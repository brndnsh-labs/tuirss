package tui

import (
	"context"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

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
	m.gfx.cache.Put(src, solid(400, 300), nil)
	m.gfx.cache.Put("https://comics.example/pixel.gif", solid(1, 1), nil)

	m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 10, CellHeight: 20})
	if !m.gfx.enabled() {
		t.Fatal("sixel + cell size should enable images")
	}
	press(m, "]") // Local; the comic is the newest item
	press(m, "j")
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
	imgs := m.View().Images
	if len(imgs) != 1 || imgs[0].X != left+pad || imgs[0].Y != l.top+p.line || imgs[0].Width != 40 || imgs[0].Height != 15 {
		t.Fatalf("images = %+v", imgs)
	}
	if want := image.Rect(left, l.top, left+l.readerW, l.top+l.bodyH); *imgs[0].Clip != want {
		t.Errorf("clip = %v, want the reader pane %v", *imgs[0].Clip, want)
	}

	// Scrolled so the image starts above the pane: the clip cuts it off.
	m.reader.SetYOffset(p.line + 5)
	if imgs = m.View().Images; len(imgs) != 1 || imgs[0].Y != l.top-5 {
		t.Errorf("scrolled: %+v", imgs)
	}
	m.reader.SetYOffset(p.line + p.rows)
	if imgs := m.View().Images; len(imgs) != 0 {
		t.Errorf("scrolled past: %+v", imgs)
	}
}

func TestImagesHideUnderOverlays(t *testing.T) {
	m, _ := setupImages(t)
	press(m, "?")
	if len(m.View().Images) != 0 {
		t.Error("images are drawn over the text, so none may show under help")
	}
	press(m, "esc")
	if len(m.View().Images) != 1 {
		t.Error("the image should come back")
	}
}

func TestImagesDuringScroll(t *testing.T) {
	m, _ := setupImages(t)
	m.scroll.active = true
	for protocol, want := range map[tea.ImageProtocol]int{
		tea.ImageProtocolSixel: 0, tea.ImageProtocolITerm2: 0, tea.ImageProtocolKitty: 1, tea.ImageProtocolHalfBlocks: 1,
	} {
		m.gfx.protocol = protocol
		if got := len(m.View().Images); got != want {
			t.Errorf("%v: %d images while scrolling, want %d", protocol, got, want)
		}
	}
}

func TestNoImagesUntilChecked(t *testing.T) {
	m, _ := setup(t)
	press(m, "j")
	if m.imageFunc(80, 30, "") != nil || len(m.View().Images) != 0 {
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
