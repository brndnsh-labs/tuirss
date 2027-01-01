package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/brndnsh-labs/tuirss/internal/render"
)

// Colors are the terminal's own ANSI palette, so tuirss follows whatever theme
// the terminal uses (Omarchy themes foot, Alacritty, Ghostty, …). The accent
// and the color of secondary text come from theme.go.
var (
	cBlue  = lipgloss.Color("4")
	cAlt   = lipgloss.Color("5")
	cFaint = lipgloss.Color("8") // lines and rules only: too dim for text
	cStar  = lipgloss.Color("3")
	cErr   = lipgloss.Color("1")
	cOK    = lipgloss.Color("2")
	cCode  = lipgloss.Color("6")
	cOnAcc = lipgloss.Color("0")
)

type styles struct {
	logo, crumb, crumbSep, headerRight lipgloss.Style
	sep                                lipgloss.Style
	sideHead, sideItem, sideEmpty      lipgloss.Style
	sideSel, sideCount, sideErr        lipgloss.Style
	sparkBar, sparkQuiet, sparkBase    lipgloss.Style
	selection                          color.Color // behind the selected row, if known
	acct, acctActive, acctMark         lipgloss.Style
	bar, dot, star, fresh, freshTitle  lipgloss.Style
	titleUnread, titleRead, titleCur   lipgloss.Style
	meta, day                          lipgloss.Style
	rTitle                             lipgloss.Style
	rMeta, rLink, rRule                lipgloss.Style
	status, key, ok, errMsg, spinner   lipgloss.Style
	box, boxTitle, boxKey, boxSel      lipgloss.Style
	muted, splash, splashLogo          lipgloss.Style
	render                             render.Styles
}

func newStyles(p palette) styles {
	n := lipgloss.NewStyle
	return styles{
		logo:        n().Background(p.accent).Foreground(cOnAcc).Bold(true).Padding(0, 1),
		crumb:       n().Bold(true),
		crumbSep:    n().Foreground(cFaint),
		headerRight: n().Foreground(p.muted),
		sep:         n().Foreground(cFaint),

		sideHead:   n().Foreground(p.muted).Bold(true),
		sideItem:   n(),
		sideEmpty:  n().Foreground(p.muted),
		sideSel:    n().Foreground(p.accent).Bold(true),
		sideCount:  n().Foreground(p.muted),
		sideErr:    n().Foreground(cErr),
		sparkBar:   n().Foreground(p.accent),
		sparkQuiet: n().Foreground(p.muted),
		sparkBase:  n().Foreground(cFaint),
		selection:  p.selection,

		acct:       n().Foreground(p.muted),
		acctActive: n().Bold(true),
		acctMark:   n().Foreground(p.accent),

		bar:         n().Foreground(p.accent),
		dot:         n().Foreground(p.accent),
		star:        n().Foreground(cStar),
		fresh:       n().Foreground(cStar).Bold(true),
		freshTitle:  n().Foreground(p.accent).Bold(true),
		titleUnread: n().Bold(true),
		titleRead:   n().Foreground(p.muted),
		titleCur:    n().Bold(true).Foreground(p.accent),
		meta:        n().Foreground(p.muted),
		day:         n().Foreground(cAlt).Bold(true),

		rTitle: n().Bold(true).Foreground(p.accent),
		rMeta:  n().Foreground(p.muted),
		rLink:  n().Foreground(p.muted).Underline(true),
		rRule:  n().Foreground(cFaint),

		status:  n().Foreground(p.muted),
		key:     n().Foreground(p.accent).Bold(true),
		ok:      n().Foreground(cOK),
		errMsg:  n().Foreground(cErr),
		spinner: n().Foreground(cAlt),

		box:      n().Border(lipgloss.RoundedBorder()).BorderForeground(p.accent).Padding(1, 2),
		boxTitle: n().Foreground(p.accent).Bold(true),
		boxKey:   n().Foreground(p.accent).Bold(true),
		boxSel:   n().Foreground(p.accent).Bold(true),

		muted:      n().Foreground(p.muted),
		splash:     n().Foreground(p.muted),
		splashLogo: n().Foreground(p.accent).Bold(true),

		render: render.Styles{
			Heading:   n().Bold(true).Foreground(p.accent),
			Link:      n().Foreground(p.accent).Underline(true),
			LinkRef:   n().Foreground(p.muted),
			Code:      n().Foreground(cCode),
			CodeBlock: n().Foreground(cCode),
			Quote:     n().Foreground(cAlt),
			Muted:     n().Foreground(p.muted),
			Bullet:    n().Foreground(p.accent),
		},
	}
}

// tint puts the selection color behind a styled row. Each style in the row ends
// with a reset, so the background is set again after every one.
func (s styles) tint(row string) string {
	if s.selection == nil {
		return row
	}
	bg := ansi.NewStyle().BackgroundColor(s.selection).String()
	return bg + strings.ReplaceAll(row, ansi.ResetStyle, ansi.ResetStyle+bg) + ansi.ResetStyle
}
