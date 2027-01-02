package tui

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/brndnsh-labs/tuirss/internal/images"
	"github.com/brndnsh-labs/tuirss/internal/render"
)

// Inline images are drawn by Bubble Tea, over the text, in whatever way the
// terminal supports. The article reserves blank lines for each image;
// viewImages works out where those lines are on screen in the current frame.
//
// settleImages decides what to load after every update. Images in or near view
// come first, then the rest of the open article, then those of the article
// that's likely opened next (upcoming), so that they're ready by then.

const (
	imageMemory  = 128 << 20 // bytes of images ready to draw
	maxLoads     = 8         // images loading at the same time
	maxPreloads  = 3         // of those, for the next article
	preloadCount = 12        // images to preload of an article, from the top
	minImageSize = 24        // smaller ones are tracking pixels and icons
	stripHeight  = 100       // pixels, at least
	revealPixels = 120_000   // new ones per frame, which take around 20 ms
)

type gfxState struct {
	disabled     bool // by the user (TUIRSS_IMAGES=0)
	preload      bool // the next article's images
	protocol     tea.ImageProtocol
	cellW, cellH int // cell size in pixels
	cache        *images.Cache
	place        []imgPlace // in article lines, from the last render

	shown      map[string]bool // the open article's images → whether they had their space
	wanted     []imageJob      // for the open article, most urgent first
	ahead      []imageJob      // for the next one
	loading    map[string]bool
	preloading int    // how many of those are for the next article
	aheadOf    string // the article, and picture size, that ahead was filled for

	revealed  map[string]bool // strips that are drawn, by key
	revealing bool            // more are to come
	revealNow bool            // it's time for the next ones

	margins int   // see settleMargins
	frame   frame // that margins was last changed for
}

type imageJob struct{ src, referer string }

type imgPlace struct {
	line, rows, cols int
	imageJob
}

type (
	imageLoadedMsg struct {
		src   string
		ahead bool
	}
	revealMsg struct{}
	// nextImagesMsg lists the images of the next article.
	nextImagesMsg struct {
		of   string
		box  images.Box
		jobs []imageJob
	}
)

