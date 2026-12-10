package tui

// Test Traceability Table
// | ID    | Category | Description                                                              | Priority |
// | EX-01 | Happy    | An exec ask opens with its command highlighted and a rule to keep        | P0       |
// | EX-02 | Happy    | Allowed, the command runs and the note says so; nothing kept, asks again | P0       |
// | EX-03 | Happy    | A rule kept from the question lets the command through from now on       | P0       |
// | EX-04 | Security | Denied, the command does not run, the denial kept, the next run fails    | P0       |
// | EX-05 | Edge     | Esc in the rule form goes back to the question, still waiting            | P1       |

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/tools"
)

// The command the test interface's script runs, and the file it leaves in
// the folder it works in when it runs.
const (
	execAskCmd  = "touch exec-made.txt"
	execAskFile = "exec-made.txt"
)

// execAskModel makes a model with one interface whose script runs a
// command when its button is clicked.
func execAskModel(t *testing.T) (model, *tools.UIs, int, string) {
	t.Helper()
	return fsAskModelWithScript(t, `function save() sh.run("`+execAskCmd+`") end`)
}

// execAskRun clicks the interface's button and waits for the script to end,
// failing when it waits for an answer instead: the question was expected
// not to come.
func execAskRun(t *testing.T, uis *tools.UIs, id int) {
	t.Helper()
	done := fsAskFire(t, uis, id)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the script waited for an answer that was not expected")
	}
}

func TestExecAsks(t *testing.T) {
	t.Run("EX-01 an exec ask opens with its command highlighted and a rule to keep", func(t *testing.T) {
		m, uis, id, _ := execAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = updated.(model)

		if m.popup == nil || !m.popup.fsAsk || m.popup.command != execAskCmd ||
			!strings.Contains(m.popup.title, "UI 1 asks to exec") {
			t.Fatalf("popup %+v\n%s", m.popup, shown(m))
		}
		keys := make([]string, 0, len(m.popup.options))
		for _, option := range m.popup.options {
			keys = append(keys, option.Key)
		}
		if len(keys) != 3 || keys[1] != "allow it, keeping a rule…" {
			t.Errorf("options %q", keys)
		}
		// The command goes on the screen as one highlighted block.
		highlighted := false
		for _, line := range m.popupLayout().lines {
			if strings.Contains(ansi.Strip(line), execAskCmd) && strings.Contains(line, "\x1b[") {
				highlighted = true
			}
		}
		if !highlighted {
			t.Errorf("the command is not on screen highlighted:\n%s", ansi.Strip(m.View().Content))
		}
		m = chooseFsAsk(t, m, 0)
		<-done
	})

	t.Run("EX-02 allowed, the command runs and the note says so; nothing kept, asks again", func(t *testing.T) {
		m, uis, id, dir := execAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = chooseFsAsk(t, updated.(model), 0)
		<-done

		if _, err := os.ReadFile(filepath.Join(dir, execAskFile)); err != nil {
			t.Errorf("the allowed command did not run: %v", err)
		}
		if m.popup != nil || !strings.Contains(shown(m), "UI 1 allowed exec of "+execAskCmd) {
			t.Errorf("popup %v shown:\n%s", m.popup, shown(m))
		}

		// Nothing was kept, so the next run asks again.
		done = fsAskClick(t, uis, id)
		updated, _ = m.Update(uiChangedMsg{})
		m = chooseFsAsk(t, updated.(model), 0)
		<-done
		if len(uis.FsPending()) != 0 || m.popup != nil {
			t.Errorf("pending %d popup %v", len(uis.FsPending()), m.popup)
		}
	})

	t.Run("EX-03 a rule kept from the question lets the command through from now on", func(t *testing.T) {
		m, uis, id, dir := execAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = chooseFsAsk(t, updated.(model), 1)

		// The rule form opens with the parts of the command as plain rules.
		if m.settings == nil || !strings.Contains(screen(m), execAskCmd) || !strings.Contains(screen(m), "one per line") {
			t.Fatalf("no rule form with the command:\n%s", screen(m))
		}
		m = enter(t, m)
		<-done

		if _, err := os.ReadFile(filepath.Join(dir, execAskFile)); err != nil {
			t.Errorf("the allowed command did not run: %v", err)
		}
		ui, _ := uis.Get(id)
		if !slices.Contains(ui.ExecRules, execAskCmd) {
			t.Errorf("rules %q kept none for %q", ui.ExecRules, execAskCmd)
		}
		if !strings.Contains(shown(m), "kept as rules: "+execAskCmd) {
			t.Errorf("shown:\n%s", shown(m))
		}

		// The rule covers the command now, so the next run needs no answer.
		execAskRun(t, uis, id)
		if len(uis.FsPending()) != 0 || m.popup != nil {
			t.Errorf("pending %d popup %v", len(uis.FsPending()), m.popup)
		}
	})

	t.Run("EX-04 denied, the command does not run, the denial kept, the next run fails at once", func(t *testing.T) {
		m, uis, id, dir := execAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = chooseFsAsk(t, updated.(model), 2)
		<-done

		if _, err := os.ReadFile(filepath.Join(dir, execAskFile)); err == nil {
			t.Error("the denied command ran")
		}
		if m.popup != nil || !strings.Contains(shown(m), "UI 1 denied exec of "+execAskCmd) {
			t.Errorf("popup %v shown:\n%s", m.popup, shown(m))
		}
		ui, _ := uis.Get(id)
		if !slices.Contains(ui.ExecDeny, execAskCmd) {
			t.Errorf("denials %q kept none for %q", ui.ExecDeny, execAskCmd)
		}

		// The denial is kept, so the next run fails at once, without asking.
		execAskRun(t, uis, id)
		if len(uis.FsPending()) != 0 || m.popup != nil {
			t.Errorf("pending %d popup %v", len(uis.FsPending()), m.popup)
		}
	})

	t.Run("EX-05 Esc in the rule form goes back to the question, still waiting", func(t *testing.T) {
		m, uis, id, _ := execAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = chooseFsAsk(t, updated.(model), 1)
		if m.settings == nil {
			t.Fatal("no rule form opened")
		}
		updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		m = updated.(model)

		if m.settings != nil || m.popup == nil || !m.popup.fsAsk || m.popup.command != execAskCmd {
			t.Fatalf("settings %v popup %+v\n%s", m.settings, m.popup, shown(m))
		}
		m = chooseFsAsk(t, m, 0)
		<-done
	})
}
