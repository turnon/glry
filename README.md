# glry

A read-only image browser built with [MyGo](https://github.com/egoist/mygo) native `ui`: a folder tree with a grid of thumbnails, a search view, and a single-image view with history tags.

## Files

- `main.go` — app state and startup: the rail and view switching, the folder tree, loading folders and decoding thumbnails through the `files` package, and the window.
- `folders.go` — the folders view: the sidebar's outline rows and the selected folder's grid of folder and photo cells, with their selection, the image count tag, and an image's Search, Index and Remove menu items.
- `select.go` — choosing several items in the folders and search grids: Cmd-click, Shift-click, and dragging a rectangle over them.
- `single.go` — the single-image view: opening photos, zoom, pan, the history tags with their kept views, the footer naming the image's place in its folder, dimensions, size and name, and the image's Search menu item.
- `search.go` — the search view: query/scope header with the picture icon that picks a local image as the query, the results grid that loads more as it nears its end, its images' Open and Search menu items, and opening its chosen images.
- `search_group.go` — the search view's grouped results: a row of one directory's images, ordered by score, that loads a batch as it scrolls sideways.
- `searcher/files.go` — the image formats the embedding service reads, recognizing a query that names a local image, and listing the images a path's index adds.
- `searcher/gmbd.go` — the `gmbd` search way: the HTTP request to the gmbd service at `http://localhost:8500`; it searches text only, so image queries report why, and keeps its own index.
- `searcher/searcher.go` — the `searcher` package: the `Searcher` interface the search view asks, a search page's size, and its results and index progress.
- `searcher/sqlite.go` — the `sqlite` search way: the sqlite-vec database at `~/.glry/db.sqlite`, the nearest-image queries, embedding a query image when the query is a local image, and indexing folders or images into it, removing them from it, or cleaning out the ones the machine no longer has.
- `searcher/pg.go` — the `postgresql` search way: the pgvector database its DSN names, the nearest-image queries, and the same indexing, removal and cleaning as the sqlite way, for an index shared between machines.
- `embedding/embedding.go` — the `embedding` package: the embedding service, query text and base64 images in, vectors out, with its address, model and vector dimensions. `embedding/service.go` starts a local service when the config uses the defaults: `uvx mbdx` when the machine fits it (Apple Silicon Mac with `uvx`), otherwise `ollama serve` next, leaving an already listening service alone. When `ollama` is on `PATH`, mbdx starts on a free port above 11434 and glry asks that address, leaving ollama's port alone; if mbdx fails to start it falls back to ollama on 11434. While a started service is still loading or downloading its model, the search page shows its download progress and embed requests wait for it to become ready.
- `files/files.go` — the `files` package: reading folders, listing images, decoding thumbnails, and applying EXIF orientation.
- `index.go` — indexing progress and the `Index` and `Index Recursively` context menu items of folders and images.
- `remove.go` — the `Remove` context menu item: moving folders and images to the trash, taking them out of the index, and refreshing the folders view.
- `config.go` — `~/.glry/config.json`: cell-size and search settings, plus the config view's form. `search.backends` lists the backends, each a way (`gmbd`, `sqlite` or `postgresql`), the `dsn` the postgresql way connects with, the `path` of the sqlite way's database, and the `embed` it searches with: the embedding service's `url`, `model` and vector `dimensions`, 768 by default. A config written before each backend had its embed still reads its top-level `embed` into them. `search.way` is the index of the chosen one. The form lists a radio before each backend and splits it into a Database section, holding its way and its path or DSN, and an Embedding section, holding its embed fields. It adds a backend below them and removes one with the cross beside it; a backend added in the form chooses its way until it is saved, after which the way is fixed.

## Run

```sh
go tool mygo dev        # builds and launches glry Dev.app
go run . [folder]       # one-off run, starting at folder or the default one
go run . --clean        # cleans the configured backend's index, printing each dir and its count
go tool mygo build      # writes to ./build
```

## Test

```sh
CGO_ENABLED=0 go test ./...
GLRY_TEST_POSTGRES_DSN=postgres://user:pass@host:5432/db go test ./searcher
go tool mygo vet .
go tool mygo vet ./files
go tool mygo vet ./embedding
go tool mygo vet ./searcher
```

The postgresql tests skip without `GLRY_TEST_POSTGRES_DSN`; each one creates a schema of its own and drops it again.
