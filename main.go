package main

import (
	"fmt"
	"image"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/turnon/glry/embedding"
	"github.com/turnon/glry/files"
	"github.com/turnon/glry/searcher"
)

var (
	folderIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7.5A1.5 1.5 0 0 1 4.5 6H9l2 2h8.5A1.5 1.5 0 0 1 21 9.5v8A1.5 1.5 0 0 1 19.5 19h-15A1.5 1.5 0 0 1 3 17.5z"/></svg>`))
	configIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2Z"/><circle cx="12" cy="12" r="3"/></svg>`))
	pictureIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="m4 17 4.5-4.5L13 17l2.5-2.5L20 19"/></svg>`))
	treeIcon    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M20 10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1h-2.5a1 1 0 0 1-.8-.4l-.9-1.2A1 1 0 0 0 15 3h-2a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M20 21a1 1 0 0 0 1-1v-3a1 1 0 0 0-1-1h-2.5a1 1 0 0 1-.8-.4l-.9-1.2a1 1 0 0 0-.8-.4h-2a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M3 5a2 2 0 0 0 2 2h3"/><path d="M3 3v13a2 2 0 0 0 2 2h3"/></svg>`))
	searchIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.2-3.2"/></svg>`))
	eyeIcon     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/></svg>`))
	closeIcon   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
	trashIcon   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6h18"/><path d="M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/><path d="M10 11v6"/><path d="M14 11v6"/></svg>`))
)

// railWidth is the width of the bar that chooses the view.
const railWidth = 48

// singleMaxPixels is the longest side of the bitmap the single image view
// decodes: sharp on a large window without holding a photo's full size in
// memory.
const singleMaxPixels = 2048

// viewMode is what the window shows beside the rail: the folders view,
// the search, one image alone, or the config.
type viewMode uint8

const (
	viewFolders viewMode = iota
	viewSearch
	viewSingle
	viewConfig
)

// thumbMaxPixels is the longest side of the bitmaps the grid decodes:
// enough for a cell on a high-density display, small enough that a folder
// of photos does not hold their full size in memory.
const thumbMaxPixels = 512

// thumbCacheLimit is how many thumbnails the app keeps. Scrolling far
// through a large folder lets go of the ones loaded first rather than
// holding every image seen.
const thumbCacheLimit = 240

// thumbState is where a photo's thumbnail is in its loading.
type thumbState uint8

const (
	thumbIdle thumbState = iota
	thumbLoading
	thumbReady
	thumbFailed
)

// photo is an image in the folder shown, with its thumbnail once decoded.
// img follows the decoded picture, so that the cell showing it updates as
// it lands; dims follows the picture's size, which the cell shows once it
// is decoded; failed tells that it could not be decoded.
type photo struct {
	path, name string
	size       int64
	width      int
	height     int
	state      thumbState
	img        *ui.Signal[ui.ImageSource]
	dims       *ui.Signal[[2]int]
	failed     *ui.Signal[bool]
}

func newPhoto(path, name string, size int64) *photo {
	return &photo{
		path:   path,
		name:   name,
		size:   size,
		img:    ui.NewSignal[ui.ImageSource](nil).OwnedWrite(),
		dims:   ui.NewSignal([2]int{}).OwnedWrite(),
		failed: ui.NewSignal(false).OwnedWrite(),
	}
}

// setDimensions records the picture's size, telling the cells showing it.
func (p *photo) setDimensions(width, height int) {
	p.width, p.height = width, height
	p.dims.Set([2]int{width, height})
}

// folderItem is an item of the folders view: a subfolder or an image of
// the selected folder.
type folderItem struct {
	path, name string
	dir        bool
	photo      *photo
}

// folderStatus is what the folders view shows: an error, a folder on its
// way, an empty folder, or the folder's items.
type folderStatus uint8

const (
	foldersError folderStatus = iota
	foldersLoading
	foldersEmpty
	foldersGrid
)

