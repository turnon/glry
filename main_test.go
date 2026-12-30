package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/turnon/glry/embedding"
	"github.com/turnon/glry/searcher"
)

// TestMain keeps the tests' files in ~/.glry_test rather than ~/.glry.
func TestMain(m *testing.M) {
	glryDirName = ".glry_test"
	os.Exit(m.Run())
}

// syncApp makes the app do its file work inline, as a test can wait for.
func syncApp(root string) *app {
	a := newApp(root)
	a.async = func(fn func()) { fn() }
	a.start()
	return a
}

// cleanRequested spots the option that cleans the backend instead of
// opening the window, among the folder and any other arguments.
func TestCleanRequested(t *testing.T) {
	for _, test := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"/tmp/photos"}, false},
		{[]string{"--clean"}, true},
		{[]string{"-clean"}, true},
		{[]string{"/tmp/photos", "--clean"}, true},
	} {
		if got := cleanRequested(test.args); got != test.want {
			t.Errorf("cleanRequested(%q) is %v, want %v", test.args, got, test.want)
		}
	}
}

// The --clean option cleans the backend the config chooses, as the app's
// own index would: the dirs and images the machine no longer has go, and
// the rest stay.
func TestCleanIndexCleansConfiguredBackend(t *testing.T) {
	dir := t.TempDir()
	keptDir := filepath.Join(dir, "Kept")
	goneDir := filepath.Join(dir, "Gone")
	partialDir := filepath.Join(dir, "Partial")
	for _, d := range []string{keptDir, goneDir, partialDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(keptDir, "keep.png")
	gone := filepath.Join(goneDir, "gone.png")
	here := filepath.Join(partialDir, "here.png")
	missing := filepath.Join(partialDir, "missing.png")
	writePNG(t, keep, indexColor(1))
	writePNG(t, gone, indexColor(2))
	writePNG(t, here, indexColor(3))

	dbPath := filepath.Join(dir, "db.sqlite")
	insertIndexedPaths(t, dbPath, keep, gone, here, missing)
	// The whole Gone folder is missing, while Partial only lost one image.
	if err := os.RemoveAll(goneDir); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "config.json")
	cfg := fmt.Sprintf(`{"search":{"way":1,"backends":[{"way":"gmbd"},{"way":"sqlite","path":%q}]}}`, dbPath)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	var results []searcher.CleanResult
	err := cleanIndex(cfgPath, func(result searcher.CleanResult) {
		results = append(results, result)
	})
	if err != nil {
		t.Fatal(err)
	}

	got := indexedPaths(t, dbPath)
	want := []string{here, keep}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the cleaned index holds %v, want %v", got, want)
	}
	wantResults := []searcher.CleanResult{
		{Path: goneDir, Removed: 1},
		{Path: partialDir, Removed: 1},
	}
	if !slices.Equal(results, wantResults) {
		t.Errorf("cleaning reported %v, want %v", results, wantResults)
	}
}

// The clean report names each dir it touched and how many images it removed
// from it, marking the count when the output can show it.
func TestWriteCleanResult(t *testing.T) {
	result := searcher.CleanResult{Path: "/photos/Trips", Removed: 3}
	var plain, marked bytes.Buffer
	writeCleanResult(&plain, result, false)
	writeCleanResult(&marked, result, true)
	if got, want := plain.String(), "/photos/Trips 3\n"; got != want {
		t.Errorf("the clean report is %q, want %q", got, want)
	}
	if got, want := marked.String(), "/photos/Trips \x1b[1m3\x1b[0m\n"; got != want {
		t.Errorf("the highlighted clean report is %q, want %q", got, want)
	}
}

// gmbdAt makes the app search through the gmbd service at url.
func gmbdAt(a *app, url string) {
	a.gmbdURL = url
	a.setSearcher(searchWayGmbd)
}

// pageSearcher serves search pages from a list, and records the queries and
// pages asked.
type pageSearcher struct {
	pages   [][]string
	total   int
	asked   []int
	queries []string
}

func (s *pageSearcher) Search(query, scope string, page int) ([]searcher.Result, int, error) {
	s.asked = append(s.asked, page)
	s.queries = append(s.queries, query)
	var results []searcher.Result
	if page >= 1 && page <= len(s.pages) {
		for _, path := range s.pages[page-1] {
			results = append(results, searcher.Result{Path: path})
		}
	}
	return results, s.total, nil
}

func (s *pageSearcher) Index(path string, recursive bool) (chan searcher.Progress, error) {
	return nil, nil
}

func (s *pageSearcher) Remove(path string) error                      { return nil }
func (s *pageSearcher) Clean(report func(searcher.CleanResult)) error { return nil }

func singleViewNow(t *testing.T, a *app) *tagView {
	t.Helper()
	view := a.currentTagView()
	if view == nil {
		t.Fatal("the single image view has no tag to show")
	}
	return view
}

// openCell double-clicks the folders view's cell showing name, which opens
// the image in the single image view as the user does.
func openCell(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	cell, ok := tt.Find(name)
	if !ok {
		t.Fatalf("%q is not shown: %q", name, tt.Texts())
	}
	doubleClick(tt, cell.Center())
}

// sidebarHas reports whether s shows in the left sidebar, not the folders
// view.
func sidebarHas(a *app, tt *ui.Tester, s string) bool {
	r, ok := tt.Find(s)
	return ok && r.X < a.sidebarWidth
}

func writePNG(t *testing.T, path string, c color.Color) {
	t.Helper()
	writePNGSize(t, path, 40, 30, c)
}

