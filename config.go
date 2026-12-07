package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/turnon/glry/embedding"
)

const (
	defaultCellWidth  = 176
	defaultCellHeight = 176
)

// searchWay is how the search view finds images: through gmbd's HTTP
// service, through the SQLite vector database the app owns, or through a
// PostgreSQL database with pgvector.
type searchWay string

const (
	searchWayGmbd       searchWay = "gmbd"
	searchWaySQLite     searchWay = "sqlite"
	searchWayPostgresql searchWay = "postgresql"
)

// searchWayNames is the ways a backend can serve, in the order the config
// file and the config form list them.
var searchWayNames = []searchWay{searchWayGmbd, searchWaySQLite, searchWayPostgresql}

// parseSearchWay reads a search.way value. An empty value is gmbd, so a
// config written before the search settings existed keeps working.
func parseSearchWay(s string) (searchWay, error) {
	switch searchWay(strings.ToLower(strings.TrimSpace(s))) {
	case searchWayGmbd, "":
		return searchWayGmbd, nil
	case searchWaySQLite:
		return searchWaySQLite, nil
	case searchWayPostgresql:
		return searchWayPostgresql, nil
	}
	return "", fmt.Errorf(`search must be "gmbd", "sqlite" or "postgresql"`)
}

// settings is what the config file holds, once read: the size of a grid
// cell, how the search view finds images, the backends it can choose from,
// and the chosen backend's embedding service. backend is the index of the
// chosen one in backends.
type settings struct {
	cell      cellSize
	searchWay searchWay
	backends  []searchBackend
	backend   wayIndex
	embed     embedding.EmbedConfig
}

func defaultSettings() settings {
	return settings{
		cell:      defaultCellSize(),
		searchWay: searchWayGmbd,
		backends:  defaultBackends(),
		embed:     embedding.DefaultEmbedConfig(),
	}
}

// defaultBackends is the list a config without any backends uses: one
// backend per way, each with the default embedding service.
func defaultBackends() []searchBackend {
	backends := make([]searchBackend, 0, len(searchWayNames))
	for _, way := range searchWayNames {
		backends = append(backends, searchBackend{
			Way:   string(way),
			Embed: embedding.DefaultEmbedConfig(),
		})
	}
	return backends
}

// searchWayOptions returns the ways the form offers for a new backend.
func searchWayOptions() []string {
	options := make([]string, len(searchWayNames))
	for i, way := range searchWayNames {
		options[i] = string(way)
	}
	return options
}

// cellSize is the size of a grid cell, in DIPs.
type cellSize struct {
	width, height float32
}

func defaultCellSize() cellSize {
	return cellSize{width: defaultCellWidth, height: defaultCellHeight}
}

// configFile mirrors ~/.glry/config.json. Sizes are written with a px suffix, as
// {"cell": {"height": "176px", "width": "176px"}}, and every backend holds
// the embed it searches with.
type configFile struct {
	Cell   cellConfig   `json:"cell"`
	Search searchConfig `json:"search"`
	// Embed is where older configs kept one embedding service for every
	// backend. A load applies it to the backends that name none, and a save
	// writes each backend's own.
	Embed *embedding.EmbedConfig `json:"embed,omitempty"`
}

type cellConfig struct {
	Height string `json:"height"`
	Width  string `json:"width"`
}

// searchConfig chooses how the search view finds images: backends lists
// them in the order the form shows them, and Way is the index of the chosen
// one in backends. Each backend holds the embed config that names the
// service turning a query into the vector the sqlite and postgresql ways
// match.
type searchConfig struct {
	Way      wayIndex        `json:"way"`
	Backends []searchBackend `json:"backends,omitempty"`
}

// wayIndex is search.way: the index of the chosen backend in
// search.backends. An older config named the way instead, as "sqlite", so
// reading one turns that name into the index of the way's backend; writing
// always stores the index.
type wayIndex int

