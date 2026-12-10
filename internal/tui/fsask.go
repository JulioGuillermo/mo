package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/jg/mo/internal/tools"
)

// The file-system permissions the interfaces' scripts ask for. A script
// that writes waits for the user's answer as long as it takes, so the
// question is put over the screen as soon as the screen can take it, and
// put off until the user reopens it when they cannot answer then.

// fsAskRetry is how long the screen waits to ask again while something
// else holds it.
const fsAskRetry = time.Second

// fsAskRetryMsg asks again about a waiting permission once nothing else is
// open.
type fsAskRetryMsg struct{}

// fsAskQueue is how the permission asks that wait for the user stand:
// whether the last question was put off, whether a retry is coming while
// the screen is busy, which interface to ask about (0 for any), and the
// ask the open question shows.
type fsAskQueue struct {
	postponed bool
	retrying  bool
	want      int
	open      int
}

func (m *model) fsAskQ() *fsAskQueue {
	if m.fsAsks == nil {
		m.fsAsks = &fsAskQueue{}
	}
	return m.fsAsks
}

// syncFsAsks looks at the permission asks that wait after the interfaces
// changed: it drops a question whose ask is gone, and asks about the ones
// that wait when the question was not put off.
func (m model) syncFsAsks() (tea.Model, tea.Cmd) {
	uis := m.uis()
	if uis == nil {
		return m, nil
	}
	pending := uis.FsPending()
	if m.popup != nil && m.popup.fsAsk && !fsAskPresent(pending, m.fsAskQ().open) {
		m.popup = nil
		m.fsAskQ().open = 0
	}
	if len(pending) == 0 {
		m.fsAskQ().postponed = false
		return m, nil
	}
	if m.fsAskQ().postponed {
		return m, nil
	}
	return m.askFs(0)
}

// askFs opens the question about the ask waiting by the lowest number, of
// the interface named (any when id is 0), or tries again in a moment while
// something else holds the screen.
func (m model) askFs(id int) (tea.Model, tea.Cmd) {
	m.fsAskQ().want = id
	ask := m.oldestFsAsk(id)
	if ask == nil {
		m.fsAskQ().postponed = false
		return m, nil
	}
	if m.popup != nil && m.popup.fsAsk {
		return m, nil
	}
	if m.fsAskBusy() {
		if m.fsAskQ().retrying {
			return m, nil
		}
		m.fsAskQ().retrying = true
		return m, tea.Tick(fsAskRetry, func(time.Time) tea.Msg { return fsAskRetryMsg{} })
	}
	return m.openFsAsk(*ask)
}

// fsAskBusy tells whether the screen holds something the question cannot go
// over.
func (m model) fsAskBusy() bool {
	return m.popup != nil || m.dialog != nil || m.settings != nil || m.viewer != nil
}

// fsAskRetried takes the retry after the screen was busy.
func (m model) fsAskRetried() (tea.Model, tea.Cmd) {
	m.fsAskQ().retrying = false
	return m.askFs(m.fsAskQ().want)
}

// reopenFsAsk opens the question about the asks of one interface that
// waits, after the user put it off: its mark in the side panel.
func (m model) reopenFsAsk(id int) (tea.Model, tea.Cmd) {
	m.fsAskQ().postponed = false
	return m.askFs(id)
}

// fsAskWaiting are the interfaces with a permission ask waiting, by their
// number, for the mark in the side panel.
func (m model) fsAskWaiting() map[int]bool {
	waiting := map[int]bool{}
	if uis := m.uis(); uis != nil {
		for _, ask := range uis.FsPending() {
			waiting[ask.UI] = true
		}
	}
	return waiting
}

// oldestFsAsk is the ask waiting by the lowest number, of the interface
// named (any when id is 0), or nil when none waits.
func (m model) oldestFsAsk(id int) *tools.FsAsk {
	uis := m.uis()
	if uis == nil {
		return nil
	}
	var found tools.FsAsk
	have := false
	for _, ask := range uis.FsPending() {
		if id != 0 && ask.UI != id {
			continue
		}
		if !have || ask.ID < found.ID {
			found, have = ask, true
		}
	}
	if !have {
		return nil
	}
	return &found
}

// fsAskPresent tells whether the ask by that number still waits.
func fsAskPresent(pending []tools.FsAsk, id int) bool {
	for _, ask := range pending {
		if ask.ID == id {
			return true
		}
	}
	return false
}

// openFsAsk shows the question about one waiting ask: what the script wants
// to do, and whether to let it. The choice is kept for that path, as the
// interfaces do.
func (m model) openFsAsk(ask tools.FsAsk) (tea.Model, tea.Cmd) {
	m.fsAskQ().open = ask.ID
	description := ask.Path + " · its script waits for your answer; the choice is kept for this path."
	if uis := m.uis(); uis != nil {
		if more := len(uis.FsPending()) - 1; more > 0 {
			description += fmt.Sprintf(" %d more ask.", more)
		}
	}
	m.popup = &popup{
		title:       fmt.Sprintf("UI %d asks to %s", ask.UI, ask.Kind),
		description: description,
		options: []huh.Option[string]{
			huh.NewOption("allow it", "allow"),
			huh.NewOption("deny it", "deny"),
		},
		fsAsk: true,
		do: func(m model, choice string) (tea.Model, tea.Cmd) {
			return m.answerFsAsk(ask, choice == "allow")
		},
		dismiss: func(m model) (tea.Model, tea.Cmd) {
			m.fsAskQ().postponed = true
			m.fsAskQ().open = 0
			return m.emit(m.printer.Note(fmt.Sprintf("UI %d waits for your permission · its mark in the side panel reopens the question", ask.UI)))
		},
	}
	return m, nil
}

// answerFsAsk gives the user's answer to the ask, then asks about the next
// that waits.
func (m model) answerFsAsk(ask tools.FsAsk, allow bool) (tea.Model, tea.Cmd) {
	m.fsAskQ().open = 0
	uis := m.uis()
	if uis == nil || !uis.FsAnswer(ask.ID, allow, "") {
		return m.emit(m.printer.Note("that permission ask is gone"))
	}
	verb := "allowed"
	if !allow {
		verb = "denied"
	}
	shown, note := m.emit(m.printer.Note(fmt.Sprintf("UI %d %s %s of %s", ask.UI, verb, ask.Kind, ask.Path)))
	m = shown.(model)
	asked, more := m.askFs(0)
	return asked, tea.Batch(note, more)
}
