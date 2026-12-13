package main

import (
	"fmt"
	"image"
	"log"
	"os"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/turnon/glry/files"
)

// The single image view zooms its photo from fitting its box to
// maxSingleZoom times that, a step of singleZoomStep a notch of a wheel,
// and moves it around within the box while zoomed.
const (
	minSingleZoom  = 1
	maxSingleZoom  = 8
	singleZoomStep = 1.25
)

// singleView shows one photo, of the folder or the search results,
// as large as the window allows.
func (a *app) singleView() {
	// The footer counts the photo among its own directory's images, which
	// another directory's scan fills in.
	ui.Watch(func() int { return a.singleRev.Get() }, func(n, _ int) {
		if p := a.singlePhoto(); p != nil {
			a.loadSingleDir(filepath.Dir(p.path))
		}
	})
	ui.DynamicOn(a.singleRev.Get, func(int) {
		a.singleContent()
	})
	ui.Shortcut(0, ui.KeyLeft, func() {
		if a.mode == viewSingle && a.singlePhoto() != nil {
			a.stepSingle(-1)
		}
	})
	ui.Shortcut(0, ui.KeyRight, func() {
		if a.mode == viewSingle && a.singlePhoto() != nil {
			a.stepSingle(1)
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.mode == viewSingle && a.tag >= 0 && a.tag < len(a.history) {
			a.closeTag(a.tag)
		}
	})
}

// singleContent lays the view out: the tags, the photo, and its footer.
func (a *app) singleContent() {
	p := a.singlePhoto()
	info := a.singleInfoText()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		if len(a.history) > 0 {
			// The tags fill the header's height and touch, as the tabs
			// of a tab bar do, over the face the tags not showing have,
			// so that the header is theirs and the one showing. The line
			// below runs under the tags too, and the tag showing covers
			// it with the viewer's background, so that it looks one with
			// the photo below. Too many tags for the window scroll
			// sideways rather than wrap, so that the header keeps the
			// height of one row of them.
			ui.Row().Style(s.Align(s.Stretch), s.Background(s.Palette.Surface)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(1),
					s.Background(s.Palette.Border), s.ZIndex(-1)).IgnoreInput(true)
				a.historyTags()
			})
		}
		switch {
		case p == nil && len(a.history) == 0:
			a.gridMessage("No image opened", "Double-click an image in the folders view, or choose Open from its menu.", false)
		case p == nil:
			a.gridMessage("No images in this folder", "Choose a folder with images in the file tree.", false)
		case a.singleErr != nil:
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(pictureIcon).Style(s.Width(42), s.Height(42), s.TextColor(s.Palette.TextMuted))
				ui.Text("Can't open this image").Style(s.TextColor(s.Palette.TextMuted))
				ui.Text(a.singleErr.Error()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		default:
			// Grow takes the room the header leaves, so that the photo's
			// box ends inside the window rather than past it, where its
			// scroll bars would not show. The padding leaves a margin of the
			// viewer's background around it, which the tag showing runs
			// into below the header.
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Padding(2)).Children(func() {
				a.singlePhotoBox()
			})
		}
		if p != nil && info != "" {
			a.singleFooter(info)
		}
	})
}

// singleSource is the image the single image view shows: the decoded
// photo, or its thumbnail while the larger one decodes.
func (a *app) singleSource() ui.ImageSource {
	p := a.singlePhoto()
	if p == nil {
		return nil
	}
	if a.singleImg != nil {
		return a.singleImg
	}
	return p.img.Peek()
}

// singleInfoText names the photo the single image view shows: where it is
// in its directory, its dimensions, its file size, and its name, as
// "3/12  1920x1080  2.1 MB  beach.jpg". The selected folder's images
// already loaded tell the place; another directory is scanned once, and
// the footer shows once it arrives.
func (a *app) singleInfoText() string {
	p := a.singlePhoto()
	if p == nil {
		return ""
	}
	dir := filepath.Dir(p.path)
	photos := a.photos
	if dir != a.selected {
		photos = a.singleDirPhotos
	}
	i := photoIndex(photos, p.path)
	if i < 0 {
		return ""
	}
	dimensions := "—x—"
	if p.width > 0 && p.height > 0 {
		dimensions = fmt.Sprintf("%dx%d", p.width, p.height)
	}
	name := p.name
	if name == "" {
		name = filepath.Base(p.path)
	}
	return fmt.Sprintf("%d/%d  %s  %s  %s", i+1, len(photos), dimensions, byteSize(p.size), name)
}

