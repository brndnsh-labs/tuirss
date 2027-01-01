package tui

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/backend"
)

type (
	refreshMsg      struct{}
	spinMsg         struct{}
	syncProgressMsg struct {
		account string
		p       backend.Progress
	}
	syncDoneMsg struct {
		res  backend.SyncResult
		errs map[string]error // by account id; nil entry = synced fine
	}
)

var spinner = []string{"⣾", "⣽", "⣻", "⢿", "⡿", "⣟", "⣯", "⣷"}

func spinTick() tea.Cmd {
	return tea.Tick(90*time.Millisecond, func(time.Time) tea.Msg { return spinMsg{} })
}

func (m *Model) scheduleRefresh() tea.Cmd {
	return tea.Tick(m.refresh, func(time.Time) tea.Msg { return refreshMsg{} })
}

// startSync runs every backend in a goroutine, streaming progress back as
// messages. Only one sync runs at a time.
func (m *Model) startSync() tea.Cmd {
	if m.syncing || len(m.backends) == 0 {
		return nil
	}
	m.syncing = true
	m.syncProg = backend.Progress{}
	m.syncMaxID, _ = m.store.MaxItemID(m.ctx)
	ch := make(chan tea.Msg, 32)
	m.syncCh = ch
	backends, ctx, st, keepRead := m.backends, m.ctx, m.store, m.keepRead
	go func() {
		var total backend.SyncResult
		errs := map[string]error{}
		for _, b := range backends {
			id := b.AccountID()
			res, err := b.Sync(ctx, func(p backend.Progress) {
				select {
				case ch <- syncProgressMsg{account: id, p: p}:
				default: // drop progress rather than block the sync
				}
			})
			total.Feeds += res.Feeds
			total.Updated += res.Updated
			total.NotModified += res.NotModified
			total.NewItems += res.NewItems
			total.Failed = append(total.Failed, res.Failed...)
			if err != nil && ctx.Err() == nil {
				slog.Error("sync failed", "account", id, "err", err)
				errs[id] = err
			} else {
				errs[id] = nil
			}
		}
		if keepRead > 0 && ctx.Err() == nil {
			if n, err := st.Cleanup(ctx, time.Now().Add(-keepRead)); err != nil {
				slog.Error("cleaning up old articles", "err", err)
			} else if n > 0 {
				slog.Info("cleaned up old articles", "count", n)
			}
		}
		ch <- syncDoneMsg{res: total, errs: errs}
	}()
	m.startTicking()
	return m.waitSync()
}

// syncNow syncs right away, or right after the sync that's already running,
// which doesn't know about whatever just changed.
func (m *Model) syncNow() {
	if m.syncing {
		m.syncNext = true
		return
	}
	m.loudSync = true
	m.do(m.startSync())
}

// startTicking runs the spinner while anything is in progress.
func (m *Model) startTicking() {
	if !m.ticking {
		m.ticking = true
		m.do(spinTick())
	}
}

func (m *Model) waitSync() tea.Cmd {
	ch := m.syncCh
	if ch == nil {
		return nil
	}
	return func() tea.Msg { return <-ch }
}

func (m *Model) accountName(id string) string {
	for _, a := range m.accounts {
		if a.ID == id {
			return a.Name
		}
	}
	return id
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// notifyArrivals sends a desktop notification about unread articles newer
// than afterID, unless tuirss has the focus.
func (m *Model) notifyArrivals(afterID int64) {
	if !m.notify || !m.blurred {
		return
	}
	feeds, err := m.store.NewUnread(m.ctx, afterID)
	if err != nil {
		slog.Error("counting new articles", "err", err)
		return
	}
	total := 0
	var names []string
	for _, f := range feeds {
		total += f.Count
		names = append(names, f.Title)
	}
	if total == 0 {
		return
	}
	if n := len(names); n > 3 {
		names = append(names[:3], fmt.Sprintf("%d more", n-3))
	}
	m.do(tea.Notify(plural(total, "new article"), strings.Join(names, ", ")))
}

func (m *Model) finishSync(msg syncDoneMsg) {
	// Feed failures are reported after the first sync and manual refreshes,
	// not every background refresh; the sidebar's ! marks persist either way.
	loud := m.loudSync || m.lastSync.IsZero()
	m.syncing = false
	m.syncCh = nil
	m.lastSync = m.now()
	before := m.countSnapshot()
	m.reloadAccounts()
	m.reloadSidebar()
	m.loadItems(0, true)
	if msg.res.NewItems > 0 {
		m.highlightArrivals(m.syncMaxID, before)
		m.notifyArrivals(m.syncMaxID)
	}
	var failures []error
	for id, err := range msg.errs {
		if err == nil {
			delete(m.acctErr, id)
			continue
		}
		m.acctErr[id] = err.Error()
		failures = append(failures, fmt.Errorf("%s: %w", m.accountName(id), err))
	}
	switch {
	case len(failures) > 0 && loud:
		m.fail(errors.Join(failures...))
	case len(msg.res.Failed) > 0 && loud && msg.res.NewItems > 0:
		m.setStatus(fmt.Sprintf("✓ %s · %s failed", plural(msg.res.NewItems, "new article"), plural(len(msg.res.Failed), "feed")), true)
	case len(msg.res.Failed) > 0 && loud:
		m.setStatus(fmt.Sprintf("%s failed to refresh (marked ! in the sidebar)", plural(len(msg.res.Failed), "feed")), true)
	case msg.res.NewItems > 0:
		m.flash("✓ " + plural(msg.res.NewItems, "new article"))
	case loud && !m.syncNext && !m.welcoming():
		m.flash("✓ up to date")
	}
	m.loudSync = false
	if m.syncNext {
		m.syncNext = false
		m.syncNow()
	}
}
