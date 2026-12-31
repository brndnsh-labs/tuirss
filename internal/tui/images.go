package tui

import (
	"image"

	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/images"
	"github.com/brndnsh-labs/tuirss/internal/render"
)

// Inline images are drawn by Bubble Tea, over the text, in whatever way the
// terminal supports. The article reserves blank lines for each image;
// viewImages works out where those lines are on screen in the current frame.

type gfxState struct {
	disabled     bool // by the user (TUIRSS_IMAGES=0)
	protocol     tea.ImageProtocol
	cellW, cellH int // cell size in pixels
	cache        *images.Cache
	loading      map[string]bool
	sem          chan struct{} // bounds concurrent downloads
	place        []imgPlace    // in article lines, from the last render
}

type imgPlace struct {
	line, rows, cols int
	src              string
}

type imageLoadedMsg struct{ src string }

func newGfx(disabled bool) gfxState {
	return gfxState{
		disabled: disabled,
		cache:    images.NewCache(24),
		loading:  map[string]bool{},
		sem:      make(chan struct{}, 4),
	}
}

// enabled reports whether images can be drawn: once the terminal has been
// checked, and only with a believable cell size, since a bogus one would
// reserve absurd amounts of space.
func (g *gfxState) enabled() bool {
	return !g.disabled && g.protocol != tea.ImageProtocolAuto &&
		g.cellW >= 4 && g.cellW <= 100 && g.cellH >= 8 && g.cellH <= 200
}

// imageSupport learns how images are drawn. Bubble Tea reports it again when
// the font size changes.
func (m *Model) imageSupport(msg tea.ImageSupportMsg) {
	m.gfx.protocol = msg.Protocol
	m.gfx.cellW, m.gfx.cellH = msg.CellWidth, msg.CellHeight
	m.readerStale = true // re-render with images
}

// imageFunc sizes images for the article being rendered, and starts
// downloading ones it hasn't seen.
func (m *Model) imageFunc(measure, bodyH int, referer string) render.ImageFunc {
	if !m.gfx.enabled() {
		return nil
	}
	return func(src, alt string) int {
		info, st := m.gfx.cache.Info(src)
		switch st {
		case images.Missing:
			m.loadImage(src, referer)
			return 0
		case images.Failed:
			return 0
		}
		if info.W < 24 || info.H < 24 {
			return -1 // tracking pixels, icons
		}
		_, h := m.fit(info, measure, bodyH)
		return (h + m.gfx.cellH - 1) / m.gfx.cellH
	}
}

func (m *Model) fit(info images.Info, measure, bodyH int) (int, int) {
	return images.Fit(info, measure*m.gfx.cellW, 12*bodyH*m.gfx.cellH)
}

// placeImages records where the rendered article's images are, in article
// line numbers (offset is how many lines precede the body).
func (m *Model) placeImages(res render.Result, offset, measure, bodyH int) {
	m.gfx.place = m.gfx.place[:0]
	for _, p := range res.Images {
		info, st := m.gfx.cache.Info(p.Src)
		if st != images.Ready {
			continue
		}
		w, _ := m.fit(info, measure, bodyH)
		m.gfx.place = append(m.gfx.place, imgPlace{
			line: offset + p.Line, rows: p.Rows, src: p.Src,
			cols: (w + m.gfx.cellW - 1) / m.gfx.cellW,
		})
	}
}

func (m *Model) loadImage(src, referer string) {
	if m.gfx.loading[src] {
		return
	}
	m.gfx.loading[src] = true
	cache, sem, ctx := m.gfx.cache, m.gfx.sem, m.ctx
	m.do(func() tea.Msg {
		sem <- struct{}{}
		defer func() { <-sem }()
		_ = cache.Load(ctx, src, referer) // failures are cached and shown as placeholders
		return imageLoadedMsg{src: src}
	})
}

func (m *Model) imageLoaded(msg imageLoadedMsg) {
	delete(m.gfx.loading, msg.src)
	m.readerStale = true
}

// viewImages is the open article's images, for the current frame.
func (m *Model) viewImages(l layout) []tea.Image {
	// Images are drawn over everything, so they hide under overlays.
	if !m.gfx.enabled() || m.open == nil || !l.reader || m.overlay != overlayNone {
		return nil
	}
	// Sixel and iTerm2 pictures are sent again for every step they move, too
	// much for each frame of a scroll: they come back when it stops.
	if p := m.gfx.protocol; m.scroll.active && (p == tea.ImageProtocolSixel || p == tea.ImageProtocolITerm2) {
		return nil
	}
	x := 0
	if l.side {
		x += l.sideW + 1
	}
	if l.list {
		x += l.listW + 1
	}
	pane := image.Rect(x, 1, x+l.readerW, 1+l.bodyH)
	var out []tea.Image
	for _, p := range m.gfx.place {
		top := 1 + p.line - m.reader.YOffset()
		img, ok := m.gfx.cache.Image(p.src)
		if !ok || top+p.rows <= pane.Min.Y || top >= pane.Max.Y {
			continue
		}
		out = append(out, tea.Image{
			Image: img, Key: p.src, Clip: &pane,
			X: x + readerPad, Y: top, Width: p.cols, Height: p.rows,
		})
	}
	return out
}
