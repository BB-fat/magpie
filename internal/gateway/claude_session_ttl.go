package gateway

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Claude accounts saved by magpie have no user-visible transcript manager of
// their own. Keep their resumable sessions for a day since the last completed
// activity, then remove both the checkpoints and the files that belonged to
// them. Claude Code's own home is deliberately not included.
const (
	claudeAccountSessionTTL        = 24 * time.Hour
	claudeAccountSessionSweepEvery = time.Hour
)

// keepClaudeAccountSessions expires saved-account sessions once at startup
// and then while this gateway serves. The sweep is synchronous in each pass,
// so a large account cannot start overlapping removals.
func (s *Server) keepClaudeAccountSessions(ctx context.Context) {
	s.sweepClaudeAccountSessions(time.Now())
	tick := time.NewTicker(claudeAccountSessionSweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			s.sweepClaudeAccountSessions(now)
		}
	}
}

// claudeAccountSessionRefs are the sessions and work folders that must survive
// a pass. A project name only protects the folder itself: another old session
// in the same project is still expired on its own.
type claudeAccountSessionRefs struct {
	ids       map[string]bool
	works     map[string]bool
	workPaths map[string]bool
	projects  map[string]bool
}

func newClaudeAccountSessionRefs() claudeAccountSessionRefs {
	return claudeAccountSessionRefs{
		ids: map[string]bool{}, works: map[string]bool{},
		workPaths: map[string]bool{}, projects: map[string]bool{},
	}
}

func (r *claudeAccountSessionRefs) addSession(sid string, dirs []string) {
	if claudeAccountSessionIDOK(sid) {
		r.ids[sid] = true
	}
	for _, dir := range dirs {
		r.projects[filepath.Base(dir)] = true
	}
}

func (r *claudeAccountSessionRefs) addWork(configDir, work, key string) {
	if key != "" {
		r.works[key] = true
	}
	if work == "" {
		return
	}
	r.workPaths[filepath.Clean(work)] = true
	for _, dir := range claudeSessions(configDir, work) {
		r.projects[filepath.Base(dir)] = true
	}
}

func (r *claudeAccountSessionRefs) addWorkKey(key string) {
	if key == "" {
		return
	}
	r.works[key] = true
	work := filepath.Join(tuiRuntimeTempRoot(), "magpie-claude-interactive-"+key)
	for _, w := range []string{work, evalSymlinks(work)} {
		r.projects[claudeProjectName(w)] = true
	}
}

func (r *claudeAccountSessionRefs) merge(other claudeAccountSessionRefs) {
	for k := range other.ids {
		r.ids[k] = true
	}
	for k := range other.works {
		r.works[k] = true
	}
	for k := range other.workPaths {
		r.workPaths[k] = true
	}
	for k := range other.projects {
		r.projects[k] = true
	}
}

// liveClaudeAccountSessions snapshots live and shelved runs without holding a
// bridge lock while reading a run's fields. claimedSessions covers a native
// resume after it has reserved its transcript but before the run is published.
func (s *Server) liveClaudeAccountSessions() claudeAccountSessionRefs {
	live := newClaudeAccountSessionRefs()
	if s == nil {
		return live
	}
	if b := s.subscription; b != nil {
		b.mu.Lock()
		runs := make([]*subscriptionRun, 0, len(b.runs))
		for _, run := range b.runs {
			runs = append(runs, run)
		}
		saved := make([]*savedSession, 0, len(b.shelf))
		for _, session := range b.shelf {
			saved = append(saved, session)
		}
		b.mu.Unlock()
		for _, run := range runs {
			run.mu.Lock()
			live.addSession(run.sessionID, run.sessions)
			run.mu.Unlock()
		}
		for _, session := range saved {
			session.mu.Lock()
			live.addSession(session.session, session.sessions)
			session.mu.Unlock()
		}
	}
	if s.tui != nil && s.tui.rt != nil && s.tui.rt.bridge != nil {
		b := s.tui.rt.bridge
		b.mu.Lock()
		runs := make([]*tuiRuntimeSubscriptionRun, 0, len(b.runs))
		for _, run := range b.runs {
			runs = append(runs, run)
		}
		saved := make([]*tuiRuntimeSavedSession, 0, len(b.shelf))
		for _, session := range b.shelf {
			saved = append(saved, session)
		}
		for sid := range b.claimedSessions {
			live.addSession(sid, nil)
		}
		b.mu.Unlock()
		for _, run := range runs {
			run.mu.Lock()
			live.addSession(run.sessionID, run.sessions)
			live.addWork(run.nativeConfigDir, run.nativeWork, run.workKey)
			run.mu.Unlock()
		}
		for _, session := range saved {
			session.mu.Lock()
			live.addSession(session.session, session.sessions)
			session.mu.Unlock()
		}
	}
	return live
}