// UnmarshalJSON reads search's object, since resolving a way named by an
// older config needs the backends beside it.
func (s *searchConfig) UnmarshalJSON(data []byte) error {
	var raw struct {
		Way      json.RawMessage `json:"way"`
		Backends []searchBackend `json:"backends"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Backends = raw.Backends
	s.Way = 0
	if len(raw.Way) == 0 {
		return nil
	}
	var index int
	if err := json.Unmarshal(raw.Way, &index); err == nil {
		s.Way = wayIndex(index)
		return nil
	}
	var name string
	if err := json.Unmarshal(raw.Way, &name); err != nil {
		return fmt.Errorf("search.way must be the index of a backend")
	}
	way, err := parseSearchWay(name)
	if err != nil {
		return err
	}
	if len(s.Backends) > 0 {
		s.Way = backendIndex(s.Backends, way)
		return nil
	}
	// Without backends, the load fills in defaultBackends, whose order is
	// searchWayNames'.
	for i, known := range searchWayNames {
		if known == way {
			s.Way = wayIndex(i)
			break
		}
	}
	return nil
}

// searchBackend is one entry of search.backends: the way it serves, the
// DSN the postgresql way connects with, the database file the sqlite way
// owns, the embedding service it searches with, and whether the form added
// it and has yet to save it, which leaves its way open to change.
type searchBackend struct {
	Way   string                `json:"way"`
	DSN   string                `json:"dsn,omitempty"`
	Path  string                `json:"path,omitempty"`
	Embed embedding.EmbedConfig `json:"embed"`

	draft bool
	// dimensions is the form's text for Embed.Dimensions, which a load
	// fills and a save reads.
	dimensions string
}

// backendIndex returns the index of way's backend in backends, or 0 when
// none serves it.
func backendIndex(backends []searchBackend, way searchWay) wayIndex {
	for i, backend := range backends {
		if strings.EqualFold(strings.TrimSpace(backend.Way), string(way)) {
			return wayIndex(i)
		}
	}
	return 0
}

// validBackends drops the backends whose way the app does not know, logging
// each, and trims what they hold, filling an embed's unset values from the
// defaults.
func validBackends(path string, backends []searchBackend) []searchBackend {
	kept := make([]searchBackend, 0, len(backends))
	for _, backend := range backends {
		way, err := parseSearchWay(backend.Way)
		if err != nil {
			log.Printf("%s: search.backends: %v", path, err)
			continue
		}
		kept = append(kept, searchBackend{
			Way:   string(way),
			DSN:   strings.TrimSpace(backend.DSN),
			Path:  strings.TrimSpace(backend.Path),
			Embed: backend.Embed.WithDefaults(),
		})
	}
	return kept
}

// formBackends returns backends as the config form edits them, with each
// embed's dimensions as text.
func formBackends(backends []searchBackend) []searchBackend {
	shown := make([]searchBackend, len(backends))
	for i, backend := range backends {
		backend.Embed = backend.Embed.WithDefaults()
		backend.dimensions = strconv.Itoa(backend.Embed.Dimensions)
		shown[i] = backend
	}
	return shown
}

// usableBackend returns the index of the first backend that can search: one
// whose way is not postgresql, or whose DSN is filled.
func usableBackend(backends []searchBackend) (wayIndex, bool) {
	for i, backend := range backends {
		way, err := parseSearchWay(backend.Way)
		if err != nil {
			continue
		}
		if way != searchWayPostgresql || strings.TrimSpace(backend.DSN) != "" {
			return wayIndex(i), true
		}
	}
	return 0, false
}

// postgresDSN returns backend's DSN, which the postgresql way needs.
func postgresDSN(backend searchBackend) (string, error) {
	dsn := strings.TrimSpace(backend.DSN)
	if dsn == "" {
		return "", fmt.Errorf(`the postgresql backend in search.backends needs a "dsn"`)
	}
	return dsn, nil
}

// sqlitePath returns backend's database file, or the one the app keeps
// when it names none.
func sqlitePath(backend searchBackend) string {
	if path := strings.TrimSpace(backend.Path); path != "" {
		return path
	}
	return defaultSQLitePath()
}

func defaultConfigFile() configFile {
	backends := defaultBackends()
	return configFile{
		Cell: cellConfig{
			Height: fmt.Sprintf("%dpx", defaultCellHeight),
			Width:  fmt.Sprintf("%dpx", defaultCellWidth),
		},
		Search: searchConfig{Way: backendIndex(backends, searchWayGmbd), Backends: backends},
	}
}

// formatPixels writes a size as the config file does, as 176px.
func formatPixels(v float32) string {
	return strconv.FormatFloat(float64(v), 'f', -1, 32) + "px"
}

// glryDir is where the app keeps its files: ~/.glry.
func glryDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".glry"
	}
	return filepath.Join(home, ".glry")
}

// configPath is ~/.glry/config.json.
func configPath() string {
	return filepath.Join(glryDir(), "config.json")
}

// loadConfig reads the settings from path, making the file with defaults
// when it is absent. A file that cannot be read or understood leaves the
// defaults in place.
func loadConfig(path string) settings {
	s := defaultSettings()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if err := writeConfig(path, defaultConfigFile()); err != nil {
				log.Printf("writing %s: %v", path, err)
			}
		} else {
			log.Printf("reading %s: %v", path, err)
		}
		return s
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("reading %s: %v", path, err)
		return s
	}
	if cfg.Cell.Width != "" {
		if w, err := parsePixels(cfg.Cell.Width); err == nil {
			s.cell.width = w
		} else {
			log.Printf("%s: cell width: %v", path, err)
		}
	}
	if cfg.Cell.Height != "" {
		if h, err := parsePixels(cfg.Cell.Height); err == nil {
			s.cell.height = h
		} else {
			log.Printf("%s: cell height: %v", path, err)
		}
	}
	backends := cfg.Search.Backends
	// A config written before each backend had its embed holds one beside
	// search; the backends that name none take it. A config without
	// backends gets its defaults after, so that they take it too.
	missing := len(backends) == 0
	if missing {
		backends = defaultBackends()
	}
	if cfg.Embed != nil {
		for i := range backends {
			if missing || backends[i].Embed == (embedding.EmbedConfig{}) {
				backends[i].Embed = *cfg.Embed
			}
		}
	}
	backends = validBackends(path, backends)
	if len(backends) == 0 {
		backends = defaultBackends()
	}
	index := cfg.Search.Way
	if index < 0 || int(index) >= len(backends) {
		log.Printf("%s: search.way: %d is not a backend index", path, int(index))
		index = 0
	}
	way, err := parseSearchWay(backends[index].Way)
	if err != nil {
		log.Printf("%s: search.backends[%d]: %v", path, int(index), err)
		index, way = 0, searchWayGmbd
	}
	if way == searchWayPostgresql {
		if _, err := postgresDSN(backends[index]); err != nil {
			log.Printf("%s: search.backends[%d]: %v", path, int(index), err)
			if fallback, ok := usableBackend(backends); ok {
				index = fallback
				way, _ = parseSearchWay(backends[index].Way)
			} else {
				way = searchWayGmbd
			}
		}
	}
	s.searchWay = way
	s.backends = backends
	s.backend = index
	s.embed = backends[index].Embed
	return s
}

// writeConfig writes cfg to path as JSON, making the directory as needed.
func writeConfig(path string, cfg configFile) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeConfigText(path, string(data))
}

// writeConfigText writes text to path, making the directory as needed.
func writeConfigText(path, text string) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// parsePixels reads a length as 176px, or 176. It accepts surrounding
// space and either case for px. A size must be at least 1 pixel and at
// most 4096, a cell of either extreme being meaningless.
func parsePixels(s string) (float32, error) {
	v := strings.TrimSpace(strings.ToLower(s))
	v = strings.TrimSuffix(v, "px")
	v = strings.TrimSpace(v)
	n, err := strconv.ParseFloat(v, 32)
	if err != nil {
		return 0, fmt.Errorf("%q is not a size in pixels", strings.TrimSpace(s))
	}
	if n < 1 || n > 4096 {
		return 0, fmt.Errorf("%q must be between 1px and 4096px", strings.TrimSpace(s))
	}
	return float32(n), nil
}

// parseDimensions reads the form's text for an embed's dimensions, an empty
// text leaving fallback. A width must be one the embedding service can
// return.
func parseDimensions(s string, fallback int) (int, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number of dimensions", strings.TrimSpace(s))
	}
	if !embedding.ValidDimensions(n) {
		return 0, fmt.Errorf("%q must be between 1 and 8192", strings.TrimSpace(s))
	}
	return n, nil
}

// loadSettings reads path's config, applies its settings, and fills the
// config view's form with them.
func (a *app) loadSettings(path string) {
	a.configPath = path
	s := loadConfig(path)
	a.setCellSize(s.cell)
	a.pgDSN = ""
	if s.searchWay == searchWayPostgresql {
		a.pgDSN, _ = postgresDSN(s.backends[s.backend])
	}
	a.sqlitePath = defaultSQLitePath()
	if s.searchWay == searchWaySQLite {
		a.sqlitePath = sqlitePath(s.backends[s.backend])
	}
	a.embed.SetConfig(s.embed)
	a.setSearcher(s.searchWay)
	a.config = configFile{
		Cell: cellConfig{
			Width:  formatPixels(s.cell.width),
			Height: formatPixels(s.cell.height),
		},
		Search: searchConfig{Way: s.backend, Backends: formBackends(s.backends)},
	}
	a.configErr = ""
	if data, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(data))) > 0 && !json.Valid(data) {
		a.configErr = "The config is not valid JSON; showing the defaults."
	}
	a.configStatus = ""
	a.configStatusErr = false
}

// showConfig opens the config view.
func (a *app) showConfig() {
	if a.mode == viewConfig {
		return
	}
	a.mode = viewConfig
	a.clearSingle()
}

// configSection is a titled group of the config form, which shows a line
// under its title, indents its fields, and shows the theme's hover fill
// under the pointer.
func configSection(c *ui.Context, title string, fn func()) {
	t := c.Theme()
	section := ui.Fieldset(c, title, func() {
		ui.Divider(c)
		ui.Column(c).Gap(t.Space(3)).Padding(0, 0, 0, t.Space(3)).Children(fn)
	}).Padding(12).Radius(t.Radius).FillWidth()
	if section.Hovered() {
		section.Background(t.SurfaceHover)
	}
}

// configView edits the config file as a form: a section for each part of
// config.json's cell and search objects, in that order. The search section
// lists every backend after a radio button, whose index the form stores as
// search.way, and adds a backend below them. Each backend shows the embed
// it searches with.
func (a *app) configView(c *ui.Context) {
	t := c.Theme()
	edited := func() {
		a.configErr = ""
		a.configStatus = ""
	}
	ui.Column(c).Fill().Background(t.Background).Padding(24).Gap(12).Children(func() {
		ui.Text(c, "Config").FontSize(22).Bold()
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Form(c, func() {
				configSection(c, "Cell", func() {
					ui.Field(c, "Width", func() {
						ui.TextInput(c, &a.config.Cell.Width).Placeholder(formatPixels(defaultCellWidth)).FillWidth().MaxWidth(100).OnChange(edited)
					})
					ui.Field(c, "Height", func() {
						ui.TextInput(c, &a.config.Cell.Height).Placeholder(formatPixels(defaultCellHeight)).FillWidth().MaxWidth(100).OnChange(edited)
					})
				})
				configSection(c, "Search", func() {
					// A radio per backend chooses search.way, the index of
					// the chosen backend in search.backends.
					ui.RadioGroup(c, func() {
						for i := range a.config.Search.Backends {
							a.searchBackendField(c, i, edited)
						}
					}).Label("Backends")
					ui.Button(c, "Add backend").AlignSelf(ui.Start).MarginStart(32).OnClick(a.addSearchBackend)
				})
			}).FillWidth()
		})
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.PrimaryButton(c, "Save").OnClick(a.saveConfig)
			if a.configErr != "" {
				ui.Text(c, a.configErr).FontSize(12).TextColor(t.Danger)
			}
			if a.configStatus != "" {
				color := t.TextMuted
				if a.configStatusErr {
					color = t.Danger
				}
				ui.Text(c, a.configStatus).FontSize(12).TextColor(color)
			}
			if a.configPath != "" {
				ui.Text(c, a.configPath).FontSize(11).TextColor(t.TextMuted).SingleLine().Tooltip(a.configPath)
			}
		})
	})
}

// backendSection is a titled group inside a backend, with a line under its
// title, so that a backend's database settings and its embedding settings
// read apart.
func backendSection(c *ui.Context, title string, fn func()) {
	ui.Fieldset(c, title, func() {
		ui.Divider(c)
		fn()
	}).FillWidth()
}

// searchBackendField shows backend i of the form: the radio that chooses
// it, the cross that removes it, the database it searches, and the embed it
// searches with. A backend the form added shows a select for its way until
// a save fixes it.
func (a *app) searchBackendField(c *ui.Context, i int, edited func()) {
	t := c.Theme()
	embedDefaults := embedding.DefaultEmbedConfig()
	backend := &a.config.Search.Backends[i]
	name := strings.TrimSpace(backend.Way)
	if name == "" {
		name = "new backend"
	}
	label := fmt.Sprintf("backend %d (%s)", i+1, name)
	block := ui.Column(c).Gap(6).Shrink(0).FillWidth().Padding(6, 8).Radius(t.Radius)
	if block.Hovered() {
		block.Background(t.SurfacePressed)
	}
	block.Children(func() {
		// The radio chooses the backend; its settings sit beside it as the
		// backend's database and embedding sections.
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
			ui.Radio(c, &a.config.Search.Way, wayIndex(i), "").Label("Use " + label).OnChange(edited)
			ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
				// The way and the database it connects with: the DSN of the
				// postgresql way, or the file of the sqlite way.
				backendSection(c, "Database", func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Way:").FontSize(12).TextColor(t.TextMuted)
						if backend.draft {
							ui.Select(c, &backend.Way, searchWayOptions()).Width(140).Label("Way of " + label).OnChange(edited)
						} else {
							ui.Text(c, name)
						}
					})
					switch {
					case strings.EqualFold(strings.TrimSpace(backend.Way), string(searchWayPostgresql)):
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							caption := ui.Text(c, "DSN:").FontSize(12).TextColor(t.TextMuted)
							ui.TextInput(c, &backend.DSN).LabelledBy(caption).Placeholder("postgres://user:password@host:5432/dbname").Grow(1).MinWidth(0).MaxWidth(600).OnChange(edited)
						})
					case strings.EqualFold(strings.TrimSpace(backend.Way), string(searchWaySQLite)):
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							caption := ui.Text(c, "Path:").FontSize(12).TextColor(t.TextMuted)
							ui.TextInput(c, &backend.Path).LabelledBy(caption).Placeholder(defaultSQLitePath()).Grow(1).MinWidth(0).MaxWidth(600).OnChange(edited)
						})
					}
				})
				// The embedding service: the address and model it asks, and
				// the width of the vectors it returns.
				backendSection(c, "Embedding", func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						caption := ui.Text(c, "URL:").FontSize(12).TextColor(t.TextMuted)
						ui.TextInput(c, &backend.Embed.URL).LabelledBy(caption).Placeholder(embedDefaults.URL).Grow(1).MinWidth(0).MaxWidth(300).OnChange(edited)
					})
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						caption := ui.Text(c, "Model:").FontSize(12).TextColor(t.TextMuted)
						ui.TextInput(c, &backend.Embed.Model).LabelledBy(caption).Placeholder(embedDefaults.Model).Grow(1).MinWidth(0).MaxWidth(400).OnChange(edited)
					})
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						caption := ui.Text(c, "Dimensions:").FontSize(12).TextColor(t.TextMuted)
						ui.TextInput(c, &backend.dimensions).LabelledBy(caption).Placeholder(strconv.Itoa(embedDefaults.Dimensions)).Grow(1).MinWidth(0).MaxWidth(100).OnChange(edited)
					})
				})
			})
			// The bin shows while the backend is under the pointer, so
			// that the list stays quiet until a backend can be removed.
			// It keeps its room while hidden, so that the backend does
			// not change height as the pointer enters it.
			remove := ui.ButtonBase(c).Label("Remove "+label).Shrink(0).
				Padding(5, 6).Radius(t.Radius).TextColor(t.TextMuted).
				OnClick(func() { a.removeSearchBackend(i) })
			if !block.Hovered() {
				remove.Invisible()
			}
			if remove.Hovered() {
				remove.TextColor(t.Danger)
			}
			remove.Children(func() {
				ui.Icon(c, trashIcon).Size(12, 12)
			})
		})
	})
}

// addSearchBackend appends a backend the form lets the user configure, and
// chooses it.
func (a *app) addSearchBackend() {
	embed := embedding.DefaultEmbedConfig()
	a.config.Search.Backends = append(a.config.Search.Backends, searchBackend{
		Way:        string(searchWayGmbd),
		Embed:      embed,
		draft:      true,
		dimensions: strconv.Itoa(embed.Dimensions),
	})
	a.config.Search.Way = wayIndex(len(a.config.Search.Backends) - 1)
	a.configErr = ""
	a.configStatus = ""
}

// removeSearchBackend takes backend i out of the form, keeping search.way
// on the backend it chose, or on a neighbour when that was the one removed.
func (a *app) removeSearchBackend(i int) {
	backends := a.config.Search.Backends
	if i < 0 || i >= len(backends) {
		return
	}
	backends = append(backends[:i], backends[i+1:]...)
	a.config.Search.Backends = backends
	chosen := int(a.config.Search.Way)
	if chosen > i {
		chosen--
	}
	if chosen >= len(backends) {
		chosen = len(backends) - 1
	}
	if chosen < 0 {
		chosen = 0
	}
	a.config.Search.Way = wayIndex(chosen)
	a.configErr = ""
	a.configStatus = ""
}

// saveConfig reads the form, applies its settings, and writes them to the
// config file when there is one. A value it cannot read stays in the form
// with a message; a write that fails keeps the applied settings and says
// why. A saved backend keeps the way it has: only a backend the form adds
// chooses one.
func (a *app) saveConfig() {
	a.configErr = ""
	a.configStatus = ""
	a.configStatusErr = false

	width, err := parsePixels(a.config.Cell.Width)
	if err != nil {
		a.configErr = "cell.width: " + err.Error()
		return
	}
	height, err := parsePixels(a.config.Cell.Height)
	if err != nil {
		a.configErr = "cell.height: " + err.Error()
		return
	}
	if len(a.config.Search.Backends) == 0 {
		a.configErr = "search.backends: the search needs a backend"
		return
	}
	backends := append([]searchBackend(nil), a.config.Search.Backends...)
	for i := range backends {
		way, err := parseSearchWay(backends[i].Way)
		if err != nil {
			a.configErr = fmt.Sprintf("search.backends[%d].way: %v", i, err)
			return
		}
		embed := backends[i].Embed.WithDefaults()
		dimensions, err := parseDimensions(backends[i].dimensions, embed.Dimensions)
		if err != nil {
			a.configErr = fmt.Sprintf("search.backends[%d].embed.dimensions: %v", i, err)
			return
		}
		embed.Dimensions = dimensions
		backends[i] = searchBackend{
			Way:   string(way),
			DSN:   strings.TrimSpace(backends[i].DSN),
			Path:  strings.TrimSpace(backends[i].Path),
			Embed: embed,
		}
	}
	index := int(a.config.Search.Way)
	if index < 0 || index >= len(backends) {
		a.configErr = fmt.Sprintf("search.way: %d is not the index of a backend", index)
		return
	}
	way, err := parseSearchWay(backends[index].Way)
	if err != nil {
		a.configErr = fmt.Sprintf("search.backends[%d].way: %v", index, err)
		return
	}
	a.pgDSN = ""
	if way == searchWayPostgresql {
		dsn, err := postgresDSN(backends[index])
		if err != nil {
			a.configErr = "search.backends: " + err.Error()
			return
		}
		a.pgDSN = dsn
	}
	a.sqlitePath = defaultSQLitePath()
	if way == searchWaySQLite {
		a.sqlitePath = sqlitePath(backends[index])
	}
	a.embed.SetConfig(backends[index].Embed)

	cfg := configFile{
		Cell: cellConfig{
			Width:  formatPixels(width),
			Height: formatPixels(height),
		},
		Search: searchConfig{Way: wayIndex(index), Backends: backends},
	}
	a.config = configFile{
		Cell:   cfg.Cell,
		Search: searchConfig{Way: cfg.Search.Way, Backends: formBackends(backends)},
	}
	a.setCellSize(cellSize{width: width, height: height})
	a.setSearcher(way)
	if a.configPath == "" {
		a.configStatus = "Applied."
		return
	}
	if err := writeConfig(a.configPath, cfg); err != nil {
		a.configStatus = err.Error()
		a.configStatusErr = true
		return
	}
	a.configStatus = "Saved."
}
