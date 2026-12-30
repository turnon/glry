package embedding

import (
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// uvxLookPath finds uvx on PATH, as exec.LookPath does. Tests replace it so
// that they control whether uvx is present.
var uvxLookPath = exec.LookPath

// embedConfigBlank reports whether c leaves the embedding service
// unconfigured: every field is blank, or holds the default the app fills in
// for it.
func embedConfigBlank(c EmbedConfig) bool {
	return c.WithDefaults() == DefaultEmbedConfig()
}

// mbdxCommand returns the uvx path to run `uvx mbdx` with when the machine
// is an Apple Silicon Mac, uvx is on PATH, and c leaves the embedding
// service blank.
func mbdxCommand(goos, goarch string, c EmbedConfig, lookPath func(string) (string, error)) (string, bool) {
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

// ServiceStatus is what a local embedding service started by StartService is
// doing: its name, the latest download progress it reported, and whether it
// is still starting rather than ready to answer.
type ServiceStatus struct {
	Service  string
	Progress string
	Starting bool
}

// Process is a running embedding service child, with Stop shutting
// down the command and everything it started.
type Process struct {
	cmd      *exec.Cmd
	done     chan struct{}
	stopOnce sync.Once

	service   embeddingService
	url       string
	ready     chan struct{}
	readyOnce sync.Once

	mu        sync.Mutex
	outputBuf string
	progress  string
	lastLine  string
	exitErr   error
	onChange  func()
}

// mbdxArgs returns the arguments uvx runs mbdx with. The default port needs
// no argument.
func mbdxArgs(port int) []string {
	args := []string{"mbdx"}
	if port != 0 && port != defaultPort {
		args = append(args, "--port", strconv.Itoa(port))
	}
	return args
}

// startMBDX runs `uvx mbdx` on port and returns the process to stop when
// glry closes.
func startMBDX(uvx string, port ...int) (*Process, error) {
	p := 0
	if len(port) > 0 {
		p = port[0]
	}
	return startEmbeddingProcess(embeddingServiceMBDX, uvx, mbdxArgs(p)...)
}

type outputWriter func([]byte)

func (f outputWriter) Write(b []byte) (int, error) {
	f(b)
	return len(b), nil
}

// startEmbeddingProcess runs path with args as an embedding service child,
// returning the process to stop when glry closes. Its output still reaches
// stderr, and is read for download progress while the service starts.
func startEmbeddingProcess(service embeddingService, path string, args ...string) (*Process, error) {
	cmd := exec.Command(path, args...)
	p := &Process{
		cmd:     cmd,
		done:    make(chan struct{}),
		service: service,
		ready:   make(chan struct{}),
	}
	out := io.MultiWriter(os.Stderr, outputWriter(p.consumeOutput))
	cmd.Stdout = out
	cmd.Stderr = out
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		err := cmd.Wait()
		p.mu.Lock()
		p.exitErr = err
		p.mu.Unlock()
		close(p.done)
		p.changed()
	}()
	return p, nil
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
var progressRE = regexp.MustCompile(`^(.*?)\s*(\d{1,3})%\|[^|]*\|\s*(.*)$`)

// parseProgressLine turns a tqdm-style progress bar into short text for the
// search view, and reports whether the line was a progress bar.
func parseProgressLine(line string) (string, bool) {
	line = strings.TrimSpace(ansiRE.ReplaceAllString(line, ""))
	m := progressRE.FindStringSubmatch(line)
	if m == nil {
		// Other downloaders print a plain percentage instead of a tqdm bar.
		if strings.Contains(line, "%") {
			return line, true
		}
		return "", false
	}
	label := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[1]), ":"))
	percent := m[2] + "%"
	rest := strings.TrimSpace(m[3])
	if i := strings.IndexByte(rest, '['); i >= 0 {
		rest = strings.TrimSpace(rest[:i])
	}
	parts := make([]string, 0, 3)
	if label != "" {
		parts = append(parts, label)
	}
	parts = append(parts, percent)
	if rest != "" {
		parts = append(parts, rest)
	}
	return strings.Join(parts, " "), true
}

// consumeOutput reads chunks of the process's output, keeping its latest
// progress line and calling the change callback when it changes.
func (p *Process) consumeOutput(b []byte) {
	p.mu.Lock()
	p.outputBuf += string(b)
	changed := false
	for {
		i := strings.IndexAny(p.outputBuf, "\r\n")
		if i < 0 {
			if len(p.outputBuf) > 16<<10 {
				// A runaway line without a newline must not grow forever.
				p.outputBuf = p.outputBuf[len(p.outputBuf)-16<<10:]
			}
			break
		}
		line := p.outputBuf[:i]
		p.outputBuf = p.outputBuf[i+1:]
		line = strings.TrimSpace(ansiRE.ReplaceAllString(line, ""))
		if line == "" {
			continue
		}
		p.lastLine = line
		if progress, ok := parseProgressLine(line); ok && progress != p.progress {
			p.progress = progress
			changed = true
		}
	}
	p.mu.Unlock()
	if changed {
		p.changed()
	}
}

// SetOnChange sets fn to run when the service's progress or readiness
// changes.
func (p *Process) SetOnChange(fn func()) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.onChange = fn
	p.mu.Unlock()
}

func (p *Process) changed() {
	p.mu.Lock()
	fn := p.onChange
	p.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (p *Process) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Ready reports whether the service is listening for requests.
func (p *Process) Ready() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.ready:
		return true
	default:
		return false
	}
}

// Status returns what the service is doing, for a view to show while it
// starts or downloads its model.
func (p *Process) Status() ServiceStatus {
	if p == nil {
		return ServiceStatus{}
	}
	p.mu.Lock()
	progress := p.progress
	p.mu.Unlock()
	return ServiceStatus{
		Service:  string(p.service),
		Progress: progress,
		Starting: !p.Ready() && !p.exited(),
	}
}

// failure says why a service that never became ready stopped.
func (p *Process) failure() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lastLine != "" {
		return p.lastLine
	}
	if p.exitErr != nil {
		return p.exitErr.Error()
	}
	return "the embedding service stopped before it was ready"
}

// waitReady waits until the service is listening or stops, reporting whether
// it became ready.
func (p *Process) waitReady() bool {
	select {
	case <-p.ready:
		return true
	default:
	}
	select {
	case <-p.ready:
		return true
	case <-p.done:
		return false
	}
}

// watchReady marks the process ready once its address accepts connections.
func (p *Process) watchReady() {
	if p == nil || p.url == "" {
		return
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if embeddingServiceUp(p.url) {
			p.readyOnce.Do(func() { close(p.ready) })
			p.changed()
			return
		}
		select {
		case <-p.done:
			return
		case <-ticker.C:
		}
	}
}

// Stop shuts the process down, asking it to stop first and killing it when
// it does not exit. Stopping more than once is harmless.
func (p *Process) Stop() {
	if p == nil {
		return
	}
	p.stopOnce.Do(func() {
		clearActiveProcess(p)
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
