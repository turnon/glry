package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/turnon/glry/embedding"
	"github.com/turnon/glry/searcher"
)

// searchConfigWith is the form's search object with way chosen among
// backends, which default to one per way.
func searchConfigWith(way searchWay, backends []searchBackend) searchConfig {
	if len(backends) == 0 {
		backends = defaultBackends()
	}
	return searchConfig{Way: backendIndex(backends, way), Backends: backends}
}

// hoverBackend moves the pointer onto the backend showing or labelled s,
// which shows its remove button.
func hoverBackend(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("the config form does not show %q", s)
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
}

func TestLoadConfigCreatesDefaultFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	settings := loadConfig(path)
	if settings.cell != defaultCellSize() {
		t.Errorf("loaded %+v, want defaults %+v", settings.cell, defaultCellSize())
	}
	if settings.searchWay != searchWayGmbd || settings.embed != embedding.DefaultEmbedConfig() {
		t.Errorf("loaded search settings %+v, want gmbd defaults", settings)
	}
	if settings.backend != 0 || len(settings.backends) != len(searchWayNames) {
		t.Errorf("loaded backends %+v choosing %d, want one per way choosing the first", settings.backends, settings.backend)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the default config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the default config is not JSON: %v\n%s", err, data)
	}
	if cfg.Cell.Height != "176px" || cfg.Cell.Width != "176px" {
		t.Errorf("default config is %+v", cfg)
	}
	if cfg.Search.Way != 0 || len(cfg.Search.Backends) != len(searchWayNames) {
		t.Errorf("default config search is %+v", cfg.Search)
	}
	for i, way := range searchWayNames {
		if len(cfg.Search.Backends) > i && cfg.Search.Backends[i].Way != string(way) {
			t.Errorf("default config backend %d is %q, want %q", i, cfg.Search.Backends[i].Way, way)
		}
	}
	if cfg.Embed != nil {
		t.Errorf("the default config keeps a top-level embed %+v", cfg.Embed)
	}
	for i, backend := range cfg.Search.Backends {
		if backend.Embed != embedding.DefaultEmbedConfig() {
			t.Errorf("default config backend %d embeds with %+v", i, backend.Embed)
		}
	}
}

func TestLoadConfigReadsCellSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"cell":{"height":"20px","width":"15px"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := loadConfig(path)
	if settings.cell.width != 15 || settings.cell.height != 20 {
		t.Errorf("loaded %+v, want 15×20", settings.cell)
	}
	if settings.searchWay != searchWayGmbd {
		t.Errorf("an old config's search way is %q, want gmbd", settings.searchWay)
	}
}

func TestParsePixels(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float32
		ok   bool
	}{
		{"20px", 20, true},
		{" 15 PX ", 15, true},
		{"12", 12, true},
		{"0px", 0, false},
		{"-4px", 0, false},
		{"0.5px", 0, false},
		{"5000px", 0, false},
		{"wide", 0, false},
		{"", 0, false},
	} {
		got, err := parsePixels(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("parsePixels(%q) error = %v, want ok %v", tc.in, err, tc.ok)
			continue
		}
		if tc.ok && got != tc.want {
			t.Errorf("parsePixels(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// An older config named its search way, as "sqlite"; the load reads that
// name as the index of that way's backend.
func TestLoadConfigReadsNamedSearchWay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":"sqlite"},"embed":{"url":"http://example.test/embed","model":"m","dimensions":512}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := loadConfig(path)
	if settings.searchWay != searchWaySQLite {
		t.Errorf("search way is %q, want sqlite", settings.searchWay)
	}
	if settings.backend != backendIndex(settings.backends, searchWaySQLite) {
		t.Errorf("search.way chose backend %d, want sqlite's", settings.backend)
	}
	if settings.embed.URL != "http://example.test/embed" || settings.embed.Model != "m" || settings.embed.Dimensions != 512 {
		t.Errorf("embed settings are %+v, want the older config's", settings.embed)
	}
}

// Every backend holds its own embedding service, and the chosen backend's
// is the one the app applies.
func TestLoadConfigReadsBackendEmbeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":1,"backends":[
		{"way":"gmbd","embed":{"url":"http://gmbd.test/embed","model":"g","dimensions":512}},
		{"way":"sqlite","embed":{"url":"http://sqlite.test/embed","model":"s","dimensions":1024}}
	]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := loadConfig(path)
	if settings.backend != 1 {
		t.Fatalf("search.way chose backend %d, want 1", settings.backend)
	}
	want := embedding.EmbedConfig{URL: "http://sqlite.test/embed", Model: "s", Dimensions: 1024}
	if settings.embed != want {
		t.Errorf("the chosen embed is %+v, want %+v", settings.embed, want)
	}
	if got := settings.backends[0].Embed; got.URL != "http://gmbd.test/embed" || got.Model != "g" || got.Dimensions != 512 {
		t.Errorf("the gmbd backend embeds with %+v", got)
	}
}