// singleFooter shows the photo's path, dimensions, size and place along the
// view's bottom, in the layout rather than over the photo.
func (a *app) singleFooter(info string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(3, 8),
		s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border)).
		Children(func() {
			ui.Text(info).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				s.Shrink(1), s.MinWidth(0))
		})
}

// loadSingleDir caches the images of dir for the single image view's
// footer, scanning it on a goroutine when another directory's images are
// cached.
func (a *app) loadSingleDir(dir string) {
	if dir == a.singleDir {
		return
	}
	a.singleDir = dir
	a.singleDirPhotos = nil
	a.singleDirGen++
	gen := a.singleDirGen
	a.async(func() {
		entries, err := files.ScanImages(dir)
		if err != nil {
			log.Printf("reading %s: %v", dir, err)
			return
		}
		photos := photoEntries(entries)
		a.post(func() {
			if gen != a.singleDirGen {
				return // another directory's images were asked meanwhile
			}
			a.singleDirPhotos = photos
			a.touchSingle()
		})
	})
}

// tagView is how the single image view showed the photo of one history
// tag: zoomed and scrolled, kept with the tag so that going back to it
// shows the same part again. Stepping to another image with the arrows or
// a double click fits it.
type tagView struct {
	zoom   float32
	scroll *tagScroll
}

func newTagView() tagView {
	return tagView{zoom: minSingleZoom, scroll: newTagScroll()}
}

// tagScroll is how the photo of a tag is scrolled: the place the app reads
// as it zooms, and the state of the container the user scrolls.
type tagScroll struct {
	state *ui.ScrollState
	x, y  float32
}

func newTagScroll() *tagScroll {
	return &tagScroll{state: ui.NewScrollState()}
}

// X and Y return how far the photo is scrolled from its start.
func (t *tagScroll) X() float32 { return t.x }
func (t *tagScroll) Y() float32 { return t.y }

// MaxX and MaxY return as far as the photo can scroll.
func (t *tagScroll) MaxX() float32 { return t.state.MaxX() }
func (t *tagScroll) MaxY() float32 { return t.state.MaxY() }

// ScrollTo scrolls the photo to x, y.
func (t *tagScroll) ScrollTo(x, y float32) {
	t.x, t.y = x, y
	t.state.ScrollTo(x, y)
}

// track binds the state to the container showing the photo, and puts the
// container back where the tag left the photo as it is laid out: a new
// container starts at its start, and the photo sizes itself as its room
// is known.
func (t *tagScroll) track(el ui.Element, room func() (float32, float32)) {
	el.TrackScroll(t.state)
	ui.Effect(func() {
		if w, h := room(); w > 0 && h > 0 {
			t.state.ScrollTo(t.x, t.y)
		}
	})
	// The content laid out anew, as a zoomed photo whose room just got its
	// size, takes the place the tag is at again: the first scroll, asked
	// for before the content had a size, landed nowhere.
	ui.Watch(func() [2]float32 {
		return [2]float32{t.state.MaxX(), t.state.MaxY()}
	}, func(cur, prev [2]float32) {
		if t.x != 0 || t.y != 0 {
			t.state.ScrollTo(t.x, t.y)
		}
	})
}

// fitTagView fits the tag's photo to its room again: no zoom, and
// nothing out of sight to scroll to.
func (a *app) fitTagView(v *tagView) {
	v.zoom = minSingleZoom
	v.scroll.ScrollTo(0, 0)
	a.zoomSig.Set(minSingleZoom)
}

// currentTagView is how the view shows the current tag's photo, or nil
// when no tag shows one.
func (a *app) currentTagView() *tagView {
	if a.tag < 0 || a.tag >= len(a.tagViews) {
		return nil
	}
	return &a.tagViews[a.tag]
}