// app is the viewer: a rail chooses between the folder's tree and images
// and one image alone. The plain fields are the state the app reads and
// changes on the main thread; the signals tell the retained view what
// changed, and the widgets that edit a value hold it in signals of their
// own. State posted back from goroutines goes through Window.Update.
type app struct {
	win *mygo.Window

	// root is the directory the tree starts at, and selected the folder
	// whose images show.
	root     string
	selected string

	// dirs caches each directory's subdirectories; a nil slice is a
	// directory without any. dirsLoading keeps a directory from being
	// scanned twice while it loads. treeOpen holds the folders showing
	// their children, treeSel the folder chosen in the tree, and treeRev
	// tells the tree that the cache changed.
	dirs        map[string][]string
	dirsLoading map[string]bool
	treeOpen    *ui.Set[string]
	treeSel     *ui.Signal[string]
	treeRev     *ui.Signal[int]
	treeEl      *ui.TreeElement[string, string]
	// nameWidths caches how wide a tree row's label draws, for the row
	// width that lets the tree scroll sideways when one does not fit.
	nameWidths map[string]float32
	// pendingTreePath is a folder the folders view chose, which the tree
	// scrolls to once its row is built. pendingPhotoPath is a photo the
	// single image view was on, which the folders view shows with its
	// folder and chooses among its items once they load. revealChosen is
	// that item, which the grid scrolls into view.
	pendingTreePath  string
	pendingPhotoPath string
	revealChosen     int

	// items is the folders view's grid: the selected folder's
	// subdirectories first, then its images. photos is those images
	// alone, for the size tag. foldersGen tells the results of a folder
	// left meanwhile to drop themselves. foldersRev tells the view that
	// the items, or how they load, changed.
	items          []folderItem
	photos         []*photo
	thumbOrder     []*photo
	foldersGen     uint64
	foldersLoading bool
	foldersErr     error
	foldersRev     *ui.Signal[int]
	gridEl         *ui.GridElement[folderItem, string]
	chosen         int

	// folderPick and searchPick hold each grid's choice of several items,
	// as Cmd-click and a drag over it choose them.
	folderPick gridPick
	searchPick gridPick

	// mode chooses between the folders view, the search, the single
	// image view and the config. singlePhotos is the images the single
	// view's arrows step through, and single the index into them: the
	// selected folder's photos, or the search results' when a result
	// opened the view there, so that the folders view keeps its own.
	// singleImg is the photo's decoded bitmap, which singleGen tells the
	// results of an image left meanwhile to drop.
	mode          viewMode
	modeSig       *ui.Signal[viewMode]
	singlePhotos  []*photo
	single        int
	singleImg     ui.ImageSource
	singleGen     uint64
	singlePath    string
	singleErr     error
	singleLoading bool
	singleInfo    string
	singleRev     *ui.Signal[int]
	zoomSig       *ui.Signal[float32]
	draggingSig   *ui.Signal[bool]
	roomSig       *ui.Signal[int]

	// tagViews is how the single image view shows the photo of each
	// history tag, zoomed and scrolled, in step with history. singleRef is
	// the room the photo has, and singleDragging tells that the pointer
	// moves the photo, from singleFrom.
	tagViews       []tagView
	singleRef      ui.Element
	singleDragging bool
	singleFrom     ui.Point

	// singleDirPhotos is the images of the directory the single image
	// view's photo is in, for its footer; singleDir names that directory
	// and singleDirGen tells the scan of a directory left meanwhile to
	// drop.
	singleDir       string
	singleDirPhotos []*photo
	singleDirGen    uint64

	// history is the path of each photo the single image view's header
	// tags, in the order they opened, and tag is the index of the tag the
	// view is on. The arrows rename that tag instead of adding one, so two
	// tags can show the same photo. Tags outlive the folder the view shows;
	// pendingTag is the tag whose photo a loading folder has yet to show.
	// tagScroll is how far the header's tags scrolled sideways, in the room
	// tagsRef measures, and tagShown the tag they last brought into view.
	history    []string
	tag        int
	tagSig     *ui.Signal[int]
	pendingTag int
	tagScroll  *ui.ScrollState
	tagsRef    ui.Element
	tagShown   int

	// searcher is the backend the search view asks: gmbd's HTTP service, the
	// SQLite vector database, or the PostgreSQL vector database. gmbdURL is
	// that service's address, sqlitePath the SQLite database, and pgDSN the
	// PostgreSQL database's DSN. searchQuery and searchScope are the search's
	// inputs, and searchPage the page it asks next. searchResults is what the
	// search has found so far, with searchTotal how many it counted in all,
	// and searchGen tells the answer of a search run meanwhile to drop.
	// searchingMore and searchedNoMore tell that another page is on its
	// way and that the backend has no more. searchScroll keeps the results'
	// place, and searchChosen is the grid's choice.
	searcher   searcher.Searcher
	gmbdURL    string
	sqlitePath string
	pgDSN      string

	// embed is the chosen backend's service: it embeds a search query or
	// the images the sqlite and postgresql ways index. embedStatus reports
	// a local service glry started as it starts or downloads its model.
	embed       embedding.Embedding
	embedStatus func() embedding.ServiceStatus

	searchQuery    string
	searchScope    string
	querySig       *ui.Signal[string]
	scopeSig       *ui.Signal[string]
	searchPage     int
	searchResults  []searchResult
	searchTotal    int
	searchErr      string
	searchLoading  bool
	searchingMore  bool
	searchedNoMore bool
	searchGen      uint64
	searchScroll   *ui.ScrollState
	searchAtY      float32
	searchRev      *ui.Signal[int]
	searchChosen   int
	searchGridEl   *ui.GridElement[searchResult, string]

	// searchGroup tells that the results show grouped by directory. The
	// groups hold each directory's loaded results, most matched first, and
	// searchGroupFlat is those results in the order the rows show them.
	// searchGroupRows keeps each directory's sideways place and the batch
	// it shows, and searchGroupChosen is the grouped image chosen.
	// searchScoreAsc tells that a lower score matches better, as the
	// sqlite way's distance does.
	searchGroup       bool
	searchGroupSig    *ui.Signal[bool]
	searchScoreAsc    bool
	searchGroups      []*searchGroup
	searchGroupFlat   []int
	searchGroupChosen int
	searchGroupRows   map[string]*searchDirRow
	groupFit          int
	groupListEl       ui.Element

	// indexPath is the image or folder the last index added, indexCount how
	// many images it handled, and indexTotal how many it has to handle.
	// indexSkipped is how many of those it left out of the index.
	// indexRunning tells whether it is still going, and indexQueue holds the
	// paths, with whether each reaches the folders under it, added while it
	// runs. indexErr says why it could not start or stopped, and indexGen
	// tells the progress of an index started meanwhile to drop.
	indexPath    string
	indexCount   int
	indexTotal   int
	indexSkipped int
	indexQueue   []indexTarget
	indexRunning bool
	indexErr     string
	indexGen     uint64
	indexRev     *ui.Signal[int]

	// removePath is the image or folder the last Remove moved to the trash,
	// removeRunning tells whether it is still going, and removeErr says why
	// it stopped. removeGen tells the result of a removal started meanwhile
	// to drop.
	removePath    string
	removeRunning bool
	removeErr     string
	removeGen     uint64
	removeRev     *ui.Signal[int]

	// config is the config view's form, in config.json's shape, and
	// configPath is where Save writes it. configErr says what Save could
	// not read; configStatus says what Save did, and configStatusErr
	// whether it failed. configRev tells the form that its backends
	// changed, and the status signals what Save said.
	config          configFile
	configPath      string
	configErr       string
	configStatus    string
	configStatusErr bool
	configRev       *ui.Signal[int]
	configErrSig    *ui.Signal[string]
	configStatusSig *ui.Signal[string]
	configFailedSig *ui.Signal[bool]

	sidebarWidth float32
	sidebarSig   *ui.Signal[float32]
	cellWidth    float32
	cellHeight   float32
	cellSig      *ui.Signal[int]
	thumbSlots   chan struct{}

	// async runs slow work off the main thread. Tests make it run inline.
	async func(func())

	// trash moves a path to the trash. Tests replace it, as the real one
	// needs the running app.
	trash func(string) error

	// pickImage asks the user for an image to search by, as the native file
	// dialog does. Tests replace it, as the dialog needs the running app.
	pickImage func(*mygo.Window) ([]string, error)
}

