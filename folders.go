package main

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dynKey is what the folders view makes its content anew for: the state
// the folder is in, and the size of its cells.
type dynKey struct {
	status folderStatus
	cells  int
}

func (a *app) sidebar() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		tree := ui.Tree(
			func() []string {
				a.treeRev.Get()
				return []string{a.root}
			},
			func(dir string) string { return dir },
			a.children,
			func(dir string, r ui.TreeRow) { a.treeRow(r, dir) },
		).Select(a.treeSel).
			Expanded(a.treeOpen).
			RowLabel(func(dir string) string { return rootName(dir) }).
			Label("Folders").
			Style(s.Grow(1), s.Padding(6))
		tree.RowWidth(func() float64 { return float64(a.treeRowWidth()) })
		a.treeEl = tree
		// A folder chosen in the tree shows its images and opens, as
		// choosing it in the folders view does.
		ui.Watch(a.treeSel.Get, func(dir, _ string) {
			if dir != "" && dir != a.selected {
				a.selectDir(dir)
			}
		})
		// The folder the folders view chose scrolls into view once the
		// tree built its row.
		ui.Effect(func() {
			a.treeRev.Get()
			_ = a.treeOpen.Len()
			path := a.pendingTreePath
			if path == "" || a.treeEl == nil {
				return
			}
			i := a.treeRowIndex(path)
			if i < 0 {
				return
			}
			a.pendingTreePath = ""
			a.treeEl.ScrollTo(i, 0)
		})
	})
}

func (a *app) treeRow(r ui.TreeRow, dir string) {
	row := r.Element()
	menu := func(m *ui.Menu) {
		a.indexMenuItem(m, dir, true)
		a.removeMenuItem(m, dir, true)
	}
	row.ContextMenu(menu)
	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(folderIcon).Style(
				s.Width(treeIconSize), s.Height(treeIconSize),
				s.TextColor(func() s.Color {
					if a.treeSel.Get() == dir {
						// The chosen row draws on the accent, where only
						// its text shows.
						return s.Palette.AccentText
					}
					return s.Palette.TextMuted
				}),
			)
			ui.Text(rootName(dir)).Style(s.SingleLine(true)).ContextMenu(menu)
		})
	})
}

// treeIconSize is the size of a tree row's folder icon, and treeIconGap
// the room after it.
const (
	treeIconSize float32 = 14
	treeIconGap  float32 = 6
)

// treeRowWidth is the least width of the tree's rows that shows every
// label whole: the tree scrolls sideways only when one does not fit the
// sidebar. The room around a label is that of a row: its padding, its
// indentation and arrow, and the folder icon.
func (a *app) treeRowWidth() float32 {
	a.treeRev.Get()
	_ = a.treeOpen.Len()
	// The tree's indent, arrow, and the row's padding and gap.
	const (
		indent = 16
		arrow  = 16
		pad    = 8
		gap    = 4
	)
	widest := float32(0)
	var walk func(items []string, depth int)
	walk = func(items []string, depth int) {
		for _, item := range items {
			w := 2*pad + arrow + gap + treeIconSize + treeIconGap + float32(depth)*indent
			w += a.treeLabelWidth(rootName(item))
			widest = max(widest, w)
			if a.treeOpen.PeekHas(item) {
				walk(a.dirs[item], depth+1)
			}
		}
	}
	walk([]string{a.root}, 0)
	// A little more than measured, so that rounding never trims a label.
	return widest + 1
}

// treeLabelWidth is how wide name draws in a tree row, measured once.
func (a *app) treeLabelWidth(name string) float32 {
	if w, ok := a.nameWidths[name]; ok {
		return w
	}
	l := ui.ShapeText(name, s.Of(), 0)
	a.nameWidths[name] = l.Width
	return l.Width
}

// folderStatusNow is what the folders view shows, following what the
// folder loads.
func (a *app) folderStatusNow() folderStatus {
	a.foldersRev.Get()
	switch {
	case a.foldersErr != nil:
		return foldersError
	case a.foldersLoading:
		return foldersLoading
	case len(a.items) == 0:
		return foldersEmpty
	}
	return foldersGrid
}

func (a *app) folders() {
	status := ui.NewMemoFunc(func() folderStatus { return a.folderStatusNow() }, nil)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(func() dynKey {
			return dynKey{status: status.Get(), cells: a.cellSig.Get()}
		}, func(k dynKey) {
			switch k.status {
			case foldersError:
				a.gridMessage("Can't read this folder", a.foldersErr.Error(), false)
			case foldersLoading:
				a.gridMessage("Loading images…", "", true)
			case foldersEmpty:
				a.gridMessage("This folder is empty", "Choose another folder in the sidebar.", false)
			default:
				a.foldersGrid()
			}
		})
	})
	ui.Overlay(func() {
		ui.Show(func() bool {
			a.foldersRev.Get()
			return !a.foldersLoading && a.foldersErr == nil && a.selected != "" && len(a.items) > 0
		}, func() {
			ui.Badge(func() string { return a.imagesTag() }).
				Style(s.Position(s.Absolute), s.Bottom(0), s.Right(0),
					s.Padding(3, 8), s.Radius(8, 0, 0, 0),
					s.Background(s.Palette.Surface), s.TextColor(s.Palette.TextMuted)).
				Tooltip("Images and their total size")
		})
	})
}