// pruneClaudeAccountCheckpoints expires both kinds of native checkpoint and
// returns the sessions still fresh. If either store cannot be read or replaced,
// no files are removed: an unreadable store is unknown, never an empty one.
func (s *Server) pruneClaudeAccountCheckpoints(cutoff time.Time) (fresh claudeAccountSessionRefs, checkpoints int, err error) {
	fresh = newClaudeAccountSessionRefs()
	if s == nil || s.tui == nil || s.tui.rt == nil || s.tui.rt.bridge == nil {
		return fresh, 0, nil
	}
	b := s.tui.rt.bridge
	if _, err := b.toolJournal.prune(cutoff); err != nil {
		return fresh, 0, fmt.Errorf("tool journal: %w", err)
	}
	b.stateMu.Lock()
	state, err := tuiRuntimeLoadInteractiveSessionStateStrict()
	if err != nil {
		b.stateMu.Unlock()
		return fresh, 0, fmt.Errorf("interactive checkpoint store: %w", err)
	}
	changed := false
	for key, entry := range state.Sessions {
		if claudeAccountSessionExpired(entry.UpdatedAt, cutoff) {
			delete(state.Sessions, key)
			changed = true
			checkpoints++
			continue
		}
		fresh.addSession(entry.SessionID, nil)
		fresh.addWorkKey(key)
	}
	if changed {
		if err := tuiRuntimeWriteInteractiveSessionState(state); err != nil {
			b.stateMu.Unlock()
			return fresh, 0, fmt.Errorf("replace interactive checkpoint store: %w", err)
		}
	}
	b.stateMu.Unlock()

	tuiRuntimeNativeCheckpointMu.Lock()
	native, err := tuiRuntimeLoadNativeCheckpoints()
	if err != nil {
		tuiRuntimeNativeCheckpointMu.Unlock()
		return fresh, 0, fmt.Errorf("native checkpoint store: %w", err)
	}
	changed = false
	for key, point := range native.Points {
		if claudeAccountSessionExpired(point.UpdatedAt, cutoff) {
			delete(native.Points, key)
			changed = true
			checkpoints++
			continue
		}
		fresh.addSession(point.SessionID, nil)
		fresh.addWorkKey(point.Work)
	}
	if changed {
		if err := tuiRuntimeWriteNativeCheckpoints(native); err != nil {
			tuiRuntimeNativeCheckpointMu.Unlock()
			return fresh, 0, fmt.Errorf("replace native checkpoint store: %w", err)
		}
	}
	tuiRuntimeNativeCheckpointMu.Unlock()
	return fresh, checkpoints, nil
}

func claudeAccountSessionExpired(at, cutoff time.Time) bool {
	return !at.After(cutoff)
}

func claudeAccountSessionIDOK(sid string) bool {
	return sid != "" && !strings.ContainsAny(sid, `/\\`) && !strings.Contains(sid, "..")
}

