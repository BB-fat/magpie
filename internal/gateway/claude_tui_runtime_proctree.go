package gateway

import (
	"context"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/proc"
)

// commandContext is proc.CommandContext with a bounded WaitDelay after ctx
// ends, so a detached child can't hold the run's pipes forever.
func tuiRuntimeCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := proc.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// procTree is a run's wrapper and every process it starts. tmux gives a
// pane a session of its own, so Claude Code and its MCP helper are not in
// the wrapper's group: the tree also keeps the processes it has seen under
// the wrapper (seen), each by its start time, and ends those still running
// as the same process once the wrapper has gone. It ends nothing by name.
type tuiRuntimeProcTree struct {
	tree *proc.Tree
	pid  int

	mu   sync.Mutex
	seen map[int]uint64 // pid → start time, of the wrapper's descendants
}

func tuiRuntimeStartTree(cmd *exec.Cmd) (*tuiRuntimeProcTree, error) {
	tuiRuntimeEndWithParent(cmd)
	t, err := proc.StartTree(cmd)
	if err != nil {
		return nil, err
	}
	// what the wrapper starts from now on is given the same
	claudeOOMAdjust(cmd.Process.Pid)
	return &tuiRuntimeProcTree{tree: t, pid: cmd.Process.Pid, seen: map[int]uint64{}}, nil
}

// look notes the wrapper's descendants as they are now, and gives one
// seen the first time claudeOOMScoreAdj, in case it was started before the
// wrapper had it.
func (t *tuiRuntimeProcTree) look() {
	found := tuiRuntimeDescendants(t.pid)
	var fresh []int
	t.mu.Lock()
	for pid, start := range found {
		if had, ok := t.seen[pid]; !ok || had != start {
			fresh = append(fresh, pid)
		}
		t.seen[pid] = start
	}
	t.mu.Unlock()
	for _, pid := range fresh {
		claudeOOMAdjust(pid)
	}
}

// rss is what the wrapper and every process seen under it hold resident,
// and false when it could not be read.
func (t *tuiRuntimeProcTree) rss() (int64, bool) {
	t.look()
	t.mu.Lock()
	pids := map[int]uint64{t.pid: 0}
	for pid, start := range t.seen {
		pids[pid] = start
	}
	t.mu.Unlock()
	return tuiRuntimeGroupRSS(pids)
}

// Wait waits for the wrapper, then ends what it and its panes left. It is
// called once the wrapper's output has ended, when what it started has
// been adopted by init already: what was seen under it before (the
// readings, abort) is what is ended.
func (t *tuiRuntimeProcTree) Wait() error {
	err := t.tree.Wait()
	t.sweep()
	return err
}

// Kill ends the wrapper, its group and every process seen under it.
func (t *tuiRuntimeProcTree) Kill() {
	t.look()
	t.tree.Kill()
	t.sweep()
}

// sweep kills the processes seen under the wrapper that still run as the
// process seen.
func (t *tuiRuntimeProcTree) sweep() {
	t.mu.Lock()
	seen := t.seen
	t.seen = map[int]uint64{}
	t.mu.Unlock()
	tuiRuntimeKillSeen(seen)
}

// upOnOutput reads r, and says up once the first of it is read.
type tuiRuntimeUpOnOutput struct {
	r    io.Reader
	up   func()
	said bool
}

func (o *tuiRuntimeUpOnOutput) Read(p []byte) (int, error) {
	n, err := o.r.Read(p)
	if n > 0 && !o.said {
		o.said = true
		if o.up != nil {
			o.up()
		}
	}
	return n, err
}
