package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestArrowsGoInAndBack(t *testing.T) {
	m, _ := setup(t)
	press(m, "]") // Local: Starred, All, Tech, Go Blog, LWN, xkcd
	press(m, "down", "down")
	if m.place() != placeList || m.cursor != 2 || m.items[2].Read {
		t.Fatalf("down should only move: place=%v cursor=%d", m.place(), m.cursor)
	}
	press(m, "right")
	if m.place() != placeArticle || m.open.ID != m.items[2].ID {
		t.Fatalf("right should open the article, place=%v", m.place())
	}
	press(m, "down")
	if m.cursor != 2 || m.reader.YOffset() != arrowLines {
		t.Errorf("down should scroll: cursor=%d y=%d", m.cursor, m.reader.YOffset())
	}
	press(m, "end")
	if !m.atBottom() || m.cursor != 2 {
		t.Error("end should go to the end of the article")
	}
	press(m, "left")
	if m.place() != placeList || m.cursor != 2 {
		t.Fatalf("left should go back to where you were, place=%v cursor=%d", m.place(), m.cursor)
	}
	press(m, "left")
	if m.place() != placeFeeds || m.view.kind != sideAll {
		t.Fatalf("left again should go to the feeds: %v %+v", m.place(), m.view)
	}
	press(m, "down", "down")
	if m.view.title != "Go Blog" || len(m.items) != 3 {
		t.Fatalf("down in the feeds → %+v", m.view)
	}
	press(m, "enter")
	if m.place() != placeList || m.view.title != "Go Blog" {
		t.Fatalf("enter should go to the feed's articles: %v", m.place())
	}
	press(m, "enter")
	if m.place() != placeArticle {
		t.Error("enter should open the article")
	}
	press(m, "esc", "esc", "esc", "esc")
	if m.place() != placeFeeds {
		t.Errorf("escape ends up at the feeds, not %v", m.place())
	}
}

func TestFoldersFoldWithArrows(t *testing.T) {
	m, _ := setup(t)
	press(m, "]", "tab", "down", "down")
	if m.view.title != "Go Blog" {
		t.Fatalf("view = %+v", m.view)
	}
	press(m, "left") // to its folder
	if m.view.title != "Tech" || m.side[m.sideCursor].collapsed {
		t.Fatalf("left on a feed → %+v", m.view)
	}
	press(m, "left")
	if !m.side[m.sideCursor].collapsed || m.place() != placeFeeds {
		t.Fatal("left on a folder should fold it")
	}
	press(m, "right")
	if m.side[m.sideCursor].collapsed || m.place() != placeFeeds {
		t.Fatal("right should unfold it")
	}
	press(m, "right")
	if m.place() != placeList || len(m.items) != 8 {
		t.Errorf("right on an open folder should show its articles: %v, %d", m.place(), len(m.items))
	}
}

func TestAccountsAreReachableWithArrows(t *testing.T) {
	m, _ := setup(t) // accounts: FreshRSS, Local
	press(m, "tab", "up", "up")
	if !m.onAccount || m.account().ID != "freshrss:home" || m.view.kind != sideAll {
		t.Fatalf("up past Starred should be on this account: %v %s %+v", m.onAccount, m.account().ID, m.view)
	}
	press(m, "up") // nothing above
	press(m, "down")
	if !m.onAccount || m.account().ID != "local" || len(m.items) != 10 {
		t.Fatalf("down → the other account, got %s with %d items", m.account().ID, len(m.items))
	}
	checkView(t, m)
	press(m, "down")
	if m.onAccount || m.view.kind != sideStarred {
		t.Errorf("down from the last account → %+v", m.view)
	}
	press(m, "up", "right")
	if m.onAccount || m.place() != placeList || m.view.kind != sideAll {
		t.Errorf("right → its articles, got %v %+v", m.place(), m.view)
	}
}

func TestBackKeepsSearchWhileReading(t *testing.T) {
	m, _ := setup(t)
	press(m, "]", "/", "z", "e", "b", "r", "a", "enter", "down", "enter")
	if m.open == nil || m.query != "zebra" {
		t.Fatalf("open=%v query=%q", m.open, m.query)
	}
	press(m, "esc")
	if m.open != nil || m.query != "zebra" || m.cursor != 1 {
		t.Fatalf("esc from a result should go back to the results: query=%q cursor=%d", m.query, m.cursor)
	}
	press(m, "esc")
	if m.query != "" || m.place() != placeList {
		t.Errorf("esc again should clear the search: %q %v", m.query, m.place())
	}
}

