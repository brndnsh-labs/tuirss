package tui

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func resize(m *Model, w, h int) { m.Update(tea.WindowSizeMsg{Width: w, Height: h}) }

func TestLayoutAddsUp(t *testing.T) {
	for _, open := range []bool{false, true} {
		t.Run(fmt.Sprintf("open=%v", open), func(t *testing.T) {
			t.Parallel()
			m, _ := setup(t)
			if open {
				press(m, "j")
			}
			for w := 20; w <= 220; w += 3 {
				for _, h := range []int{8, 24, 30, 36, 52, 80} {
					resize(m, w, h)
					l := m.layout()
					if l.stacked {
						if l.listH+1+l.readerH != l.bodyH || l.readerY != l.top+l.listH+1 || l.readerW != w {
							t.Fatalf("%dx%d stacked: %+v", w, h, l)
						}
					} else if l.reader && l.readerX+l.readerW != w {
						t.Fatalf("%dx%d: the article ends at %d: %+v", w, h, l.readerX+l.readerW, l)
					}
					if open && !l.reader || !open && !l.list {
						t.Fatalf("%dx%d open=%v: %+v", w, h, open, l)
					}
					checkView(t, m)
				}
			}
		})
	}
}

func TestHalfWidthStacksListAboveArticle(t *testing.T) {
	m, _ := setup(t)
	press(m, "]") // Local, ten articles
	resize(m, 99, 52)
	if out := checkView(t, m); !strings.Contains(out, "All articles") {
		t.Errorf("before opening:\n%s", out)
	}
	press(m, "j")
	l := m.layout()
	if !l.stacked || l.side || l.readerW != 99 {
		t.Fatalf("layout = %+v", l)
	}
	lines := strings.Split(checkView(t, m), "\n")
	list := strings.Join(lines[l.top:l.top+l.listH], "\n")
	for _, it := range m.items[:5] {
		if !strings.Contains(list, headline(it)[:50]) {
			t.Errorf("%q should be readable in the list:\n%s", headline(it), list)
		}
	}
	// The list takes no more rows than it needs.
	all := m.items
	m.items = all[:1]
	if l := m.layout(); l.listH != 2 {
		t.Errorf("one article and its day take 2 rows, not %d", l.listH)
	}
	m.items = all
	// A short window shows only the article.
	resize(m, 99, 25)
	if l := m.layout(); l.list || l.readerW != 99 {
		t.Errorf("quarter tile: %+v", l)
	}
}

func TestListKeepsUpcomingArticlesInSight(t *testing.T) {
	m, _ := setup(t)
	press(m, "]")
	resize(m, 99, 38)
	press(m, "j")
	for i := range len(m.items) - 1 {
		l := m.layout()
		list := strings.Join(strings.Split(checkView(t, m), "\n")[l.top:l.top+l.listH], "\n")
		for _, j := range []int{i, i + 1} {
			if !strings.Contains(list, headline(m.items[j])[:12]) {
				t.Errorf("article %d open: %q isn't in the list:\n%s", i, headline(m.items[j]), list)
			}
		}
		press(m, "j")
	}
}

func TestCompactList(t *testing.T) {
	m, _ := setup(t)
	press(m, "]")
	resize(m, 100, 30)
	count := func() int { return strings.Count(checkView(t, m), " post ") }
	roomy := count()
	if out := checkView(t, m); !strings.Contains(out, " · ") {
		t.Errorf("feed and age should share a line:\n%s", out)
	}
	press(m, "d")
	if n := count(); n != len(m.items) || n <= roomy {
		t.Errorf("compact shows %d articles, roomy %d, of %d", n, roomy, len(m.items))
	}
	press(m, "d")
	if n := count(); n != roomy {
		t.Errorf("back to roomy: %d articles, want %d", n, roomy)
	}
	resize(m, 100, 24)
	press(m, "d", "d")
	if !strings.Contains(m.status, "too short") {
		t.Errorf("status = %q", m.status)
	}
}

func TestUnreadDotsOnlyWhereTheyTellYouSomething(t *testing.T) {
	m, _ := setup(t)
	if out := checkView(t, m); strings.Contains(out, "●") {
		t.Errorf("everything listed is unread:\n%s", out)
	}
	press(m, "t")
	if out := checkView(t, m); !strings.Contains(out, "●") {
		t.Errorf("read and unread are mixed here:\n%s", out)
	}
}

func TestClampLines(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"short", "short"},
		{"one two three", "one two|three"},
		{"one two three four five", "one two|three f…"},
		{"averyveryverylongword", "averyver|yverylo…"},
		{"日本語の見出しです", "日本語の|見出しで…"},
	} {
		got := clampLines(tc.in, 8, 2)
		if tc.in != "日本語の見出しです" && strings.Join(got, "|") != tc.want {
			t.Errorf("clampLines(%q) = %q, want %q", tc.in, got, tc.want)
		}
		for _, l := range got {
			if ansi.StringWidth(l) > 8 || len(got) > 2 {
				t.Errorf("clampLines(%q) = %q doesn't fit", tc.in, got)
			}
		}
	}
}

// The height used to lay the list out has to match what's drawn.
func TestItemHeights(t *testing.T) {
	m, _ := setup(t)
	it := m.items[0]
	for _, compact := range []bool{false, true} {
		for w := 12; w < 120; w += 7 {
			for _, title := range []string{"", "x", strings.Repeat("word ", 30), strings.Repeat("x", 60), "日本語" + strings.Repeat("の見出し", 9)} {
				it.Title = title
				r := itemRenderer{m: m, w: w, now: m.now(), compact: compact, multiFeed: true, agoW: 8}
				if got := len(r.rows(it, true)); got != r.height(it) {
					t.Errorf("w=%d compact=%v %q: %d rows, height says %d", w, compact, title, got, r.height(it))
				}
			}
		}
	}
}

func TestTint(t *testing.T) {
	s := newStyles(palette{accent: cBlue, muted: cFaint})
	if got := s.tint("x"); got != "x" {
		t.Errorf("without a known background: %q", got)
	}
	s.selection = color.RGBA{1, 2, 3, 255}
	row := s.tint(s.key.Render("a") + "b" + s.muted.Render("c"))
	bg := "\x1b[48;2;1;2;3m"
	if n := strings.Count(row, bg); n != 3 || ansi.Strip(row) != "abc" {
		t.Errorf("tint = %q (%d backgrounds)", row, n)
	}
}
