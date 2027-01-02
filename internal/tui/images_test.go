package tui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/brndnsh-labs/tuirss/internal/images"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

func solid(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{30, 120, 200, 255})
		}
	}
	return img
}

// fakeSite serves images by path, without a network.
type fakeSite map[string]image.Image

func (f fakeSite) RoundTrip(r *http.Request) (*http.Response, error) {
	img, ok := f[r.URL.Path]
	if !ok {
		return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: http.NoBody}, nil
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(&b)}, nil
}

// runImages sends a message and then loads images until there are none left to
// load. It returns what was loaded, in order. Other commands (timers, mostly)
// are ignored.
func runImages(m *Model, msg tea.Msg) []string {
	_, cmd := m.Update(msg)
	return runCmd(m, cmd)
}

// runCmd runs commands side by side, like Bubble Tea does. It's done when no
// images are loading and only timers are left.
func runCmd(m *Model, cmd tea.Cmd) []string {
	var loaded []string
	msgs := make(chan tea.Msg, 1000)
	running := 0
	run := func(cmd tea.Cmd) {
		if cmd != nil {
			running++
			go func() { msgs <- cmd() }()
		}
	}
	run(cmd)
	giveUp := time.Now().Add(20 * time.Second)
	for running > 0 && len(loaded) < 500 {
		select {
		case msg := <-msgs:
			running--
			switch msg := msg.(type) {
			case tea.BatchMsg:
				for _, cmd := range msg {
					run(cmd)
				}
			case imageLoadedMsg, nextImagesMsg:
				if l, ok := msg.(imageLoadedMsg); ok {
					loaded = append(loaded, path.Base(l.src))
				}
				_, next := m.Update(msg)
				run(next)
			}
		case <-time.After(200 * time.Millisecond):
			if len(m.gfx.loading) == 0 || time.Now().After(giveUp) {
				return loaded
			}
		}
	}
	return loaded
}

// reveal waits until everything in view is drawn.
func reveal(m *Model) {
	for m.gfx.revealing {
		m.Update(revealMsg{})
	}
}

// drawn is how the images look on screen: the strips of each one put together.
func drawn(m *Model) []tea.Image {
	reveal(m)
	var out []tea.Image
	for _, img := range m.View().Images {
		if image.Rect(img.X, img.Y, img.X+img.Width, img.Y+img.Height).Intersect(*img.Clip).Empty() {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Y+out[n-1].Height == img.Y {
			out[n-1].Height += img.Height
			continue
		}
		out = append(out, img)
	}
	return out
}

// setupImages opens a local article containing a 400×300 image in a sixel
// terminal with 10×20 pixel cells.
func setupImages(t *testing.T) (*Model, string) {
	t.Helper()
	m, st := setup(t)
	ctx := context.Background()
	f, err := st.AddFeed(ctx, store.Feed{AccountID: "local", URL: "https://comics.example/feed", Title: "Comics"})
	if err != nil {
		t.Fatal(err)
	}
	src := "https://comics.example/strip.png"
	st.UpsertItems(ctx, f.ID, []store.Item{{
		GUID: "c1", Title: "Today's strip", URL: "https://comics.example/1", PublishedAt: time.Now().Add(time.Hour),
		Content: `<p>Intro text.</p><p><img src="` + src + `" alt="strip"></p><img src="https://comics.example/pixel.gif">` +
			"<p>" + strings.Repeat("After the comic there is a lot of text. ", 120) + "</p>",
	}})
	m.gfx.cache.Client = &http.Client{Transport: fakeSite{"/strip.png": solid(400, 300), "/pixel.gif": solid(1, 1)}}

	m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 10, CellHeight: 20})
	if !m.gfx.enabled() {
		t.Fatal("sixel + cell size should enable images")
	}
	press(m, "]") // Local; the comic is the newest item
	runImages(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.open == nil || m.open.Title != "Today's strip" {
		t.Fatalf("opened %+v", m.open)
	}
	return m, src
}