func TestOpenArticleStaysInTheList(t *testing.T) {
	m, st := setup(t)
	press(m, "]", "s", "down", "s", "down", "s", "g", "s", "down", "enter")
	id := m.open.ID
	press(m, "s") // no longer starred, but still being read
	m.loadItems(0, true)
	if len(m.items) != 3 || m.items[m.cursor].ID != id || m.cursor != 1 {
		t.Fatalf("the open article left the list: %d items, cursor %d", len(m.items), m.cursor)
	}
	it, _ := st.Item(context.Background(), id)
	if err := st.DeleteFeed(context.Background(), it.FeedID); err != nil {
		t.Fatal(err)
	}
	m.loadItems(0, true)
	if m.open != nil {
		t.Error("a deleted article should close")
	}
}

func TestArticleKeysNeedAnArticle(t *testing.T) {
	m, st := setup(t)
	press(m, "tab", "s", "m")
	it, _ := st.Item(context.Background(), m.items[0].ID)
	if it.Starred || it.Read {
		t.Errorf("s and m in the feeds changed an article nobody picked: %+v", it)
	}
}

func menuLabels(m *Model) string {
	var out []string
	for _, it := range m.menu.items {
		out = append(out, it.key+" "+it.label)
	}
	return strings.Join(out, "\n")
}

func TestMenuRunsShortcuts(t *testing.T) {
	m, st := setup(t)
	press(m, "]", ".")
	if m.overlay != overlayMenu || !strings.Contains(checkView(t, m), "Mark as read") {
		t.Fatalf("menu:\n%s", checkView(t, m))
	}
	id := m.items[0].ID
	press(m, "s") // its shortcut works in the menu
	if it, _ := st.Item(context.Background(), id); !it.Starred || m.overlay != overlayNone {
		t.Error("s in the menu should star and close it")
	}
	press(m, ".")
	if !strings.Contains(menuLabels(m), "s Remove star") {
		t.Errorf("the menu should know it's starred:\n%s", menuLabels(m))
	}
	press(m, "enter") // the first item
	if m.place() != placeArticle {
		t.Error("Read should open the article")
	}
	press(m, "enter")
	if m.overlay != overlayMenu || !strings.Contains(menuLabels(m), "m Mark as unread") {
		t.Errorf("enter on an open article should show its menu:\n%s", menuLabels(m))
	}
	press(m, "left")
	if m.overlay != overlayNone || m.open == nil {
		t.Error("left should only close the menu")
	}
}

// Every shortcut in a menu has to do something where the menu was opened.
func TestMenuItemsAllWork(t *testing.T) {
	places := map[string][]string{
		"list": {}, "article": {"enter"}, "feed": {"tab", "down", "down"},
		"folder": {"tab", "down"}, "account": {"tab", "up", "up"}, "search": {"/", "z", "e", "b", "r", "a", "enter"},
	}
	for name, keys := range places {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			open := func() *Model {
				m, _ := setup(t)
				m.extractor = nil
				press(m, "]")
				press(m, keys...)
				press(m, ".")
				return m
			}
			n := len(open().menu.items)
			if n < 3 {
				t.Errorf("%s: only %d items", name, n)
			}
			for i := range n {
				m := open()
				it := m.menu.items[i]
				if it.label == "" {
					continue
				}
				if it.key == "v" {
					continue // would start a browser
				}
				for m.menu.cursor != i {
					press(m, "down")
				}
				before := ansi.Strip(m.View().Content)
				m.overlay = overlayNone
				closed := m.View().Content
				m.overlay = overlayMenu
				m.cmds = nil
				press(m, "enter")
				if m.View().Content == closed && !m.syncing && len(m.cmds) == 0 {
					t.Errorf("%s: %q %q did nothing:\n%s", name, it.key, it.label, before)
				}
			}
		})
	}
}