// singlePhotoBox shows the photo in the room the view gives it, and
// takes the wheel, the fingers and the pointer that zoom and move it.
// Zoomed past the room, the photo scrolls in a container whose scroll
// bars show how much of it is out of sight.
func (a *app) singlePhotoBox() {
	view := a.currentTagView()
	box := ui.Box().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(func() s.CursorShape {
			if a.draggingSig.Get() {
				return s.CursorGrabbing
			}
			return s.CursorGrab
		}),
	).Ref(&a.singleRef)
	// The room the photo has: the photo sizes itself again as the window
	// resizes, which the room's size tells.
	room := box.Size()
	ui.Watch(room.Get, func(cur, prev ui.Size) {
		a.roomSig.Update(func(n int) int { return n + 1 })
	})
	roomOf := func() (float32, float32) {
		a.roomSig.Get()
		b := box.Bounds()
		return b.W, b.H
	}
	box.OnScroll(func(ev ui.ScrollEvent) bool { return a.singleScroll(view, ev) })
	box.OnPointer(func(ev ui.PointerEvent) { a.singlePointer(view, ev) })
	box.OnPinch(func(pn ui.Pinch) { a.zoomSingleAt(view, pn.X, pn.Y, pn.Scale) })
	if p := a.singlePhoto(); p != nil {
		path := p.path
		box.ContextMenu(func(m *ui.Menu) { a.searchPhotoMenuItem(m, path) })
	}
	box.Children(func() {
		ui.DynamicOn(func() int {
			if a.zoomSig.Get() <= minSingleZoom {
				return 0
			}
			return 1
		}, func(zoomed int) {
			src := a.singleSource()
			switch {
			case src == nil:
				ui.Spinner()
			case zoomed == 0:
				// Fitting the room, as a photo opens: the first frame of
				// the window has no room to read yet.
				ui.Image(func() ui.ImageSource { return src }).
					Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0))
			default:
				a.zoomedPhoto(src, view, roomOf)
			}
		})
	})
}

// zoomedPhoto shows the photo larger than its room, in a scroll container
// tracked by the tag's state, whose content is the photo and the room
// where it is smaller.
func (a *app) zoomedPhoto(src ui.ImageSource, view *tagView, room func() (float32, float32)) {
	box := ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.ScrollBoth)).
		KeepScrollbars(true)
	view.scroll.track(box, room)
	box.OnScroll(func(ev ui.ScrollEvent) bool {
		// A touchpad's scroll pans the photo, as the scroll container it
		// would scroll does.
		if !ev.Precise {
			return false
		}
		dx, dy := ev.Distance()
		a.panSingle(view, -dx, -dy)
		return true
	})
	box.Children(func() {
		ui.Column().Style(
			s.Shrink(0),
			s.Width(func() float32 {
				w, h := room()
				cw, _, _, _ := singleContentSize(src, a.zoomSig.Get(), w, h)
				return cw
			}),
			s.Height(func() float32 {
				w, h := room()
				_, ch, _, _ := singleContentSize(src, a.zoomSig.Get(), w, h)
				return ch
			}),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Style(
				s.Width(func() float32 {
					w, h := room()
					_, _, iw, _ := singleContentSize(src, a.zoomSig.Get(), w, h)
					return iw
				}),
				s.Height(func() float32 {
					w, h := room()
					_, _, _, ih := singleContentSize(src, a.zoomSig.Get(), w, h)
					return ih
				}),
			)
		})
	})
}

// singleScroll zooms the photo with the wheel and a pinch. A touchpad's
// precise scroll goes on to the container, which scrolls the zoomed photo.
func (a *app) singleScroll(view *tagView, ev ui.ScrollEvent) bool {
	if view == nil {
		return false
	}
	switch {
	case ev.Precise: // the scroll container around the photo scrolls
		return false
	case ev.DY < 0: // a notch zooms in, the pointer's way
		a.zoomSingleAt(view, ev.X, ev.Y, singleZoomStep)
	case ev.DY > 0:
		a.zoomSingleAt(view, ev.X, ev.Y, 1/singleZoomStep)
	default:
		return false
	}
	return true
}