func newApp(root string) *app {
	d := defaultSettings()
	a := &app{
		root:              root,
		selected:          root,
		dirs:              map[string][]string{},
		dirsLoading:       map[string]bool{},
		treeOpen:          ui.NewSet[string](),
		treeSel:           ui.NewSignal(""),
		treeRev:           ui.NewSignal(0),
		nameWidths:        map[string]float32{},
		chosen:            -1,
		revealChosen:      -1,
		folderPick:        newGridPick(),
		searchPick:        newGridPick(),
		tag:               -1,
		pendingTag:        -1,
		tagShown:          -1,
		gmbdURL:           searcher.DefaultGmbdURL,
		sqlitePath:        defaultSQLitePath(),
		embed:             embedding.Default(),
		searchPage:        1,
		searchChosen:      -1,
		searchGroupChosen: -1,
		searchGroupRows:   map[string]*searchDirRow{},
		sidebarWidth:      250,
		groupFit:          1,
		thumbSlots:        make(chan struct{}, 4),
		trash:             mygo.Shell.TrashItem,
		pickImage: func(parent *mygo.Window) ([]string, error) {
			return mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:  parent,
				Title:   "Search by image",
				Message: "Choose an image to find similar ones",
				Filters: []mygo.FileFilter{{Name: "Images", Extensions: searcher.EmbeddingImageExtensions()}},
			})
		},
		modeSig:         ui.NewSignal(viewFolders),
		singleRev:       ui.NewSignal(0),
		zoomSig:         ui.NewSignal(float32(minSingleZoom)),
		draggingSig:     ui.NewSignal(false),
		roomSig:         ui.NewSignal(0),
		foldersRev:      ui.NewSignal(0),
		searchRev:       ui.NewSignal(0),
		indexRev:        ui.NewSignal(0),
		removeRev:       ui.NewSignal(0),
		configRev:       ui.NewSignal(0),
		configErrSig:    ui.NewSignal(""),
		configStatusSig: ui.NewSignal(""),
		configFailedSig: ui.NewSignal(false),
		sidebarSig:      ui.NewSignal(float32(250)),
		cellSig:         ui.NewSignal(0),
		tagScroll:       ui.NewScrollState(),
		searchScroll:    ui.NewScrollState(),
		searchGroupSig:  ui.NewSignal(false),
		tagSig:          ui.NewSignal(-1),
	}
	a.setSearcher(d.searchWay)
	a.setCellSize(d.cell)
	a.config = defaultConfigFile()
	a.async = func(fn func()) { go fn() }
	a.treeSel.Set(root)
	return a
}

