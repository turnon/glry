package embedding

import (
	"errors"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestEmbedConfigBlank(t *testing.T) {
	defaults := DefaultEmbedConfig()
	for _, tc := range []struct {
		name string
		cfg  EmbedConfig
		want bool
	}{
		{"zero", EmbedConfig{}, true},
		{"defaults", defaults, true},
		{"custom url", EmbedConfig{URL: "http://example.test/embed"}, false},
		{"custom model", EmbedConfig{Model: "other"}, false},
		{"custom dimensions", EmbedConfig{Dimensions: 512}, false},
	} {
		if got := embedConfigBlank(tc.cfg); got != tc.want {
			t.Errorf("%s: embedConfigBlank(%+v) = %v, want %v", tc.name, tc.cfg, got, tc.want)
		}
	}
}

func TestMBDXCommand(t *testing.T) {
	blank := EmbedConfig{}
	custom := EmbedConfig{URL: "http://example.test/embed"}
	found := func(name string) (string, error) {
		if name != "uvx" {
			t.Errorf("looked up %q, want uvx", name)
		}
		return "/opt/bin/uvx", nil
	}
	missing := func(string) (string, error) { return "", errors.New("not found") }

	for _, tc := range []struct {
		name     string
		goos     string
		goarch   string
		cfg      EmbedConfig
		lookPath func(string) (string, error)
		want     string
		ok       bool
	}{
		{"apple silicon blank", "darwin", "arm64", blank, found, "/opt/bin/uvx", true},
		{"apple silicon custom", "darwin", "arm64", custom, found, "", false},
		{"apple silicon without uvx", "darwin", "arm64", blank, missing, "", false},
		{"intel mac", "darwin", "amd64", blank, found, "", false},
		{"linux", "linux", "arm64", blank, found, "", false},
	} {
		got, ok := mbdxCommand(tc.goos, tc.goarch, tc.cfg, tc.lookPath)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: mbdxCommand = %q, %v, want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestOllamaCommand(t *testing.T) {
	blank := EmbedConfig{}
	custom := EmbedConfig{URL: "http://example.test/embed"}
	found := func(name string) (string, error) {
		if name != "ollama" {
			t.Errorf("looked up %q, want ollama", name)
		}
		return "/opt/bin/ollama", nil
	}
	missing := func(string) (string, error) { return "", errors.New("not found") }

	for _, tc := range []struct {
		name     string
		cfg      EmbedConfig
		lookPath func(string) (string, error)
		want     string
		ok       bool
	}{
		{"blank", blank, found, "/opt/bin/ollama", true},
		{"defaults", DefaultEmbedConfig(), found, "/opt/bin/ollama", true},
		{"custom", custom, found, "", false},
		{"without ollama", blank, missing, "", false},
	} {
		got, ok := ollamaCommand(tc.cfg, tc.lookPath)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: ollamaCommand = %q, %v, want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestPreferredEmbeddingService(t *testing.T) {
	blank := EmbedConfig{}
	custom := EmbedConfig{URL: "http://example.test/embed"}
	found := func(name string) (string, error) {
		switch name {
		case "uvx":
			return "/opt/bin/uvx", nil
		case "ollama":
			return "/opt/bin/ollama", nil
		}
		return "", errors.New("not found")
	}
	without := func(missing string) func(string) (string, error) {
		return func(name string) (string, error) {
			if name == missing {
				return "", errors.New("not found")
			}
			return found(name)
		}
	}

	for _, tc := range []struct {
		name     string
		goos     string
		goarch   string
		cfg      EmbedConfig
		lookPath func(string) (string, error)
		want     embeddingService
		path     string
		ok       bool
	}{
		{"apple silicon uses mbdx", "darwin", "arm64", blank, found, embeddingServiceMBDX, "/opt/bin/uvx", true},
		{"apple silicon without uvx uses ollama", "darwin", "arm64", blank, without("uvx"), embeddingServiceOllama, "/opt/bin/ollama", true},
		{"intel mac uses ollama", "darwin", "amd64", blank, found, embeddingServiceOllama, "/opt/bin/ollama", true},
		{"linux uses ollama", "linux", "arm64", blank, found, embeddingServiceOllama, "/opt/bin/ollama", true},
		{"apple silicon without ollama still uses mbdx", "darwin", "arm64", blank, without("ollama"), embeddingServiceMBDX, "/opt/bin/uvx", true},
		{"custom config starts nothing", "darwin", "arm64", custom, found, "", "", false},
		{"no commands starts nothing", "linux", "arm64", blank, func(string) (string, error) { return "", errors.New("not found") }, "", "", false},
	} {
		got, path, ok := preferredEmbeddingService(tc.goos, tc.goarch, tc.cfg, tc.lookPath)
		if got != tc.want || path != tc.path || ok != tc.ok {
			t.Errorf("%s: preferredEmbeddingService = %q, %q, %v, want %q, %q, %v",
				tc.name, got, path, ok, tc.want, tc.path, tc.ok)
		}
	}
}

func TestFreePortFromSkipsBusyPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	tcpAddr := busy.Addr().(*net.TCPAddr)

	got, ok := freePortFrom(tcpAddr.Port, net.Listen)
	if !ok {
		t.Fatal("freePortFrom found no port")
	}
	if got == tcpAddr.Port || got <= tcpAddr.Port {
		t.Errorf("freePortFrom(%d) = %d, want a free port above the busy one", tcpAddr.Port, got)
	}
}

func TestMBDXArgs(t *testing.T) {
	for _, tc := range []struct {
		name string
		port int
		want []string
	}{
		{"default port", defaultPort, []string{"mbdx"}},
		{"no port", 0, []string{"mbdx"}},
		{"other port", defaultPort + 1, []string{"mbdx", "--port", "11435"}},
	} {
		if got := mbdxArgs(tc.port); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: mbdxArgs(%d) = %v, want %v", tc.name, tc.port, got, tc.want)
		}
	}
}

func TestParseProgressLine(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		want string
		ok   bool
	}{
		{
			"file download",
			"model.safetensors:  45%|████▌     | 1.20G/2.75G [01:00<01:20, 20MB/s]",
			"model.safetensors 45% 1.20G/2.75G",
			true,
		},
		{
			"file count",
			"Fetching 12 files:  50%|█████     | 6/12 [00:01<00:01, 4.00it/s]",
			"Fetching 12 files 50% 6/12",
			true,
		},
		{"ansi", "\x1b[32mmodel.safetensors: 10%|# | 1/10 [00:01<00:09]\x1b[0m", "model.safetensors 10% 1/10", true},
		{"plain percentage", "Downloading weights 30%", "Downloading weights 30%", true},
		{"plain output", "Serving Ollama embedding API", "", false},
	} {
		got, ok := parseProgressLine(tc.line)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: parseProgressLine(%q) = %q, %v, want %q, %v",
				tc.name, tc.line, got, ok, tc.want, tc.ok)
		}
	}
}