func TestImagePlacementAndScroll(t *testing.T) {
	m, src := setupImages(t)
	if len(m.gfx.place) != 1 {
		t.Fatalf("placements = %+v", m.gfx.place)
	}
	p := m.gfx.place[0]
	// 140-wide terminal: the measure fits 400px (40 cells) without scaling.
	if p.src != src || p.rows != 15 || p.cols != 40 {
		t.Fatalf("placement = %+v", p)
	}
	l := m.layout()
	left := l.sideW + 1 + l.listW + 1
	pad, _ := column(l.readerW)
	imgs := drawn(m)
	if len(imgs) != 1 || imgs[0].X != left+pad || imgs[0].Y != l.top+p.line || imgs[0].Width != 40 || imgs[0].Height != 15 {
		t.Fatalf("images = %+v", imgs)
	}
	if want := image.Rect(left, l.top, left+l.readerW, l.top+l.bodyH); *imgs[0].Clip != want {
		t.Errorf("clip = %v, want the reader pane %v", *imgs[0].Clip, want)
	}

	// Scrolled so the image starts above the pane: the clip cuts it off.
	m.reader.SetYOffset(p.line + 5)
	m.Update(nil)
	if imgs = drawn(m); len(imgs) != 1 || imgs[0].Y+imgs[0].Height != l.top-5+15 {
		t.Errorf("scrolled: %+v", imgs)
	}
	m.reader.SetYOffset(p.line + p.rows)
	if imgs := drawn(m); len(imgs) != 0 {
		t.Errorf("scrolled past: %+v", imgs)
	}
}

func TestImagesHideUnderOverlays(t *testing.T) {
	m, _ := setupImages(t)
	press(m, "?")
	if len(drawn(m)) != 0 {
		t.Error("images are drawn over the text, so none may show under help")
	}
	press(m, "esc")
	if len(drawn(m)) != 1 {
		t.Error("the image should come back")
	}
}

func TestImagesAreDrawnInStrips(t *testing.T) {
	m, src := setupImages(t)
	pic, _, _ := m.gfx.cache.Picture(src)
	reveal(m)
	all := m.View().Images
	if len(all) != 3 { // 15 rows of 20 pixels, in strips of 6 rows
		t.Fatalf("%d strips, want 3", len(all))
	}
	y, px := all[0].Y, 0
	for _, s := range all {
		if s.Y != y || s.Image.Bounds().Min.Y != px || s.Image.Bounds().Dy() != s.Height*20 || s.Width != 40 {
			t.Errorf("strip at %d, rows %d, pixels %v: want it at %d from pixel %d", s.Y, s.Height, s.Image.Bounds(), y, px)
		}
		y, px = y+s.Height, px+s.Height*20
	}
	if px != pic.Bounds().Dy() {
		t.Errorf("the strips cover %d of %d pixels", px, pic.Bounds().Dy())
	}

	// Covered by an overlay or just scrolled out of view, they stay encoded.
	press(m, "?")
	if n := len(m.View().Images); n != 3 || len(drawn(m)) != 0 {
		t.Errorf("under help: %d strips, %d showing", n, len(drawn(m)))
	}
	press(m, "esc")
	m.reader.SetYOffset(m.gfx.place[0].line + 20)
	m.Update(nil)
	if n := len(m.View().Images); n != 3 || len(drawn(m)) != 0 {
		t.Errorf("scrolled past: %d strips, %d showing", n, len(drawn(m)))
	}

	for cellH, want := range map[int]int{20: 6, 19: 6, 36: 3, 18: 6, 25: 6, 200: 3} {
		if got := stripRows(cellH); got != want {
			t.Errorf("stripRows(%d) = %d, want %d", cellH, got, want)
		}
	}
}

func TestImagesAreRevealedOverSeveralFrames(t *testing.T) {
	m := setupGalleries(t, 3, "")
	runImages(m, openNext)
	reveal(m)
	press(m, "j", "k")
	if n := len(m.View().Images); n != 0 || !m.gfx.revealing {
		t.Errorf("%d strips hold up the text", n)
	}
	m.Update(revealMsg{})
	first := len(m.View().Images)
	reveal(m)
	if all := len(m.View().Images); first == 0 || first >= all || len(drawn(m)) < 2 {
		t.Errorf("%d strips in the first frame and %d in all", first, all)
	}
}

func TestImagesDuringScroll(t *testing.T) {
	m, _ := setupImages(t)
	reveal(m)
	m.scroll.active = true
	for protocol, want := range map[tea.ImageProtocol]int{
		tea.ImageProtocolSixel: 0, tea.ImageProtocolITerm2: 0, tea.ImageProtocolKitty: 1, tea.ImageProtocolHalfBlocks: 1,
	} {
		m.gfx.protocol = protocol
		if got := len(drawn(m)); got != want {
			t.Errorf("%v: %d images while scrolling, want %d", protocol, got, want)
		}
	}
}

