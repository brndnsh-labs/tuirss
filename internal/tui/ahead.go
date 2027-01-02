package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/store"
)

// Articles are made ready before they're opened: their images (lookAhead) and,
// if they'll show it, their full text. With one open that's the one after it.
// Otherwise it's the one under the cursor, which both enter and j open, but only
// once the cursor rests there: moving through a list shouldn't download
// everything on the way.

const restTime = 150 * time.Millisecond

type restedMsg struct{ id int64 }

// upcoming is the article that's likely opened next.
func (m *Model) upcoming() (store.Item, bool) {
	i := m.cursor
	if m.open != nil {
		i++
	} else if !m.rested {
		return store.Item{}, false
	}
	if i >= len(m.items) {
		return store.Item{}, false
	}
	return m.items[i], true
}

// settleRest notices when the cursor gets to another article.
func (m *Model) settleRest() {
	var id int64
	if it := m.current(); it != nil && m.open == nil {
		id = it.ID
	}
	if id == m.resting {
		return
	}
	m.resting, m.rested = id, false
	if id != 0 {
		m.do(tea.Tick(restTime, func(time.Time) tea.Msg { return restedMsg{id} }))
	}
}

func (m *Model) gotRest(msg restedMsg) {
	if msg.id != m.resting {
		return // it moved on
	}
	m.rested = true
	if it, ok := m.upcoming(); ok && m.wantFull(it) {
		m.fetchFull(it, false)
	}
}
