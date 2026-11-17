package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestClaudeAccountSessionTTLRemovesSessionsAndRelatedResources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	tempRoot := filepath.Join(home, "tmp")
	oldSettings := tuiRuntimeSettings
	t.Cleanup(func() { tuiRuntimeSettings = oldSettings })
	initTUIRuntime(&tuiRuntimeConfig{StateDir: filepath.Join(home, "state"), TempRoot: tempRoot})

	now := time.Now()
	old := now.Add(-25 * time.Hour)
	recent := now.Add(-time.Hour)
	account := filepath.Join(filepath.Dir(provider.Path()), "claude-accounts", "0123456789abcdef")
	oldWorkKey, freshWorkKey, activeWorkKey := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	oldWork := filepath.Join(tempRoot, "magpie-claude-interactive-"+oldWorkKey)
	freshWork := filepath.Join(tempRoot, "magpie-claude-interactive-"+freshWorkKey)
	activeWork := filepath.Join(tempRoot, "magpie-claude-interactive-"+activeWorkKey)
	oldProject := filepath.Join(account, "projects", claudeProjectName(oldWork))
	freshProject := filepath.Join(account, "projects", claudeProjectName(freshWork))
	activeProject := filepath.Join(account, "projects", claudeProjectName(activeWork))
	oldSID, orphanSID, freshSID, activeSID := "old-session", "orphan-session", "fresh-session", "active-session"

	write := func(path string, at time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("session resource"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	age := func(path string, at time.Time) {
		t.Helper()
		if err := filepath.WalkDir(path, func(p string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(p, at, at)
		}); err != nil {
			t.Fatal(err)
		}
	}

	write(filepath.Join(oldProject, oldSID+".jsonl"), old)
	write(filepath.Join(oldProject, oldSID+".jsonl.seen"), old)
	write(filepath.Join(oldProject, orphanSID+".jsonl"), old)
	write(filepath.Join(oldProject, oldSID, "subagents", "agent.jsonl"), old)
	write(filepath.Join(oldProject, "notes.txt"), old)
	write(filepath.Join(freshProject, freshSID+".jsonl"), recent)
	write(filepath.Join(activeProject, activeSID+".jsonl"), old)
	write(filepath.Join(oldWork, ".claude", "settings.local.json"), old)
	write(filepath.Join(freshWork, ".claude", "settings.local.json"), recent)
	write(filepath.Join(activeWork, ".claude", "settings.local.json"), old)
	for _, sid := range []string{oldSID, orphanSID, activeSID} {
		project := oldProject
		if sid == activeSID {
			project = activeProject
		}
		write(filepath.Join(claudeTempDir(project), sid, "images", "1.png"), old)
	}
	write(filepath.Join(claudeTempDir(freshProject), freshSID, "images", "1.png"), recent)
	for _, root := range []string{"sessions", "session-env"} {
		write(filepath.Join(account, root, oldSID, "state.json"), old)
		write(filepath.Join(account, root, activeSID, "state.json"), old)
		write(filepath.Join(account, root, freshSID, "state.json"), recent)
	}
	write(filepath.Join(account, "paste-cache", "old.txt"), old)
	write(filepath.Join(account, "paste-cache", "fresh.txt"), recent)
	write(filepath.Join(account, ".credentials.json"), old)
	write(filepath.Join(account, "settings.json"), old)
	age(oldProject, old)
	age(oldWork, old)
	age(activeProject, old)
	age(activeWork, old)
	age(filepath.Join(account, "sessions", oldSID), old)
	age(filepath.Join(account, "session-env", oldSID), old)
	age(filepath.Join(account, "sessions", activeSID), old)
	age(filepath.Join(account, "session-env", activeSID), old)
	age(claudeTempDir(oldProject), old)
	age(claudeTempDir(activeProject), old)

	state := tuiRuntimeInteractiveSessionState{Version: tuiRuntimeInteractiveSessionStateVersion, Sessions: map[string]tuiRuntimeInteractiveSessionEntry{
		oldWorkKey:   {SessionID: oldSID, ConvKey: "old-conv", InstructionKey: "old-context", UpdatedAt: old},
		freshWorkKey: {SessionID: freshSID, ConvKey: "fresh-conv", InstructionKey: "fresh-context", UpdatedAt: recent},
	}}
	writeCheckpoint(t, tuiRuntimeInteractiveSessionStatePath(), state)
	native := tuiRuntimeNativeCheckpointStore{Version: tuiRuntimeNativeCheckpointVersion, Points: map[string]tuiRuntimeNativeCheckpoint{
		"old":   {SessionID: oldSID, Work: oldWorkKey, UpdatedAt: old},
		"fresh": {SessionID: freshSID, Work: freshWorkKey, UpdatedAt: recent},
	}}
	writeCheckpoint(t, tuiRuntimeNativeCheckpointPath(), native)
	write(filepath.Join(tuiRuntimeInteractiveToolsDir(), "old.json"), old)
	write(filepath.Join(tuiRuntimeInteractiveToolsDir(), "fresh.json"), recent)

	bridge := tuiRuntimeNewSubscriptionBridge()
	t.Cleanup(func() { tuiRuntimeBridges.Delete(bridge) })
	bridge.runs["active"] = &tuiRuntimeSubscriptionRun{
		bridge: bridge, token: "active", interactive: true, sessionID: activeSID,
		nativeConfigDir: account, nativeWork: activeWork, workKey: activeWorkKey,
	}
	s := &Server{
		subscription: &subscriptionBridge{runs: map[string]*subscriptionRun{}, shelf: map[string]*savedSession{}},
		tui:          &tuiRuntimeBridge{rt: &tuiRuntime{bridge: bridge}},
	}
	s.sweepClaudeAccountSessions(now)

	for _, path := range []string{
		oldProject, oldWork,
		filepath.Join(claudeTempDir(oldProject), oldSID),
		filepath.Join(claudeTempDir(oldProject), orphanSID),
		filepath.Join(account, "sessions", oldSID),
		filepath.Join(account, "session-env", oldSID),
		filepath.Join(account, "paste-cache", "old.txt"),
		filepath.Join(tuiRuntimeInteractiveToolsDir(), "old.json"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("expired resource remains: %s", path)
		}
	}
	for _, path := range []string{
		filepath.Join(freshProject, freshSID+".jsonl"), freshWork,
		filepath.Join(claudeTempDir(freshProject), freshSID),
		filepath.Join(account, "sessions", freshSID),
		filepath.Join(account, "session-env", freshSID),
		filepath.Join(account, "paste-cache", "fresh.txt"),
		filepath.Join(tuiRuntimeInteractiveToolsDir(), "fresh.json"),
		filepath.Join(activeProject, activeSID+".jsonl"), activeWork,
		filepath.Join(claudeTempDir(activeProject), activeSID),
		filepath.Join(account, "sessions", activeSID),
		filepath.Join(account, "session-env", activeSID),
		filepath.Join(account, ".credentials.json"), filepath.Join(account, "settings.json"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("fresh or active resource was removed: %s: %v", path, err)
		}
	}
	gotState, err := tuiRuntimeLoadInteractiveSessionStateStrict()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := gotState.Sessions[oldWorkKey]; ok {
		t.Error("expired interactive checkpoint remains")
	}
	if _, ok := gotState.Sessions[freshWorkKey]; !ok {
		t.Error("fresh interactive checkpoint was removed")
	}
	gotNative, err := tuiRuntimeLoadNativeCheckpoints()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := gotNative.Points["old"]; ok {
		t.Error("expired native checkpoint remains")
	}
	if _, ok := gotNative.Points["fresh"]; !ok {
		t.Error("fresh native checkpoint was removed")
	}

	ownTranscript := filepath.Join(home, ".claude", "projects", "own", "own-session.jsonl")
	write(ownTranscript, old)
	s.sweepClaudeAccountSessions(now)
	if _, err := os.Stat(ownTranscript); err != nil {
		t.Fatalf("Claude Code's own home was swept: %v", err)
	}
}

func TestClaudeAccountSessionTTLRejectsExpiredCheckpoints(t *testing.T) {
	dir := t.TempDir()
	oldSettings := tuiRuntimeSettings
	t.Cleanup(func() { tuiRuntimeSettings = oldSettings })
	initTUIRuntime(&tuiRuntimeConfig{StateDir: dir})
	bridge := tuiRuntimeNewSubscriptionBridge()
	t.Cleanup(func() { tuiRuntimeBridges.Delete(bridge) })
	owner, outer := "owner", "outer"
	if err := bridge.saveInteractiveSession(owner, outer, tuiRuntimeInteractiveSessionEntry{
		SessionID: "sid", ConvKey: "conv", InstructionKey: "instructions",
	}); err != nil {
		t.Fatal(err)
	}
	state, err := tuiRuntimeLoadInteractiveSessionStateStrict()
	if err != nil {
		t.Fatal(err)
	}
	for key, entry := range state.Sessions {
		entry.UpdatedAt = time.Now().Add(-25 * time.Hour)
		state.Sessions[key] = entry
	}
	writeCheckpoint(t, tuiRuntimeInteractiveSessionStatePath(), state)
	if _, ok, err := bridge.loadInteractiveSession(owner, outer); err != nil || ok {
		t.Fatalf("expired interactive checkpoint was offered for resume: ok=%v err=%v", ok, err)
	}
	if err := bridge.markInteractiveSessionDirty(owner, outer); err == nil {
		t.Fatal("expired interactive checkpoint was reactivated")
	}
	bridge.toolJournal = &tuiRuntimeInteractiveToolJournal{}
	run := &tuiRuntimeSubscriptionRun{
		bridge: bridge, owner: owner, outerSession: outer, sessionID: "new-sid",
		firstTurnAnchorKey: "new-anchor", seenMCPCallIDs: map[string]bool{"call": true},
		interactiveContextSnapshot: &tuiRuntimeInteractiveContextDiagnosticSnapshot{instructions: "new-instructions"},
	}
	if err := run.persistFirstToolAnchorLocked(); err != nil {
		t.Fatalf("an expired checkpoint blocked a new conversation: %v", err)
	}

	scope := "scope"
	messages := []Message{
		{Role: "user", Parts: []Part{{Kind: Text, Text: "question"}}},
		{Role: "assistant", Parts: []Part{{Kind: Text, Text: "answer"}}},
		{Role: "user", Parts: []Part{{Kind: Text, Text: "next"}}},
	}
	digests := tuiRuntimePrefixDigests(scope, messages)
	if err := tuiRuntimeSaveNativeCheckpoint(tuiRuntimeNativeCheckpoint{
		Prefix: tuiRuntimeNativeCheckpointKey(scope, digests[1])[len(scope)+1:], Scope: scope,
		SessionID: "sid", Row: "row", Work: "work", InstructionKey: "instructions",
	}); err != nil {
		t.Fatal(err)
	}
	native, err := tuiRuntimeLoadNativeCheckpoints()
	if err != nil {
		t.Fatal(err)
	}
	for key, point := range native.Points {
		point.UpdatedAt = time.Now().Add(-25 * time.Hour)
		native.Points[key] = point
	}
	writeCheckpoint(t, tuiRuntimeNativeCheckpointPath(), native)
	req := &tuiRuntimeRequest{Request: Request{Messages: messages}}
	req.scope = scope
	if _, _, ok := tuiRuntimeFindNativeCheckpoint(req, ""); ok {
		t.Fatal("expired native checkpoint was offered for resume")
	}
}

func TestClaudeAccountSessionTTLPrunesWholeToolJournalCalls(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("durable tool journal requires its interprocess lock")
	}
	journal := &tuiRuntimeInteractiveToolJournal{path: filepath.Join(t.TempDir(), "journal.jsonl")}
	registered := tuiRuntimeInteractiveToolEvidence{
		Session: "session", Run: "run", Call: "call", Tool: "tool", ArgsHash: "args", Stage: "registered",
	}
	if err := journal.append(registered); err != nil {
		t.Fatal(err)
	}
	verified := registered
	verified.Stage, verified.Result = "result_verified", "result"
	if err := journal.append(verified); err != nil {
		t.Fatal(err)
	}
	if removed, err := journal.prune(time.Now().Add(-time.Hour)); err != nil || removed != 0 {
		t.Fatalf("recent tool evidence was pruned: removed=%d err=%v", removed, err)
	}
	if removed, err := journal.prune(time.Now().Add(time.Hour)); err != nil || removed != 2 {
		t.Fatalf("whole expired call was not pruned: removed=%d err=%v", removed, err)
	}
	records, err := journal.read()
	if err != nil || len(records) != 0 {
		t.Fatalf("expired tool evidence remains: %+v, err=%v", records, err)
	}
}

func TestClaudeAccountSessionTTLUnreadableCheckpointsKeepSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	oldSettings := tuiRuntimeSettings
	t.Cleanup(func() { tuiRuntimeSettings = oldSettings })
	initTUIRuntime(&tuiRuntimeConfig{StateDir: filepath.Join(home, "state"), TempRoot: filepath.Join(home, "tmp")})
	if err := os.MkdirAll(filepath.Dir(tuiRuntimeInteractiveSessionStatePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tuiRuntimeInteractiveSessionStatePath(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	account := filepath.Join(filepath.Dir(provider.Path()), "claude-accounts", "account")
	transcript := filepath.Join(account, "projects", "project", "old.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("session"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(transcript, old, old); err != nil {
		t.Fatal(err)
	}
	bridge := tuiRuntimeNewSubscriptionBridge()
	t.Cleanup(func() { tuiRuntimeBridges.Delete(bridge) })
	s := &Server{tui: &tuiRuntimeBridge{rt: &tuiRuntime{bridge: bridge}}}
	s.sweepClaudeAccountSessions(time.Now())
	if _, err := os.Stat(transcript); err != nil {
		t.Fatalf("a session was deleted while its checkpoint store was unreadable: %v", err)
	}
}

func writeCheckpoint(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