// A tick that arrives after the article was closed isn't meant for the next one.
func TestLateRevealIsDropped(t *testing.T) {
	m, _ := setupImages(t)
	open := m.open
	m.open = nil
	m.Update(revealMsg{})
	m.open, m.readerKey = open, ""
	m.Update(nil)
	if n := len(m.View().Images); n != 0 {
		t.Errorf("%d strips hold up the text", n)
	}
	if len(drawn(m)) != 1 {
		t.Error("the picture should still come")
	}
}

func TestNoImagesUntilChecked(t *testing.T) {
	m, _ := setup(t)
	press(m, "j")
	if m.imageFunc(80, 30, "") != nil || len(drawn(m)) != 0 {
		t.Error("nothing should be placed before the terminal is checked")
	}
	m.gfx.disabled = true
	m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	if m.gfx.enabled() {
		t.Error("TUIRSS_IMAGES=0 should win")
	}
}

func TestImageOnlyArticle(t *testing.T) {
	m, st := setup(t)
	ctx := context.Background()
	f, err := st.AddFeed(ctx, store.Feed{AccountID: "local", URL: "https://comic-only.example/feed", Title: "Comic only"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.UpsertItems(ctx, f.ID, []store.Item{{
		GUID: "x", Title: "Voyager Crash", URL: "https://xkcd.example/1", PublishedAt: time.Now().Add(time.Hour),
		Summary: `<img src="https://imgs.xkcd.example/voyager.png" title="Hover joke here." alt="Voyager Crash" />`,
	}})
	if err != nil {
		t.Fatal(err)
	}
	press(m, "]", "j")
	out := checkView(t, m)
	if strings.Contains(out, "didn't include the article text") || strings.Contains(out, "looks like a summary") {
		t.Errorf("a comic is content, not a teaser:\n%s", out)
	}
	if !strings.Contains(out, "▣ Voyager Crash") || !strings.Contains(out, "Hover joke here.") {
		t.Errorf("want placeholder and caption:\n%s", out)
	}
}

func TestBogusCellSizeDisablesImages(t *testing.T) {
	m, _ := setup(t)
	for _, sz := range [][2]int{{0, 0}, {1, 1}, {500, 900}} {
		m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: sz[0], CellHeight: sz[1]})
		if m.gfx.enabled() {
			t.Errorf("cell size %v should not enable images", sz)
		}
	}
	m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 9, CellHeight: 19})
	if !m.gfx.enabled() {
		t.Error("a normal cell size should")
	}
}

// setupGalleries selects the first of two articles with n images each, without
// opening it. attrs goes in their <img> tags.
func setupGalleries(t *testing.T, n int, attrs string) *Model {
	t.Helper()
	m, st := setup(t)
	ctx := context.Background()
	f, err := st.AddFeed(ctx, store.Feed{AccountID: "local", URL: "https://photos.example/feed", Title: "Photos"})
	if err != nil {
		t.Fatal(err)
	}
	site := fakeSite{}
	var items []store.Item
	for g := range 2 {
		var b strings.Builder
		for i := range n {
			name := fmt.Sprintf("/%d-%02d.png", g+1, i)
			site[name] = solid(300, 200) // 30×10 cells
			fmt.Fprintf(&b, `<p>Words before photo %d of %d.</p><p><img src="%s" alt="photo" %s></p>`, i, g+1, name, attrs)
		}
		b.WriteString(strings.Repeat("<p>And some more of them after.</p>", 40))
		items = append(items, store.Item{
			GUID: fmt.Sprint(g), Title: fmt.Sprintf("Gallery %d", g+1), URL: "https://photos.example/post",
			PublishedAt: time.Now().Add(time.Duration(2-g) * time.Hour), Content: b.String(),
		})
	}
	if _, err := st.UpsertItems(ctx, f.ID, items); err != nil {
		t.Fatal(err)
	}
	m.gfx.cache.Client = &http.Client{Transport: site}
	m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 10, CellHeight: 20})
	press(m, "]")
	if it := m.current(); it == nil || it.Title != "Gallery 1" {
		t.Fatalf("selected %+v", it)
	}
	return m
}

