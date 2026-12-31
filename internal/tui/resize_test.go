package tui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRedrawOnceResizeSettles(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	first := resizeSettledMsg{m.resizes}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	clears := func(msg tea.Msg) bool {
		_, cmd := m.Update(msg)
		return cmd != nil && fmt.Sprintf("%T", cmd()) == fmt.Sprintf("%T", tea.Sequence(tea.ClearScreen, tea.ClearScreen)())
	}
	if clears(first) {
		t.Error("redrew while the window was still being resized")
	}
	if !clears(resizeSettledMsg{m.resizes}) {
		t.Error("should redraw once the size settles")
	}
}