// foldersGrid shows the selected folder's items.
func (a *app) foldersGrid() {
	m := a.folderGrid()
	a.folderPick.built = a.folderPick.built[:0]
	items := func() []folderItem {
		a.foldersRev.Get()
		return a.items
	}
	grid := ui.GridView(items, folderItemKey, func(item folderItem, r ui.ListRow) {
		a.itemCell(m, item)
	}).CellSize(a.cellWidth, a.cellHeight).
		Label("Images").
		Style(s.Grow(1), s.Padding(12))
	grid.OnPointer(func(ev ui.PointerEvent) {
		a.gridPointer(m, -1, ev)
	})
	a.gridEl = grid
	grid.DrawOver(func(p *ui.Painter, r ui.Rect) { a.paintGridDrag(p, r, &a.folderPick) })
	// The item a photo brought to the view scrolls into sight once the
	// grid laid its columns out: a scroll asked for as it is made lands
	// nowhere, as neither the rows nor the columns are known yet.
	ui.Effect(func() {
		w := grid.Size().Get().Width
		if w <= 0 || a.revealChosen < 0 {
			return
		}
		i := a.revealChosen
		a.revealChosen = -1
		grid.ScrollTo(i, 0)
	})
}

// folderItemKey is a folder item's identity in the grid.
func folderItemKey(item folderItem) string { return item.path }

// imagesTag says how many images the folder shows and how large they are.
func (a *app) imagesTag() string {
	a.foldersRev.Get()
	var total int64
	for _, p := range a.photos {
		total += p.size
	}
	return fmt.Sprintf("%s, %s", imageCount(len(a.photos)), byteSize(total))
}

func (a *app) gridMessage(title, detail string, loading bool) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
		if loading {
			ui.Spinner()
		} else {
			ui.Icon(pictureIcon).Style(s.Width(42), s.Height(42), s.TextColor(s.Palette.TextMuted))
		}
		ui.Text(title).Style(s.TextColor(s.Palette.TextMuted))
		if detail != "" {
			ui.Text(detail).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}
	})
}

// folderGrid is the folders view's grid as choosing items needs it.
func (a *app) folderGrid() gridModel {
	return gridModel{
		pick:      &a.folderPick,
		chosen:    func() int { return a.chosen },
		setChosen: func(i int) { a.chosen = i },
		count:     func() int { return len(a.items) },
		key: func(i int) string {
			if i >= 0 && i < len(a.items) {
				return a.items[i].path
			}
			return ""
		},
		indexOf: func(key string) int {
			for i, item := range a.items {
				if item.path == key {
					return i
				}
			}
			return -1
		},
		open: func(i int) {
			a.chosen = i
			a.activateItem()
		},
		grid: func() ui.Element { return a.gridEl.Element },
	}
}

func (a *app) itemCell(m gridModel, item folderItem) {
	if item.dir {
		a.folderCell(m, item.path, item.name)
		return
	}
	if item.photo != nil {
		a.photoCell(m, item.photo)
	}
}

// gridCellLook is the look of a grid cell apart from its size: the room
// it leaves, the fill of the pointer over it, and the accent of the
// chosen items, which a binding follows one key at a time.
func (a *app) gridCellLook(m gridModel, path string) []s.Attr {
	pad, gap, _, _ := a.cellMetrics()
	return []s.Attr{
		s.Padding(pad), s.Gap(gap),
		s.Radius(themeRadius()), s.BorderWidth(2), s.BorderColor(s.Transparent),
		s.Hover(s.Background(s.Palette.SurfacePressed)),
		s.Dynamic(func() s.Attr {
			if m.pick.selection.Has(path) {
				return s.Of(s.Background(s.Palette.Accent.Alpha(0.2)), s.BorderColor(s.Palette.Accent))
			}
			return s.Attr{}
		}),
	}
}

// cellMetrics adapts a cell's padding and icon to its configured size.
func (a *app) cellMetrics() (pad, gap, iconSize float32, showName bool) {
	pad, gap, iconSize = 8, 6, 32
	if compact := a.cellWidth < 90 || a.cellHeight < 90; compact {
		side := min(a.cellWidth, a.cellHeight)
		pad = max(1, min(6, side/12))
		gap = max(1, min(4, side/16))
		iconSize = max(8, min(32, side*0.55))
	}
	showName = a.cellHeight >= 34 && a.cellWidth >= 44
	return
}

func (a *app) folderCell(m gridModel, path, name string) {
	_, _, iconSize, showName := a.cellMetrics()
	cell := ui.Column().Style(append([]s.Attr{s.Width(s.Fill), s.Height(s.Fill)}, a.gridCellLook(m, path)...)...)
	a.bindGridCell(m, cell, path)
	cell.Children(func() {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(folderIcon).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(s.Palette.Accent))
		})
		if showName {
			ui.Text(name).Style(s.FontSize(12), s.SingleLine(true), s.TextAlign(s.Center), s.Width(s.Fill)).Tooltip(name)
		}
	})
	cell.ContextMenu(func(menu *ui.Menu) {
		a.indexGridMenuItem(menu, path, true)
		a.removeGridMenuItem(menu, path, true)
	})
}