// writePNGSize writes a plain picture of the size given, whose aspect its
// view fits.
func writePNGSize(t *testing.T, path string, w, h int, c color.Color) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeSplitPNG writes a picture whose left half is red and right half
// blue, which tells how much of it a cell shows: fitted whole, both show;
// cropped to its first pixels, only red does.
func writeSplitPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	mid := w / 2
	draw.Draw(img, image.Rect(0, 0, mid, h), &image.Uniform{C: color.RGBA{R: 255, A: 255}}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(mid, 0, w, h), &image.Uniform{C: color.RGBA{B: 255, A: 255}}, image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestViewShowsFolderImages(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	trips := filepath.Join(root, "Trips")
	if err := os.Mkdir(trips, 0o755); err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(trips, "beach.png"), color.RGBA{B: 255, A: 255})
	empty := filepath.Join(root, "Empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}

	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	for _, name := range []string{"alpha.png", "beta.png", "Trips", "Empty"} {
		if !tt.HasText(name) {
			t.Fatalf("%q is not shown: %q", name, tt.Texts())
		}
	}
	if len(a.items) != 4 || !a.items[0].dir || !a.items[1].dir || a.items[2].dir || a.items[3].dir {
		t.Fatalf("folders items are %+v, want two folders before two images", a.items)
	}
	if a.photos[0].img.Peek() == nil {
		t.Error("the first thumbnail did not load")
	}
	if !tt.HasText("2 images,") {
		t.Errorf("the size tag does not count the folder's images: %q", tt.Texts())
	}

	if err := tt.Click("Trips"); err != nil {
		t.Fatal(err)
	}
	if a.selected != trips || !tt.HasText("beach.png") {
		t.Errorf("choosing Trips shows folder %q and %q, want its image", a.selected, tt.Texts())
	}
	if tt.HasText("alpha.png") || tt.HasText("beta.png") {
		t.Errorf("the folders view kept the root's images: %q", tt.Texts())
	}

	if err := tt.Click("Empty"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("This folder is empty") {
		t.Errorf("the empty folder shows no empty state: %q", tt.Texts())
	}
	if err := tt.Click("Single image"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("No image opened") {
		t.Errorf("an empty folder has no single image state: %q", tt.Texts())
	}
}

// A thumbnail fits the room its cell leaves for it rather than drawing at
// the bitmap's own size, cropped by the cell's edge.
func TestFolderThumbnailFitsItsCell(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "split.png")
	writeSplitPNG(t, path, 400, 200)

	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)
	for range 3 {
		tt.Frame()
	}
	cell := a.folderPick.handles[path].Bounds()
	shot := tt.Image()
	var red, blue int
	for y := int(cell.Y) + 2; y < int(cell.Y+cell.H)-2; y++ {
		for x := int(cell.X) + 2; x < int(cell.X+cell.W)-2; x++ {
			r, g, b, _ := shot.At(x, y).RGBA()
			r, g, b = r>>8, g>>8, b>>8
			switch {
			case r > 200 && g < 80 && b < 80:
				red++
			case b > 200 && r < 80 && g < 80:
				blue++
			}
		}
	}
	if red+blue < 1000 || red < blue/2 || blue < red/2 {
		t.Errorf("the thumbnail shows %d red and %d blue pixels in its cell %v, want both halves of the picture", red, blue, cell)
	}
}

// The dimensions a cell shows follow its thumbnail's decode, which lands
// after the cell was first built.
func TestFolderImageDimensionsFollowTheThumbnail(t *testing.T) {
	root := t.TempDir()
	writePNGSize(t, filepath.Join(root, "wide.png"), 140, 90, color.RGBA{G: 255, A: 255})

	a := newApp(root)
	var jobs []func()
	a.async = func(fn func()) { jobs = append(jobs, fn) }
	a.start()
	tt := newTester(t, a.view, 900, 600)
	tt.Frame()
	if tt.HasText("140 × 90") {
		t.Fatalf("the dimensions show before the thumbnail decoded: %q", tt.Texts())
	}
	for len(jobs) > 0 {
		job := jobs[0]
		jobs = jobs[1:]
		job()
		tt.Frame()
	}
	for range 2 {
		tt.Frame()
	}
	if !tt.HasText("140 × 90") {
		t.Errorf("the dimensions do not follow the decoded thumbnail: %q", tt.Texts())
	}
}

func TestTreeLoadsChildrenWhenOpened(t *testing.T) {
	root := t.TempDir()
	trips := filepath.Join(root, "Trips")
	italy := filepath.Join(trips, "Italy")
	if err := os.MkdirAll(italy, 0o755); err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(italy, "colosseum.png"), color.RGBA{R: 200, G: 120, A: 255})

	a := syncApp(root)
	tt := newTester(t, a.view, 900, 600)
	if sidebarHas(a, tt, "Italy") {
		t.Fatalf("a closed folder's child shows in the tree: %q", tt.Texts())
	}
	if err := tt.Click("Trips"); err != nil {
		t.Fatal(err)
	}
	if !sidebarHas(a, tt, "Italy") {
		t.Fatalf("choosing Trips did not show Italy in the tree: %q", tt.Texts())
	}
	if err := tt.Click("Italy"); err != nil {
		t.Fatal(err)
	}
	if a.selected != italy {
		t.Fatalf("the chosen folder is %q, want %q", a.selected, italy)
	}
	if !tt.HasText("colosseum.png") {
		t.Errorf("Italy's image is not shown: %q", tt.Texts())
	}
}

// treeBand returns the pixels of the tree rows at r, clear of the tree's
// scroll bars, which the app's sidebar draws beside them.
func treeBand(a *app, tt *ui.Tester, r ui.Rect) []byte {
	img := tt.Image()
	x0, x1 := railWidth+8, railWidth+int(a.sidebarWidth)-16
	y0, y1 := int(r.Y), int(r.Y+r.H)
	var out []byte
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			out = append(out, byte(r>>8), byte(g>>8), byte(b>>8))
		}
	}
	return out
}