func TestMenuOpensBesideTheSelection(t *testing.T) {
	m, _ := setup(t)
	press(m, "]")
	resize(m, 200, 50)
	row := func(out, s string) int {
		for i, l := range strings.Split(out, "\n") {
			if strings.Contains(l, s) {
				return i
			}
		}
		return -1
	}
	for _, downs := range []int{0, 1, 9} {
		press(m, "home")
		for range downs {
			press(m, "down")
		}
		press(m, ".")
		out := checkView(t, m)
		menuTop, menuEnd := row(out, "╭"), row(out, "╰")
		sel := m.layout().top + m.cursorTop
		end := m.layout().top + m.cursorEnd
		if menuTop < 0 || menuTop < end && menuEnd >= sel {
			t.Errorf("item %d: the menu (%d-%d) covers the headline at %d:\n%s", downs, menuTop, menuEnd, sel, out)
		}
		press(m, "esc")
	}
	press(m, "tab", "down", "down", ".")
	out := checkView(t, m)
	if a, b := row(out, "╭"), row(out, "▌    Go Blog"); a != b {
		t.Errorf("menu at row %d, its feed at %d:\n%s", a, b, out)
	}
}

func TestMenuGroups(t *testing.T) {
	m, _ := setup(t)
	m.showMenu(menu{items: []menuItem{{}, {key: "a", label: "A"}, {}, {}, {key: "b", label: "B"}, {}}})
	if len(m.menu.items) != 3 {
		t.Fatalf("items = %+v", m.menu.items)
	}
	press(m, "down")
	if m.menu.cursor != 2 {
		t.Errorf("down should skip the line, cursor=%d", m.menu.cursor)
	}
	press(m, "down")
	if m.menu.cursor != 0 {
		t.Errorf("and wrap around, cursor=%d", m.menu.cursor)
	}
}

func TestLinksMenu(t *testing.T) {
	m, _ := setup(t)
	m.items[0].Content = strings.Repeat(`<p>Some text.</p>`, 3) + links(12) + `<a href="file:///etc/passwd">bad</a>`
	press(m, "enter", "right")
	if m.overlay != overlayMenu || len(m.menu.items) != 13 {
		t.Fatalf("right in an article should list its links: %+v", m.menu.items)
	}
	checkView(t, m)
	press(m, "1", "2")
	if m.menu.cursor != 11 {
		t.Errorf("typing 12 → item %d", m.menu.cursor+1)
	}
	press(m, "7")
	if m.menu.cursor != 6 {
		t.Errorf("there's no 127: start over with 7, got %d", m.menu.cursor+1)
	}
	press(m, "1", "3", "enter")
	if !strings.Contains(m.status, "only opens web") {
		t.Errorf("a feed shouldn't be able to open local files: %q", m.status)
	}
}

func links(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(`<a href="https://example.com/` + string(rune('a'+i)) + `">link</a> `)
	}
	return b.String()
}

func TestNarrowWindowShowsFeedsAlone(t *testing.T) {
	m, _ := setup(t)
	resize(m, 50, 20)
	if out := checkView(t, m); strings.Contains(out, "Starred") {
		t.Fatalf("no room for the sidebar:\n%s", out)
	}
	press(m, "left")
	if out := checkView(t, m); !strings.Contains(out, "Starred") || !strings.Contains(out, "Remote Feed") {
		t.Errorf("the feeds should take over:\n%s", out)
	}
	press(m, "down", "right")
	if m.view.kind != sideFolder || m.place() != placeList {
		t.Errorf("→ %+v", m.view)
	}
}

func TestArticleDetailsBreakBetweenParts(t *testing.T) {
	m, _ := setup(t)
	m.items[0].Author = "Somebody With A Long Name"
	press(m, "enter")
	for w := 40; w < 110; w++ {
		resize(m, w, 30)
		out := strings.ReplaceAll(checkView(t, m), "\u00a0", " ")
		if !strings.Contains(out, "min read") || !strings.Contains(out, "Somebody With A Long Name") {
			t.Fatalf("%d wide: details broke in the middle:\n%s", w, out)
		}
	}
}

func TestHintsFit(t *testing.T) {
	m, _ := setup(t)
	for w := 30; w < 160; w += 5 {
		resize(m, w, 30)
		for _, k := range []string{"enter", "esc", "esc", "right"} {
			press(m, k)
			lines := strings.Split(checkView(t, m), "\n")
			if last := lines[len(lines)-1]; m.status == "" && strings.Contains(last, "…") {
				t.Errorf("%d wide: hints are cut off: %q", w, last)
			}
		}
	}
}

func TestSearchLeavesTheOpenArticle(t *testing.T) {
	m, _ := setup(t)
	press(m, "enter", "/", "down")
	if m.open != nil || m.cursor != 1 {
		t.Errorf("open=%v cursor=%d; the keys would act on another article than the open one", m.open != nil, m.cursor)
	}
}
