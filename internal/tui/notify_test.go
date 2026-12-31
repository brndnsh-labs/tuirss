package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/store"
)

// notifications runs the queued commands that are notifications and describes
// them. The message type is Bubble Tea's own, so it's known by its name.
func notifications(m *Model) []string {
	var out []string
	for _, c := range m.cmds {
		done := make(chan tea.Msg, 1)
		go func() { done <- c() }()
		if msg := <-done; strings.Contains(fmt.Sprintf("%T", msg), "notificationMsg") {
			out = append(out, fmt.Sprintf("%v", msg))
		}
	}
	return out
}

func TestNotifyArrivals(t *testing.T) {
	m, st := setup(t)
	ctx := context.Background()
	arrive := func(id string) {
		m.syncMaxID, _ = st.MaxItemID(ctx)
		feeds, _ := st.Feeds(ctx, "local")
		for _, f := range feeds {
			if _, err := st.UpsertItems(ctx, f.ID, []store.Item{{GUID: id, Title: "New"}, {GUID: id + "read", Title: "Seen elsewhere", Read: true}}); err != nil {
				t.Fatal(err)
			}
		}
		m.cmds = m.cmds[:0]
		m.notifyArrivals(m.syncMaxID)
	}

	m.Update(tea.BlurMsg{})
	arrive("a")
	if got := notifications(m); len(got) != 0 || m.View().ReportFocus {
		t.Errorf("notified without being asked to: %v", got)
	}
	m.notify = true
	if !m.View().ReportFocus {
		t.Error("knowing whether to notify needs focus reports")
	}
	arrive("b")
	if got := notifications(m); len(got) != 1 || !strings.Contains(got[0], "3 new articles") || !strings.Contains(got[0], "Go Blog, LWN, xkcd") {
		t.Errorf("notifications = %v", got)
	}
	m.Update(tea.FocusMsg{})
	arrive("c")
	if got := notifications(m); len(got) != 0 {
		t.Errorf("notified while in focus: %v", got)
	}
}
