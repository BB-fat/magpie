package gateway

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// guardRoom is freshRoom with no bound on how many run, starts held to
// starts, and the memory left read from head (in MiB, below 0 not known).
func guardRoom(t *testing.T, starts int, head *atomic.Int64) {
	t.Helper()
	freshRoom(t, 0)
	oldStarts, oldHead, oldLook, oldLongest := claudeStartsMost, claudeMemHeadroom, roomLook, claudeStartLongest
	claudeStartsMost = func() int { return starts }
	claudeMemHeadroom = func() (int64, bool) {
		n := head.Load()
		return n << 20, n >= 0
	}
	roomLook = 10 * time.Millisecond
	t.Cleanup(func() {
		claudeStartsMost, claudeMemHeadroom, roomLook, claudeStartLongest = oldStarts, oldHead, oldLook, oldLongest
	})
}

// takeWithin is takeStarting given d: whether it had room, and its funcs.
func takeWithin(t *testing.T, d time.Duration) (func(bool), func(), bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	free, up, err := claudeRoom.takeStarting(ctx, "a test run")
	if err != nil {
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("take: %v", err)
		}
		return nil, nil, false
	}
	return free, up, true
}

// A Claude Code is not started while the memory left holds no more, even
// with no bound on how many run: on a 2 GiB host the bound from memory let
// 10 TUI runs in, and the kernel killed the gateway with them. One with
// nothing else running is let in, as only it could free any; one waiting
// is let in once the memory is there.
func TestClaudeRoomWaitsForMemoryLeft(t *testing.T) {
	var head atomic.Int64
	head.Store(100) // MiB: less than one more wants
	guardRoom(t, 10, &head)

	free1, up1, ok := takeWithin(t, time.Second)
	if !ok {
		t.Fatal("the first run waited, with nothing running to free memory")
	}
	defer free1(false)
	up1()
	if _, _, ok := takeWithin(t, 200*time.Millisecond); ok {
		t.Fatal("a second run started with 100 MiB left")
	}
	got := make(chan func(bool), 1)
	go func() {
		free, _, ok := takeWithin(t, 5*time.Second)
		if ok {
			got <- free
		}
		close(got)
	}()
	time.Sleep(50 * time.Millisecond)
	head.Store(4096)
	select {
	case free, ok := <-got:
		if !ok {
			t.Fatal("the waiting run found no room once 4 GiB were left")
		}
		free(false)
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting run did not start once 4 GiB were left")
	}
}

// The memory a new one waits for counts those still starting, which have
// not grown to what they will hold yet.
func TestClaudeRoomMemoryCountsThoseStarting(t *testing.T) {
	var head atomic.Int64
	head.Store(claudeMemNeed(0)>>20 + 1) // enough for one more, not two
	guardRoom(t, 10, &head)
	free1, up1, _ := takeWithin(t, time.Second)
	defer free1(false)
	up1()
	free2, up2, ok := takeWithin(t, time.Second)
	if !ok {
		t.Fatal("a run waited with memory left for one more")
	}
	defer free2(false)
	if _, _, ok := takeWithin(t, 200*time.Millisecond); ok {
		t.Fatal("a third run started beside one starting, with memory for one")
	}
	up2()
	if free3, _, ok := takeWithin(t, time.Second); !ok {
		t.Fatal("a third run waited once the second was up")
	} else {
		free3(false)
	}
}

// No more Claude Code start at once than claudeStartsMost: a gateway
// coming back up started every conversation's at once, on one CPU. One
// that is up, freed, or starting past claudeStartLongest lets the next in.
func TestClaudeRoomStartsAtMostStartsMost(t *testing.T) {
	var head atomic.Int64
	head.Store(-1)
	guardRoom(t, 2, &head)
	free1, up1, _ := takeWithin(t, time.Second)
	free2, _, _ := takeWithin(t, time.Second)
	defer free1(false)
	if _, _, ok := takeWithin(t, 200*time.Millisecond); ok {
		t.Fatal("a third run started beside two starting")
	}
	up1()
	free3, up3, ok := takeWithin(t, time.Second)
	if !ok {
		t.Fatal("a run waited once one of two starting was up")
	}
	defer free3(false)
	free2(false) // freed before it said it was up
	free4, _, ok := takeWithin(t, time.Second)
	if !ok {
		t.Fatal("a run waited once one starting was freed")
	}
	defer free4(false)
	up3()
	up3() // once only
	claudeStartLongest = 50 * time.Millisecond
	free5, _, ok := takeWithin(t, time.Second)
	if !ok {
		t.Fatal("a run waited beside one starting")
	}
	defer free5(false)
	if free6, _, ok := takeWithin(t, 2*time.Second); !ok {
		t.Fatal("a run waited on one that never said it was up, past claudeStartLongest")
	} else {
		free6(false)
	}
	claudeRoom.mu.Lock()
	starting := claudeRoom.starting
	claudeRoom.mu.Unlock()
	if starting < 0 {
		t.Fatalf("%d starting: a place said it was up twice", starting)
	}
}