func TestProcessStatusReportsProgress(t *testing.T) {
	p := &Process{
		done:    make(chan struct{}),
		ready:   make(chan struct{}),
		service: embeddingServiceMBDX,
	}
	calls := 0
	p.SetOnChange(func() { calls++ })
	p.consumeOutput([]byte("model.safetensors:  45%|████▌     | 1.20G/2.75G [01:00<01:20, 20MB/s]\r"))
	if calls != 1 {
		t.Fatalf("progress change ran the callback %d times, want 1", calls)
	}
	st := p.Status()
	if st.Service != "mbdx" || st.Progress != "model.safetensors 45% 1.20G/2.75G" || !st.Starting {
		t.Errorf("Status() = %+v, want starting mbdx with its progress", st)
	}
	close(p.ready)
	if st := p.Status(); st.Starting {
		t.Errorf("Status() after ready = %+v, want not starting", st)
	}
}

func TestWaitReadyWaitsOrStops(t *testing.T) {
	p := &Process{ready: make(chan struct{}), done: make(chan struct{})}
	go func() {
		time.Sleep(10 * time.Millisecond)
		close(p.ready)
	}()
	if !p.waitReady() {
		t.Error("waitReady returned false while the service became ready")
	}
	stopped := &Process{ready: make(chan struct{}), done: make(chan struct{})}
	close(stopped.done)
	if stopped.waitReady() {
		t.Error("waitReady returned true after the service stopped")
	}
}