// A backend that leaves its embed values out takes the defaults for them.
func TestLoadConfigFillsUnsetEmbedValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":0,"backends":[{"way":"gmbd","embed":{"model":"m"}}]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := loadConfig(path)
	want := embedding.EmbedConfig{URL: embedding.DefaultEmbedConfig().URL, Model: "m", Dimensions: embedding.DefaultDimensions}
	if settings.backends[0].Embed != want {
		t.Errorf("the backend embeds with %+v, want %+v", settings.backends[0].Embed, want)
	}
}

func TestParseSearchWay(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want searchWay
		ok   bool
	}{
		{"", searchWayGmbd, true},
		{"gmbd", searchWayGmbd, true},
		{" SQLITE ", searchWaySQLite, true},
		{"PostgreSQL", searchWayPostgresql, true},
		{"other", "", false},
	} {
		got, err := parseSearchWay(tc.in)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("parseSearchWay(%q) = %q, %v, want %q, ok %v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

// search.way stores the index of the chosen backend, which an older named
// config turns into that backend's index on the way in.
func TestLoadConfigReadsBackendIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":2,"backends":[{"way":"gmbd"},{"way":"sqlite"},{"way":"postgresql","dsn":"postgres://example.test/glry"}]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := loadConfig(path)
	if settings.searchWay != searchWayPostgresql || settings.backend != 2 {
		t.Errorf("the config chose %q at %d, want postgresql at 2", settings.searchWay, settings.backend)
	}
	dsn, err := postgresDSN(settings.backends[settings.backend])
	if err != nil || dsn != "postgres://example.test/glry" {
		t.Errorf("the backend DSN is %q, %v, want postgres://example.test/glry", dsn, err)
	}
}

func TestLoadConfigReadsPostgresqlBackend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":"postgresql","backends":[{"way":"postgresql","dsn":"postgres://example.test/glry"}]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := loadConfig(path)
	if settings.searchWay != searchWayPostgresql || settings.backend != 0 {
		t.Errorf("loaded %q at %d, want the only backend's postgresql", settings.searchWay, settings.backend)
	}
	dsn, err := postgresDSN(settings.backends[settings.backend])
	if err != nil || dsn != "postgres://example.test/glry" {
		t.Errorf("the backend DSN is %q, %v, want postgres://example.test/glry", dsn, err)
	}
}

// Two postgresql backends are two databases; search.way's index says which
// one the search asks.
func TestLoadConfigChoosesAmongBackendsOfOneWay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":1,"backends":[{"way":"postgresql","dsn":"postgres://example.test/a"},{"way":"postgresql","dsn":"postgres://example.test/b"}]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := loadConfig(path)
	if settings.backend != 1 {
		t.Fatalf("search.way chose backend %d, want 1", settings.backend)
	}
	if dsn, err := postgresDSN(settings.backends[settings.backend]); err != nil || dsn != "postgres://example.test/b" {
		t.Errorf("the chosen DSN is %q, %v, want postgres://example.test/b", dsn, err)
	}
}

// A postgresql search way without a filled backend falls back to a backend
// that can search rather than one that cannot.
func TestLoadConfigPostgresqlWithoutDSNUsesGmbd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":"postgresql","backends":[{"way":"postgresql","dsn":""}]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if settings := loadConfig(path); settings.searchWay != searchWayGmbd {
		t.Errorf("search way is %q, want gmbd", settings.searchWay)
	}
}

