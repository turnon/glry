package main

import (
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/turnon/glry/searcher"
)

// searchPageSize is how many images a search page holds; the grid asks
// for the next page as it nears the end of the results it has.
const searchPageSize = searcher.PageSize

// defaultSQLitePath is ~/.glry/db.sqlite.
func defaultSQLitePath() string {
	return filepath.Join(glryDir(), "db.sqlite")
}

// searchResult is one image the search service found, with its score.
type searchResult struct {
	photo *photo
	score float64
}

// searchKey is what the results area makes anew for: the state it shows,
// the size of the cells, and whether the results group by directory.
type searchKey struct {
	status searchStatus
	cells  int
	group  bool
	title  string
	detail string
}

// searchStatus is what the search view shows below its header.
type searchStatus uint8

const (
	searchIdle searchStatus = iota
	searching
	searchFailed
	searchEmpty
	searchFound
)

// showSearch opens the search view, keeping what the last search found.
func (a *app) showSearch() {
	if a.mode == viewSearch {
		return
	}
	a.setMode(viewSearch)
	a.clearSingle()
}

// searchByImage opens the search view with path as the query, so that Submit
// searches the images by the local image's embedding. The image context
// menus use it.
func (a *app) searchByImage(path string) {
	a.setSearchQuery(path)
	a.showSearch()
}

// setSearchQuery fills the query with s, in its field too.
func (a *app) setSearchQuery(s string) {
	a.searchQuery = s
	if a.querySig != nil {
		a.querySig.Set(s)
	}
}

// setSearchScope fills the scope with s, in its field too.
func (a *app) setSearchScope(s string) {
	a.searchScope = s
	if a.scopeSig != nil {
		a.scopeSig.Set(s)
	}
}

// searchPhotoMenuItem adds the item that searches by path's embedding to an
// image's context menu.
func (a *app) searchPhotoMenuItem(m *ui.Menu, path string) {
	m.Item("Search").OnClick(func() { a.searchByImage(path) })
}

// searchView searches the folder tree's images and shows the results as a
// grid that loads more as it nears its end.
func (a *app) searchView() {
	// The inputs live in signals the fields edit; the app reads their
	// values in its plain fields.
	a.querySig = ui.NewSignal(a.searchQuery)
	a.scopeSig = ui.NewSignal(a.searchScope)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		a.searchHeader()
		ui.Divider()
		a.searchResultsArea()
	})
	ui.Overlay(func() {
		ui.Show(func() bool {
			notice, _, _ := a.searchNotice()
			return notice != ""
		}, func() {
			ui.Badge(func() string {
				notice, _, _ := a.searchNotice()
				return notice
			}).Style(s.Position(s.Absolute), s.Bottom(0), s.Right(0),
				s.Padding(3, 8), s.Radius(8, 0, 0, 0),
				s.Background(s.Palette.Surface),
				s.TextColor(func() s.Color {
					_, _, failed := a.searchNotice()
					if failed {
						return s.Palette.Danger
					}
					return s.Palette.TextMuted
				})).
				Tooltip(func() string {
					_, tooltip, _ := a.searchNotice()
					return tooltip
				})
		})
	})
}

// searchNotice says what the search view tells in its corner: how far an
// index or a removal got, and how many results show.
func (a *app) searchNotice() (notice, tooltip string, failed bool) {
	a.indexRev.Get()
	a.removeRev.Get()
	a.searchRev.Get()
	showResults := a.searchResults != nil && !a.searchLoading && a.searchErr == ""
	notice, tooltip, failed = a.removeNotice()
	if notice == "" {
		notice, tooltip, failed = a.indexNotice()
	}
	if showResults {
		showing := fmt.Sprintf("Showing %d/%d", len(a.searchResults), a.searchTotal)
		if notice == "" {
			notice, tooltip = showing, "Images shown and found"
		} else {
			notice += ". " + showing
		}
	}
	return notice, tooltip, failed
}

// searchHeader holds the search view's query, scope and the button that runs
// the search. Enter in either input submits it too.
func (a *app) searchHeader() {
	submit := func() {
		a.setSearchQuery(a.querySig.Peek())
		a.setSearchScope(a.scopeSig.Peek())
		a.searchPage = 1
		a.runSearch()
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(14, 24), s.Gap(10), s.Align(s.Center), s.Wrap(true)).Children(func() {
		a.queryField(submit)
		a.scopeField(submit)
		a.groupSwitch()
		ui.PrimaryButton("Submit").Tooltip("Run the search").OnClick(submit)
	})
}

