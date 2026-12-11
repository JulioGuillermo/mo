package tui

// Test Traceability Table
// | ID    | Category | Description                                                                            | Priority |
// | CB-01 | Happy    | While compacting, its line says click to see the summary; a click opens the box with it | P0       |
// | CB-02 | Happy    | The box stays open once the compaction is done, until it is closed                      | P1       |
// | CB-03 | Edge     | y copies the summary; a click outside closes it                                         | P1       |

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/agent"
)

// compactingModel is a model mid-compaction, with two pieces of summary.
func compactingModel(t *testing.T) model {
	t.Helper()
	m := savedModel(t)
	m.running = true
	m.runStarted = time.Now()
	m = sendTo(t, m, activityMsg(agent.CompactingActivity))
	m = sendTo(t, m, compactTextMsg("- fixed the build\n"))
	return sendTo(t, m, compactTextMsg("- tests pass"))
}

func sendTo(t *testing.T, m model, msg tea.Msg) model {
	t.Helper()
	updated, _ := m.Update(msg)
	return updated.(model)
}

func TestCompactBox(t *testing.T) {
	t.Run("CB-01 while compacting, its line says click to see the summary; a click opens the box with it", func(t *testing.T) {
		m := compactingModel(t)

		line, regions := m.upperLayout()
		if text := ansi.Strip(line); !strings.Contains(text, "compacting") || !strings.Contains(text, "click to see the summary") {
			t.Errorf("line %q", text)
		}
		clicked, _ := regions[0].do(m)
		opened := clicked.(model)

		if opened.compactWin == nil {
			t.Fatal("the box did not open")
		}
		view := ansi.Strip(opened.View().Content)
		if !strings.Contains(view, "- fixed the build") || !strings.Contains(view, "- tests pass") || !strings.Contains(view, "writing…") {
			t.Errorf("box:\n%s", view)
		}
	})

	t.Run("CB-02 the box stays open once the compaction is done, until it is closed", func(t *testing.T) {
		m := compactingModel(t)
		opened, _ := m.openCompactBox()
		done := sendTo(t, opened.(model), activityMsg(""))

		if done.compactWin == nil || !done.compactRun.done {
			t.Fatalf("box %v done %v", done.compactWin, done.compactRun.done)
		}
		if view := ansi.Strip(done.View().Content); strings.Contains(view, "writing…") || !strings.Contains(view, "- tests pass") {
			t.Errorf("box:\n%s", view)
		}
		closed, _ := done.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		if closed.(model).compactWin != nil {
			t.Error("esc did not close the box")
		}
	})

	t.Run("CB-03 y copies the summary; a click outside closes it", func(t *testing.T) {
		m := compactingModel(t)
		opened, _ := m.openCompactBox()
		m = opened.(model)

		_, cmd := m.Update(tea.KeyPressMsg{Code: 'y'})
		if cmd == nil {
			t.Error("y copied nothing")
		}
		outside, _ := m.Update(tea.MouseClickMsg{})
		if outside.(model).compactWin != nil {
			t.Error("a click outside did not close the box")
		}
	})
}