func newGridPick() gridPick {
	return gridPick{
		selection: ui.NewSet[string](),
		pivot:     -1,
		handles:   map[string]ui.Element{},
	}
}

// setMode shows another view.
func (a *app) setMode(m viewMode) {
	a.mode = m
	a.modeSig.Set(m)
}

// setCellSize sets the size of a grid cell.
func (a *app) setCellSize(size cellSize) {
	a.cellWidth = size.width
	a.cellHeight = size.height
	a.cellSig.Update(func(int) int { return a.cellSig.Peek() + 1 })
}

// touchFolders tells the folders view that its items, or how they load,
// changed.
func (a *app) touchFolders() { a.foldersRev.Update(func(n int) int { return n + 1 }) }

// touchSearch tells the search view that what it shows changed.
func (a *app) touchSearch() { a.searchRev.Update(func(n int) int { return n + 1 }) }

// touchSingle tells the single image view that what it shows changed.
func (a *app) touchSingle() { a.singleRev.Update(func(n int) int { return n + 1 }) }

// start loads the tree's root and its images. Call it once the window is
// set, so that results from goroutines reach the main thread through it.
func (a *app) start() { a.setRoot(a.root) }

// post runs fn on the main thread and redraws the window.
func (a *app) post(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	fn()
}

// setRoot makes dir the tree's root, as choosing another folder does.
func (a *app) setRoot(dir string) {
	if dir == "" {
		return
	}
	a.root = dir
	a.selected = dir
	a.pendingTreePath = ""
	a.dirs = map[string][]string{}
	a.dirsLoading = map[string]bool{}
	a.treeOpen.Clear()
	a.treeOpen.Add(dir)
	a.treeSel.Set(dir)
	a.treeRev.Update(func(n int) int { return n + 1 })
	a.loadChildren(dir)
	a.loadImages()
}

// children gives the tree a directory's subdirectories. A directory not
// scanned yet shows an arrow, so it can be opened, and is scanned as it
// opens.
func (a *app) children(dir string) []string {
	if kids, ok := a.dirs[dir]; ok {
		return kids
	}
	if dir == a.root || a.treeOpen.PeekHas(dir) {
		a.loadChildren(dir)
		if kids, ok := a.dirs[dir]; ok {
			return kids
		}
	}
	return []string{} // not scanned: it may have children
}