var openNext = tea.KeyPressMsg{Code: 'j', Text: "j"}

func TestPreloadsTheNextArticle(t *testing.T) {
	m := setupGalleries(t, 3, "")
	m.gfx.preload = true
	loaded := runImages(m, openNext)
	slices.Sort(loaded[:3]) // these load at the same time
	slices.Sort(loaded[3:])
	if want := []string{"1-00.png", "1-01.png", "1-02.png", "2-00.png", "2-01.png", "2-02.png"}; !slices.Equal(loaded, want) {
		t.Fatalf("loaded %v, want this article's images and then the next one's", loaded)
	}
	press(m, "j")
	if len(m.gfx.place) != 3 || len(drawn(m)) == 0 {
		t.Errorf("the next article's images should be there right away: %+v", m.gfx.place)
	}

	m = setupGalleries(t, preloadCount+5, "")
	m.gfx.preload = true
	if n, want := len(runImages(m, openNext)), preloadCount+5+preloadCount; n != want {
		t.Errorf("loaded %d images, want %d", n, want)
	}

	m = setupGalleries(t, 3, "")
	if n := len(runImages(m, openNext)); n != 3 {
		t.Errorf("loaded %d images with preloading off, want 3", n)
	}
}

func TestOpenArticleComesFirst(t *testing.T) {
	m := setupGalleries(t, 20, "")
	m.gfx.preload = true
	m.Update(openNext)
	if len(m.gfx.loading) != maxLoads || len(m.gfx.wanted) != 20-maxLoads {
		t.Fatalf("%d loading, %d waiting", len(m.gfx.loading), len(m.gfx.wanted))
	}
	m.Update(openNext)
	for _, job := range m.gfx.wanted {
		if !strings.HasPrefix(path.Base(job.src), "2-") {
			t.Errorf("still waiting for %s of the article before", job.src)
		}
	}
}

// An article with more images than fit in memory used to download them over and
// over.
func TestMoreImagesThanFit(t *testing.T) {
	m := setupGalleries(t, 30, "")
	client := m.gfx.cache.Client
	m.gfx.cache = images.NewCache(300_000, nil) // about five of them
	m.gfx.cache.Client = client
	if n := len(runImages(m, openNext)); n < 30 || n > 40 {
		t.Errorf("loaded %d times for 30 images", n)
	}
	// Ones that were dropped come back when they're scrolled to.
	for m.reader.YOffset() < m.gfx.place[29].line {
		m.reader.ScrollDown(10)
		runImages(m, nil)
		l := m.layout()
		want := 0
		for _, p := range m.gfx.place {
			if y := p.line - m.reader.YOffset(); y+p.rows > 0 && y < l.readerH {
				want++
			}
		}
		if got := len(drawn(m)); got != want {
			t.Fatalf("at line %d: %d images, want %d", m.reader.YOffset(), got, want)
		}
	}
	if n := len(runImages(m, nil)); n != 0 {
		t.Errorf("%d more loads with nothing going on", n)
	}
}

func TestTextStaysPutWhenImagesArrive(t *testing.T) {
	m := setupGalleries(t, 4, "")
	_, load := m.Update(openNext)
	m.reader.SetYOffset(13)
	words := func() string {
		for i, line := range strings.Split(ansi.Strip(m.reader.View()), "\n") {
			if strings.Contains(line, "Words") {
				return fmt.Sprintf("row %d: %s", i, strings.TrimSpace(line))
			}
		}
		return "none"
	}
	before, y := words(), m.reader.YOffset()
	m.scroll = scrollAnim{active: true, pos: float64(y), target: y + 3}
	runCmd(m, load)
	if got := words(); before == "none" || got != before || m.reader.YOffset() <= y {
		t.Errorf("was %q at %d, now %q at %d", before, y, got, m.reader.YOffset())
	}
	if m.scroll.target != m.reader.YOffset()+3 {
		t.Errorf("a scroll should go on to the same text: %+v at %d", m.scroll, m.reader.YOffset())
	}
}

