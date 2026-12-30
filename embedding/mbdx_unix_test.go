//go:build unix

package embedding

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Closing glry shuts down `uvx mbdx` and the child processes it started.
func TestMBDXStopShutsDownProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	script := filepath.Join(dir, "uvx")
	contents := "#!/bin/sh\nsleep 60 &\necho $! > '" + pidFile + "'\nwait\n"
	if err := os.WriteFile(script, []byte(contents), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := startMBDX(script)
	if err != nil {
		t.Fatalf("starting fake uvx: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	var pid int
	for {
		data, err := os.ReadFile(pidFile)
		if err == nil {
			pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatalf("child pid %q: %v", data, err)
			}
			break
		}
		if time.Now().After(deadline) {
			p.Stop()
			t.Fatal("fake uvx did not start its child")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.Stop()
	p.Stop() // idempotent
	deadline = time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if err == syscall.ESRCH {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("uvx child %d is still running after Stop: %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