func TestTreeScrollsSidewaysForLongNames(t *testing.T) {
	tree := func(t *testing.T, name string) (*app, *ui.Tester) {
		t.Helper()
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
		a := syncApp(root)
		return a, newTester(t, a.view, 900, 600)
	}

	// A name wider than the sidebar scrolls sideways, the pointer over its
	// row: the strip of rows shows other pixels, a little to the left.
	long := "A folder whose name is far too long to fit in the sidebar"
	a, tt := tree(t, long)
	row, ok := tt.Find(long)
	if !ok {
		t.Fatalf("the long folder's row is not shown: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: row.X + 10, Y: row.Y + row.H/2})
	before := treeBand(a, tt, row)
	tt.Scroll(ui.Point{X: row.X + 10, Y: row.Y + row.H/2}, 80, 0)
	if after := treeBand(a, tt, row); bytes.Equal(before, after) {
		t.Error("the tree did not scroll sideways for a name wider than it")
	}

	// A name that fits stays where it is: there is nothing to scroll.
	a, tt = tree(t, "Trips")
	row, ok = tt.Find("Trips")
	if !ok {
		t.Fatalf("the folder's row is not shown: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: row.X + 10, Y: row.Y + row.H/2})
	before = treeBand(a, tt, row)
	tt.Scroll(ui.Point{X: row.X + 10, Y: row.Y + row.H/2}, 80, 0)
	if after := treeBand(a, tt, row); !bytes.Equal(before, after) {
		t.Error("the tree scrolled sideways for a name that fits")
	}
}

func TestRailSwitchesViews(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	if a.mode != viewFolders {
		t.Fatalf("the window starts in view %d, want the folders view", a.mode)
	}
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewSearch {
		t.Fatalf("clicking the magnifier shows view %d, want the search", a.mode)
	}
	if err := tt.Click("Single image"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewSingle || !tt.HasText("No image opened") {
		t.Fatalf("clicking the eye shows view %d with %q, want the single view and how to open an image", a.mode, tt.Texts())
	}
	if _, ok := tt.Find(rootName(root)); ok {
		t.Error("the tree still shows in the single image view")
	}
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewFolders || !tt.HasText("alpha.png") || !tt.HasText("beta.png") {
		t.Fatalf("clicking the folders button shows view %d with %q, want its images", a.mode, tt.Texts())
	}
}

func TestSingleViewOpensPhoto(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	// A double click opens that photo alone, with a tag for it.
	cell, ok := tt.Find("beta.png")
	if !ok {
		t.Fatalf("the image cell is not shown: %q", tt.Texts())
	}
	doubleClick(tt, cell.Center())
	if a.mode != viewSingle || a.single != 1 || !tt.HasText("beta.png") {
		t.Errorf("double clicking beta.png shows view %d image %d: %q", a.mode, a.single, tt.Texts())
	}
	if len(a.history) != 1 || a.history[0] != a.photos[1].path {
		t.Errorf("the history is %v, want beta.png alone", a.history)
	}

	// Choosing another photo in the folders view does not open it: the
	// eye shows the tag the single view was on.
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("alpha.png"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewFolders {
		t.Fatalf("choosing alpha.png shows view %d, want the folders view", a.mode)
	}
	if err := tt.Click("Single image"); err != nil {
		t.Fatal(err)
	}
	if a.single != 1 || !tt.HasText("beta.png") {
		t.Errorf("the eye shows image %d: %q, want the tag's beta.png", a.single, tt.Texts())
	}
}

// The single image view's footer tells where the photo is in its folder,
// below it rather than over it, and follows the arrows.
func TestSingleViewFooterTellsImagePlace(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	writePNG(t, filepath.Join(root, "gamma.png"), color.RGBA{B: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	openCell(t, tt, "beta.png")
	tt.Frame()
	p := a.singlePhoto()
	want := fmt.Sprintf("2/3  %dx%d  %s  %s", p.width, p.height, byteSize(p.size), p.name)
	footer, ok := tt.Find(want)
	if !ok {
		t.Fatalf("the view does not tell beta.png's path, dimensions, size and place: %q", tt.Texts())
	}
	if footer.Y < 500 {
		t.Errorf("the image's details are at %v, want the view's bottom", footer)
	}

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("3/3") {
		t.Errorf("the right arrow does not tell gamma.png's place: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if !tt.HasText("1/3") {
		t.Errorf("the left arrows do not tell alpha.png's place: %q", tt.Texts())
	}
}

// The single image view's footer counts the photo among its own folder's
// images, not among the search results the view steps through.
func TestSingleViewFooterCountsItsOwnFolder(t *testing.T) {
	root := t.TempDir()
	trips := filepath.Join(root, "Trips")
	if err := os.Mkdir(trips, 0o755); err != nil {
		t.Fatal(err)
	}
	alpha := filepath.Join(root, "alpha.png")
	beach, sunset := filepath.Join(trips, "beach.png"), filepath.Join(trips, "sunset.png")
	writePNG(t, alpha, color.RGBA{R: 255, A: 255})
	writePNG(t, beach, color.RGBA{B: 255, A: 255})
	writePNG(t, sunset, color.RGBA{G: 255, A: 255})

	a := syncApp(root)
	a.setMode(viewSearch)
	a.setResults([]searchResult{
		{photo: newPhoto(sunset, "sunset.png", 0)},
		{photo: newPhoto(alpha, "alpha.png", 0)},
		{photo: newPhoto(beach, "beach.png", 0)},
	}, 3)
	tt := newTester(t, a.view, 1000, 640)
	tt.Frame()

	openCell(t, tt, "sunset.png")
	tt.Frame()
	if !tt.HasText("2/2") {
		t.Errorf("the view does not count sunset.png in Trips: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("1/1") {
		t.Errorf("the view does not count alpha.png in the root folder: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("1/2") {
		t.Errorf("the view does not count beach.png in Trips: %q", tt.Texts())
	}
}

func TestTagsSurviveOpeningAnotherFolder(t *testing.T) {
	root := t.TempDir()
	trips := filepath.Join(root, "Trips")
	if err := os.Mkdir(trips, 0o755); err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(trips, "beach.png"), color.RGBA{B: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	// Open alpha.png: it becomes the only tag.
	openCell(t, tt, "alpha.png")
	if len(a.history) != 1 || a.history[0] != a.photos[0].path {
		t.Fatalf("the history is %v, want alpha.png alone", a.history)
	}

	// Choosing another folder and opening its image adds a tag rather
	// than clearing the ones opened before.
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Trips"); err != nil {
		t.Fatal(err)
	}
	openCell(t, tt, "beach.png")
	if len(a.history) != 2 {
		t.Fatalf("opening an image in another folder cleared the tags: %v", a.history)
	}
	if base := filepath.Base(a.history[0]); base != "alpha.png" {
		t.Errorf("the first tag is %q, want alpha.png", base)
	}
	if base := filepath.Base(a.history[1]); base != "beach.png" {
		t.Errorf("the second tag is %q, want beach.png", base)
	}
	if !tt.HasText("alpha.png") || !tt.HasText("beach.png") {
		t.Errorf("the header does not show both tags: %q", tt.Texts())
	}

	// The old tag goes back to its folder and shows its photo.
	if err := tt.Click("alpha.png"); err != nil {
		t.Fatal(err)
	}
	if a.selected != root {
		t.Errorf("choosing alpha.png's tag shows folder %q, want %q", a.selected, root)
	}
	if a.single < 0 || a.single >= len(a.photos) || a.photos[a.single].name != "alpha.png" {
		t.Fatalf("choosing alpha.png's tag shows image %d: %v", a.single, a.photos)
	}
	if a.tag != 0 {
		t.Errorf("the current tag is %d, want alpha.png's", a.tag)
	}
}

func TestArrowsRenameCurrentTagOnly(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	writePNG(t, filepath.Join(root, "gamma.png"), color.RGBA{B: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	// Show alpha, then beta from the folders view: each opens a tag.
	openCell(t, tt, "alpha.png")
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	openCell(t, tt, "beta.png")
	if len(a.history) != 2 || a.tag != 1 {
		t.Fatalf("the history is %v, tag %d, want both photos tagged at the second", a.history, a.tag)
	}

	// Stepping onto a photo another tag shows renames the current tag,
	// not that tag.
	tt.Key(0, ui.KeyLeft)
	if a.single != 0 {
		t.Errorf("the left arrow shows image %d, want alpha.png", a.single)
	}
	if len(a.history) != 2 || a.tag != 1 || a.history[1] != a.photos[0].path {
		t.Errorf("the current tag did not change to alpha.png: tag %d, %v", a.tag, a.history)
	}
	if !tt.HasText("alpha.png") {
		t.Errorf("the current tag's name is not shown: %q", tt.Texts())
	}

	// The arrows keep renaming the same tag as they step.
	tt.Key(0, ui.KeyRight)
	if a.single != 1 || a.tag != 1 || a.history[1] != a.photos[1].path {
		t.Errorf("the right arrow shows image %d, tag %d, %v", a.single, a.tag, a.history)
	}
	tt.Key(0, ui.KeyRight)
	if a.single != 2 || a.tag != 1 || a.history[1] != a.photos[2].path {
		t.Errorf("the right arrow shows image %d, tag %d, %v", a.single, a.tag, a.history)
	}
	if _, ok := tt.Find("beta.png"); ok {
		t.Errorf("the renamed tag still shows beta.png: %q", tt.Texts())
	}
}

func TestClosingTags(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	// Show alpha, then beta from the folders view: each opens a tag.
	openCell(t, tt, "alpha.png")
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	openCell(t, tt, "beta.png")
	if len(a.history) != 2 || a.tag != 1 {
		t.Fatalf("the history is %v, tag %d, want both photos tagged at the second", a.history, a.tag)
	}

	// Each tag shows its close icon on its right.
	name, ok := tt.Find("alpha.png")
	if !ok {
		t.Fatalf("alpha.png's tag is not shown: %q", tt.Texts())
	}
	close, ok := tt.Find("Close alpha.png")
	if !ok {
		t.Fatalf("alpha.png's close icon is not shown: %q", tt.Texts())
	}
	if close.X < name.X+name.W-1 || close.Y > 50 {
		t.Errorf("the close icon is at %v, want the tag's right in the header", close)
	}

	// Closing another tag drops it, with its view, and leaves the photo
	// the view shows.
	if err := tt.Click("Close alpha.png"); err != nil {
		t.Fatal(err)
	}
	if len(a.history) != 1 || a.history[0] != a.photos[1].path {
		t.Errorf("closing alpha.png's tag leaves %v, want beta.png alone", a.history)
	}
	if len(a.tagViews) != 1 {
		t.Errorf("%d tag views for %d tags", len(a.tagViews), len(a.history))
	}
	if a.tag != 0 || a.single != 1 {
		t.Errorf("closing alpha.png's tag shows image %d with tag %d, want beta.png", a.single, a.tag)
	}
	if _, ok := tt.Find("alpha.png"); ok {
		t.Errorf("the closed tag still shows: %q", tt.Texts())
	}

	// Escape closes the current tag, the last, and returns to the folders view.
	tt.Key(0, ui.KeyEscape)
	if len(a.history) != 0 || a.tag != -1 {
		t.Errorf("closing the last tag leaves %v with tag %d", a.history, a.tag)
	}
	if a.mode != viewFolders {
		t.Errorf("closing the last tag shows view %d, want the folders view", a.mode)
	}
}

func TestTagContextMenuClosesTags(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	writePNG(t, filepath.Join(root, "gamma.png"), color.RGBA{B: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)

	// Open the three photos, each with its own tag; the last one shows.
	for i := range a.photos {
		a.showPhotoAt(i)
	}
	tt.Frame()
	if len(a.history) != 3 || a.tag != 2 {
		t.Fatalf("the history is %v with tag %d, want all three photos", a.history, a.tag)
	}

	// A tag's menu closes it, the ones beside it, or those to its right.
	if err := tt.RightClick("beta.png"); err != nil {
		t.Fatal(err)
	}
	menu := tt.Menu()
	if want := []string{"Close", "Close others", "Close to the Right"}; !slices.Equal(menu, want) {
		t.Fatalf("the tag's menu is %q, want %q", menu, want)
	}
	if err := tt.ChooseMenuItem("Close to the Right"); err != nil {
		t.Fatal(err)
	}
	if len(a.history) != 2 || filepath.Base(a.history[0]) != "alpha.png" || filepath.Base(a.history[1]) != "beta.png" {
		t.Errorf("Close to the Right leaves %v, want alpha.png and beta.png", a.history)
	}
	if a.tag != 1 || a.singlePhoto() == nil || a.singlePhoto().name != "beta.png" {
		t.Errorf("Close to the Right shows tag %d with %v, want beta.png", a.tag, a.singlePhoto())
	}
	if len(a.tagViews) != 2 {
		t.Errorf("%d tag views for %d tags", len(a.tagViews), len(a.history))
	}

	// Close others keeps the tag the menu opened on.
	a.showPhotoAt(2)
	tt.Frame()
	if err := tt.RightClick("alpha.png"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Close others"); err != nil {
		t.Fatal(err)
	}
	if len(a.history) != 1 || filepath.Base(a.history[0]) != "alpha.png" {
		t.Errorf("Close others leaves %v, want alpha.png alone", a.history)
	}
	if a.tag != 0 || a.singlePhoto() == nil || a.singlePhoto().name != "alpha.png" {
		t.Errorf("Close others shows tag %d with %v, want alpha.png", a.tag, a.singlePhoto())
	}
	if len(a.tagViews) != 1 || a.mode != viewSingle {
		t.Errorf("Close others leaves %d tag views in view %d", len(a.tagViews), a.mode)
	}

	// With one tag left, the menu items that would close nothing are disabled.
	if err := tt.RightClick("alpha.png"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Close others"); err == nil {
		t.Error("Close others is enabled with one tag")
	}
	if err := tt.ChooseMenuItem("Close to the Right"); err == nil {
		t.Error("Close to the Right is enabled on the last tag")
	}
	if err := tt.ChooseMenuItem("Close"); err != nil {
		t.Fatal(err)
	}
	if len(a.history) != 0 || a.tag != -1 || a.mode != viewFolders {
		t.Errorf("Close leaves %v with tag %d in view %d, want the folders view", a.history, a.tag, a.mode)
	}
}

func TestSingleImageZoomsAndPans(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)
	openCell(t, tt, "alpha.png")
	tt.Frame()
	room := a.singleRef.Bounds()
	if room.W <= 0 || room.H <= 0 {
		t.Fatalf("the single image view has no room: %v", room)
	}
	cx, cy := room.X+room.W/2, room.Y+room.H/2
	view := singleViewNow(t, a)

	if view.zoom != minSingleZoom || view.scroll.X() != 0 || view.scroll.Y() != 0 {
		t.Fatalf("the photo shows at %v scrolled to %v, want it fitting", view.zoom, view.scroll)
	}
	// Fitting, there is nowhere to scroll and no bar.
	tt.Press(ui.Point{X: cx - 100, Y: cy - 100}, 0)
	tt.MoveTo(ui.Point{X: cx - 60, Y: cy - 60})
	tt.Release(ui.Point{X: cx - 60, Y: cy - 60})
	if view.scroll.X() != 0 || view.scroll.Y() != 0 || view.scroll.MaxX() != 0 || view.scroll.MaxY() != 0 {
		t.Errorf("a fitting photo scrolls to %v, with max %v/%v", view.scroll, view.scroll.MaxX(), view.scroll.MaxY())
	}

	// A notch zooms about the pointer: at the center the photo stays
	// centered in its content.
	tt.Wheel(ui.Point{X: cx, Y: cy}, 0, -1, false, 0)
	if view.zoom != singleZoomStep {
		t.Fatalf("a notch zooms to %v, want %v", view.zoom, singleZoomStep)
	}
	cw, ch, _, _ := singleContentSize(a.singleSource(), view.zoom, room.W, room.H)
	if want := (cw - room.W) / 2; view.scroll.X() != want {
		t.Errorf("zooming at the center scrolls to %v, want %v", view.scroll.X(), want)
	}
	if want := (ch - room.H) / 2; view.scroll.Y() != want {
		t.Errorf("zooming at the center scrolls to %v, want %v", view.scroll.Y(), want)
	}
	// The content exceeds the room, so its scroll bars show and scroll.
	tt.Frame()
	if view.scroll.MaxX() <= 0 || view.scroll.MaxY() <= 0 {
		t.Fatalf("a zoomed photo does not overflow: max %v/%v", view.scroll.MaxX(), view.scroll.MaxY())
	}
	tt.MoveTo(ui.Point{X: room.X + room.W - 6, Y: cy})
	if got := tt.Cursor(); got != style.CursorDefault {
		t.Errorf("the scroll bar at the room's edge has cursor %v, want the default", got)
	}
	tt.MoveTo(ui.Point{X: cx, Y: cy})

	// Off center, the photo moves the other way so what showed under the
	// pointer stays there, and a touchpad's scroll scrolls it.
	x0 := view.scroll.X()
	tt.Wheel(ui.Point{X: cx + 100, Y: cy}, 0, -1, false, 0)
	if view.scroll.X() <= x0 {
		t.Errorf("zooming right of the center scrolls to %v, want more than %v", view.scroll.X(), x0)
	}
	x0, y0 := view.scroll.X(), view.scroll.Y()
	tt.Scroll(ui.Point{X: cx, Y: cy}, 0, 50)
	if view.scroll.Y() != y0+50 {
		t.Errorf("a touchpad's scroll moves to %v, want %v", view.scroll.Y(), y0+50)
	}

	// A drag moves it, as far as its zoom leaves past the room's edges.
	x0, y0 = view.scroll.X(), view.scroll.Y()
	tt.Press(ui.Point{X: cx + 20, Y: cy + 20}, 0)
	tt.MoveTo(ui.Point{X: cx - 10, Y: cy})
	tt.Release(ui.Point{X: cx - 10, Y: cy})
	if view.scroll.X() != x0+30 || view.scroll.Y() != y0+20 {
		t.Errorf("dragging (-30, -20) scrolls to %v/%v, want %v/%v", view.scroll.X(), view.scroll.Y(), x0+30, y0+20)
	}

	// A pinch zooms too, and the wheel stops at the limits.
	zoom := view.zoom
	tt.Pinch(ui.Point{X: cx, Y: cy}, 2)
	if view.zoom <= zoom {
		t.Errorf("a pinch left the zoom at %v", view.zoom)
	}
	for range 20 {
		tt.Wheel(ui.Point{X: cx, Y: cy}, 0, -1, false, 0)
	}
	if view.zoom != maxSingleZoom {
		t.Errorf("zooming in ends at %v, want %v", view.zoom, maxSingleZoom)
	}
	for range 20 {
		tt.Wheel(ui.Point{X: cx, Y: cy}, 0, 1, false, 0)
	}
	if view.zoom != minSingleZoom || view.scroll.X() != 0 || view.scroll.Y() != 0 {
		t.Errorf("zooming out leaves %v scrolled to %v, want it fitting", view.zoom, view.scroll)
	}

	// A double click fits the photo again.
	tt.Wheel(ui.Point{X: cx + 80, Y: cy + 60}, 0, -1, false, 0)
	if view.zoom == minSingleZoom {
		t.Fatal("the wheel did not zoom the photo")
	}
	doubleClick(tt, ui.Point{X: cx, Y: cy})
	if view.zoom != minSingleZoom || view.scroll.X() != 0 || view.scroll.Y() != 0 {
		t.Errorf("a double click leaves %v scrolled to %v, want it fitting", view.zoom, view.scroll)
	}
}

func TestSingleImageZoomResetsOnArrows(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)
	openCell(t, tt, "alpha.png")
	tt.Wheel(ui.Point{X: 700, Y: 400}, 0, -1, false, 0)
	view := singleViewNow(t, a)
	if view.zoom == minSingleZoom {
		t.Fatal("the wheel did not zoom the photo")
	}
	// The arrows step to another image, which shows fitting.
	tt.Key(0, ui.KeyRight)
	if a.single != 1 {
		t.Fatalf("the right arrow shows image %d, want beta.png", a.single)
	}
	if got := singleViewNow(t, a); got.zoom != minSingleZoom || got.scroll.X() != 0 || got.scroll.Y() != 0 {
		t.Errorf("another photo shows at %v scrolled to %v, want it fitting", got.zoom, got.scroll)
	}
}

func TestSingleImageKeepsZoomPerTag(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, filepath.Join(root, "beta.png"), color.RGBA{G: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)
	openCell(t, tt, "alpha.png")
	tt.Wheel(ui.Point{X: 700, Y: 400}, 0, -1, false, 0)
	view := singleViewNow(t, a)
	zoom, scroll := view.zoom, view.scroll.X()
	if zoom == minSingleZoom {
		t.Fatal("the wheel did not zoom the photo")
	}

	// Leaving the view and coming back keeps where the photo was.
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Single image"); err != nil {
		t.Fatal(err)
	}
	if got := singleViewNow(t, a); got.zoom != zoom || got.scroll.X() != scroll {
		t.Errorf("the photo shows at %v scrolled to %v again, want %v/%v", got.zoom, got.scroll.X(), zoom, scroll)
	}

	// Another photo opens as another tag, fitting on its own: the first
	// tag keeps where its photo was.
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	cell, ok := tt.Find("beta.png")
	if !ok {
		t.Fatalf("the image cell is not shown: %q", tt.Texts())
	}
	doubleClick(tt, cell.Center())
	if a.single != 1 {
		t.Fatalf("double clicking beta.png shows image %d, want 1", a.single)
	}
	if len(a.tagViews) != 2 {
		t.Fatalf("%d tags for the two photos", len(a.tagViews))
	}
	if got := a.tagViews[0]; got.zoom != zoom || got.scroll.X() != scroll {
		t.Errorf("alpha.png kept at %v scrolled to %v, want %v/%v", got.zoom, got.scroll.X(), zoom, scroll)
	}
	if got := singleViewNow(t, a); got.zoom != minSingleZoom || got.scroll.X() != 0 {
		t.Errorf("beta.png shows at %v scrolled to %v, want it fitting", got.zoom, got.scroll.X())
	}

	// Back to a tag, where its photo was is where it shows again.
	tt.Wheel(ui.Point{X: 700, Y: 400}, 0, -1, false, 0)
	tt.Wheel(ui.Point{X: 700, Y: 400}, 0, -1, false, 0)
	betaZoom := singleViewNow(t, a).zoom
	if err := tt.Click("alpha.png"); err != nil {
		t.Fatal(err)
	}
	if got := singleViewNow(t, a); got.zoom != zoom || got.scroll.X() != scroll {
		t.Errorf("alpha.png shows at %v scrolled to %v again, want %v/%v", got.zoom, got.scroll.X(), zoom, scroll)
	}
	if err := tt.Click("beta.png"); err != nil {
		t.Fatal(err)
	}
	if got := singleViewNow(t, a); got.zoom != betaZoom {
		t.Errorf("beta.png shows at %v again, want %v", got.zoom, betaZoom)
	}
}

func TestSearchViewFindsImages(t *testing.T) {
	root := t.TempDir()
	found := filepath.Join(root, "beta.png")
	writePNG(t, found, color.RGBA{G: 255, A: 255})

	var got struct{ method, path, accept, query, scope, page string }
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = struct{ method, path, accept, query, scope, page string }{
			r.Method, r.URL.Path, r.Header.Get("Accept"),
			r.URL.Query().Get("query"), r.URL.Query().Get("scope"), r.URL.Query().Get("page"),
		}
		pages = append(pages, got.page)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"list":[{"path":%q,"score":0.75}],"total":1}`, found)
	}))
	defer srv.Close()

	a := syncApp(root)
	gmbdAt(a, srv.URL)
	a.setSearchQuery("beta")
	a.setSearchScope(root)
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}
	if got.method != http.MethodGet || got.path != "/search" || got.accept != "application/json" ||
		got.query != "beta" || got.scope != root || got.page != "1" {
		t.Errorf("the search sent %+v, want GET /search?query=beta&scope=%s&page=1", got, root)
	}
	if len(a.searchResults) != 1 || a.searchResults[0].photo.path != found {
		t.Fatalf("the search found %v, want %q", a.searchResults, found)
	}
	if !tt.HasText("0.750") || !tt.HasText("Showing 1/1") {
		t.Errorf("the view does not show the result and its count: %q", tt.Texts())
	}
	if tt.HasText("Next page") || tt.HasText("Previous page") {
		t.Errorf("the view still shows a paginator: %q", tt.Texts())
	}
	if !slices.Equal(pages, []string{"1"}) {
		t.Errorf("the search asked for pages %v, want one", pages)
	}
}

func TestSearchViewPicksImageAsQuery(t *testing.T) {
	root := t.TempDir()
	image := filepath.Join(root, "query.png")
	writePNG(t, image, color.RGBA{R: 255, A: 255})
	searcher := &pageSearcher{pages: [][]string{{image}}, total: 1}

	a := syncApp(root)
	a.searcher = searcher
	a.pickImage = func(*mygo.Window) ([]string, error) {
		return []string{image}, nil
	}
	a.showSearch()
	tt := newTester(t, a.view, 1000, 640)

	if _, ok := tt.Find("Search by image"); !ok {
		t.Fatalf("the empty query shows %q, want the picture icon", tt.Texts())
	}
	if err := tt.Click("Search by image"); err != nil {
		t.Fatal(err)
	}
	if a.searchQuery != image {
		t.Errorf("the query is %q, want the picked image %q", a.searchQuery, image)
	}
	if len(searcher.asked) != 0 || a.searchResults != nil {
		t.Errorf("picking %s ran the search: it asked for pages %v", image, searcher.asked)
	}
	if _, ok := tt.Find("Search by image"); ok {
		t.Error("the picture icon still shows while the query holds an image")
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(searcher.asked, []int{1}) {
		t.Errorf("Submit asked for pages %v, want page 1", searcher.asked)
	}
	if len(a.searchResults) != 1 || a.searchResults[0].photo.path != image {
		t.Errorf("the picked image found %v, want the search to run on Submit", a.searchResults)
	}
}

func TestFolderImageMenuSearchesByImage(t *testing.T) {
	root := t.TempDir()
	image := filepath.Join(root, "beach.png")
	writePNG(t, image, color.RGBA{B: 255, A: 255})
	searcher := &pageSearcher{pages: [][]string{{image}}, total: 1}

	a := syncApp(root)
	a.searcher = searcher
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.RightClick("beach.png"); err != nil {
		t.Fatal(err)
	}
	menu := tt.Menu()
	searchAt, indexAt := slices.Index(menu, "Search"), slices.Index(menu, "Index")
	if searchAt < 0 {
		t.Fatalf("the image's menu is %q, want a Search item", menu)
	}
	if indexAt < 0 || searchAt > indexAt {
		t.Errorf("the image's menu is %q, want Search over Index", menu)
	}
	if err := tt.ChooseMenuItem("Search"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewSearch || a.searchQuery != image {
		t.Errorf("Search opened view %d with query %q, want the search view with %q",
			a.mode, a.searchQuery, image)
	}
	if len(searcher.queries) != 0 {
		t.Errorf("Search asked for %q, want no search until Submit", searcher.queries)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(searcher.queries, []string{image}) {
		t.Errorf("Submit asked for %q, want the image alone", searcher.queries)
	}
	if len(a.searchResults) != 1 || a.searchResults[0].photo.path != image {
		t.Errorf("the search by %s found %v", image, a.searchResults)
	}
}

func TestSearchResultMenuSearchesByImage(t *testing.T) {
	root := t.TempDir()
	image := filepath.Join(root, "beach.png")
	writePNG(t, image, color.RGBA{B: 255, A: 255})
	searcher := &pageSearcher{pages: [][]string{{image}}, total: 1}

	a := syncApp(root)
	a.searcher = searcher
	a.setSearchQuery("beach")
	a.showSearch()
	a.runSearch()
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.RightClick("beach.png"); err != nil {
		t.Fatal(err)
	}
	menu := tt.Menu()
	openAt, searchAt := slices.Index(menu, "Open"), slices.Index(menu, "Search")
	if searchAt < 0 {
		t.Fatalf("the result's menu is %q, want a Search item", menu)
	}
	if openAt < 0 || searchAt < openAt {
		t.Errorf("the result's menu is %q, want Search below Open", menu)
	}
	if err := tt.ChooseMenuItem("Search"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewSearch || a.searchQuery != image {
		t.Errorf("Search opened view %d with query %q, want the search view with %q",
			a.mode, a.searchQuery, image)
	}
	if !slices.Equal(searcher.queries, []string{"beach"}) {
		t.Errorf("Search asked for %q, want no search until Submit", searcher.queries)
	}
}

func TestSingleImageMenuSearchesByImage(t *testing.T) {
	root := t.TempDir()
	image := filepath.Join(root, "beach.png")
	writePNG(t, image, color.RGBA{B: 255, A: 255})
	searcher := &pageSearcher{pages: [][]string{{image}}, total: 1}

	a := syncApp(root)
	a.searcher = searcher
	tt := newTester(t, a.view, 1000, 640)
	openCell(t, tt, "beach.png")
	if a.mode != viewSingle {
		t.Fatalf("opening beach.png shows view %d, want the single view", a.mode)
	}
	tt.RightClickAt(ui.Point{X: 500, Y: 400})
	menu := tt.Menu()
	if !slices.Contains(menu, "Search") {
		t.Fatalf("the single view's menu is %q, want a Search item", menu)
	}
	if err := tt.ChooseMenuItem("Search"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewSearch || a.searchQuery != image {
		t.Errorf("Search opened view %d with query %q, want the search view with %q",
			a.mode, a.searchQuery, image)
	}
	if len(searcher.queries) != 0 {
		t.Errorf("Search asked for %q, want no search until Submit", searcher.queries)
	}
}

func TestSearchViewLoadsMoreAtTheEnd(t *testing.T) {
	root := t.TempDir()
	const total = 2*searchPageSize + 5
	for i := 0; i < total; i++ {
		writePNG(t, filepath.Join(root, fmt.Sprintf("img%02d.png", i)), color.RGBA{A: 255})
	}
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		asked = append(asked, page)
		count := searchPageSize
		switch page {
		case "3":
			count = total - 2*searchPageSize
		default:
			if page != "1" && page != "2" {
				count = 0
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"list":[`)
		for i := 0; i < count; i++ {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			n := 0
			switch page {
			case "1":
				n = i
			case "2":
				n = searchPageSize + i
			default:
				n = 2*searchPageSize + i
			}
			path := filepath.Join(root, fmt.Sprintf("img%02d.png", n))
			fmt.Fprintf(w, `{"path":%q,"score":0.5}`, path)
		}
		fmt.Fprintf(w, `],"total":%d}`, total)
	}))
	defer srv.Close()

	a := syncApp(root)
	gmbdAt(a, srv.URL)
	a.setSearchQuery("pictures")
	a.setSearchScope(root)
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}
	if len(a.searchResults) != searchPageSize {
		t.Fatalf("the first page holds %d results, want %d", len(a.searchResults), searchPageSize)
	}
	if !tt.HasText(fmt.Sprintf("Showing %d/%d", searchPageSize, total)) {
		t.Errorf("the view does not show the count: %q", tt.Texts())
	}
	if !slices.Equal(asked, []string{"1"}) {
		t.Fatalf("the view asked for pages %v before a scroll, want one", asked)
	}

	// Scrolling near the end asks for the page after it.
	tt.MoveTo(ui.Point{X: 500, Y: 400})
	tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 10000)
	for range 10 {
		tt.Frame()
		if len(a.searchResults) > searchPageSize {
			break
		}
	}
	if len(a.searchResults) != 2*searchPageSize {
		t.Fatalf("the end loaded %d results, want %d", len(a.searchResults), 2*searchPageSize)
	}

	// The new end loads the rest.
	a.searchScroll.ScrollTo(0, a.searchScroll.MaxY()-a.cellHeight/2)
	for range 10 {
		tt.Frame()
		if len(a.searchResults) == total {
			break
		}
	}
	if len(a.searchResults) != total || !slices.Equal(asked, []string{"1", "2", "3"}) {
		t.Fatalf("the search loaded %d results from pages %v, want %d from 1, 2, 3",
			len(a.searchResults), asked, total)
	}
	if !tt.HasText(fmt.Sprintf("Showing %d/%d", total, total)) {
		t.Errorf("the view does not show the count loaded: %q", tt.Texts())
	}
}

func TestSearchViewFillsAViewportWithoutScroll(t *testing.T) {
	root := t.TempDir()
	const total = searchPageSize + 10
	var pages [][]string
	for i := 0; i < total; i++ {
		path := filepath.Join(root, fmt.Sprintf("img%02d.png", i))
		writePNG(t, path, color.RGBA{A: 255})
		if i%searchPageSize == 0 {
			pages = append(pages, nil)
		}
		pages[len(pages)-1] = append(pages[len(pages)-1], path)
	}
	searcher := &pageSearcher{pages: pages, total: total}
	a := syncApp(root)
	a.searcher = searcher
	a.setSearchQuery("pictures")
	a.setMode(viewSearch)
	a.runSearch()
	tt := newTester(t, a.view, 2000, 2000)
	for range 10 {
		tt.Frame()
		if len(a.searchResults) == total {
			break
		}
	}
	if len(a.searchResults) != total || !slices.Equal(searcher.asked, []int{1, 2}) {
		t.Fatalf("the view loaded %d results from pages %v, want %d from 1, 2",
			len(a.searchResults), searcher.asked, total)
	}
}

func TestFoldersAndSearchKeepOwnState(t *testing.T) {
	root := t.TempDir()
	alpha := filepath.Join(root, "alpha.png")
	beta := filepath.Join(root, "beta.png")
	writePNG(t, alpha, color.RGBA{R: 255, A: 255})
	writePNG(t, beta, color.RGBA{G: 255, A: 255})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"list":[{"path":%q,"score":0.6},{"path":%q,"score":0.5}],"total":2}`,
			alpha, beta)
	}))
	defer srv.Close()

	// Both views list images, each with the item it chose.
	a := syncApp(root)
	gmbdAt(a, srv.URL)
	a.setSearchQuery("beta")
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.Click("alpha.png"); err != nil {
		t.Fatal(err)
	}
	if got := a.items[a.chosen].name; got != "alpha.png" {
		t.Fatalf("the folders view chose %q, want alpha.png", got)
	}

	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("beta.png"); err != nil {
		t.Fatal(err)
	}
	if a.searchChosen != 1 {
		t.Fatalf("the search chose result %d, want beta.png's, the second", a.searchChosen)
	}
	if a.chosen != 0 || a.items[a.chosen].name != "alpha.png" {
		t.Errorf("the search changed the folders view's choice to %q", a.items[a.chosen].name)
	}

	// Back in the folders view, each view keeps its own choice.
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if a.searchChosen != 1 || a.chosen != 0 || a.items[a.chosen].name != "alpha.png" {
		t.Errorf("the folders view shows choices %d and %d, want each view to keep its own",
			a.chosen, a.searchChosen)
	}
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if a.searchChosen != 1 || !tt.HasText("beta.png") {
		t.Errorf("the search view lost its choice %d: %q", a.searchChosen, tt.Texts())
	}
}

func TestSearchResultShowsItsFolderInTheFoldersView(t *testing.T) {
	root := t.TempDir()
	trips := filepath.Join(root, "Trips")
	if err := os.Mkdir(trips, 0o755); err != nil {
		t.Fatal(err)
	}
	beach := filepath.Join(trips, "beach.png")
	sunset := filepath.Join(trips, "sunset.png")
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, beach, color.RGBA{B: 255, A: 255})
	writePNG(t, sunset, color.RGBA{G: 255, B: 255, A: 255})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"list":[{"path":%q,"score":0.6},{"path":%q,"score":0.5}],"total":2}`,
			beach, sunset)
	}))
	defer srv.Close()

	a := syncApp(root)
	gmbdAt(a, srv.URL)
	a.setSearchQuery("beach")
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}

	// Doubling onto a result shows it alone, stepping through the results.
	cell, ok := tt.Find("beach.png")
	if !ok {
		t.Fatalf("the result is not shown: %q", tt.Texts())
	}
	doubleClick(tt, cell.Center())
	if a.mode != viewSingle {
		t.Fatalf("double clicking a result shows view %d, want the single image", a.mode)
	}
	if p := a.singlePhoto(); p == nil || p.name != "beach.png" {
		t.Fatalf("the view shows %v, want beach.png", p)
	}
	if a.selected != root {
		t.Errorf("the folders view shows folder %q, want %q", a.selected, root)
	}
	if len(a.photos) != 1 || a.photos[0].name != "alpha.png" {
		t.Errorf("the folders view's images are %v, want alpha.png alone", a.photos)
	}

	tt.Key(0, ui.KeyRight)
	if p := a.singlePhoto(); p == nil || p.name != "sunset.png" {
		t.Errorf("the right arrow shows %v, want the next result", p)
	}
	tt.Key(0, ui.KeyRight)
	if p := a.singlePhoto(); p == nil || p.name != "sunset.png" {
		t.Errorf("the arrow past the last result shows %v", p)
	}

	// The folders view shows the result's folder, with the result chosen.
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewFolders || a.selected != trips {
		t.Errorf("the folders view shows folder %q, want %q", a.selected, trips)
	}
	if a.chosen < 0 || a.chosen >= len(a.items) || a.items[a.chosen].name != "sunset.png" {
		t.Errorf("the folders view chose item %d, want sunset.png", a.chosen)
	}
	if !a.folderPick.selection.Has(a.items[a.chosen].path) || a.folderPick.selection.Len() != 1 {
		t.Errorf("the folders view shows %d items chosen, want sunset.png alone",
			a.folderPick.selection.Len())
	}
	if tt.HasText("alpha.png") || !tt.HasText("beach.png") {
		t.Errorf("the folders view shows %q, want the Trips folder", tt.Texts())
	}
}