func TestSaveConfigAppliesPostgresqlBackend(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.configPath = path
	a.config = configFile{
		Cell: cellConfig{Height: "20px", Width: "15px"},
		Search: searchConfigWith(searchWayPostgresql, []searchBackend{
			{Way: "postgresql", DSN: "postgres://example.test/glry"},
		}),
	}
	a.saveConfig()
	if a.configErr != "" {
		t.Fatalf("saving the config failed: %s", a.configErr)
	}
	pg, ok := a.searcher.(searcher.Postgres)
	if !ok || pg.DSN != "postgres://example.test/glry" {
		t.Errorf("the config applied %+v, want the postgresql backend's DSN", a.searcher)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the saved config is not JSON: %v\n%s", err, data)
	}
	want := searchBackend{Way: "postgresql", DSN: "postgres://example.test/glry", Embed: embedding.DefaultEmbedConfig()}
	if cfg.Search.Way != 0 || len(cfg.Search.Backends) != 1 || cfg.Search.Backends[0] != want {
		t.Errorf("the saved config is %+v, want the postgresql backend at 0", cfg.Search)
	}
}

// The chosen postgresql backend needs its DSN filled, and a save without
// one says so rather than writing a config that cannot search.
func TestSaveConfigRejectsPostgresqlWithoutDSN(t *testing.T) {
	a := syncApp(t.TempDir())
	a.configPath = filepath.Join(t.TempDir(), "config.json")
	a.config = configFile{
		Cell: cellConfig{Height: "20px", Width: "15px"},
		Search: searchConfigWith(searchWayPostgresql, []searchBackend{
			{Way: "postgresql"},
		}),
	}
	a.saveConfig()
	if a.configErr != `search.backends: the postgresql backend in search.backends needs a "dsn"` {
		t.Errorf("the config error is %q", a.configErr)
	}
	if a.configStatus != "" {
		t.Errorf("a rejected config reports %q", a.configStatus)
	}
}

func TestSaveConfigAppliesSearchWay(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.configPath = path
	backends := defaultBackends()
	for i := range backends {
		if backends[i].Way == string(searchWaySQLite) {
			backends[i].Embed = embedding.EmbedConfig{URL: "http://example.test/embed", Model: "m", Dimensions: 512}
		}
	}
	a.config = configFile{
		Cell:   cellConfig{Height: "20px", Width: "15px"},
		Search: searchConfigWith(searchWaySQLite, backends),
	}
	a.saveConfig()
	if a.configErr != "" {
		t.Fatalf("saving the config failed: %s", a.configErr)
	}
	sq, ok := a.searcher.(searcher.SQLite)
	if !ok || a.embed.URL() != "http://example.test/embed" || a.embed.Model() != "m" || a.embed.Dimensions() != 512 || sq.Dimensions != 512 {
		t.Errorf("the config applied %+v with embed %+v", a.searcher, a.embed.Config())
	}
	if a.cellWidth != 15 || a.cellHeight != 20 {
		t.Errorf("the config applied cell %v×%v", a.cellWidth, a.cellHeight)
	}
	if a.configStatus != "Saved." {
		t.Errorf("the config status is %q", a.configStatus)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the saved config is not JSON: %v\n%s", err, data)
	}
	wantWay := backendIndex(cfg.Search.Backends, searchWaySQLite)
	embed := cfg.Search.Backends[wantWay].Embed
	if cfg.Cell.Width != "15px" || cfg.Cell.Height != "20px" || cfg.Search.Way != wantWay || embed.URL != "http://example.test/embed" || embed.Model != "m" || embed.Dimensions != 512 {
		t.Errorf("the saved config is %+v", cfg)
	}
}

func TestSaveConfigNeedsABackend(t *testing.T) {
	a := syncApp(t.TempDir())
	a.config = configFile{
		Cell:   cellConfig{Height: "20px", Width: "15px"},
		Search: searchConfig{},
	}
	a.saveConfig()
	if a.configErr != "search.backends: the search needs a backend" {
		t.Errorf("the config error is %q", a.configErr)
	}
}

