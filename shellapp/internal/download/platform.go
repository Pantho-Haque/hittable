package download

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// shellTimeout bounds the helper commands below. None of them should take more
// than a few milliseconds; a hung `df` on a stale network mount must not hang
// an install.
const shellTimeout = 3 * time.Second

func output(name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), shellTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

// FreeDisk reports the bytes available on the filesystem holding dir (or its
// nearest existing parent), or 0 when it cannot be determined.
//
// This shells out rather than calling syscall.Statfs because Statfs does not
// exist on Windows, and this package must compile for every GOOS the module
// builds for without introducing a build tag or promoting x/sys to a direct
// dependency.
func FreeDisk(dir string) int64 {
	dir = nearestExisting(dir)
	if dir == "" {
		return 0
	}
	if runtime.GOOS == "windows" {
		return freeDiskWindows(dir)
	}
	// -P forces the POSIX one-line-per-filesystem format; without it a long
	// device name wraps and the columns move.
	out, ok := output("df", "-Pk", dir)
	if !ok {
		return 0
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return 0
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 4 {
		return 0
	}
	blocks, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil || blocks < 0 {
		return 0
	}
	return blocks * 1024
}

func freeDiskWindows(dir string) int64 {
	// Single-quote escaping for a PowerShell literal is doubling the quote.
	lit := strings.ReplaceAll(dir, "'", "''")
	out, ok := output("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"(Get-PSDrive -Name (Get-Item -LiteralPath '"+lit+"').PSDrive.Name).Free")
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// nearestExisting walks up from dir until it finds something that exists, so
// free space can be measured for a directory that has not been created yet.
func nearestExisting(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	for {
		if _, err := os.Stat(abs); err == nil {
			return abs
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return ""
		}
		abs = parent
	}
}

// ProcessAlive reports whether a pid names a live process. Signal 0 is the
// portable liveness probe on unix; Windows does not implement it, so a process
// os.FindProcess could open is taken as alive there rather than reporting every
// running process as dead.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	switch {
	case err == nil:
		return true
	case errors.Is(err, os.ErrProcessDone), errors.Is(err, syscall.ESRCH):
		return false
	default:
		// EPERM (someone else's process) or "not supported" (Windows): it
		// exists, we just may not signal it.
		return true
	}
}
