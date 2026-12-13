package main

import (
	"fmt"
	"path/filepath"
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// searchGroupPad is the room the grouped results leave around their rows.
const searchGroupPad = 12

// The grouped rows leave room for their scroll bar below the images: its
// track, and a gap clear of the images.
const (
	searchGroupBarWidth = 8
	searchGroupBarGap   = 12
)

// searchDirRow is a directory's row in the grouped search: where it
// scrolls sideways, how many batches of images it shows, and the offset
// it last considered for loading the next batch.
type searchDirRow struct {
	scroll     *ui.ScrollState
	batches    int
	batchesSig *ui.Signal[int]
	atX        float32
}

func newSearchDirRow() *searchDirRow {
	return &searchDirRow{scroll: ui.NewScrollState(), batches: 1, batchesSig: ui.NewSignal(1)}
}

func (r *searchDirRow) setBatches(n int) {
	r.batches = n
	r.batchesSig.Set(n)
}

// searchGroup is one directory's images among the search results, most
// matched first. start is where its images begin in the flat order the
// grouped grid chooses them in.
type searchGroup struct {
	dir     string
	abs     string
	results []int
	score   float64
	start   int
	row     *searchDirRow
}

// searchGroupFit is how many images fit across a row, from the width the
// window's content has.
func (a *app) searchGroupFit(windowWidth float32) int {
	w := windowWidth - railWidth - 1 - 2*searchGroupPad
	if w <= 0 || a.cellWidth <= 0 {
		return 0
	}
	gap := themeSpace(2)
	return max(1, int((w+gap)/(a.cellWidth+gap)))
}

// searchGroupLabel names a directory in the grouped results: its path
// under the root, or its absolute path when it lies elsewhere.
func (a *app) searchGroupLabel(dir string) string {
	if underRoot(a.root, dir) {
		if rel, err := filepath.Rel(a.root, dir); err == nil {
			if rel == "." {
				return rootName(a.root)
			}
			return filepath.Join(rootName(a.root), rel)
		}
	}
	return dir
}

// resetSearchGroups forgets the grouped results, for a search that starts
// again.
func (a *app) resetSearchGroups() {
	a.searchGroups = nil
	a.searchGroupFlat = nil
	a.searchGroupChosen = -1
	a.searchGroupRows = map[string]*searchDirRow{}
}

// toggleSearchGroup switches the results between the grid and the rows
// grouped by directory, keeping the images chosen.
func (a *app) toggleSearchGroup() {
	a.resetSearchGroups()
	a.searchPick = newGridPick()
	if a.searchGroup {
		a.rebuildSearchGroups()
	}
	a.touchSearch()
}

// rebuildSearchGroups groups the results loaded so far by their
// directory: each group's images most matched first, and the groups by
// the score of their first image, ties by absolute directory path. It
// keeps each directory's row, so its sideways place survives a page.
func (a *app) rebuildSearchGroups() {
	chosen := ""
	if i := a.searchGroupChosen; i >= 0 && i < len(a.searchGroupFlat) {
		if result, ok := a.searchGroupResult(i); ok && result.photo != nil {
			chosen = result.photo.path
		}
	}
	// Each directory keeps the group it had, so that the row showing it, and
	// the place the row scrolls, last as the results load.
	was := make(map[string]*searchGroup, len(a.searchGroups))
	for _, g := range a.searchGroups {
		was[g.dir] = g
	}
	byDir := make(map[string]*searchGroup, len(a.searchResults))
	groups := make([]*searchGroup, 0, len(a.searchResults))
	for i, result := range a.searchResults {
		if result.photo == nil {
			continue
		}
		dir := filepath.Dir(result.photo.path)
		g := byDir[dir]
		if g == nil {
			g = was[dir]
			if g == nil {
				g = &searchGroup{dir: dir, abs: absSearchDir(dir)}
			}
			g.results = nil
			byDir[dir] = g
			groups = append(groups, g)
		}
		g.results = append(g.results, i)
	}
	for _, g := range groups {
		sort.SliceStable(g.results, func(i, j int) bool {
			return a.searchResultBefore(a.searchResults[g.results[i]], a.searchResults[g.results[j]])
		})
		g.score = a.searchResults[g.results[0]].score
		row := a.searchGroupRows[g.dir]
		if row == nil {
			row = newSearchDirRow()
			a.searchGroupRows[g.dir] = row
		}
		g.row = row
	}
	sort.SliceStable(groups, func(i, j int) bool {
		x, y := groups[i], groups[j]
		if x.score != y.score {
			if a.searchScoreAsc {
				return x.score < y.score
			}
			return x.score > y.score
		}
		return x.abs < y.abs
	})
	// Forget the rows of directories the results no longer hold.
	for dir := range a.searchGroupRows {
		if byDir[dir] == nil {
			delete(a.searchGroupRows, dir)
		}
	}
	a.searchGroups = a.searchGroups[:0]
	a.searchGroupFlat = a.searchGroupFlat[:0]
	for _, g := range groups {
		g.start = len(a.searchGroupFlat)
		a.searchGroups = append(a.searchGroups, g)
		for _, i := range g.results {
			a.searchGroupFlat = append(a.searchGroupFlat, i)
		}
	}
	a.searchGroupChosen = -1
	if chosen != "" {
		for i := range a.searchGroupFlat {
			result, ok := a.searchGroupResult(i)
			if ok && result.photo != nil && result.photo.path == chosen {
				a.searchGroupChosen = i
				break
			}
		}
	}
}

// searchResultBefore reports whether x ranks before y: the higher score
// first, or the lower one for a nearest-first search, ties by path.
func (a *app) searchResultBefore(x, y searchResult) bool {
	if x.score != y.score {
		if a.searchScoreAsc {
			return x.score < y.score
		}
		return x.score > y.score
	}
	if x.photo == nil || y.photo == nil {
		return y.photo == nil && x.photo != nil
	}
	return x.photo.path < y.photo.path
}

// absSearchDir is the absolute form of a directory, for ordering groups.
func absSearchDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// searchGroupResult returns the result at a place in the grouped order.
func (a *app) searchGroupResult(i int) (searchResult, bool) {
	if i < 0 || i >= len(a.searchGroupFlat) {
		return searchResult{}, false
	}
	j := a.searchGroupFlat[i]
	if j < 0 || j >= len(a.searchResults) {
		return searchResult{}, false
	}
	return a.searchResults[j], true
}

// searchGroupGridModel is the grouped results as choosing images needs
// them, in the order the rows and their images show.
func (a *app) searchGroupGridModel() gridModel {
	return gridModel{
		pick:      &a.searchPick,
		chosen:    func() int { return a.searchGroupChosen },
		setChosen: func(i int) { a.searchGroupChosen = i },
		count:     func() int { return len(a.searchGroupFlat) },
		key: func(i int) string {
			if result, ok := a.searchGroupResult(i); ok && result.photo != nil {
				return result.photo.path
			}
			return ""
		},
		indexOf: func(key string) int {
			for i := range a.searchGroupFlat {
				if result, ok := a.searchGroupResult(i); ok && result.photo != nil && result.photo.path == key {
					return i
				}
			}
			return -1
		},
		open: func(i int) {
			if result, ok := a.searchGroupResult(i); ok && result.photo != nil {
				a.searchGroupChosen = i
				a.openSearchPhotos(result.photo.path)
			}
		},
		grid: func() ui.Element { return a.groupListEl },
	}
}

// searchGroupsView shows the results grouped by directory. A row holds
// one directory's images, most matched first, and scrolls sideways: it
// builds enough images to fill it and one more, and loads the next batch
// as the row scrolls to its end.
func (a *app) searchGroupsView() {
	if len(a.searchResults) == 0 {
		return
	}
	if a.searchGroups == nil {
		a.rebuildSearchGroups()
	}
	size := ui.Current().Size()
	fit := ui.NewMemoFunc(func() int { return a.searchGroupFit(size.Get().Width) }, nil)
	ui.Watch(fit.Get, func(n, prev int) {
		if n <= 0 {
			return
		}
		a.groupFit = n
		if a.groupsNeedMore(n) {
			a.loadMoreSearch()
		}
	})
	groups := func() []*searchGroup {
		a.searchRev.Get()
		return a.searchGroups
	}
	list := ui.List(groups, func(g *searchGroup) string { return g.dir }, func(g *searchGroup, r ui.ListRow) {
		a.searchGroupRow(g, fit)
	}).Label("Directories").
		Style(s.Grow(1), s.Padding(searchGroupPad))
	list.EndReached(func(int) { a.loadMoreSearch() })
	list.DrawOver(func(p *ui.Painter, r ui.Rect) { a.paintGridDrag(p, r, &a.searchPick) })
	a.groupListEl = list.Element
}

// groupsNeedMore asks for another page when a row in view has too few
// images to fill its batch, so that results in directories not loaded yet
// show as they come.
func (a *app) groupsNeedMore(fit int) bool {
	if fit <= 0 || a.searchLoading || a.searchingMore || a.searchedNoMore ||
		len(a.searchResults) >= a.searchTotal {
		return false
	}
	for _, g := range a.searchGroups {
		row := g.row
		if row != nil && row.batches*fit+1 > len(g.results) {
			return true // not enough results yet to fill this row's batch
		}
	}
	return false
}

// showSearchGroupDir jumps from a grouped row's directory to the folders
// view showing it.
func (a *app) showSearchGroupDir(dir string) {
	a.showFolders()
	a.selectDir(dir)
}

// searchGroupRow shows a directory in the grouped results: its name, the
// images loaded for it in a row that scrolls sideways, and the batch the
// row shows so far.
func (a *app) searchGroupRow(g *searchGroup, fit *ui.Memo[int]) {
	row := g.row
	if row == nil {
		return
	}
	gen := a.searchGen
	m := a.searchGroupGridModel()
	gap := themeSpace(2)
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(4), s.Padding(themeSpace(2), 0, 0, 0),
		s.Margin(0, 0, themeSpace(3), 0),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.PaddingX(themeSpace(2))).Children(func() {
			name := a.searchGroupLabel(g.dir)
			ui.Text(name).Style(
				s.FontSize(12), s.SingleLine(true), s.TextColor(s.Palette.TextMuted),
				s.Hover(s.TextColor(s.Palette.Accent)),
			).Tooltip(g.dir).OnClick(func() { a.showSearchGroupDir(g.dir) })
			ui.Text(func() string {
				a.searchRev.Get()
				limit := min(len(g.results), row.batchesSig.Get()*fit.Get()+1)
				return fmt.Sprintf("%d/%d", limit, len(g.results))
			}).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted)).
				Tooltip("Images shown of those loaded for this directory")
		})
		box := ui.Row().Style(
			s.Width(s.Fill), s.Height(a.cellHeight+searchGroupBarWidth+searchGroupBarGap),
			s.Gap(gap), s.Align(s.Stretch), s.Overflow(s.ScrollX),
		).TrackScroll(row.scroll).
			Scrollbars(true).KeepScrollbars(true).
			ScrollbarAxes(true, false).
			ScrollbarStyle(ui.ScrollbarStyle{
				TrackWidth: searchGroupBarWidth,
				ThumbWidth: 4,
				MinLength:  24,
			})
		box.Children(func() {
			visible := ui.NewMemoFunc(func() []searchResult {
				limit := min(len(g.results), row.batchesSig.Get()*fit.Get()+1)
				a.searchRev.Get()
				out := make([]searchResult, 0, limit)
				for _, i := range g.results[:limit] {
					if i >= 0 && i < len(a.searchResults) {
						out = append(out, a.searchResults[i])
					}
				}
				return out
			}, nil)
			ui.For(visible, searchResultKey, func(result searchResult) {
				a.searchResultCell(gen, m, result, a.cellWidth, a.cellHeight)
			})
		})
		ui.Watch(func() [3]float32 {
			return [3]float32{
				row.scroll.X(),
				row.scroll.MaxX(),
				float32(row.batchesSig.Get()),
			}
		}, func(cur, prev [3]float32) {
			if row.scroll.MaxX() <= 0 {
				row.atX = row.scroll.X()
				return
			}
			if row.scroll.X() == row.atX {
				return
			}
			row.atX = row.scroll.X()
			if row.scroll.X() < row.scroll.MaxX()-a.cellWidth/2 {
				return
			}
			shown := min(len(g.results), (row.batches+1)*fit.Peek()+1)
			row.setBatches(row.batches + 1)
			a.touchSearch()
			if shown >= len(g.results) {
				a.loadMoreSearch()
			}
		})
	})
}
