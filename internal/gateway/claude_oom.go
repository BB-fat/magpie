package gateway

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// claudeOOMScoreAdj is the oom_score_adj each Claude Code magpie starts is
// given on Linux, with what starts it (its TUI wrapper, tmux, MCP helper).
// When memory runs out, the kernel then ends a Claude Code before the
// gateway, sshd and the users' session managers (100): with all of them
// at 0 it took the gateway four times on one evening, and every
// conversation with it.
const claudeOOMScoreAdj = 500

// claudeOOMAdjust gives pid claudeOOMScoreAdj; tests give their own.
var claudeOOMAdjust = func(pid int) { raiseOOMScore(runtime.GOOS, "/", pid, claudeOOMScoreAdj) }

// raiseOOMScore raises pid's oom_score_adj under root to to, and says
// whether it is that high now. Only Linux has one; a higher one is left as
// it is, and a file that can't be read or written changes nothing (the
// process has ended, or the system has no such file).
func raiseOOMScore(goos, root string, pid, to int) bool {
	if goos != "linux" || pid <= 0 {
		return false
	}
	file := filepath.Join(root, "proc", strconv.Itoa(pid), "oom_score_adj")
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n >= to {
		return true
	}
	return os.WriteFile(file, []byte(strconv.Itoa(to)), 0) == nil
}