func (a *app) photoCell(m gridModel, p *photo) {
	if p == nil {
		return
	}
	gen := a.foldersGen
	_, _, iconSize, showName := a.cellMetrics()
	showMeta := a.cellHeight >= 64 && a.cellWidth >= 60
	cell := ui.Column().Style(append([]s.Attr{s.Width(s.Fill), s.Height(s.Fill)}, a.gridCellLook(m, p.path)...)...)
	a.bindGridCell(m, cell, p.path)
	cell.Children(func() {
		ui.Show(func() bool { return p.img.Get() != nil }, func() {
			ui.Image(p.img).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))
		}, func() {
			// A guarded job: only the cells the grid builds, which are
			// those in view, ask for their thumbnail, and only once.
			a.requestThumb(func() bool { return gen == a.foldersGen }, p)
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Show(func() bool { return p.failed.Get() && showName }, func() {
					ui.Text("Can't open").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}, func() {
					ui.Icon(pictureIcon).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
		if showMeta {
			ui.Column().Style(s.Gap(1), s.Width(s.Fill)).Children(func() {
				ui.Text(func() string { return photoDimensions(p) }).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.TextAlign(s.Center))
				ui.Text(byteSize(p.size)).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.TextAlign(s.Center))
			})
		}
		if showName {
			ui.Text(p.name).Style(s.FontSize(12), s.SingleLine(true), s.TextAlign(s.Center), s.Width(s.Fill)).Tooltip(p.name)
		}
	})
	cell.ContextMenu(func(menu *ui.Menu) {
		menu.Item("Open").OnClick(func() { a.openPhoto(p.path) })
		a.searchPhotoMenuItem(menu, p.path)
		a.indexGridMenuItem(menu, p.path, false)
		a.removeGridMenuItem(menu, p.path, false)
	})
}

// bindGridCell gives the cell of the item at path the input that chooses
// items, and the place a drag tests.
func (a *app) bindGridCell(m gridModel, cell ui.Element, path string) {
	m.pick.handles[path] = cell
	m.pick.built = append(m.pick.built, path)
	cell.OnPointer(func(ev ui.PointerEvent) {
		a.gridPointer(m, m.indexOf(path), ev)
	})
}

// photoDimensions names a photo's width and height in pixels, as the
// signal its thumbnail's decode updates tells them.
func photoDimensions(p *photo) string {
	dims := p.dims.Get()
	if dims[0] > 0 && dims[1] > 0 {
		return fmt.Sprintf("%d × %d", dims[0], dims[1])
	}
	return "— × —"
}

func imageCount(n int) string {
	if n == 1 {
		return "1 image"
	}
	return fmt.Sprintf("%d images", n)
}

// activateItem opens the chosen folders item: a folder shows its
// contents, an image shows alone in the single image view.
func (a *app) activateItem() {
	if a.chosen < 0 || a.chosen >= len(a.items) {
		return
	}
	item := a.items[a.chosen]
	if item.dir {
		a.selectDir(item.path)
		return
	}
	if item.photo != nil {
		a.showPhoto(item.photo)
	}
}

// showFolders returns to the tree and the selected folder's images. A
// photo the single image view shows brings its folder, as a search result
// opened elsewhere does, and is chosen among its images.
func (a *app) showFolders() {
	if a.mode == viewFolders {
		return
	}
	// Without a tag the view came back from its last one, whose folder
	// the folders view still shows.
	shown := ""
	if a.mode == viewSingle && a.tag >= 0 {
		if p := a.singlePhoto(); p != nil {
			shown = p.path
		}
	}
	a.setMode(viewFolders)
	a.clearSingle()
	if shown != "" {
		a.revealPhoto(shown)
	}
}

// revealPhoto shows path's folder in the folders view and chooses the
// image among its items, waiting for the folder to load when it is not the
// one showing. A folder past the root has no tree row to show, so the
// folders view keeps the folder it shows.
func (a *app) revealPhoto(path string) {
	dir := filepath.Dir(path)
	if !underRoot(a.root, dir) {
		return
	}
	if dir == a.selected {
		if a.choosePhotoPath(path) {
			a.revealChosen = a.chosen
		}
		return
	}
	a.pendingPhotoPath = path
	a.selectDir(dir)
}

// choosePhotoPath chooses the folders view's item at path, when the folder
// shows it, and reports whether it did. The item is the grid's only
// choice, as a click makes it, so that the grid shows it chosen.
func (a *app) choosePhotoPath(path string) bool {
	for i, item := range a.items {
		if item.photo != nil && item.path == path {
			a.chosen = i
			a.folderPick.selection.Clear()
			a.folderPick.selection.Add(path)
			a.folderPick.pivot = i
			return true
		}
	}
	return false
}

// underRoot reports whether dir is root or inside it.
func underRoot(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