// One that finds no room for want of memory is answered 503 in the words
// routing knows, saying why.
func TestClaudeRoomShortOfMemoryIs503(t *testing.T) {
	var head atomic.Int64
	head.Store(10)
	guardRoom(t, 10, &head)
	old := claudeRoomWait
	claudeRoomWait = 50 * time.Millisecond
	t.Cleanup(func() { claudeRoomWait = old })
	free1, _, _ := takeWithin(t, time.Second)
	defer free1(false)
	_, _, err := claudeRoom.takeStarting(context.Background(), "a test run")
	var full *claudeFull
	if !errors.As(err, &full) {
		t.Fatalf("err %v, want claudeFull", err)
	}
	if msg := err.Error(); !strings.Contains(msg, claudeNoRoomSaid) || !strings.Contains(msg, "MiB of memory left") {
		t.Fatalf("message %q", msg)
	}
}

// writeFixture writes files under root, by path.
func writeFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, s := range files {
		f := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The memory left is the least of MemAvailable and, for each cgroup with a
// limit, that limit less what the group uses, its inactive file pages
// counted as free.
func TestClaudeMemHeadroom(t *testing.T) {
	const mib = 1 << 20
	meminfo := "MemTotal:        4010000 kB\nMemFree:          500000 kB\nMemAvailable:    2097152 kB\n" // 2048 MiB
	cg := "sys/fs/cgroup/system.slice/magpie.service/"
	for _, c := range []struct {
		name  string
		files map[string]string
		want  int64
		known bool
	}{
		{"no cgroup limit", map[string]string{
			"proc/meminfo": meminfo, "proc/self/cgroup": "0::/system.slice/magpie.service\n",
			cg + "memory.max": "max\n", cg + "memory.current": "1073741824\n",
		}, 2048 * mib, true},
		{"the service's MemoryMax", map[string]string{
			"proc/meminfo": meminfo, "proc/self/cgroup": "0::/system.slice/magpie.service\n",
			cg + "memory.max": strconv.Itoa(3200*mib) + "\n", cg + "memory.current": strconv.Itoa(2900*mib) + "\n",
			cg + "memory.stat": "anon 2000000000\nfile 565415936\ninactive_file " + strconv.Itoa(100*mib) + "\n",
		}, 400 * mib, true},
		{"a parent's limit, the least", map[string]string{
			"proc/meminfo": meminfo, "proc/self/cgroup": "0::/system.slice/magpie.service\n",
			cg + "memory.max": strconv.Itoa(3200*mib) + "\n", cg + "memory.current": strconv.Itoa(1000*mib) + "\n",
			"sys/fs/cgroup/system.slice/memory.high":    strconv.Itoa(1500*mib) + "\n",
			"sys/fs/cgroup/system.slice/memory.current": strconv.Itoa(1300*mib) + "\n",
		}, 200 * mib, true},
		{"over its limit", map[string]string{
			"proc/meminfo": meminfo, "proc/self/cgroup": "0::/system.slice/magpie.service\n",
			cg + "memory.max": strconv.Itoa(1000*mib) + "\n", cg + "memory.current": strconv.Itoa(1100*mib) + "\n",
		}, -100 * mib, true},
		{"nothing read", map[string]string{}, 0, false},
	} {
		root := t.TempDir()
		writeFixture(t, root, c.files)
		got, known := memHeadroom("linux", root)
		if got != c.want || known != c.known {
			t.Errorf("%s: %d MiB known %v, want %d MiB known %v", c.name, got/mib, known, c.want/mib, c.known)
		}
	}
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"proc/meminfo": meminfo})
	if _, known := memHeadroom("darwin", root); known {
		t.Error("memory left known off Linux")
	}
}