// loadChildren scans a directory's subdirectories on a goroutine.
func (a *app) loadChildren(dir string) {
	if _, ok := a.dirs[dir]; ok || a.dirsLoading[dir] {
		return
	}
	a.dirsLoading[dir] = true
	a.async(func() {
		kids, err := files.ScanDirs(dir)
		if err != nil {
			log.Printf("reading %s: %v", dir, err)
			kids = nil
		}
		a.post(func() {
			delete(a.dirsLoading, dir)
			a.dirs[dir] = kids
			a.treeRev.Update(func(n int) int { return n + 1 })
			if dir == a.selected {
				a.buildFolderItems()
				a.touchFolders()
			}
		})
	})
}

// selectDir shows dir's subdirectories and images, opening it in the tree.
func (a *app) selectDir(dir string) {
	if dir == "" {
		return
	}
	a.treeOpen.Add(dir)
	a.treeSel.Set(dir)
	a.revealPath(dir)
	if dir == a.selected {
		return
	}
	a.selected = dir
	a.loadImages()
}

// revealPath opens dir's ancestors under the root and asks the tree to
// show it once its row is built.
func (a *app) revealPath(dir string) {
	a.pendingTreePath = dir
	a.treeRev.Update(func(n int) int { return n + 1 })
	a.treeOpen.Add(a.root)
	if dir == a.root {
		return
	}
	if !underRoot(a.root, dir) {
		return
	}
	rel, err := filepath.Rel(a.root, dir)
	if err != nil {
		return
	}
	cur := a.root
	parts := strings.Split(rel, string(filepath.Separator))
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		a.treeOpen.Add(cur)
		a.loadChildren(cur)
	}
}

// treeRowIndex is where dir shows among the tree's rows, from the folders
// that are open, or -1 when it does not show.
func (a *app) treeRowIndex(dir string) int {
	i := 0
	var walk func(items []string) bool
	walk = func(items []string) bool {
		for _, item := range items {
			if item == dir {
				return true
			}
			if a.treeOpen.PeekHas(item) {
				i++
				if walk(a.dirs[item]) {
					return true
				}
			}
			i++
		}
		return false
	}
	if walk([]string{a.root}) {
		return i
	}
	return -1
}

// loadImages scans the selected folder for subdirectories and images on a
// goroutine.
func (a *app) loadImages() {
	dir := a.selected
	a.foldersGen++
	gen := a.foldersGen
	a.items = nil
	a.photos = nil
	a.thumbOrder = nil
	a.chosen = -1
	a.revealChosen = -1
	a.folderPick.selection.Clear()
	a.folderPick.pivot = -1
	a.foldersErr = nil
	a.foldersLoading = dir != ""
	a.touchFolders()
	if dir == "" {
		return
	}
	// The folder left shows no image, though its tags stay, showing the
	// photos opened so far.
	a.singlePhotos = nil
	a.single = 0
	a.clearSingle()
	a.async(func() {
		dirs, entries, err := files.ScanFolder(dir)
		photos := photoEntries(entries)
		a.post(func() {
			if gen != a.foldersGen {
				return // another folder was chosen meanwhile
			}
			a.foldersLoading = false
			if err != nil {
				a.foldersErr = err
				a.touchFolders()
				return
			}
			a.dirs[dir] = dirs
			a.treeRev.Update(func(n int) int { return n + 1 })
			a.photos = photos
			a.buildFolderItems()
			a.chosen = -1
			if path := a.pendingPhotoPath; path != "" {
				a.pendingPhotoPath = ""
				if a.choosePhotoPath(path) {
					a.revealChosen = a.chosen
				}
			}
			j := a.pendingTag
			a.pendingTag = -1
			if a.mode == viewSingle && (j >= 0 || a.singleShowsFolder(dir)) {
				// The view waited for the folder: show the photo its tag
				// chose, else the one the current tag shows, else the
				// folder's first image.
				if a.historyPhotoAt(j) < 0 {
					j = a.tag
				}
				if i := a.historyPhotoAt(j); i >= 0 {
					a.tag = j
					a.setSingle(i)
				} else if len(a.photos) > 0 {
					a.showPhotoAt(0)
				} else {
					a.loadSingle()
				}
			}
			a.touchFolders()
		})
	})
}