func TestFoldersViewChoosesTheResultItsFolderShows(t *testing.T) {
	root := t.TempDir()
	beta := filepath.Join(root, "beta.png")
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	writePNG(t, beta, color.RGBA{G: 255, A: 255})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"list":[{"path":%q,"score":0.6}],"total":1}`, beta)
	}))
	defer srv.Close()

	// The result is in the folder the folders view already shows.
	a := syncApp(root)
	gmbdAt(a, srv.URL)
	a.setSearchQuery("beta")
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}
	cell, ok := tt.Find("beta.png")
	if !ok {
		t.Fatalf("the result is not shown: %q", tt.Texts())
	}
	doubleClick(tt, cell.Center())
	if a.mode != viewSingle {
		t.Fatalf("double clicking the result shows view %d, want the single image", a.mode)
	}

	// Folders shows that folder, with the result chosen in its grid.
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if a.mode != viewFolders || a.selected != root {
		t.Errorf("the folders view shows folder %q, want %q", a.selected, root)
	}
	if a.chosen < 0 || a.chosen >= len(a.items) || a.items[a.chosen].name != "beta.png" {
		t.Errorf("the folders view chose item %d, want beta.png", a.chosen)
	}
	if !a.folderPick.selection.Has(beta) || a.folderPick.selection.Len() != 1 {
		t.Errorf("the folders view shows %d items chosen, want beta.png alone",
			a.folderPick.selection.Len())
	}
}

func TestFoldersViewScrollsToTheResultItShows(t *testing.T) {
	root := t.TempDir()
	var far string
	for i := range 60 {
		path := filepath.Join(root, fmt.Sprintf("img%02d.png", i))
		writePNG(t, path, color.RGBA{R: 255, A: 255})
		if i == 45 {
			far = path
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"list":[{"path":%q,"score":0.6}],"total":1}`, far)
	}))
	defer srv.Close()

	a := syncApp(root)
	gmbdAt(a, srv.URL)
	a.setSearchQuery("far")
	tt := newTester(t, a.view, 1000, 640)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatal(err)
	}
	cell, ok := tt.Find("img45.png")
	if !ok {
		t.Fatalf("the result is not shown: %q", tt.Texts())
	}
	doubleClick(tt, cell.Center())
	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}

	// The image the folder shows at its end scrolled into view, rather
	// than the folder's first images.
	for range 5 {
		tt.Frame()
	}
	if a.chosen != 45 {
		t.Fatalf("the folders view chose item %d, want img45.png", a.chosen)
	}
	grid := a.gridEl.Bounds()
	chosen := a.folderPick.handles[a.items[a.chosen].path].Bounds()
	if chosen.H <= 0 || chosen.Y < grid.Y || chosen.Y+chosen.H > grid.Y+grid.H+1 {
		t.Errorf("the chosen cell %v is not in the grid's view %v", chosen, grid)
	}
}

