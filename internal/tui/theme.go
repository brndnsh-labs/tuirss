package tui

import (
	"fmt"
	"image/color"
	"math"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/BurntSushi/toml"
)

// Two colors can't come straight from the ANSI palette:
//
//   - muted, for secondary text. "Bright black" is meant for this, but many
//     themes make it nearly invisible (1.5–2.5:1 against the background in
//     most Omarchy themes), so it's only used for lines and rules. Text gets
//     a blend of the terminal's own foreground and background instead.
//   - accent. The palette has no slot for one, so it's blue, unless the
//     terminal is showing an Omarchy theme, which names its accent.
//
// Themes change while tuirss runs, and terminals don't announce it, so the
// colors are asked for again every themeInterval. Until a terminal answers
// (some never do) the palette stands in for both.

const (
	themeInterval = 2 * time.Second
	mutedBlend    = 0.45 // at most this far from the foreground to the background
	mutedContrast = 4.5  // WCAG AA for body text

	selectionBlend = 0.1 // from the background to the foreground
)

type palette struct {
	accent, muted color.Color
	selection     color.Color // nil until the terminal's background is known
}

func ansiPalette() palette { return palette{accent: cBlue, muted: cFaint} }

type themeState struct {
	omarchy string // path of the current Omarchy theme's colors.toml
	fg      color.Color
	pal     palette
	ticking bool
}

type themeTickMsg struct{}

// queryTheme asks for the terminal's colors; themeReply gets the answers.
func queryTheme() tea.Cmd {
	return tea.Sequence(tea.RequestForegroundColor, tea.RequestBackgroundColor)
}

// themeReply handles the terminal's color reports. The background is asked
// for last, so that's when both are known.
func (m *Model) themeReply(msg tea.Msg) bool {
	switch e := msg.(type) {
	case themeTickMsg:
		m.theme.ticking = false
		m.do(queryTheme())
	case tea.ForegroundColorMsg:
		m.theme.fg = e.Color
	case tea.BackgroundColorMsg:
		// Only a terminal that answers gets asked again.
		if !m.theme.ticking {
			m.theme.ticking = true
			m.do(tea.Tick(themeInterval, func(time.Time) tea.Msg { return themeTickMsg{} }))
		}
		if m.theme.fg == nil || e.Color == nil {
			break
		}
		fg, bg := toRGB(m.theme.fg), toRGB(e.Color)
		selection := blend(bg, fg, selectionBlend)
		pal := palette{accent: cBlue, muted: mute(fg, bg, selection), selection: selection}
		if c, ok := omarchyAccent(m.theme.omarchy, bg); ok {
			pal.accent = c
		}
		m.setPalette(pal)
	default:
		return false
	}
	return true
}

func (m *Model) setPalette(p palette) {
	if p == m.theme.pal {
		return
	}
	m.theme.pal = p
	m.st = newStyles(p)
	m.search.SetStyles(inputStyles(p))
	m.picker.input.SetStyles(inputStyles(p))
	for i := range m.form.inputs {
		m.form.inputs[i].SetStyles(inputStyles(p))
	}
	m.readerStale = true
}

func inputStyles(p palette) textinput.Styles {
	s := textinput.DefaultDarkStyles()
	for _, st := range []*textinput.StyleState{&s.Focused, &s.Blurred} {
		st.Placeholder = lipgloss.NewStyle().Foreground(p.muted)
		st.Suggestion = st.Placeholder
		st.Prompt = lipgloss.NewStyle().Foreground(p.accent)
		st.Text = lipgloss.NewStyle()
	}
	return s
}

// omarchyAccent reads the accent from an Omarchy theme's colors.toml. The
// theme only counts if its background is the one the terminal reported:
// otherwise the terminal has colors of its own.
func omarchyAccent(path string, bg color.RGBA) (color.Color, bool) {
	var theme struct{ Accent, Background string }
	if path == "" {
		return nil, false
	}
	if _, err := toml.DecodeFile(path, &theme); err != nil {
		return nil, false // not Omarchy, or caught mid-switch
	}
	accent, ok1 := parseHex(theme.Accent)
	themeBG, ok2 := parseHex(theme.Background)
	return accent, ok1 && ok2 && themeBG == bg
}

func parseHex(s string) (color.RGBA, bool) {
	c := color.RGBA{A: 255}
	n, err := fmt.Sscanf(s, "#%02x%02x%02x", &c.R, &c.G, &c.B)
	return c, err == nil && n == 3 && len(s) == 7
}

// toRGB drops alpha, which see-through terminals report for the background.
func toRGB(c color.Color) color.RGBA {
	if c, ok := c.(color.RGBA); ok {
		c.A = 255
		return c
	}
	r, g, b, _ := c.RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
}

// mute blends fg toward bg as far as it can while staying readable, also on
// the selection's background.
func mute(fg, bg, selection color.RGBA) color.RGBA {
	for t := mutedBlend; t > 0; t -= 0.01 {
		if c := blend(fg, bg, t); min(contrast(c, bg), contrast(c, selection)) >= mutedContrast {
			return c
		}
	}
	return fg
}

func blend(a, b color.RGBA, t float64) color.RGBA {
	mix := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*(1-t) + float64(y)*t)) }
	return color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 255}
}

// contrast is the WCAG contrast ratio, from 1 (same) to 21 (black on white).
func contrast(a, b color.RGBA) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func luminance(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}