// A Claude Code's oom_score_adj is raised to claudeOOMScoreAdj, never
// lowered, and a file not there changes nothing.
func TestRaiseOOMScore(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"proc/10/oom_score_adj": "0\n", "proc/11/oom_score_adj": "900\n"})
	if !raiseOOMScore("linux", root, 10, 500) {
		t.Error("pid 10 not raised")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "proc/10/oom_score_adj")); strings.TrimSpace(string(b)) != "500" {
		t.Errorf("pid 10 has %q, want 500", b)
	}
	if !raiseOOMScore("linux", root, 11, 500) {
		t.Error("pid 11, at 900, said lower")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "proc/11/oom_score_adj")); strings.TrimSpace(string(b)) != "900" {
		t.Errorf("pid 11 lowered to %q", b)
	}
	if raiseOOMScore("linux", root, 12, 500) {
		t.Error("pid 12, not there, said raised")
	}
	if _, err := os.Stat(filepath.Join(root, "proc/12")); err == nil {
		t.Error("pid 12's folder made")
	}
	if raiseOOMScore("darwin", root, 10, 500) {
		t.Error("raised off Linux")
	}
}

// A TUI run's wrapper, and what it starts, have claudeOOMScoreAdj on the
// real system, so the kernel ends them before the gateway.
func TestClaudeTUITreeIsFirstForTheOOMKiller(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("oom_score_adj is Linux's")
	}
	pidFile := filepath.Join(t.TempDir(), "child")
	cmd := exec.Command("/bin/sh", "-c", "sleep 30 & echo $! > "+pidFile+"; wait")
	tree, err := tuiRuntimeStartTree(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tree.Kill(); _ = tree.Wait() })
	adj := func(pid int) int {
		b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/oom_score_adj")
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return n
	}
	if got := adj(cmd.Process.Pid); got != claudeOOMScoreAdj {
		t.Fatalf("wrapper has %d, want %d", got, claudeOOMScoreAdj)
	}
	var child int
	waitFor(t, "the wrapper's child", func() bool {
		b, _ := os.ReadFile(pidFile)
		child, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return child > 0
	})
	tree.look()
	if got := adj(child); got != claudeOOMScoreAdj {
		t.Fatalf("wrapper's child has %d, want %d", got, claudeOOMScoreAdj)
	}
}

// A TUI run says its Claude Code is up once its wrapper first writes, long
// before the run ends, so another may start beside it.
func TestClaudeTUIRunIsUpAtItsFirstLine(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "go")
	rows := strings.Split(tuiTextRows, "\n")
	wrapper := tuiWrapper(t, rows[0])
	b, _ := os.ReadFile(wrapper)
	script := string(b) + "while [ ! -f " + gate + " ]; do sleep 0.02; done\nprintf '%s\\n' '" + rows[1] + "'\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	var head atomic.Int64
	head.Store(-1)
	guardRoom(t, 10, &head)
	p := tuiAccount(t, wrapper)
	s := tuiTestServer(t)
	body := `{"model":"claude-sonnet-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), provider.Anthropic, p, "claude-sonnet-5", []byte(body), &Usage{})
	}()
	waitFor(t, "the run takes a place", func() bool { return claudeRoomLive() == 1 })
	waitFor(t, "the run is up, still running", func() bool {
		claudeRoom.mu.Lock()
		defer claudeRoom.mu.Unlock()
		return claudeRoom.starting == 0 && claudeRoom.live == 1
	})
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}

// upOnOutput says up once, at the first bytes read, not before.
func TestUpOnOutput(t *testing.T) {
	var n int
	o := &tuiRuntimeUpOnOutput{r: strings.NewReader("ab"), up: func() { n++ }}
	buf := make([]byte, 1)
	if n != 0 {
		t.Fatal("up before a read")
	}
	for {
		if _, err := o.Read(buf); err != nil {
			break
		}
	}
	if n != 1 {
		t.Fatalf("up said %d times, want 1", n)
	}
}