// photoEntries makes photos of a folder's scanned images.
func photoEntries(entries []files.Image) []*photo {
	photos := make([]*photo, 0, len(entries))
	for _, e := range entries {
		photos = append(photos, newPhoto(e.Path, e.Name, e.Size))
	}
	return photos
}

// buildFolderItems puts the selected folder's subdirectories before its
// images.
func (a *app) buildFolderItems() {
	dirs := a.dirs[a.selected]
	a.items = make([]folderItem, 0, len(dirs)+len(a.photos))
	for _, dir := range dirs {
		a.items = append(a.items, folderItem{path: dir, name: rootName(dir), dir: true})
	}
	for _, p := range a.photos {
		a.items = append(a.items, folderItem{path: p.path, name: p.name, photo: p})
	}
	a.folderPick.built = a.folderPick.built[:0]
}

// requestThumb decodes a photo's thumbnail on a goroutine, once. The grid
// asks only for the items it builds, which are those in view, so a large
// folder decodes the thumbnails the user sees rather than all of them.
// valid says whether the result still matters when it arrives.
func (a *app) requestThumb(valid func() bool, p *photo) {
	if p == nil || p.state != thumbIdle {
		return
	}
	p.state = thumbLoading
	path := p.path
	a.async(func() {
		a.thumbSlots <- struct{}{}
		defer func() { <-a.thumbSlots }()

		var (
			svg           *ui.SVG
			img           image.Image
			width, height int
			err           error
		)
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			err = rerr
		} else if files.IsSVG(path) {
			svg, err = ui.ParseSVG(data)
			if err == nil {
				if w, h := ui.ImageSize(svg); w > 0 && h > 0 {
					width, height = int(w+0.5), int(h+0.5)
				}
			}
		} else {
			img, width, height, err = files.DecodeThumb(data, thumbMaxPixels)
		}
		a.post(func() {
			if !valid() {
				return // the folder or search changed while it decoded
			}
			if err != nil {
				log.Printf("decoding %s: %v", path, err)
				p.state = thumbFailed
				p.failed.Set(true)
				return
			}
			p.state = thumbReady
			p.setDimensions(width, height)
			if svg != nil {
				p.img.Set(svg)
			} else if img != nil {
				p.img.Set(ui.NewBitmap(img))
			}
			a.rememberThumb(p)
		})
	})
}

// rememberThumb keeps the thumbnails loaded latest, letting go of the
// oldest beyond the cache limit. A cell still showing one of those asks
// for it again in the next frame.
func (a *app) rememberThumb(p *photo) {
	a.thumbOrder = append(a.thumbOrder, p)
	if len(a.thumbOrder) <= thumbCacheLimit {
		return
	}
	old := a.thumbOrder[0]
	a.thumbOrder[0] = nil
	a.thumbOrder = a.thumbOrder[1:]
	if old != p {
		old.img.Set(nil)
		old.failed.Set(false)
		old.state = thumbIdle
	}
}

// view builds the window: the rail that chooses the view, and beside it
// the folders view, the search, one image alone, or the config.
func (a *app) view() {
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.rail()
		ui.Divider()
		ui.DynamicOn(a.modeSig.Get, func(m viewMode) {
			switch m {
			case viewSearch:
				a.searchView()
			case viewSingle:
				a.singleView()
			case viewConfig:
				a.configView()
			default:
				a.foldersSplit()
			}
		})
	})
}

// foldersSplit shows the folder tree beside the selected folder's items.
func (a *app) foldersSplit() {
	ui.Split(a.sidebarSig, func() { a.sidebar() }, func() { a.folders() }).Reset(250).
		Style(s.Width(s.Fill), s.Height(s.Fill))
}

// rail is the narrow bar of icons that chooses what the window shows.
func (a *app) rail() {
	ui.Column().Style(s.Width(railWidth), s.Height(s.Fill), s.Padding(8, 0), s.Gap(6), s.Align(s.Center), s.Background(s.Palette.Background)).Children(func() {
		a.railButton("Folders", "Show folders and their images", treeIcon, viewFolders, a.showFolders)
		a.railButton("Search", "Search the folder's images", searchIcon, viewSearch, a.showSearch)
		a.railButton("Single image", "Show one image at a time", eyeIcon, viewSingle, a.showSingle)
		a.railButton("Config", "Edit the config", configIcon, viewConfig, a.showConfig)
	})
}

