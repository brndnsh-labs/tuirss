package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// rest is what happens when the cursor has stayed on an article for a moment.
func rest(m *Model) []string { return runImages(m, restedMsg{m.resting}) }

func TestPreloadsTheSelectedArticle(t *testing.T) {
	for name, tc := range map[string]struct {
		w, h    int
		sidebar bool
	}{
		"wide":                  {190, 55, true},
		"wide, without sidebar": {190, 55, false},
		"half width":            {90, 55, true},
		"small":                 {80, 24, true},
	} {
		t.Run(name, func(t *testing.T) {
			m := setupGalleries(t, 3, "")
			m.gfx.preload = true
			m.showSidebar = tc.sidebar
			m.Update(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
			m.Update(resizeSettledMsg{m.resizes})
			m.goToFeeds() // where the sidebar always shows

			loaded := rest(m)
			slices.Sort(loaded)
			if want := []string{"1-00.png", "1-01.png", "1-02.png"}; !slices.Equal(loaded, want) {
				t.Fatalf("loaded %v, want %v", loaded, want)
			}
			if m.open != nil || m.items[0].Read || !m.inFeeds {
				t.Error("it shouldn't look opened")
			}
			press(m, "enter")
			if more := rest(m); len(more) != 0 {
				t.Errorf("loaded %v again on the way to the list", more)
			}
			m.Update(openNext)
			if len(m.gfx.place) != 3 || len(m.gfx.wanted) != 0 || len(drawn(m)) == 0 {
				t.Errorf("its images should be there right away, in the right size: %+v", m.gfx.place)
			}
			for src := range m.gfx.loading {
				if slices.ContainsFunc(m.gfx.place, func(p imgPlace) bool { return p.src == src }) {
					t.Errorf("%s was made again", src)
				}
			}
		})
	}
}

func TestPassingByLoadsNothing(t *testing.T) {
	m := setupGalleries(t, 3, "")
	m.gfx.preload = true
	first := m.resting
	m.goToList()
	press(m, "down")
	if loaded := runImages(m, restedMsg{first}); len(loaded) != 0 {
		t.Errorf("loaded %v of an article that was passed", loaded)
	}
	if loaded := rest(m); len(loaded) != 3 || loaded[0][0] != '2' {
		t.Errorf("loaded %v, want the second article's", loaded)
	}

	m = setupGalleries(t, 3, "")
	if loaded := rest(m); len(loaded) != 0 {
		t.Errorf("loaded %v with preloading off", loaded)
	}
}

func TestSelectedArticleGetsItsFullText(t *testing.T) {
	m, _, ex := setupFullText(t)
	id := m.current().ID
	get := func() {
		_, cmd := m.Update(restedMsg{m.resting})
		settleCmds(m, cmd)
	}
	get()
	if ex.count() != 0 {
		t.Fatal("this feed shows its own text")
	}
	m.items[m.cursor].FeedFullText = true
	get()
	if it := m.current(); ex.count() != 1 || it.ID != id || it.FullContent == "" || m.open != nil {
		t.Errorf("fetched %d times, now at %+v", ex.count(), it)
	}
}