// singlePointer moves the photo with a drag of the pointer, so that a
// zoomed photo watches any part of itself, and fits it again on a double
// click.
func (a *app) singlePointer(view *tagView, ev ui.PointerEvent) {
	if view == nil {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		if ev.Clicks >= 2 {
			a.fitTagView(view) // a double click fits the photo again
		}
		a.singleDragging = true
		a.draggingSig.Set(true)
		a.singleFrom = ui.Point{X: ev.X, Y: ev.Y}
	case ui.PointerMove:
		if !a.singleDragging || ev.Button != 0 {
			return
		}
		a.panSingle(view, ev.X-a.singleFrom.X, ev.Y-a.singleFrom.Y)
		a.singleFrom = ui.Point{X: ev.X, Y: ev.Y}
	case ui.PointerRelease, ui.PointerCancel:
		if !a.singleDragging {
			return
		}
		a.singleDragging = false
		a.draggingSig.Set(false)
	}
}

// zoomSingleAt zooms the tag's photo by factor about the point x, y of
// its room, keeping what shows there in place as the photo scrolls in its
// content.
func (a *app) zoomSingleAt(v *tagView, x, y, factor float32) {
	if v == nil || factor <= 0 {
		return
	}
	room := a.singleRef.Bounds()
	w, h := room.W, room.H
	if w <= 0 || h <= 0 {
		return
	}
	zoom := min(max(v.zoom*factor, minSingleZoom), maxSingleZoom)
	if zoom == v.zoom {
		return
	}
	src := a.singleSource()
	cw, ch, iw, ih := singleContentSize(src, v.zoom, w, h)
	// The point shows at x + scrollX of the content, and ox from the
	// start of the photo, which is centered where it is smaller.
	ox, oy := (cw-iw)/2, (ch-ih)/2
	cx, cy := x+v.scroll.X(), y+v.scroll.Y()
	f := zoom / v.zoom
	v.zoom = zoom
	if zoom <= minSingleZoom {
		a.fitTagView(v)
		return
	}
	cw, ch, iw, ih = singleContentSize(src, zoom, w, h)
	a.scrollTag(v,
		(cw-iw)/2+(cx-ox)*f-x,
		(ch-ih)/2+(cy-oy)*f-y,
		cw, ch, w, h,
	)
}

// panSingle moves the tag's photo by dx, dy DIPs, as far as its zoom has
// room.
func (a *app) panSingle(v *tagView, dx, dy float32) {
	if v.zoom <= minSingleZoom {
		a.fitTagView(v)
		return
	}
	room := a.singleRef.Bounds()
	cw, ch, _, _ := singleContentSize(a.singleSource(), v.zoom, room.W, room.H)
	a.scrollTag(v, v.scroll.X()-dx, v.scroll.Y()-dy, cw, ch, room.W, room.H)
}

// scrollTag scrolls the tag's photo to x, y, as far as the content
// around it, cw by ch, reaches past the room w by h.
func (a *app) scrollTag(v *tagView, x, y, cw, ch, w, h float32) {
	v.scroll.ScrollTo(
		min(max(x, 0), max(cw-w, 0)),
		min(max(y, 0), max(ch-h, 0)),
	)
	a.zoomSig.Set(v.zoom)
}

// singleContentSize is the size of the photo showing at src, zoomed, and
// of the content around it: the room w by h where the photo is smaller
// on an axis, as zoomedPhoto lays them out.
func singleContentSize(src ui.ImageSource, zoom, w, h float32) (cw, ch, iw, ih float32) {
	iw, ih = singleImageSize(src, zoom, w, h)
	return max(iw, w), max(ih, h), iw, ih
}

// singleImageSize is the size the photo showing at src has, zoomed, in
// the room w by h.
func singleImageSize(src ui.ImageSource, zoom, w, h float32) (float32, float32) {
	fw, fh := singleFitSize(src, w, h)
	return fw * zoom, fh * zoom
}