func TestSaveConfigRejectsUnknownBackendWay(t *testing.T) {
	a := syncApp(t.TempDir())
	a.config = configFile{
		Cell:   cellConfig{Height: "20px", Width: "15px"},
		Search: searchConfig{Backends: []searchBackend{{Way: "other"}}},
	}
	a.saveConfig()
	if a.configErr != `search.backends[0].way: search must be "gmbd", "sqlite" or "postgresql"` {
		t.Errorf("the config error is %q", a.configErr)
	}
}

// The embed's dimensions are a number of the width the service can return.
func TestSaveConfigRejectsBadDimensions(t *testing.T) {
	a := syncApp(t.TempDir())
	a.config = defaultConfigFile()
	a.config.Search.Backends[0].dimensions = "wide"
	a.saveConfig()
	if a.configErr != `search.backends[0].embed.dimensions: "wide" is not a number of dimensions` {
		t.Errorf("the config error is %q", a.configErr)
	}
	if a.configStatus != "" {
		t.Errorf("a rejected config reports %q", a.configStatus)
	}

	a.config = defaultConfigFile()
	a.config.Search.Backends[0].dimensions = "0"
	a.saveConfig()
	if a.configErr != `search.backends[0].embed.dimensions: "0" must be between 1 and 8192` {
		t.Errorf("the config error is %q", a.configErr)
	}
}

func TestSaveConfigRejectsBadCellSize(t *testing.T) {
	a := syncApp(t.TempDir())
	a.config = defaultConfigFile()
	a.config.Cell.Width = "wide"
	a.saveConfig()
	if a.configErr != `cell.width: "wide" is not a size in pixels` {
		t.Errorf("the config error is %q", a.configErr)
	}
	if a.configStatus != "" {
		t.Errorf("a rejected config reports %q", a.configStatus)
	}
}

