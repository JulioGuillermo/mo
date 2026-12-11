package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/agent"
)

const compactBoxHelp = "↑↓ pgup pgdn scroll · y copy · esc closes"

// compacting is the summary being written while the agent compacts: what
// the model has said so far, and when the compaction started. It is done
// once the summary is whole; its box stays open to read it at leisure.
type compacting struct {
	started time.Time
	text    strings.Builder
	done    bool
}

// compactBox shows the compaction's summary over the screen, live while it
// streams: top is the first row shown, and follow keeps the last in view.
type compactBox struct {
	top    int
	follow bool
}

// watchCompaction starts the watch when a compaction begins, and marks its
// summary done when the agent waits on something else again.
func (m *model) watchCompaction(activity string) {
	switch {
	case activity == agent.CompactingActivity:
		m.compactRun = &compacting{started: time.Now()}
	case m.compactRun != nil:
		m.compactRun.done = true
	}
}

func (m model) openCompactBox() (tea.Model, tea.Cmd) {
	if m.compactRun == nil {
		return m, nil
	}
	m.compactWin = &compactBox{follow: true}
	m.popup = nil
	return m, nil
}

// compactBoxWidth is how wide the box is drawn, and its text this wide.
func (m model) compactBoxWidth() int {
	return max(min(m.printer.width+4, m.width-2), 20)
}

// compactBoxRows is how many rows of the summary the box shows.
func (m model) compactBoxRows() int {
	return max(m.height-6, 3)
}

// compactSummary is the summary written so far, wrapped to the box's text.
func (m model) compactSummary() []string {
	run := m.compactRun
	if run == nil || run.text.Len() == 0 {
		return []string{dimStyle.Render("  waiting for the summary…")}
	}
	text := strings.TrimSpace(run.text.String())
	return strings.Split(hangingWrap(text, m.compactBoxWidth()-4), "\n")
}

// compactBoxLines are the rows of the summary shown now, scrolled.
func (m model) compactBoxLines() []string {
	box := m.compactWin
	body := m.compactSummary()
	rows := m.compactBoxRows()
	last := max(len(body)-rows, 0)
	if box.follow {
		box.top = last
	}
	box.top = min(max(box.top, 0), last)
	return body[box.top:min(box.top+rows, len(body))]
}

// overCompactBox draws the box over the screen, in its middle.
func (m model) overCompactBox(screen string) string {
	run := m.compactRun
	width := m.compactBoxWidth()
	title := compactPill().Render(" compacting ")
	if !run.done {
		title += dimStyle.Render(" · writing…")
	}
	lines := []string{title, ""}
	for _, line := range m.compactBoxLines() {
		lines = append(lines, ansi.Truncate(line, width-4, "…"))
	}
	lines = append(lines, "", dimStyle.Render(compactBoxHelp))
	drawn := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent()).Padding(0, 1).Width(width).
		Background(col(uiNow().popup)).Render(strings.Join(lines, "\n"))
	x, y := max((m.width-lipgloss.Width(drawn))/2, 0), max((m.height-lipgloss.Height(drawn))/2, 0)
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(drawn).X(x).Y(y).Z(1),
	).Render()
}

// updateCompactBox scrolls the box, copies its summary or closes it; a
// click outside it closes it too.
func (m model) updateCompactBox(msg tea.Msg) (tea.Model, tea.Cmd) {
	box := m.compactWin
	page := max(m.compactBoxRows()-2, 1)
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "q", "ctrl+c":
			m.compactWin = nil
		case "up", "k":
			m.scrollCompactBox(-1)
		case "down", "j":
			m.scrollCompactBox(1)
		case "pgup", "b":
			m.scrollCompactBox(-page)
		case "pgdown", "space", "f":
			m.scrollCompactBox(page)
		case "home", "g":
			box.follow, box.top = false, 0
		case "end", "G":
			box.follow = true
		case "y":
			if run := m.compactRun; run.text.Len() > 0 {
				return m.flashCopied(run.text.String(), "copied the summary")
			}
		}
	case tea.MouseWheelMsg:
		if msg.Button == tea.MouseWheelUp {
			m.scrollCompactBox(-3)
		} else {
			m.scrollCompactBox(3)
		}
	case tea.MouseClickMsg:
		m.compactWin = nil
	case tea.WindowSizeMsg:
		return m, m.resize(msg)
	}
	return m, nil
}

// scrollCompactBox moves the box by rows; reaching the end follows it again.
func (m model) scrollCompactBox(rows int) {
	box := m.compactWin
	last := max(len(m.compactSummary())-m.compactBoxRows(), 0)
	if box.follow {
		box.top = last
	}
	box.top = min(max(box.top+rows, 0), last)
	box.follow = box.top == last
}

func compactPill() lipgloss.Style {
	return lipgloss.NewStyle().Background(col(uiNow().purple)).Foreground(col(uiNow().onAccent)).Bold(true)
}