// singleFitSize is the size the photo showing at src fits the room w by h
// at, before it zooms.
func singleFitSize(src ui.ImageSource, w, h float32) (float32, float32) {
	iw, ih := ui.ImageSize(src)
	if iw <= 0 || ih <= 0 {
		return w, h // its proportions are not known yet
	}
	s := min(w/iw, h/ih)
	return iw * s, ih * s
}

// resetSingleZoom fits the current tag's photo to its room again, as
// stepping to another image and a double click do. Other tags keep where
// they were.
func (a *app) resetSingleZoom() {
	if v := a.currentTagView(); v != nil {
		a.fitTagView(v)
	}
	a.singleDragging = false
	a.draggingSig.Set(false)
}

// tagWidth is how wide a tag of the single image view's header is,
// whatever the length of the photo's name: the name cuts with an
// ellipsis.
const tagWidth = 150

// historyTags are the photos the single image view opened, on the left of
// its header, as tags that show one again. A tag outlives the folder the
// view shows, so opening an image elsewhere keeps the ones opened before.
// Its close icon on the right drops it. The tag showing takes the viewer's
// background, as a tab of a tab bar does, so that it looks one with the
// photo below, and the accent marks it with a line along its top. A line
// along a tag's sides sets it apart from the header and the tags beside
// it. Tags past the window's width scroll sideways, so that opening more
// of them never grows the header: a bar along the header's bottom shows
// how much of them is out of sight, and drags them.
func (a *app) historyTags() {
	// face styles a part of a tag: every part leaves room for the line, so
	// that nothing moves as the choice does, the tag showing filling it
	// with the accent, the others leaving it clear so that the header shows
	// through with no border. A tag the pointer is over lights whole, both
	// its parts at once, the clear line taking its face.
	face := func(e ui.Element, j int, hover s.Attr) ui.Element {
		return e.Style(
			s.BorderWidth(2, 0, 0, 0),
			s.BorderColor(func() s.Color {
				if a.tagSig.Get() == j {
					return s.Palette.Accent
				}
				return s.Transparent
			}),
			s.Dynamic(func() s.Attr {
				if a.tagSig.Get() == j {
					return s.Background(s.Palette.Background)
				}
				return s.Attr{}
			}),
			s.Hover(hover),
		).AccessSelected(func() bool { return a.tagSig.Get() == j })
	}
	// The bar is thin and sticks to the header's bottom, under the tags
	// rather than over their names: the thumb takes the whole height of
	// its track, so that the track holds it at the bottom instead of
	// floating it in the middle of a wider one.
	tags := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.ScrollX)).
		Ref(&a.tagsRef).TrackScroll(a.tagScroll).
		ScrollbarAxes(true, false).KeepScrollbars(true).
		ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: 4, ThumbWidth: 4, MinLength: 24})
	// The tag showing comes into view as it changes, as one opened past
	// the right edge does, but scrolling the tags leaves it where it is.
	// The room the tags show in is the frame before's, so the scroll waits
	// for a frame that laid the header out.
	ui.Effect(func() {
		tag := a.tagSig.Get()
		if w := tags.Size().Get().Width; w > 0 {
			a.revealTag(tag, w)
		}
	})
	tags.Children(func() {
		ui.Row().Style(s.Align(s.Stretch)).Children(func() {
			for j, path := range a.history {
				j, name := j, filepath.Base(path)
				// The line between two tags is the left border of the one
				// after, so that it stays one line thick, and the last tag
				// ends the row with a line on its right. The row of tags
				// opens with none.
				right := float32(0)
				if j == len(a.history)-1 {
					right = 1
				}
				left := float32(0)
				if j > 0 {
					left = 1
				}
				row := ui.Row().Key(j).Style(
					s.Align(s.Stretch), s.Gap(0), s.Width(tagWidth), s.Shrink(0),
					s.BorderWidth(0, right, 0, left), s.BorderColor(s.Palette.Border),
				)
				menu := func(m *ui.Menu) { a.tagMenuItem(m, j) }
				row.ContextMenu(menu)
				row.Children(func() {
					face(ui.Button(name).
						Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.Padding(6, 10), s.Radius(0)).
						Tooltip(name), j, s.Background(s.Palette.SurfaceHover)).
						ContextMenu(menu).OnClick(func() { a.selectTag(j) })
					// The close icon has no tooltip: under the pointer it turns red,
					// which says what it does without a hint over the header.
					closeBtn := face(ui.Button("").Label("Close "+name).
						Style(s.Padding(6, 8), s.Radius(0), s.Shrink(0)),
						j, s.Of(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Danger))).
						ContextMenu(menu).OnClick(func() { a.closeTag(j) })
					closeBtn.Children(func() {
						ui.Icon(closeIcon).Style(s.Width(10), s.Height(10))
					})
				})
			}
		})
	})
}