func TestConfigViewEditsTheForm(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.loadSettings(path)
	a.showConfig()
	tt := newTester(t, a.view, 900, 600)
	for _, text := range []string{"Cell", "Search", "Database", "Embedding", "Width", "Height", "Way:", "URL:", "Model:", "Dimensions:", "gmbd", "sqlite", "postgresql", "DSN:", "Path:", "Add backend", "Save"} {
		if !tt.HasText(text) {
			t.Errorf("the config form does not show %q: %q", text, tt.Texts())
		}
	}
	// The sections come in cell, search order.
	cell, ok := tt.AccessByRole(ui.RoleGroup, "Cell")
	if !ok {
		t.Fatal("the config form does not show the Cell section")
	}
	search, ok := tt.AccessByRole(ui.RoleGroup, "Search")
	if !ok {
		t.Fatal("the config form does not show the Search section")
	}
	if !(cell.Bounds.Y < search.Bounds.Y) {
		t.Errorf("the sections sit at %v and %v, not cell, search", cell.Bounds.Y, search.Bounds.Y)
	}
	// Each backend splits its own settings into a database section and an
	// embedding section, in that order.
	database, ok := tt.AccessByRole(ui.RoleGroup, "Database")
	if !ok {
		t.Fatal("the config form does not show a Database section")
	}
	embed, ok := tt.AccessByRole(ui.RoleGroup, "Embedding")
	if !ok {
		t.Fatal("the config form does not show an Embedding section")
	}
	if !(database.Bounds.Y < embed.Bounds.Y) {
		t.Errorf("the backend sections sit at %v and %v, not database, embedding", database.Bounds.Y, embed.Bounds.Y)
	}
	// The choice sits beside the section titles, without a label of its
	// own.
	if slices.Contains(tt.Texts(), "backend 1 (gmbd)") {
		t.Errorf("the backend still shows its label: %q", tt.Texts())
	}
	choice, ok := tt.Find("Use backend 1 (gmbd)")
	if !ok {
		t.Fatal("the config form does not show the backend's radio")
	}
	if choice.X >= database.Bounds.X {
		t.Errorf("the choice sits at %v, not before the Database section at %v", choice.X, database.Bounds.X)
	}
	if err := tt.Click("Width"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("20px")
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	if a.configErr != "" || a.configStatus != "Saved." {
		t.Fatalf("saving the form reports %q / %q", a.configErr, a.configStatus)
	}
	if a.cellWidth != 20 {
		t.Errorf("the form saved cell width %v, want 20", a.cellWidth)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil || cfg.Cell.Width != "20px" {
		t.Errorf("the saved config is %+v, %v\n%s", cfg, err, data)
	}
}

// A radio before each backend chooses it, and Save stores its index as
// search.way.
func TestConfigChoosesABackendByRadio(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.loadSettings(path)
	a.showConfig()
	tt := newTester(t, a.view, 900, 900)
	if err := tt.Click("Use backend 2 (sqlite)"); err != nil {
		t.Fatal(err)
	}
	if a.config.Search.Way != 1 {
		t.Errorf("the radio chose backend %d, want 1", a.config.Search.Way)
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	if a.configErr != "" || a.configStatus != "Saved." {
		t.Fatalf("saving the form reports %q / %q", a.configErr, a.configStatus)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the saved config is not JSON: %v\n%s", err, data)
	}
	if cfg.Search.Way != 1 || cfg.Search.Backends[1].Way != "sqlite" {
		t.Errorf("the saved config is %+v, want sqlite at 1", cfg.Search)
	}
	if _, ok := a.searcher.(searcher.SQLite); !ok {
		t.Errorf("the config applied %+v, want the sqlite searcher", a.searcher)
	}
}

// Add appends a backend whose way the form lets the user choose, and a
// cross removes a backend, moving search.way with the list.
func TestConfigAddsAndRemovesBackends(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.loadSettings(path)
	a.showConfig()
	tt := newTester(t, a.view, 900, 1600)

	if err := tt.Click("Add backend"); err != nil {
		t.Fatal(err)
	}
	backends := a.config.Search.Backends
	if len(backends) != len(searchWayNames)+1 || !backends[len(backends)-1].draft {
		t.Fatalf("the form holds %+v, want a new draft backend", backends)
	}
	if a.config.Search.Way != wayIndex(len(backends)-1) {
		t.Errorf("the new backend is %d, want it chosen at %d", a.config.Search.Way, len(backends)-1)
	}
	if _, ok := tt.Find("Way of backend 4 (gmbd)"); !ok {
		t.Fatalf("the new backend has no way select: %q", tt.Texts())
	}
	// The select offers a way for the new backend.
	if err := tt.Click("Way of backend 4 (gmbd)"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if got := a.config.Search.Backends[3].Way; got != "sqlite" {
		t.Fatalf("the new backend's way is %q, want sqlite", got)
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	if a.configErr != "" || a.configStatus != "Saved." {
		t.Fatalf("saving the form reports %q / %q", a.configErr, a.configStatus)
	}
	if a.config.Search.Backends[3].draft {
		t.Error("a saved backend still shows its way select")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the saved config is not JSON: %v\n%s", err, data)
	}
	if cfg.Search.Way != 3 || len(cfg.Search.Backends) != 4 || cfg.Search.Backends[3].Way != "sqlite" {
		t.Errorf("the saved config is %+v, want the added backend at 3", cfg.Search)
	}

	// The bin removes the chosen backend, and search.way falls back to the
	// one before it.
	hoverBackend(t, tt, "Use backend 4 (sqlite)")
	if err := tt.Click("Remove backend 4 (sqlite)"); err != nil {
		t.Fatal(err)
	}
	if len(a.config.Search.Backends) != 3 || a.config.Search.Way != 2 {
		t.Errorf("after removing the chosen backend the form has %+v choosing %d, want 3 backends choosing 2", a.config.Search.Backends, a.config.Search.Way)
	}
}

// The DSN belongs to each postgresql backend: the other ways have no
// database to connect to.
func TestConfigShowsDSNForPostgresqlBackends(t *testing.T) {
	a := syncApp(t.TempDir())
	a.loadSettings(filepath.Join(t.TempDir(), "config.json"))
	a.showConfig()
	tt := newTester(t, a.view, 900, 1600)

	if _, ok := tt.Find("DSN:"); !ok {
		t.Fatalf("the postgresql backend shows no DSN field: %q", tt.Texts())
	}
	hoverBackend(t, tt, "Use backend 3 (postgresql)")
	if err := tt.Click("Remove backend 3 (postgresql)"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("DSN:"); ok {
		t.Errorf("without a postgresql backend the form still shows the DSN field: %q", tt.Texts())
	}
}

// The sqlite backend holds its database file, which the app opens when it
// searches.
func TestLoadConfigReadsSQLitePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"search":{"way":1,"backends":[{"way":"gmbd"},{"way":"sqlite","path":"/tmp/glry-test.sqlite"}]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	a := syncApp(t.TempDir())
	a.loadSettings(path)
	if a.sqlitePath != "/tmp/glry-test.sqlite" {
		t.Errorf("the config opened %q, want /tmp/glry-test.sqlite", a.sqlitePath)
	}
	sq, ok := a.searcher.(searcher.SQLite)
	if !ok || sq.Path != "/tmp/glry-test.sqlite" {
		t.Errorf("the config applied %+v, want the sqlite backend's path", a.searcher)
	}
}

func TestSaveConfigAppliesSQLitePath(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.configPath = path
	a.config = configFile{
		Cell: cellConfig{Height: "20px", Width: "15px"},
		Search: searchConfigWith(searchWaySQLite, []searchBackend{
			{Way: "gmbd"},
			{Way: "sqlite", Path: "/tmp/glry-test.sqlite"},
		}),
	}
	a.saveConfig()
	if a.configErr != "" {
		t.Fatalf("saving the config failed: %s", a.configErr)
	}
	if a.sqlitePath != "/tmp/glry-test.sqlite" {
		t.Errorf("the config opened %q, want /tmp/glry-test.sqlite", a.sqlitePath)
	}
	sq, ok := a.searcher.(searcher.SQLite)
	if !ok || sq.Path != "/tmp/glry-test.sqlite" {
		t.Errorf("the config applied %+v, want the sqlite backend's path", a.searcher)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the saved config is not JSON: %v\n%s", err, data)
	}
	if cfg.Search.Backends[1].Path != "/tmp/glry-test.sqlite" {
		t.Errorf("the saved config is %+v, want the sqlite backend's path", cfg.Search)
	}
}

// The sqlite backend's path is a text field of the form, as the DSN is for
// postgresql.
func TestConfigEditsSQLitePath(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.loadSettings(path)
	a.showConfig()
	tt := newTester(t, a.view, 900, 900)
	if err := tt.Click("Use backend 2 (sqlite)"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Path:"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("/tmp/other.sqlite")
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	if a.configErr != "" || a.configStatus != "Saved." {
		t.Fatalf("saving the form reports %q / %q", a.configErr, a.configStatus)
	}
	if a.sqlitePath != "/tmp/other.sqlite" {
		t.Errorf("the form saved sqlite path %q, want /tmp/other.sqlite", a.sqlitePath)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the saved config is not JSON: %v\n%s", err, data)
	}
	if got := cfg.Search.Backends[backendIndex(cfg.Search.Backends, searchWaySQLite)].Path; got != "/tmp/other.sqlite" {
		t.Errorf("the saved config is %+v, want the sqlite backend's path", cfg.Search)
	}
}

// The dimensions field edits the chosen backend's embed, which a save
// applies and writes.
func TestConfigEditsBackendDimensions(t *testing.T) {
	a := syncApp(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	a.loadSettings(path)
	a.showConfig()
	tt := newTester(t, a.view, 900, 900)
	if err := tt.Click("Dimensions:"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("512")
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	if a.configErr != "" || a.configStatus != "Saved." {
		t.Fatalf("saving the form reports %q / %q", a.configErr, a.configStatus)
	}
	if a.embed.Dimensions() != 512 {
		t.Errorf("the form saved %d dimensions, want 512", a.embed.Dimensions())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("the saved config is not JSON: %v\n%s", err, data)
	}
	if got := cfg.Search.Backends[0].Embed.Dimensions; got != 512 {
		t.Errorf("the saved config embeds at %d dimensions, want 512", got)
	}
}

func TestConfigInputWidths(t *testing.T) {
	a := syncApp(t.TempDir())
	a.loadSettings(filepath.Join(t.TempDir(), "config.json"))
	a.showConfig()
	tt := newTester(t, a.view, 900, 1400)
	for _, tc := range []struct {
		name  string
		role  ui.AccessRole
		width float32
	}{
		{"Width", ui.RoleTextField, 100},
		{"Height", ui.RoleTextField, 100},
		{"URL:", ui.RoleTextField, 300},
		{"Model:", ui.RoleTextField, 400},
		{"Dimensions:", ui.RoleTextField, 100},
		{"Path:", ui.RoleTextField, 600},
		{"DSN:", ui.RoleTextField, 600},
	} {
		info, ok := tt.AccessByRole(tc.role, tc.name)
		if !ok {
			t.Errorf("the config form has no %s control", tc.name)
			continue
		}
		if info.Bounds.W != tc.width {
			t.Errorf("%s is %v wide, want %v", tc.name, info.Bounds.W, tc.width)
		}
	}
	// Add backend lines up with the way, path and DSN captions.
	add, ok := tt.AccessByRole(ui.RoleButton, "Add backend")
	if !ok {
		t.Fatal("the config form has no Add backend button")
	}
	caption, ok := tt.Find("Way:")
	if !ok {
		t.Fatal("the config form does not show a Way caption")
	}
	if add.Bounds.X != caption.X {
		t.Errorf("Add backend starts at %v, want it under the captions at %v", add.Bounds.X, caption.X)
	}
}

func TestConfigSectionsHighlightOnHover(t *testing.T) {
	a := syncApp(t.TempDir())
	a.loadSettings(filepath.Join(t.TempDir(), "config.json"))
	a.showConfig()
	tt := newTester(t, a.view, 900, 600)
	section, ok := tt.Find("Cell")
	if !ok {
		t.Fatal("the config form does not show the Cell section")
	}
	x, y := int(section.X+3), int(section.Y+3)
	plain := tt.Image().RGBAAt(x, y)
	tt.MoveTo(ui.Point{X: section.X + section.W/2, Y: section.Y + section.H/2})
	hovered := tt.Image().RGBAAt(x, y)
	if hovered == plain {
		t.Errorf("the section stays %v under the pointer", plain)
	}
}

// A backend highlights under the pointer, so that it is clear which one
// its path or DSN belongs to.
func TestConfigBackendsHighlightOnHover(t *testing.T) {
	a := syncApp(t.TempDir())
	a.loadSettings(filepath.Join(t.TempDir(), "config.json"))
	a.showConfig()
	tt := newTester(t, a.view, 900, 900)
	gmbd, ok := tt.Find("gmbd")
	if !ok {
		t.Fatal("the config form does not show the gmbd backend")
	}
	postgres, ok := tt.Find("postgresql")
	if !ok {
		t.Fatal("the config form does not show the postgresql backend")
	}
	// A point in the gmbd row, clear of its controls.
	x, y := int(gmbd.X+gmbd.W+60), int(gmbd.Y+gmbd.H/2)
	tt.MoveTo(ui.Point{X: postgres.X + postgres.W + 60, Y: postgres.Y + postgres.H/2})
	plain := tt.Image().RGBAAt(x, y)
	before, _ := tt.Find("gmbd")
	tt.MoveTo(ui.Point{X: float32(x), Y: float32(y)})
	hovered := tt.Image().RGBAAt(x, y)
	if hovered == plain {
		t.Errorf("the backend stays %v under the pointer", plain)
	}
	// The bin takes its room whether it shows or not, so the backend
	// keeps its place and height as the pointer enters it.
	after, _ := tt.Find("gmbd")
	if after.Y != before.Y || after.H != before.H {
		t.Errorf("the backend is %+v hovered, %+v before, so it moved or resized", after, before)
	}
}

// A backend shows its remove bin only while the pointer is over it.
func TestConfigRemoveShowsOnHover(t *testing.T) {
	a := syncApp(t.TempDir())
	a.loadSettings(filepath.Join(t.TempDir(), "config.json"))
	a.showConfig()
	tt := newTester(t, a.view, 900, 900)

	if _, ok := tt.Find("Remove backend 1 (gmbd)"); ok {
		t.Fatal("the backend shows its remove bin without the pointer")
	}
	hoverBackend(t, tt, "Use backend 1 (gmbd)")
	if _, ok := tt.Find("Remove backend 1 (gmbd)"); !ok {
		t.Errorf("the backend hides its remove bin under the pointer: %q", tt.Texts())
	}
}
