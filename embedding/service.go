package embedding

import (
	"fmt"
	"log"
	"net"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"
)

// ollamaLookPath finds ollama on PATH, as exec.LookPath does. Tests replace
// it so that they control whether ollama is present.
var ollamaLookPath = exec.LookPath

// listenPort listens for a free local port. Tests replace it so that they
// control which ports are free.
var listenPort = net.Listen

// embeddingService names a local embedding service glry can start when the
// config leaves the embedding service blank.
type embeddingService string

const (
	embeddingServiceMBDX   embeddingService = "mbdx"
	embeddingServiceOllama embeddingService = "ollama"
)

// ollamaCommand returns the ollama path to run `ollama serve` with when c
// leaves the embedding service blank and ollama is on PATH.
func ollamaCommand(c EmbedConfig, lookPath func(string) (string, error)) (string, bool) {
	if !embedConfigBlank(c) {
		return "", false
	}
	ollama, err := lookPath("ollama")
	if err != nil {
		return "", false
	}
	return ollama, true
}

// preferredEmbeddingService chooses the local embedding service to start:
// mbdx when the machine fits it, Ollama next. It returns the command path to
// run service with, or false when neither fits or the config names a custom
// service.
func preferredEmbeddingService(goos, goarch string, c EmbedConfig, lookPath func(string) (string, error)) (embeddingService, string, bool) {
	if uvx, ok := mbdxCommand(goos, goarch, c, lookPath); ok {
		return embeddingServiceMBDX, uvx, true
	}
	if ollama, ok := ollamaCommand(c, lookPath); ok {
		return embeddingServiceOllama, ollama, true
	}
	return "", "", false
}

// serviceLookPath looks up a service command through the app's replaceable
// PATH lookups.
func serviceLookPath(name string) (string, error) {
	switch name {
	case "uvx":
		return uvxLookPath(name)
	case "ollama":
		return ollamaLookPath(name)
	}
	return exec.LookPath(name)
}

// embeddingServiceURL returns the embed API address on port.
func embeddingServiceURL(port int) string {
	return fmt.Sprintf("http://localhost:%d/api/embed", port)
}

// freePortFrom returns the first port at or above start that can be listened
// on locally.
func freePortFrom(start int, listen func(string, string) (net.Listener, error)) (int, bool) {
	for port := start; port < start+100; port++ {
		ln, err := listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		_ = ln.Close()
		return port, true
	}
	return 0, false
}

// embeddingServiceUp reports whether something is already listening at the
// embedding service's address, so that glry uses it instead of starting a
// second service on the same port.
var embeddingServiceUp = func(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	conn, err := net.DialTimeout("tcp", u.Host, 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// activeProcess is the local service glry started, if any, so that embed
// requests wait for it to become ready instead of failing while it downloads
// its model or starts.
var activeMu sync.Mutex
var activeProcess *Process

func setActiveProcess(p *Process, rawURL string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.url = rawURL
	p.mu.Unlock()
	activeMu.Lock()
	activeProcess = p
	activeMu.Unlock()
	go p.watchReady()
}

func clearActiveProcess(p *Process) {
	activeMu.Lock()
	if activeProcess == p {
		activeProcess = nil
	}
	activeMu.Unlock()
}

func activeProcessFor(endpoint string) *Process {
	activeMu.Lock()
	defer activeMu.Unlock()
	if activeProcess != nil && activeProcess.url == endpoint {
		return activeProcess
	}
	return nil
}

// StartService starts the preferred local embedding service for c:
// mbdx when the environment fits it, else Ollama next. It leaves an already
// running service alone and returns nil when c names a custom service or no
// service could be started.
func StartService(c EmbedConfig) *Process {
	p, _ := StartServiceWithURL(c)
	return p
}

// StartServiceWithURL starts the preferred local embedding service for c and
// returns the embed URL glry should ask. When mbdx is started and ollama is
// installed, mbdx listens on a free port above ollama's default 11434 so the
// two do not collide. It returns nil and the default URL when c names a
// custom service or no service was started.
func StartServiceWithURL(c EmbedConfig) (*Process, string) {
	if !embedConfigBlank(c) {
		return nil, ""
	}
	defaultURL := c.WithDefaults().URL
	service, path, ok := preferredEmbeddingService(runtime.GOOS, runtime.GOARCH, c, serviceLookPath)
	if !ok {
		return nil, defaultURL
	}
	if service == embeddingServiceMBDX {
		return startMBDXService(c, path, defaultURL)
	}
	return startOllamaService(c, path, defaultURL)
}

// startMBDXService starts mbdx on a port of its own when ollama is on PATH,
// leaving ollama's default port alone. If mbdx cannot start it falls back to
// ollama serve.
func startMBDXService(c EmbedConfig, uvx, defaultURL string) (*Process, string) {
	port := defaultPort
	serviceURL := defaultURL
	if _, err := serviceLookPath("ollama"); err == nil {
		alt, ok := freePortFrom(defaultPort+1, listenPort)
		if !ok {
			log.Printf("no free port for mbdx; trying ollama")
			return startOllamaService(c, "", defaultURL)
		}
		port = alt
		serviceURL = embeddingServiceURL(port)
	}
	if embeddingServiceUp(serviceURL) {
		return nil, serviceURL
	}
	p, err := startMBDX(uvx, port)
	if err != nil {
		log.Printf("starting uvx mbdx: %v; trying ollama", err)
		return startOllamaService(c, "", defaultURL)
	}
	setActiveProcess(p, serviceURL)
	return p, serviceURL
}

// startOllamaService starts ollama serve unless something is already
// listening at url. A blank path looks ollama up on PATH.
func startOllamaService(c EmbedConfig, path, serviceURL string) (*Process, string) {
	if embeddingServiceUp(serviceURL) {
		return nil, serviceURL
	}
	if path == "" {
		ollama, ok := ollamaCommand(c, serviceLookPath)
		if !ok {
			return nil, serviceURL
		}
		path = ollama
	}
	p, err := startOllama(path)
	if err != nil {
		log.Printf("starting ollama serve: %v", err)
		return nil, serviceURL
	}
	setActiveProcess(p, serviceURL)
	return p, serviceURL
}

// startOllama runs `ollama serve` and returns the process to stop when glry
// closes.
func startOllama(ollama string) (*Process, error) {
	return startEmbeddingProcess(embeddingServiceOllama, ollama, "serve")
}