func claudeAccountWorkKeyOK(key string) bool {
	if len(key) != 64 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// sweepClaudeAccountSessions removes expired sessions and their related files
// from magpie's saved Claude account directories. Fresh checkpoints and live
// runs are protected even if an old timestamp says otherwise.
func (s *Server) sweepClaudeAccountSessions(now time.Time) {
	cutoff := now.Add(-claudeAccountSessionTTL)
	live := s.liveClaudeAccountSessions()
	fresh, checkpoints, err := s.pruneClaudeAccountCheckpoints(cutoff)
	if err != nil {
		log.Printf("claude: saved-account session cleanup deferred: %v", err)
		return
	}
	// Include a run that started while the checkpoint stores were pruned.
	live.merge(s.liveClaudeAccountSessions())
	live.merge(fresh)

	removed := 0
	root := filepath.Join(filepath.Dir(provider.Path()), "claude-accounts")
	accounts, err := os.ReadDir(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("claude: saved-account session cleanup could not read accounts: %v", err)
		return
	}
	for _, account := range accounts {
		if !account.IsDir() {
			continue
		}
		configDir := filepath.Join(root, account.Name())
		projects := filepath.Join(configDir, "projects")
		entries, err := os.ReadDir(projects)
		if err != nil {
			continue
		}
		for _, project := range entries {
			if !project.IsDir() {
				continue
			}
			dir := filepath.Join(projects, project.Name())
			oldProject := claudeAccountPathOlderThan(dir, cutoff)
			sessions, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, entry := range sessions {
				name := entry.Name()
				sid, transcript := strings.CutSuffix(name, ".jsonl")
				if transcript && !entry.IsDir() && claudeAccountSessionIDOK(sid) {
					if live.ids[sid] {
						continue
					}
					info, err := entry.Info()
					if err != nil || info.ModTime().After(cutoff) {
						continue
					}
					removeClaudeAccountSession(configDir, dir, sid)
					removed++
					continue
				}
				sid, seen := strings.CutSuffix(name, ".jsonl.seen")
				if seen && !entry.IsDir() && claudeAccountSessionIDOK(sid) {
					if live.ids[sid] {
						continue
					}
					info, err := entry.Info()
					if err == nil && !info.ModTime().After(cutoff) {
						_ = os.Remove(filepath.Join(dir, name))
					}
					continue
				}
				if entry.IsDir() && claudeAccountSessionIDOK(name) && !live.ids[name] {
					path := filepath.Join(dir, name)
					if claudeAccountPathOlderThan(path, cutoff) {
						_ = os.RemoveAll(path)
					}
				}
			}
			if oldProject && !live.projects[project.Name()] {
				_ = os.RemoveAll(dir)
			}
			sweepClaudeAccountSessionTemp(dir, cutoff, live)
		}
		for _, name := range []string{"sessions", "session-env", "paste-cache"} {
			sweepClaudeAccountResources(filepath.Join(configDir, name), cutoff, live)
		}
	}

	// Native sessions also have a stable cwd outside the account folder. It
	// contains the wrapper's settings and run state, not just the transcript.
	entries, _ := os.ReadDir(tuiRuntimeTempRoot())
	for _, entry := range entries {
		key, ok := strings.CutPrefix(entry.Name(), "magpie-claude-interactive-")
		if !ok || !entry.IsDir() || !claudeAccountWorkKeyOK(key) {
			continue
		}
		path := filepath.Join(tuiRuntimeTempRoot(), entry.Name())
		if live.works[key] || live.workPaths[filepath.Clean(path)] {
			continue
		}
		if claudeAccountPathOlderThan(path, cutoff) {
			_ = os.RemoveAll(path)
		}
	}

	// Held tool definitions are another copy of session state. They have no
	// transcript of their own, so their own last-use time is the activity mark.
	toolEntries, _ := os.ReadDir(tuiRuntimeInteractiveToolsDir())
	for _, entry := range toolEntries {
		info, err := entry.Info()
		if err == nil && !info.ModTime().After(cutoff) {
			_ = os.Remove(filepath.Join(tuiRuntimeInteractiveToolsDir(), entry.Name()))
		}
	}
	if removed > 0 || checkpoints > 0 {
		log.Printf("claude: saved-account session TTL removed %d sessions and %d checkpoints", removed, checkpoints)
	}
}

// removeClaudeAccountSession removes every per-session resource, including
// the copies Claude Code keeps outside its projects folder.
func removeClaudeAccountSession(configDir, projectDir, sid string) {
	if !claudeAccountSessionIDOK(sid) {
		return
	}
	removeSession([]string{projectDir}, sid)
	_ = os.Remove(filepath.Join(projectDir, sid+".jsonl.seen"))
	for _, root := range []string{filepath.Join(configDir, "sessions"), filepath.Join(configDir, "session-env")} {
		for _, name := range []string{sid, sid + ".json", sid + ".jsonl"} {
			_ = os.RemoveAll(filepath.Join(root, name))
		}
	}
}

// sweepClaudeAccountResources expires unkeyed resources (paste-cache) and
// per-session resources whose transcript has already gone. A directory with a
// fresh child stays, since that child is still active.
func sweepClaudeAccountResources(root string, cutoff time.Time, live claudeAccountSessionRefs) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		sid := entry.Name()
		for _, suffix := range []string{".jsonl.seen", ".jsonl", ".json"} {
			sid = strings.TrimSuffix(sid, suffix)
		}
		if live.ids[sid] {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if claudeAccountPathOlderThan(path, cutoff) {
			_ = os.RemoveAll(path)
		}
	}
}

// sweepClaudeAccountSessionTemp removes orphaned images and other passing
// files after their transcript is gone. A transcript that remains keeps its
// images, however old they are.
func sweepClaudeAccountSessionTemp(projectDir string, cutoff time.Time, live claudeAccountSessionRefs) {
	root := claudeTempDir(projectDir)
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		sid := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(sid, ".") || !claudeAccountSessionIDOK(sid) || live.ids[sid] {
			continue
		}
		if _, err := os.Stat(filepath.Join(projectDir, sid+".jsonl")); err == nil {
			continue
		}
		path := filepath.Join(root, sid)
		if claudeAccountPathOlderThan(path, cutoff) {
			_ = os.RemoveAll(path)
		}
	}
}

// claudeAccountPathOlderThan says every entry under path is at or past the
// cutoff. Read errors make the path unknown and therefore keep it.
func claudeAccountPathOlderThan(path string, cutoff time.Time) bool {
	old := true
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			old = false
			return filepath.SkipAll
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			old = false
			return filepath.SkipAll
		}
		return nil
	})
	return old
}
