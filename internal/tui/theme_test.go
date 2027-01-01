package tui

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func hex(t *testing.T, s string) color.RGBA {
	t.Helper()
	c, ok := parseHex(s)
	if !ok {
		t.Fatalf("bad color %q", s)
	}
	return c
}

func reportColors(t *testing.T, m *Model, fg, bg string) {
	t.Helper()
	m.Update(tea.ForegroundColorMsg{Color: hex(t, fg)})
	m.Update(tea.BackgroundColorMsg{Color: hex(t, bg)})
}

func TestMutedTextIsReadable(t *testing.T) {
	for name, c := range map[string][2]string{
		"tokyo-night": {"#a9b1d6", "#1a1b26"},
		"everforest":  {"#d3c6aa", "#2d353b"},
		"matte-black": {"#bebebe", "#121212"},
		"rose-pine":   {"#575279", "#faf4ed"}, // light, and low contrast to begin with
		"white":       {"#000000", "#ffffff"},
	} {
		fg, bg := hex(t, c[0]), hex(t, c[1])
		selection := blend(bg, fg, selectionBlend)
		got := mute(fg, bg, selection)
		if r := contrast(got, bg); r < mutedContrast {
			t.Errorf("%s: muted contrast %.2f", name, r)
		}
		if r := contrast(got, selection); r < mutedContrast {
			t.Errorf("%s: muted contrast %.2f on the selected row", name, r)
		}
		if contrast(got, bg) >= contrast(fg, bg) {
			t.Errorf("%s: muted text doesn't stand back from normal text", name)
		}
	}
	// Nothing to give up when the theme's own text is barely readable.
	fg, bg := color.RGBA{120, 120, 120, 255}, color.RGBA{90, 90, 90, 255}
	if got := mute(fg, bg, bg); got != fg {
		t.Errorf("low-contrast theme: muted = %v, want the foreground", got)
	}
}

func TestThemeFollowsTerminal(t *testing.T) {
	m, _ := setup(t)
	m.theme.omarchy = filepath.Join(t.TempDir(), "colors.toml")
	if m.theme.pal != ansiPalette() {
		t.Fatal("should start on the ANSI palette")
	}
	reportColors(t, m, "#a9b1d6", "#1a1b26")
	first := m.theme.pal
	if first.accent != cBlue || first.muted == cFaint {
		t.Fatalf("palette without an Omarchy theme = %+v", first)
	}
	if !m.theme.ticking {
		t.Error("a terminal that answers should be asked again")
	}
	if m.st.meta.GetForeground() != first.muted {
		t.Error("styles weren't rebuilt")
	}
	checkView(t, m)

	// A theme switch, noticed by the next query.
	reportColors(t, m, "#4c4f69", "#eff1f5")
	if m.theme.pal.muted == first.muted {
		t.Error("muted color didn't follow the switch")
	}
}

func TestOmarchyAccent(t *testing.T) {
	m, _ := setup(t)
	m.theme.omarchy = filepath.Join(t.TempDir(), "colors.toml")
	write := func(s string) {
		if err := os.WriteFile(m.theme.omarchy, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mode = \"dark\"\naccent = \"#82FB9C\"\nbackground = \"#0B0C16\"\nforeground = \"#ddf7ff\"\n")
	reportColors(t, m, "#ddf7ff", "#0b0c16")
	if m.theme.pal.accent != hex(t, "#82fb9c") {
		t.Errorf("accent = %v, want the theme's", m.theme.pal.accent)
	}
	// See-through windows report an alpha with the same color.
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{0x0b, 0x0c, 0x16, 0xcc}})
	if m.theme.pal.accent != hex(t, "#82fb9c") {
		t.Errorf("accent = %v with a see-through background", m.theme.pal.accent)
	}
	// This terminal has its own colors, so the desktop's accent isn't for it.
	reportColors(t, m, "#ffffff", "#300a24")
	if m.theme.pal.accent != cBlue {
		t.Errorf("accent = %v in a terminal with its own colors", m.theme.pal.accent)
	}
	write("accent = ") // half-written
	reportColors(t, m, "#ddf7ff", "#0b0c16")
	if m.theme.pal.accent != cBlue {
		t.Errorf("accent = %v from a broken file", m.theme.pal.accent)
	}
}

// Things that redraw the open article must not lose your place in it.
func TestReaderKeepsPlace(t *testing.T) {
	m, _ := setup(t)
	press(m, "j")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	press(m, "space")
	y := m.reader.YOffset()
	if y == 0 {
		t.Fatal("space didn't page down")
	}
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"star", func() { press(m, "s") }},
		{"resize", func() {
			m.Update(tea.WindowSizeMsg{Width: 138, Height: 20})
			m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 10, CellHeight: 20})
		}},
		{"image arriving", func() { m.Update(imageLoadedMsg{src: "https://example.com/a.png"}) }},
		{"theme switch", func() { reportColors(t, m, "#4c4f69", "#eff1f5") }},
	} {
		step.do()
		if got := m.reader.YOffset(); got != y {
			t.Errorf("%s moved the reader from line %d to %d", step.name, y, got)
		}
	}
	press(m, "j")
	if got := m.reader.YOffset(); got != 0 {
		t.Errorf("next article opened at line %d", got)
	}
}