// setResults makes the search view show results, as an answer does.
func (a *app) setResults(results []searchResult, total int) {
	a.searchResults = results
	a.searchTotal = total
	a.searchPick = newGridPick()
	a.touchSearch()
}

// setSearchGroup switches the results between the grid and the rows
// grouped by directory.
func (a *app) setSearchGroup(on bool) {
	a.searchGroup = on
	a.searchGroupSig.Set(on)
	if on {
		a.rebuildSearchGroups()
	}
}

// doubleClick clicks p twice, as the user opens an image with.
func doubleClick(tt *ui.Tester, p ui.Point) {
	tt.ClickAt(p)
	tt.ClickCount(p, 2)
}

// clickWith clicks s with modifier keys held, as a Cmd-click or a
// Shift-click does.
func clickWith(t *testing.T, tt *ui.Tester, mods ui.Modifiers, s string) error {
	t.Helper()
	tt.HoldModifiers(mods)
	defer tt.HoldModifiers(0)
	return tt.Click(s)
}

// newTester runs the app's view in a window, and checks when the test
// ends that the view neither read a signal where it would never update,
// wrote one outside a handler, nor started an effect that follows
// nothing.
func newTester(t *testing.T, view func(), w, h float32) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(view, w, h)
	t.Cleanup(func() {
		for _, u := range tt.Untracked() {
			t.Errorf("the view reads a signal it does not follow, at %s", u)
		}
		for _, u := range tt.OwnedWrites() {
			t.Errorf("the view writes a signal outside a handler, at %s", u)
		}
		for _, u := range tt.StaticEffects() {
			t.Errorf("an effect follows nothing, at %s", u)
		}
	})
	return tt
}