func newGfx(opts Options) gfxState {
	return gfxState{
		disabled: opts.NoImages,
		preload:  opts.PreloadImages,
		cache:    images.NewCache(imageMemory, opts.ImageDisk),
		shown:    map[string]bool{},
		loading:  map[string]bool{},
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

// box is the space for an image in an article pane of this size.
func (g *gfxState) box(measure, bodyH int) images.Box {
	return images.Box{
		MaxW: measure * g.cellW, MaxH: 12 * bodyH * g.cellH,
		CellW: g.cellW, CellH: g.cellH,
		Sixel: g.protocol == tea.ImageProtocolSixel,
	}
}

// imageFunc sizes images for the article being rendered, and asks for the ones
// that aren't loaded.
func (m *Model) imageFunc(measure, bodyH int, referer string) render.ImageFunc {
	if !m.gfx.enabled() {
		return nil
	}
	box := m.gfx.box(measure, bodyH)
	return func(img render.Image) (int, bool) {
		declared := images.Info{W: img.W, H: img.H}
		sized := img.W > 0 && img.H > 0
		if sized && (img.W < minImageSize || img.H < minImageSize) {
			return -1, false
		}
		info, st := m.gfx.cache.Info(img.Src)
		m.gfx.shown[img.Src] = st == images.Ready
		switch {
		case st == images.Missing:
			m.gfx.want(imageJob{img.Src, referer}, false)
			if !sized {
				return 0, true
			}
			// Its real size may turn out different, but rarely by much.
			_, rows := box.Cells(declared)
			return rows, true
		case st == images.Failed:
			return 0, false
		case info.W < minImageSize || info.H < minImageSize:
			return -1, false
		}
		_, rows := box.Cells(info)
		return rows, false
	}
}

// placeImages records where the rendered article's images are, in article
// line numbers (offset is how many lines precede the body).
func (m *Model) placeImages(res render.Result, offset, measure, bodyH int, referer string) {
	m.gfx.place = m.gfx.place[:0]
	box := m.gfx.box(measure, bodyH)
	for _, p := range res.Images {
		info, st := m.gfx.cache.Info(p.Src)
		if st != images.Ready {
			continue
		}
		cols, _ := box.Cells(info)
		m.gfx.place = append(m.gfx.place, imgPlace{
			line: offset + p.Line, rows: p.Rows, cols: cols, imageJob: imageJob{p.Src, referer},
		})
	}
}

// want queues an image of the open article, ahead of the others if it's urgent.
func (g *gfxState) want(job imageJob, urgent bool) {
	same := func(j imageJob) bool { return j.src == job.src }
	if g.loading[job.src] {
		return
	}
	g.ahead = slices.DeleteFunc(g.ahead, same)
	switch i := slices.IndexFunc(g.wanted, same); {
	case i >= 0 && !urgent:
		return
	case i >= 0:
		g.wanted = slices.Delete(g.wanted, i, i+1)
	}
	if urgent {
		g.wanted = slices.Insert(g.wanted, 0, job)
	} else {
		g.wanted = append(g.wanted, job)
	}
}

// forget drops what's queued. Images already on their way still arrive.
func (g *gfxState) forget() {
	g.wanted, g.ahead, g.aheadOf = nil, nil, ""
}

// settleImages loads what the open article needs, and then looks ahead.
func (m *Model) settleImages() {
	g := &m.gfx
	if !g.enabled() {
		g.forget()
		g.revealed = nil
		return
	}
	if m.open == nil {
		g.wanted = nil
	}
	l := m.openLayout()
	_, measure := column(l.readerW)
	box := g.box(measure, l.readerH)

	// Pictures may have to be made again: for a new size, or because they were
	// dropped from memory. That's only needed within a screen of what's in view.
	top, h := m.reader.YOffset(), m.reader.Height()
	var near []string
	for _, p := range slices.Backward(g.place) {
		if p.line+p.rows <= top-h || p.line >= top+2*h {
			continue
		}
		near = append(near, p.src)
		if g.cache.Has(p.src, box) {
			continue
		}
		if _, _, ok := g.cache.Picture(p.src); ok && m.resizing {
			continue // the old one will do until the size is final
		}
		g.want(p.imageJob, true)
	}
	g.cache.Keep(near)
	m.revealImages()

	m.lookAhead(box)
	for len(g.loading) < maxLoads {
		switch {
		case len(g.wanted) > 0:
			m.loadImage(g.wanted[0], box, false)
			g.wanted = g.wanted[1:]
		case len(g.ahead) > 0 && g.preloading < maxPreloads:
			m.loadImage(g.ahead[0], box, true)
			g.ahead = g.ahead[1:]
		default:
			return
		}
	}
}

func (m *Model) loadImage(job imageJob, box images.Box, ahead bool) {
	m.gfx.loading[job.src] = true
	if ahead {
		m.gfx.preloading++
	}
	cache, ctx := m.gfx.cache, m.ctx
	m.do(func() tea.Msg {
		_ = cache.Load(ctx, job.src, job.referer, box) // failures are cached and shown as placeholders
		return imageLoadedMsg{job.src, ahead}
	})
}

func (m *Model) imageLoaded(msg imageLoadedMsg) {
	delete(m.gfx.loading, msg.src)
	if msg.ahead {
		m.gfx.preloading--
	}
	hadSpace, shown := m.gfx.shown[msg.src]
	if _, st := m.gfx.cache.Info(msg.src); shown && (!hadSpace || st != images.Ready) {
		m.readerStale = true
	}
}

// lookAhead finds the images of the upcoming article, once the open one has all
// of its own.
func (m *Model) lookAhead(box images.Box) {
	g := &m.gfx
	if !g.preload || m.resizing || len(g.wanted) > 0 || len(g.loading) > g.preloading {
		return
	}
	next, ok := m.upcoming()
	if !ok {
		g.ahead, g.aheadOf = nil, ""
		return
	}
	if m.fetching[next.ID] {
		return // its full text isn't here yet
	}
	body, _ := m.articleBody(next)
	of := fmt.Sprintf("%s %+v", bodyKey(next, body), box)
	if of == g.aheadOf {
		return
	}
	g.aheadOf, g.ahead = of, nil
	m.do(func() tea.Msg {
		msg := nextImagesMsg{of: of, box: box}
		for _, src := range render.Images(body, next.URL) {
			msg.jobs = append(msg.jobs, imageJob{src, next.URL})
		}
		return msg
	})
}

func (m *Model) gotNextImages(msg nextImagesMsg) {
	if msg.of != m.gfx.aheadOf {
		return // went somewhere else since
	}
	for _, job := range msg.jobs[:min(len(msg.jobs), preloadCount)] {
		if m.gfx.cache.Has(job.src, msg.box) || m.gfx.loading[job.src] {
			continue
		}
		if _, st := m.gfx.cache.Info(job.src); st != images.Failed {
			m.gfx.ahead = append(m.gfx.ahead, job)
		}
	}
}

// strip is a part of an image that's drawn by itself: Bubble Tea encodes what's
// new in a frame while the whole interface waits, and all of an article's images
// at once take long enough to notice. Strips are revealed a few per frame, with
// time for keys in between. And when an image is cut off at the edge of the
// pane, only the strip there has to be encoded again, not all of it.
type strip struct {
	key        string
	pic        image.Image
	line       int // in the article
	cols, rows int
}

// strips cuts up an image. Only Sixel ones, since other terminals may scale
// pictures, which could leave seams.
func (m *Model) strips(p imgPlace) []strip {
	g := &m.gfx
	pic, key, ok := g.cache.Picture(p.src)
	if !ok {
		return nil // on its way
	}
	b := pic.Bounds()
	paletted, ok := pic.(*image.Paletted)
	if !ok || b.Dx() != p.cols*g.cellW || b.Dy() != p.rows*g.cellH {
		return []strip{{key, pic, p.line, p.cols, p.rows}}
	}
	per := stripRows(g.cellH)
	var out []strip
	for row := 0; row < p.rows; row += per {
		rows := min(per, p.rows-row)
		part := paletted.SubImage(image.Rect(0, row*g.cellH, b.Dx(), (row+rows)*g.cellH))
		out = append(out, strip{fmt.Sprintf("%d %s", row, key), part, p.line + row, p.cols, rows})
	}
	return out
}

// stripRows is how many rows make a strip at least stripHeight pixels high.
// Sixel draws bands of six pixels, so strips are whole bands too.
func stripRows(cellH int) int {
	n := 1
	for n*cellH < stripHeight || n*cellH%6 != 0 {
		n++
	}
	return n
}

// imagesHidden reports whether images are kept off the screen for now.
func (m *Model) imagesHidden() bool {
	if m.overlay != overlayNone {
		return true // they're drawn over everything, so they'd cover it
	}
	// Sixel and iTerm2 pictures are sent again for every step they move, too
	// much for each frame of a scroll: they come back when it stops.
	p := m.gfx.protocol
	return m.scroll.active && (p == tea.ImageProtocolSixel || p == tea.ImageProtocolITerm2)
}

// revealImages adds the next strips that are in view to the ones that are
// drawn. That's only done on a tick of its own, so that the text a key brings up
// doesn't wait for pictures. Strips that went out of view stay for a screen, so
// that Bubble Tea doesn't have to encode them again if they come back.
func (m *Model) revealImages() {
	g := &m.gfx
	top, h := m.reader.YOffset(), m.reader.Height()
	keep := make(map[string]bool, len(g.revealed))
	hidden, budget, more := m.imagesHidden(), revealPixels, false
	now := g.revealNow
	g.revealNow = false
	for _, p := range g.place {
		if p.line+p.rows <= top-h || p.line >= top+2*h {
			continue
		}
		for _, s := range m.strips(p) {
			if g.revealed[s.key] {
				keep[s.key] = true
				continue
			}
			if hidden || more || s.line+s.rows <= top || s.line >= top+h {
				continue
			}
			size := s.cols * s.rows * g.cellW * g.cellH
			if !now || size > budget && budget < revealPixels {
				more = true
				continue
			}
			budget -= size
			keep[s.key] = true
		}
	}
	g.revealed = keep
	if more && !g.revealing {
		g.revealing = true
		// A whole picture can take a few frames, and the next one shouldn't
		// follow so closely that a key has to wait for both.
		frames := 1 + (revealPixels-budget)/revealPixels
		m.do(tea.Tick(time.Duration(frames)*animFrame, func(time.Time) tea.Msg { return revealMsg{} }))
	}
}

// viewImages is the open article's images, for the current frame.
func (m *Model) viewImages(l layout) []tea.Image {
	if !m.gfx.enabled() || m.open == nil || !l.reader {
		return nil
	}
	clip := image.Rect(l.readerX, l.readerY, l.readerX+l.readerW, l.readerY+l.readerH)
	if m.imagesHidden() {
		clip = image.Rectangle{} // rather than leave them out, so they stay encoded
	}
	pad, _ := column(l.readerW)
	var out []tea.Image
	for _, p := range m.gfx.place {
		for _, s := range m.strips(p) {
			if m.gfx.revealed[s.key] {
				out = append(out, tea.Image{
					Image: s.pic, Key: s.key, Clip: &clip,
					X: l.readerX + pad, Y: l.readerY + s.line - m.reader.YOffset(),
					Width: s.cols, Height: s.rows,
				})
			}
		}
	}
	return out
}

// When rows of text move, Bubble Tea has the terminal scroll them. Sixel and
// iTerm2 pictures move along, also to where Bubble Tea doesn't expect them, and
// pieces of them stay behind. It recognizes rows by their characters, so while
// there are pictures, a number in the article's margins that changes with every
// move keeps it from finding any. Its digits are plain and no-break spaces,
// which look the same.

// frame is everything that can make rows move.
type frame struct {
	layout          layout
	item            int64
	offset, renders int
	cursor, items   int
	compact         bool
}

const marginBits = 2 * readerPad // one per cell

func (m *Model) settleMargins() {
	g := &m.gfx
	overText := g.protocol == tea.ImageProtocolSixel || g.protocol == tea.ImageProtocolITerm2
	if !overText || len(g.revealed) == 0 {
		g.margins, g.frame = 0, frame{}
		return
	}
	f := frame{m.layout(), m.open.ID, m.reader.YOffset(), m.renders, m.cursor, len(m.items), m.compact}
	if f != g.frame {
		g.frame = f
		g.margins = g.margins%(1<<marginBits-1) + 1 // never 0, which is for no pictures
	}
}

// markMargins writes the number in the outer cells of the article's rows, which
// are always blank.
func (m *Model) markMargins(rows []string, w int) {
	n := m.gfx.margins
	if n == 0 || w <= marginBits {
		return
	}
	cells := func(n int) string {
		var b strings.Builder
		for range readerPad {
			b.WriteString([]string{" ", "\u00a0"}[n&1])
			n >>= 1
		}
		return b.String()
	}
	blank := strings.Repeat(" ", readerPad)
	for i, row := range rows {
		// The cells may be inside a style, so only the spaces are replaced.
		if at := strings.Index(row, blank); at >= 0 && ansi.StringWidth(row[:at]) == 0 {
			row = row[:at] + cells(n) + row[at+readerPad:]
		}
		if at := strings.LastIndex(row, blank); at >= 0 && ansi.StringWidth(row[at+readerPad:]) == 0 {
			row = row[:at] + cells(n>>readerPad) + row[at+readerPad:]
		}
		rows[i] = row
	}
}