// tagMenuItem adds the items of a tag's context menu, which close the
// tag, the others beside it, or the ones to its right. The last two are
// disabled when they would leave nothing to close.
func (a *app) tagMenuItem(m *ui.Menu, j int) {
	m.Item("Close").OnClick(func() { a.closeTag(j) })
	m.Item("Close others").Disabled(len(a.history) <= 1).OnClick(func() { a.closeOtherTags(j) })
	m.Item("Close to the Right").Disabled(j >= len(a.history)-1).OnClick(func() { a.closeTagsRight(j) })
}

// closeOtherTags drops every tag but j, with their views. The tag j
// shows its photo, as the tag the menu chose it from does.
func (a *app) closeOtherTags(j int) {
	if j < 0 || j >= len(a.history) {
		return
	}
	for i := len(a.history) - 1; i >= 0; i-- {
		if i != j {
			a.closeTag(i)
		}
	}
}

// closeTagsRight drops the tags after j, with their views, showing tag
// j when the tag showing was one of them.
func (a *app) closeTagsRight(j int) {
	if j < 0 || j >= len(a.history) {
		return
	}
	for i := len(a.history) - 1; i > j; i-- {
		a.closeTag(i)
	}
}

// revealTag scrolls the header's tags sideways so that the tag showing
// shows, as one opened past the right edge does. It leaves the tags where
// they are while the tag showing is the one it brought into view, so that
// scrolling the tags can carry them away from it.
func (a *app) revealTag(tag int, view float32) {
	if a.tagShown == tag {
		return
	}
	if tag < 0 {
		a.tagShown = tag
		return
	}
	a.tagShown = tag
	content := float32(len(a.history)) * tagWidth
	left, right := float32(tag)*tagWidth, float32(tag+1)*tagWidth
	x := a.tagScroll.X()
	if left < x {
		x = left
	} else if right > x+view {
		x = right - view
	}
	a.tagScroll.ScrollTo(min(max(x, 0), max(content-view, 0)), 0)
}

// showPhoto shows p alone in the single image view.
func (a *app) showPhoto(p *photo) {
	for i, candidate := range a.photos {
		if candidate == p {
			a.showPhotoAt(i)
			return
		}
	}
}

// showPhotoAt opens photos[i] in the single image view from the folders
// view or the rail: its tag becomes the current one, added or found, and
// the photo is chosen in the folders view.
func (a *app) showPhotoAt(i int) {
	if i < 0 || i >= len(a.photos) {
		return
	}
	p := a.photos[i]
	onTag := a.tag >= 0 && a.tag < len(a.history) && a.history[a.tag] == p.path
	if !onTag {
		at := -1
		for j := len(a.history) - 1; j >= 0; j-- {
			if a.history[j] == p.path {
				at = j
				break
			}
		}
		if at >= 0 {
			a.setTag(at)
		} else {
			a.addTag(p)
		}
	}
	a.setSingle(i)
}

// openPhoto opens path in the single image view, as the Open menu item
// does. When path is one of several chosen images, each chosen image gets
// its own history tag, and the view steps through them alone; otherwise
// path alone opens, and the view steps through the folder's images.
func (a *app) openPhoto(path string) {
	list, several := a.photos, false
	if a.folderPick.selection.Has(path) {
		chosen := make([]*photo, 0, a.folderPick.selection.Len())
		for _, item := range a.items {
			if item.photo != nil && a.folderPick.selection.Has(item.path) {
				chosen = append(chosen, item.photo)
			}
		}
		if len(chosen) > 1 {
			list, several = chosen, true
		}
	}
	at := photoIndex(list, path)
	if at < 0 {
		return
	}
	if !several {
		if i := photoIndex(a.photos, path); i >= 0 {
			a.showPhotoAt(i)
		}
		return
	}
	clicked := -1
	for _, p := range list {
		tag := a.ensureTag(p)
		if p.path == path {
			clicked = tag
		}
	}
	a.selectTag(clicked)
	a.singlePhotos, a.single = list, at
	a.loadSingle()
}