// queryField is the query input. While the input is empty, it shows a
// picture icon in place of the clear icon, which picks a local image to
// search by and fills the query with its path.
func (a *app) queryField(submit func()) {
	ui.Box().Style(s.Grow(1), s.MaxWidth(480)).Children(func() {
		ui.SearchField(a.querySig).
			Placeholder("Words to look for").OnSubmit(submit).
			OnChange(func() { a.searchQuery = a.querySig.Peek() }).
			Style(s.Width(s.Fill), s.PaddingEnd(themeSpace(4))).
			Label("Query")
		ui.Show(func() bool { return a.querySig.Get() == "" }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(6), s.Align(s.Center)).Children(func() {
				pick := ui.ButtonBase().Style(s.Width(themeSpace(4)), s.Height(themeSpace(4)), s.Radius(themeSpace(2))).
					Label("Search by image").Tooltip("Search by a local image").
					OnClick(func() { a.pickSearchImage() })
				pick.Children(func() {
					ui.Icon(pictureIcon).Style(s.Width(themeSpace(3)), s.Height(themeSpace(3)), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}

// pickSearchImage asks for a local image and fills the query with its path,
// which the sqlite way embeds as the query vector when the search runs.
func (a *app) pickSearchImage() {
	pick := a.pickImage
	if pick == nil {
		return
	}
	paths, err := pick(a.win)
	if err != nil {
		a.searchErr = err.Error()
		a.touchSearch()
		return
	}
	if len(paths) == 0 {
		return
	}
	a.setSearchQuery(paths[0])
}

// groupSwitch is the switch that groups the results by their directory,
// after the scope.
func (a *app) groupSwitch() {
	ui.Switch(a.searchGroupSig, "group by dir").
		Tooltip("Group the results by their directory").
		OnChange(func() {
			a.searchGroup = a.searchGroupSig.Peek()
			a.toggleSearchGroup()
		})
}

// scopeField is the scope input, with a clear icon inside it while it
// holds a folder. The icon is the one SearchField draws, a filled circle
// with a cross cut out of it, so that the two inputs' clear icons match.
// The scope starts empty, which searches every folder.
func (a *app) scopeField(submit func()) {
	ui.Box().Style(s.Width(260)).Children(func() {
		ui.TextInput(a.scopeSig).
			Placeholder("scope").OnSubmit(submit).
			OnChange(func() { a.searchScope = a.scopeSig.Peek() }).
			Style(s.Width(s.Fill), s.PaddingEnd(28)).
			Label("Scope")
		ui.Show(func() bool { return a.scopeSig.Get() != "" }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(6), s.Align(s.Center)).Children(func() {
				clear := ui.ButtonBase().Style(
					s.Width(themeSpace(4)), s.Height(themeSpace(4)), s.Radius(themeSpace(2)),
					s.Background(s.Palette.TextMuted.Alpha(0.5)),
				).Label("Clear scope").Tooltip("Clear the scope").
					OnClick(func() { a.setSearchScope("") })
				clear.Draw(func(p *ui.Painter, r ui.Rect) {
					k := r.W * 0.3
					var x ui.Path
					x.MoveTo(r.X+k, r.Y+k).LineTo(r.X+r.W-k, r.Y+r.H-k)
					x.MoveTo(r.X+r.W-k, r.Y+k).LineTo(r.X+k, r.Y+r.H-k)
					p.StrokePath(&x, 1.5, s.Palette.Background)
				})
			})
		})
	})
}

// searchStatusNow is what the results area shows, following what the
// search loads.
func (a *app) searchStatusNow() searchStatus {
	a.searchRev.Get()
	switch {
	case a.searchLoading:
		return searching
	case a.searchErr != "":
		return searchFailed
	case a.searchResults == nil:
		return searchIdle
	case len(a.searchResults) == 0:
		return searchEmpty
	}
	return searchFound
}

// searchResultsArea shows what the search found: a message for a search on its
// way, one that failed or one that found nothing, and otherwise the images
// as the folders view does, asking for more as the grid nears its end, or
// as rows of one directory grouped when the switch is on.
func (a *app) searchResultsArea() {
	status := ui.NewMemoFunc(func() searchStatus { return a.searchStatusNow() }, nil)
	ui.DynamicOn(func() searchKey {
		k := searchKey{
			status: status.Get(),
			cells:  a.cellSig.Get(),
			group:  a.searchGroupSig.Get(),
		}
		if k.status == searching {
			k.title, k.detail = a.searchingMessage()
		}
		return k
	}, func(k searchKey) {
		switch k.status {
		case searching:
			a.gridMessage(k.title, k.detail, true)
		case searchFailed:
			a.gridMessage("Can't search", a.searchErr, false)
		case searchIdle:
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(searchIcon).Style(s.Width(42), s.Height(42), s.TextColor(s.Palette.TextMuted))
				ui.Text("Search the images by name").Style(s.TextColor(s.Palette.TextMuted))
			})
		case searchEmpty:
			a.gridMessage("No images found", "Try another query or scope.", false)
		default:
			if k.group {
				a.searchGroupsView()
				return
			}
			a.searchGrid()
		}
	})
}

// searchingMessage says what the results area shows while a search runs: the
// embedding service's start or model download progress when glry started a
// local service that is not ready yet, else that it is searching.
func (a *app) searchingMessage() (title, detail string) {
	if a.embedStatus != nil {
		st := a.embedStatus()
		if st.Starting {
			if st.Service == "mbdx" {
				if st.Progress != "" {
					return "Downloading the embedding model…", st.Progress
				}
				return "Preparing the embedding model…", "Starting mbdx…"
			}
			return "Starting the embedding service…", st.Progress
		}
	}
	return "Searching…", ""
}

// searchGrid shows the results as a grid.
func (a *app) searchGrid() {
	gen := a.searchGen
	m := a.searchGridModel()
	a.searchPick.built = a.searchPick.built[:0]
	items := func() []searchResult {
		a.searchRev.Get()
		return a.searchResults
	}
	grid := ui.GridView(items, searchResultKey, func(result searchResult, r ui.ListRow) {
		a.searchResultCell(gen, m, result, 0, 0)
	}).CellSize(a.cellWidth, a.cellHeight).
		Label("Results").
		Style(s.Grow(1), s.Padding(12))
	grid.TrackScroll(a.searchScroll)
	grid.OnPointer(func(ev ui.PointerEvent) {
		a.gridPointer(m, -1, ev)
	})
	a.searchGridEl = grid
	grid.DrawOver(func(p *ui.Painter, r ui.Rect) { a.paintGridDrag(p, r, &a.searchPick) })
	// The place the grid shows and its size are read as a frame lays it
	// out; a page reads them on the frame after it arrives.
	ui.Watch(func() [2]float32 {
		return [2]float32{a.searchScroll.Y(), a.searchScroll.MaxY()}
	}, func(cur, prev [2]float32) {
		a.maybeLoadMoreGrid()
	})
	// The frame after a page arrives reads how it filled the grid: the
	// place the grid shows is written as the frame it laid out presents.
	look := func() {
		ui.Current().After(16*time.Millisecond, func() { a.maybeLoadMoreGrid() })
	}
	ui.Watch(func() int { return a.searchRev.Get() }, func(n, _ int) { look() })
	ui.Watch(func() float32 { return grid.Size().Get().Height }, func(h, _ float32) {
		if h > 0 {
			look()
		}
	})
}

// searchResultKey is a result's identity in the grid.
func searchResultKey(result searchResult) string {
	if result.photo == nil {
		return ""
	}
	return result.photo.path
}

// maybeLoadMoreGrid asks for the next page once the user scrolls the
// results near their end, or once the page shown does not fill the grid at
// all, so that the results flow on as they go down.
func (a *app) maybeLoadMoreGrid() {
	if a.searchLoading || a.searchingMore || a.searchedNoMore {
		return
	}
	if a.searchGridEl.Valid() && a.searchGridEl.Bounds().H <= 0 {
		return // the grid has yet to be laid out: its size tells when
	}
	if len(a.searchResults) == 0 {
		return
	}
	if len(a.searchResults) >= a.searchTotal {
		a.searchedNoMore = true
		return
	}
	y := a.searchScroll.Y()
	scrolled := y != a.searchAtY
	a.searchAtY = y
	if maxY := a.searchScroll.MaxY(); maxY > 0 {
		// The grid scrolls: load only as the user nears its end.
		if !scrolled || y < maxY-a.cellHeight {
			return
		}
	}
	a.loadMoreSearch()
}

// searchGridModel is the search results' grid as choosing items needs it.
func (a *app) searchGridModel() gridModel {
	return gridModel{
		pick:      &a.searchPick,
		chosen:    func() int { return a.searchChosen },
		setChosen: func(i int) { a.searchChosen = i },
		count:     func() int { return len(a.searchResults) },
		key: func(i int) string {
			if i >= 0 && i < len(a.searchResults) && a.searchResults[i].photo != nil {
				return a.searchResults[i].photo.path
			}
			return ""
		},
		indexOf: func(key string) int {
			for i, result := range a.searchResults {
				if result.photo != nil && result.photo.path == key {
					return i
				}
			}
			return -1
		},
		open: func(i int) {
			if i >= 0 && i < len(a.searchResults) && a.searchResults[i].photo != nil {
				a.openSearchPhotos(a.searchResults[i].photo.path)
			}
		},
		grid: func() ui.Element { return a.searchGridEl.Element },
	}
}

// searchResultCell shows result as the cell at slot, sized to width and
// height when the grouped rows give them, else filling its grid cell.
func (a *app) searchResultCell(gen uint64, m gridModel, result searchResult, width, height float32) {
	p := result.photo
	if p == nil {
		return
	}
	_, _, iconSize, showName := a.cellMetrics()
	showMeta := a.cellHeight >= 64 && a.cellWidth >= 60
	var cell ui.Element
	look := a.gridCellLook(m, p.path)
	if width > 0 && height > 0 {
		// A grouped row sizes its cells itself, and keeps them.
		cell = ui.Column().Style(append([]s.Attr{s.Width(width), s.Height(height), s.Shrink(0)}, look...)...)
	} else {
		cell = ui.Column().Style(append([]s.Attr{s.Width(s.Fill), s.Height(s.Fill)}, look...)...)
	}
	a.bindGridCell(m, cell, p.path)
	cell.Children(func() {
		ui.Show(func() bool { return p.img.Get() != nil }, func() {
			ui.Image(p.img).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))
		}, func() {
			a.requestThumb(func() bool { return gen == a.searchGen }, p)
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Show(func() bool { return p.failed.Get() && showName }, func() {
					ui.Text("Can't open").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}, func() {
					ui.Icon(pictureIcon).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
		if showMeta {
			ui.Textf("%.3f", result.score).
				Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.TextAlign(s.Center))
		}
		if showName {
			ui.Text(p.name).Style(s.FontSize(12), s.SingleLine(true),
				s.TextAlign(s.Center), s.Width(s.Fill)).Tooltip(p.path)
		}
	})
	cell.ContextMenu(func(menu *ui.Menu) {
		menu.Item("Open").OnClick(func() { a.openSearchPhotos(p.path) })
		a.searchPhotoMenuItem(menu, p.path)
	})
}

// openSearchPhotos opens path, or the results chosen with it, in the
// single image view. Several chosen results each get a history tag, and
// the view steps through them alone; one opens and steps through all the
// results, as choosing it with Enter does.
func (a *app) openSearchPhotos(path string) {
	if a.searchPick.selection.Has(path) {
		photos := make([]*photo, 0, a.searchPick.selection.Len())
		at := -1
		for _, result := range a.searchResults {
			p := result.photo
			if p == nil || !a.searchPick.selection.Has(p.path) {
				continue
			}
			if p.path == path {
				at = len(photos)
			}
			photos = append(photos, p)
		}
		if len(photos) > 1 && at >= 0 {
			clicked := -1
			for _, p := range photos {
				tag := a.ensureTag(p)
				if p.path == path {
					clicked = tag
				}
			}
			if clicked >= 0 {
				a.setTag(clicked)
			}
			a.clearSingle()
			a.setSingleIn(photos, at)
			return
		}
	}
	a.searchChosen = -1
	for i, result := range a.searchResults {
		if result.photo != nil && result.photo.path == path {
			a.searchChosen = i
			break
		}
	}
	a.openSearchResult()
}

// openSearchResult shows the chosen result alone, stepping through the
// results with the arrows: the folders view keeps the folder it shows.
func (a *app) openSearchResult() {
	i := a.searchChosen
	if i < 0 || i >= len(a.searchResults) {
		return
	}
	p := a.searchResults[i].photo
	if p == nil {
		return
	}
	// The view steps through the results, not the folder's images, so
	// that opening one here leaves the folders view as it was.
	photos := make([]*photo, 0, len(a.searchResults))
	at := -1
	for _, result := range a.searchResults {
		if result.photo == nil {
			continue
		}
		if result.photo == p {
			at = len(photos)
		}
		photos = append(photos, result.photo)
	}
	if at < 0 {
		return
	}
	// A tag the view opened before shows the photo again, as choosing it
	// from the folders view does.
	a.clearSingle()
	tag := -1
	for j := len(a.history) - 1; j >= 0; j-- {
		if a.history[j] == p.path {
			tag = j
			break
		}
	}
	if tag >= 0 {
		a.setTag(tag)
	} else {
		a.addTag(p)
	}
	a.setSingleIn(photos, at)
}

// asSearchResults is what the backend found as the view shows it: each
// result with a photo to load its thumbnail into.
func asSearchResults(results []searcher.Result) []searchResult {
	found := make([]searchResult, 0, len(results))
	for _, result := range results {
		found = append(found, searchResult{
			photo: newPhoto(result.Path, filepath.Base(result.Path), result.Size),
			score: result.Score,
		})
	}
	return found
}

// setSearcher chooses the backend the search asks, from the configured way.
func (a *app) setSearcher(way searchWay) {
	a.searchScoreAsc = way == searchWaySQLite || way == searchWayPostgresql
	switch way {
	case searchWaySQLite:
		a.searcher = searcher.SQLite{
			Path:        a.sqlitePath,
			Dimensions:  a.embed.Dimensions(),
			EmbedQuery:  a.embed.Query,
			EmbedImages: a.embed.Images,
			OnError:     a.indexFailed,
		}
	case searchWayPostgresql:
		a.searcher = searcher.Postgres{
			DSN:         a.pgDSN,
			Dimensions:  a.embed.Dimensions(),
			EmbedQuery:  a.embed.Query,
			EmbedImages: a.embed.Images,
			OnError:     a.indexFailed,
		}
	default:
		a.searcher = searcher.Gmbd{URL: a.gmbdURL}
	}
}

// runSearch asks the chosen backend for the images matching the query
// within the scope, from the page a.searchPage gives, on a goroutine,
// replacing the results shown when it answers.
func (a *app) runSearch() {
	query := strings.TrimSpace(a.searchQuery)
	a.searchScroll.ScrollTo(0, 0)
	if query == "" {
		a.searchGen++ // an answer on its way no longer matters
		a.searchLoading = false
		a.searchingMore = false
		a.searchedNoMore = false
		a.searchErr = "Type what to look for first."
		a.searchResults = nil
		a.searchTotal = 0
		a.searchPage = 0
		a.searchChosen = -1
		a.searchPick = newGridPick()
		a.resetSearchGroups()
		a.touchSearch()
		return
	}
	scope := strings.TrimSpace(a.searchScope)
	page := max(a.searchPage, 1)
	a.searchGen++
	gen := a.searchGen
	a.searchErr = ""
	a.searchLoading = true
	a.searchingMore = false
	a.searchedNoMore = false
	a.searchResults = nil
	a.searchTotal = 0
	a.searchPage = page
	a.searchChosen = -1
	a.searchPick = newGridPick()
	a.resetSearchGroups()
	a.touchSearch()
	a.async(func() {
		results, total, err := a.searcher.Search(query, scope, page)
		a.post(func() {
			if gen != a.searchGen {
				return // another search ran meanwhile
			}
			a.searchLoading = false
			if err != nil {
				a.searchErr = err.Error()
				a.touchSearch()
				return
			}
			a.searchResults = asSearchResults(results)
			a.searchTotal = total
			a.searchedNoMore = len(results) == 0 || len(results) >= total
			if a.searchGroup {
				a.rebuildSearchGroups()
			}
			a.touchSearch()
			if a.searchGroup && a.groupsNeedMore(a.groupFit) {
				a.loadMoreSearch()
			}
		})
	})
}

// loadMoreSearch asks for the page after the results shown and adds it when
// it answers, so that the grid holds everything the search found.
func (a *app) loadMoreSearch() {
	query := strings.TrimSpace(a.searchQuery)
	if query == "" || a.searchLoading || a.searchingMore || a.searchedNoMore {
		return
	}
	if len(a.searchResults) >= a.searchTotal {
		a.searchedNoMore = true
		return
	}
	scope := strings.TrimSpace(a.searchScope)
	page := a.searchPage + 1
	gen := a.searchGen
	a.searchingMore = true
	a.async(func() {
		results, total, err := a.searcher.Search(query, scope, page)
		a.post(func() {
			if gen != a.searchGen {
				return // another search ran meanwhile
			}
			a.searchingMore = false
			if err != nil {
				log.Printf("loading more search results: %v", err)
				a.searchedNoMore = true
				return
			}
			a.searchPage = page
			if total > 0 {
				a.searchTotal = total
			}
			before := len(a.searchResults)
			a.searchResults = append(a.searchResults, asSearchResults(results)...)
			if a.searchGroup {
				a.rebuildSearchGroups()
			}
			if len(results) == 0 || len(a.searchResults) == before || len(a.searchResults) >= a.searchTotal {
				a.searchedNoMore = true
			}
			a.touchSearch()
			if a.searchGroup && a.groupsNeedMore(a.groupFit) {
				a.loadMoreSearch()
			}
		})
	})
}
