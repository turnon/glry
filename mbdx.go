package main

import (
	"log"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/turnon/glry/embedding"
)

// uvxLookPath finds uvx on PATH, as exec.LookPath does. Tests replace it so
// that they control whether uvx is present.
var uvxLookPath = exec.LookPath

// embedConfigBlank reports whether c leaves the embedding service
// unconfigured: every field is blank, or holds the default the app fills in
// for it.
func embedConfigBlank(c embedding.EmbedConfig) bool {
	return c.WithDefaults() == embedding.DefaultEmbedConfig()
}

// mbdxCommand returns the uvx path to run `uvx mbdx` with when the machine
// is an Apple Silicon Mac, uvx is on PATH, and c leaves the embedding
// service blank.
func mbdxCommand(goos, goarch string, c embedding.EmbedConfig, lookPath func(string) (string, error)) (string, bool) {
	if goos != "darwin" || goarch != "arm64" {
		return "", false
	}
	if !embedConfigBlank(c) {
		return "", false
	}
	uvx, err := lookPath("uvx")
	if err != nil {
		return "", false
	}
	return uvx, true
}

// startMBDXForEmbedding starts `uvx mbdx` when mbdxCommand says this machine
// and config want it, returning nil when it should not start or cannot.
func startMBDXForEmbedding(c embedding.EmbedConfig) *mbdxProcess {
	uvx, ok := mbdxCommand(runtime.GOOS, runtime.GOARCH, c, uvxLookPath)
	if !ok {
		return nil
	}
	p, err := startMBDX(uvx)
	if err != nil {
		log.Printf("starting uvx mbdx: %v", err)
		return nil
	}
	return p
}

// mbdxProcess is a running `uvx mbdx` child, with Stop shutting down the
// command and everything it started.
type mbdxProcess struct {
	cmd      *exec.Cmd
	done     chan struct{}
	stopOnce sync.Once
}

// startMBDX runs `uvx mbdx` and returns the process to stop when glry closes.
func startMBDX(uvx string) (*mbdxProcess, error) {
	cmd := exec.Command(uvx, "mbdx")
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &mbdxProcess{cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// Stop shuts the process down, asking it to stop first and killing it when
// it does not exit. Stopping more than once is harmless.
func (p *mbdxProcess) Stop() {
	if p == nil {
		return
	}
	p.stopOnce.Do(func() {
		terminateProcess(p.cmd)
		select {
		case <-p.done:
			return
		case <-time.After(2 * time.Second):
		}
		killProcess(p.cmd)
		select {
		case <-p.done:
		case <-time.After(time.Second):
		}
	})
}