// ensureTag makes p a history tag, adding one when it has none, and
// returns the tag's index.
func (a *app) ensureTag(p *photo) int {
	for j := len(a.history) - 1; j >= 0; j-- {
		if a.history[j] == p.path {
			return j
		}
	}
	a.addTag(p)
	return a.tag
}

// photoIndex returns the index of the photo at path in list, or -1.
func photoIndex(list []*photo, path string) int {
	for i, p := range list {
		if p.path == path {
			return i
		}
	}
	return -1
}

// showInTag shows the images[i] the view steps through in the single
// image view, renaming the tag the view is on rather than opening another.
// The arrows step through them this way, even when another tag shows one
// of them.
func (a *app) showInTag(i int) {
	if i < 0 || i >= len(a.singlePhotos) {
		return
	}
	if a.tag < 0 || a.tag >= len(a.history) {
		a.addTag(a.singlePhotos[i])
	} else {
		a.history[a.tag] = a.singlePhotos[i].path
		a.bumpSingle()
	}
	a.setSingleIn(a.singlePhotos, i)
}

// setSingle shows photos[i] of the folder in the single image view, and
// chooses it in the folders view. It shows it as the current tag showed
// it: only stepping to another image with the arrows fits it again.
func (a *app) setSingle(i int) {
	if i < 0 || i >= len(a.photos) {
		return
	}
	a.setSingleIn(a.photos, i)
	a.choosePhotoPath(a.photos[i].path)
}

// setSingleIn shows list[i] in the single image view, whose arrows step
// through list: the folder's photos, or the search results' when a result
// opened the view there, so that the folders view keeps the folder it
// shows.
func (a *app) setSingleIn(list []*photo, i int) {
	if i < 0 || i >= len(list) {
		return
	}
	a.setMode(viewSingle)
	a.singlePhotos = list
	a.single = i
	a.loadSingle()
}

// singleShowsFolder reports whether the single image view steps through
// dir's photos: the photo of the tag it is on is there.
func (a *app) singleShowsFolder(dir string) bool {
	if a.tag < 0 || a.tag >= len(a.history) {
		return true
	}
	return filepath.Dir(a.history[a.tag]) == dir
}

// closeTag drops tag j from the header and the view kept with it.
// Closing the current tag shows the one opened before it, or the one
// after it when it was the first, and returns to the folders view when
// none is left. Closing another tag leaves the photo the view shows.
func (a *app) closeTag(j int) {
	if j < 0 || j >= len(a.history) {
		return
	}
	a.history = append(a.history[:j], a.history[j+1:]...)
	a.tagViews = append(a.tagViews[:j], a.tagViews[j+1:]...)
	switch {
	case a.pendingTag == j:
		a.pendingTag = -1
	case a.pendingTag > j:
		a.pendingTag--
	}
	switch {
	case len(a.history) == 0:
		a.setTag(-1)
		a.singleDragging = false
		a.draggingSig.Set(false)
		a.showFolders()
	case j == a.tag:
		a.selectTag(max(j-1, 0))
	case a.tag > j:
		a.setTag(a.tag - 1)
	}
	a.bumpSingle()
}

// addTag adds p to the header as the current tag.
func (a *app) addTag(p *photo) {
	if len(a.history) == 0 {
		// The header starts over with the first tag it shows.
		a.tagScroll.ScrollTo(0, 0)
		a.tagShown = -1
	}
	a.history = append(a.history, p.path)
	a.tagViews = append(a.tagViews, newTagView())
	a.zoomSig.Set(minSingleZoom)
	a.setTag(len(a.history) - 1)
	a.bumpSingle()
}