// railButton is one icon of the rail, drawn as chosen when its view is the
// one showing. A button of the rail has no face of its own, so that the
// rail is its icons and the view showing; it takes the theme's face only
// under the pointer.
func (a *app) railButton(label, tooltip string, icon *ui.SVG, mode viewMode, onClick func()) {
	btn := ui.ButtonBase().Label(label).Tooltip(tooltip).
		Style(s.Width(32), s.Height(32), s.Radius(themeRadius()),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
			s.Pressed(s.Background(s.Palette.SurfacePressed)),
			s.Dynamic(func() s.Attr {
				if a.modeSig.Get() == mode {
					return s.Attr{}
				}
				return s.TextColor(s.Palette.TextMuted)
			})).
		Selected(func() bool { return a.modeSig.Get() == mode }).
		OnClick(onClick)
	btn.Children(func() {
		ui.Icon(icon).Style(s.Width(18), s.Height(18))
	})
}

// themeRadius is the theme's radius for the built-in controls, read once.
func themeRadius() float32 {
	return ui.Untrack(func() float32 { return ui.Current().Theme().Radius })
}

// themeSpace is n units of the theme's spacing, read once.
func themeSpace(n float32) float32 {
	return ui.Untrack(func() float32 { return ui.Current().Theme().Space(n) })
}

// rootName is the name a directory shows by: its last element, or itself
// at a root such as "/".
func rootName(path string) string {
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) || name == "" {
		return path
	}
	return name
}

// byteSize formats a size in bytes, as 12.4 MB.
func byteSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(1024), 0
	for n >= div*1024 && exp < 3 {
		div *= 1024
		exp++
	}
	v := float64(n) / float64(div)
	if v >= 100 {
		return fmt.Sprintf("%.0f %cB", v, "KMGT"[exp])
	}
	return fmt.Sprintf("%.1f %cB", v, "KMGT"[exp])
}

// defaultRoot starts at a folder given on the command line, else the
// user's home.
func defaultRoot() string {
	if len(os.Args) > 1 {
		if abs, err := filepath.Abs(os.Args[1]); err == nil {
			if st, err := os.Stat(abs); err == nil && st.IsDir() {
				return abs
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// cleanRequested reports whether the command line asks to clean the
// configured backend's index, as --clean does, rather than open the window.
func cleanRequested(args []string) bool {
	for _, arg := range args {
		if arg == "--clean" || arg == "-clean" {
			return true
		}
	}
	return false
}

// cleanIndex cleans the backend the config at path chooses, reporting each
// dir it cleans as it goes.
func cleanIndex(path string, report func(searcher.CleanResult)) error {
	a := newApp("")
	a.loadSettings(path)
	return a.searcher.Clean(report)
}

// writeCleanResult writes one dir's report as its path and how many images
// were removed, highlighting the number when the output can show it.
func writeCleanResult(w io.Writer, result searcher.CleanResult, highlight bool) {
	count := fmt.Sprintf("%d", result.Removed)
	if highlight {
		count = "\x1b[1m" + count + "\x1b[0m"
	}
	fmt.Fprintf(w, "%s %s\n", result.Path, count)
}

// stdoutIsTerminal reports whether the clean report goes to a terminal,
// where the removed count can be highlighted.
func stdoutIsTerminal() bool {
	info, err := os.Stdout.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func main() {
	if cleanRequested(os.Args[1:]) {
		highlight := stdoutIsTerminal()
		err := cleanIndex(configPath(), func(result searcher.CleanResult) {
			writeCleanResult(os.Stdout, result, highlight)
		})
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	a := newApp(defaultRoot())
	a.loadSettings(configPath())
	service, serviceURL := embedding.StartServiceWithURL(a.embed.Config())
	if serviceURL != "" {
		a.embed.SetURL(serviceURL)
	}
	if service != nil {
		a.embedStatus = service.Status
		service.SetOnChange(func() { a.post(a.touchSearch) })
		defer service.Stop()
	}
	mygo.App.WhenReady(func() {
		if service != nil {
			mygo.App.OnQuit(service.Stop)
		}
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "glry",
			Width:     1040,
			Height:    700,
			MinWidth:  640,
			MinHeight: 420,
			// Opens where the user left it last time.
			StateKey: "main",
			// The window shows the interface MyGo draws, not a web page.
			Content: ui.View(a.view),
		})
		a.start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