func TestSpaceIsReservedForDeclaredSizes(t *testing.T) {
	m := setupGalleries(t, 2, `width="300" height="200"`)
	_, load := m.Update(openNext)
	lines := m.reader.TotalLineCount()
	if out := checkView(t, m); !strings.Contains(out, "▣ photo") {
		t.Errorf("no placeholder while it loads:\n%s", out)
	}
	runCmd(m, load)
	if m.reader.TotalLineCount() != lines || len(drawn(m)) != 2 {
		t.Errorf("the article was %d lines, now %d, with %d images", lines, m.reader.TotalLineCount(), len(drawn(m)))
	}
	if out := checkView(t, m); strings.Contains(out, "▣") {
		t.Errorf("placeholder left behind:\n%s", out)
	}

	m = setupGalleries(t, 2, `width="1" height="1"`)
	if n := len(runImages(m, openNext)); n != 0 {
		t.Errorf("loaded %d tracking pixels", n)
	}
}

func TestImagesAreRemadeAfterResizing(t *testing.T) {
	m, src := setupImages(t)
	_, before, _ := m.gfx.cache.Picture(src)
	narrow := tea.WindowSizeMsg{Width: 36, Height: 40} // too narrow for 40 cells
	if n := runImages(m, narrow); len(n) != 0 {
		t.Errorf("loaded %v while still resizing", n)
	}
	if imgs := drawn(m); len(imgs) != 1 || imgs[0].Width != 32 {
		t.Errorf("the old picture should do for now: %+v", imgs)
	}
	runImages(m, resizeSettledMsg{m.resizes})
	if _, after, _ := m.gfx.cache.Picture(src); after == before {
		t.Error("it should be made again in the new size")
	}
}

func TestSamePlace(t *testing.T) {
	old := "title\n\nfoo\n▣ cat\nbar\nfoo\nbaz"
	for _, tc := range []struct {
		name, now string
		top, want int
	}{
		{"unchanged", old, 2, 2},
		{"added above", "title\n\nfoo\n\n\n\nbar\nfoo\nbaz", 4, 6},
		{"the second foo", "title\n\nfoo\n\n\n\nbar\nfoo\nbaz", 5, 7},
		{"placeholder on top", "title\n\nfoo\n\n\n\nbar\nfoo\nbaz", 3, 5},
		{"nothing alike", strings.Repeat("x\n", 13) + "x", 3, 6},
	} {
		if got := samePlace(old, tc.now, tc.top, 4); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

// Bubble Tea recognizes moved rows by their text and has the terminal scroll
// them, along with the pictures on top.
func TestNoRowLooksMovedUnderPictures(t *testing.T) {
	rows := func(m *Model) []string { return strings.Split(ansi.Strip(m.View().Content), "\n") }
	shared := func(a, b []string) (n int) {
		for i, row := range a {
			if j := slices.Index(b, row); j >= 0 && j != i && strings.TrimSpace(row) != "" {
				n++
			}
		}
		return n
	}
	m, _ := setupImages(t)
	l := m.layout()
	for range 40 {
		before := rows(m)
		m.reader.ScrollDown(1)
		m.Update(nil)
		if len(drawn(m)) == 0 {
			break
		}
		after := rows(m)
		if n := shared(before[l.top:l.top+l.bodyH], after[l.top:l.top+l.bodyH]); n > 0 {
			t.Fatalf("%d rows moved at line %d", n, m.reader.YOffset())
		}
		if plain := strings.ReplaceAll(strings.Join(after, "\n"), "\u00a0", " "); strings.Contains(plain, "\u00a0") || ansi.StringWidth(after[l.top]) != m.width {
			t.Fatal("the marks should only take up blank cells")
		}
	}
	checkView(t, m)

	before := rows(m)
	press(m, "j")
	if n := shared(before[l.top:], rows(m)[l.top:]); n > 0 && m.gfx.margins != 0 {
		t.Errorf("%d rows moved when another article was opened", n)
	}
	if len(m.gfx.revealed) == 0 && m.gfx.margins != 0 {
		t.Error("no marks are needed without pictures")
	}
}

func TestSamePlaceInsideAPicture(t *testing.T) {
	top := "title\n\nintro" + strings.Repeat("\n", 40)
	old := top + "after\n▣ photo\nend"
	now := top + "after" + strings.Repeat("\n", 20) + "end"
	if got := samePlace(old, now, 10, 15); got != 10 {
		t.Errorf("moved from 10 to %d, but nothing above changed", got)
	}
}