// selectTag makes tag j the current one, showing its photo. A tag of
// another folder shows that folder first, and the photo once it loads.
func (a *app) selectTag(j int) {
	if j < 0 || j >= len(a.history) {
		return
	}
	a.setTag(j)
	a.singleDragging = false // the drag moved this tag's photo, not the next
	a.draggingSig.Set(false)
	if v := a.currentTagView(); v != nil {
		a.zoomSig.Set(v.zoom)
	}
	if dir := filepath.Dir(a.history[j]); dir != a.selected {
		a.pendingTag = j
		a.selectDir(dir)
		return
	}
	if i := a.historyPhotoAt(j); i >= 0 {
		a.setSingle(i)
		return
	}
	a.pendingTag = j // the folder may still be loading
}

// historyPhotoAt is the index in photos of the photo tag j shows, or -1
// when the folder does not hold it.
func (a *app) historyPhotoAt(j int) int {
	if j < 0 || j >= len(a.history) {
		return -1
	}
	for i, p := range a.photos {
		if p.path == a.history[j] {
			return i
		}
	}
	return -1
}

// clearSingle drops the image the single image view decoded, and any
// decode still on its way no longer matters. The zoom stays for the
// photo shown next.
func (a *app) clearSingle() {
	a.singleGen++
	a.singlePath = ""
	a.singleImg = nil
	a.singleErr = nil
	a.singleLoading = false
	a.bumpSingle()
}

// showSingle shows the single image view again, on the tag it was on. An
// image opens there by a double click on its cell, or by Open in the
// cell's menu: the folders view's choice alone does not open one.
func (a *app) showSingle() {
	if a.mode == viewSingle {
		return
	}
	a.setMode(viewSingle)
	if a.tag >= 0 && a.tag < len(a.history) {
		a.selectTag(a.tag)
		return
	}
	// Nothing opened yet: the view says how to open an image.
	a.singlePhotos, a.single = nil, 0
	a.clearSingle()
}

// stepSingle shows the image delta places from the one shown, within the
// folder's photos, in the tag that shows it, fitting it again: the
// arrows are what let go of a zoom, as another photo has other things to
// watch.
func (a *app) stepSingle(delta int) {
	n := a.single + delta
	if n < 0 || n >= len(a.singlePhotos) {
		return
	}
	a.resetSingleZoom()
	a.showInTag(n)
}

// singlePhoto is the photo the single image view shows, or nil.
func (a *app) singlePhoto() *photo {
	if a.single < 0 || a.single >= len(a.singlePhotos) {
		return nil
	}
	return a.singlePhotos[a.single]
}

// bumpSingle tells the single image view that what it shows changed.
func (a *app) bumpSingle() {
	a.singleRev.Update(func(n int) int { return n + 1 })
}

// setTag makes j the tag the view is on.
func (a *app) setTag(j int) {
	a.tag = j
	a.tagSig.Set(j)
}

// loadSingle decodes the photo the single image view shows, large enough
// for the window, on a goroutine. The photograph already in the grid
// shows meanwhile, when the grid had asked for its thumbnail.
func (a *app) loadSingle() {
	p := a.singlePhoto()
	if p == nil {
		a.clearSingle()
		return
	}
	if p.path == a.singlePath && (a.singleLoading || a.singleImg != nil) {
		return // already decoded, or being decoded
	}
	a.singlePath = p.path
	a.singleGen++
	gen := a.singleGen
	a.singleImg = nil
	a.singleErr = nil
	a.singleLoading = true
	a.bumpSingle()
	path := p.path
	a.async(func() {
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
			img, width, height, err = files.DecodeThumb(data, singleMaxPixels)
		}
		a.post(func() {
			if gen != a.singleGen {
				return // another image was chosen meanwhile
			}
			a.singleLoading = false
			if err != nil {
				log.Printf("decoding %s: %v", path, err)
				a.singleErr = err
				a.bumpSingle()
				return
			}
			if svg != nil {
				a.singleImg = svg
			} else if img != nil {
				a.singleImg = ui.NewBitmap(img)
			}
			if p.width == 0 || p.height == 0 {
				p.width, p.height = width, height
			}
			a.bumpSingle()
		})
	})
}