// The tree scrolls to the folder the folders view chose, so that a photo
// opened elsewhere shows its place among the folders.
func TestTreeScrollsToTheChosenFolder(t *testing.T) {
	root := t.TempDir()
	var dirs []string
	cur := root
	for i := range 30 {
		cur = filepath.Join(cur, "d"+string(rune('a'+i%26))+string(rune('a'+i/26)))
		if err := os.MkdirAll(cur, 0o755); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, cur)
	}
	target := dirs[20]
	writePNG(t, filepath.Join(target, "x.png"), color.RGBA{A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)
	a.selectDir(target)
	for range 4 {
		tt.Frame()
	}
	row, ok := tt.Find(rootName(target))
	if !ok {
		t.Fatalf("the tree does not show %q", rootName(target))
	}
	if row.Y < 0 || row.Y+row.H > 640 {
		t.Errorf("the tree shows the folder at %v, outside the window", row)
	}
}

// A tag kept where its photo was scrolled shows that part again when the
// view comes back to it: the container showing the photo scrolls there.
func TestSingleImageRestoresScrollOnReturn(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "alpha.png"), color.RGBA{R: 255, A: 255})
	a := syncApp(root)
	tt := newTester(t, a.view, 1000, 640)
	openCell(t, tt, "alpha.png")
	tt.Wheel(ui.Point{X: 700, Y: 400}, 0, -1, false, 0)
	tt.Frame()
	view := singleViewNow(t, a)
	want := view.scroll.X()
	if want == 0 {
		t.Fatal("the wheel did not zoom and scroll the photo")
	}

	if err := tt.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Single image"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		tt.Frame()
	}
	if got := a.currentTagView().scroll.state.X(); got != want {
		t.Errorf("the photo shows scrolled to %v again, want %v", got, want)
	}
}

func TestSearchShowsEmbeddingDownloadProgress(t *testing.T) {
	root := t.TempDir()
	a := syncApp(root)
	a.embedStatus = func() embedding.ServiceStatus {
		return embedding.ServiceStatus{
			Service:  "mbdx",
			Progress: "model.safetensors 45% 1.20G/2.75G",
			Starting: true,
		}
	}
	a.searchLoading = true
	a.searchErr = ""
	a.touchSearch()
	tt := newTester(t, a.searchView, 800, 600)
	if !tt.HasText("Downloading the embedding model…") {
		t.Errorf("the search page shows %q, want the model download title", tt.Texts())
	}
	if !tt.HasText("model.safetensors 45% 1.20G/2.75G") {
		t.Errorf("the search page shows %q, want the model download progress", tt.Texts())
	}
}
