package tui

// Test Traceability Table
// | ID    | Category | Description                                                              | Priority |
// | FA-01 | Happy    | An ask waiting with the screen free opens its question by itself         | P0       |
// | FA-02 | Happy    | Allowed, the script goes on, the note says so, and the path stays allowed | P0       |
// | FA-03 | Security | Denied, the script stops, the note says so, and the path stays denied     | P0       |
// | FA-04 | Happy    | Esc puts the question off with a mark in the panel; the mark reopens it   | P1       |
// | FA-05 | Edge     | While the screen is held the question waits and tries again               | P1       |
// | FA-06 | Edge     | An ask answered elsewhere closes the question left open                   | P1       |
// | FA-07 | Happy    | The interface's menu offers its permissions, listing the decisions kept    | P1       |
// | FA-08 | Happy    | A click turns a decision around, allowed to denied, and keeps it          | P1       |

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/llm"
	"github.com/jg/mo/internal/tools"
)

// fsAskModel makes a model with one interface whose script writes a file
// when its button is clicked, and the folder the script writes in.
func fsAskModel(t *testing.T) (model, *tools.UIs, int, string) {
	t.Helper()
	m := sidebarModel(t, 140)
	dir := t.TempDir()
	uis := tools.NewUIs("", dir)
	uis.SetConversation("c1")
	m.session.Agent = &agent.Agent{Tools: tools.NewRegistry(tools.Env{WorkDir: dir, Jobs: m.jobs(), UIs: uis}, tools.Options{})}
	m.running = true
	tree := `{"type":"panel","children":[{"type":"button","id":"go","label":"Go","on_click":"save"}]}`
	script := `function save() return fs.write("note.txt", "hola") end`
	quoted, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	output, isError := m.session.Agent.Tools.Run(context.Background(), llm.ToolCall{Name: "ui", Args: []byte(`{"action":"create","title":"Writer","tree":` + tree + `,"script":` + string(quoted) + `}`)})
	if isError {
		t.Fatalf("create: %s", output)
	}
	return m, uis, uis.List()[0].ID, dir
}

// fsAskClick clicks the interface's button from a side, so its script waits
// for a permission while the test goes on, and returns when the script ends.
func fsAskClick(t *testing.T, uis *tools.UIs, id int) <-chan struct{} {
	t.Helper()
	done := fsAskFire(t, uis, id)
	deadline := time.Now().Add(5 * time.Second)
	for len(uis.FsPending()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the script's ask never waited")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return done
}

// fsAskFire clicks the interface's button from a side and returns when the
// script ends, asked or not.
func fsAskFire(t *testing.T, uis *tools.UIs, id int) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		uis.Fire(id, "go", "click")
	}()
	return done
}

// chooseFsAsk takes one of the question's options, as a user would.
func chooseFsAsk(t *testing.T, m model, option int) model {
	t.Helper()
	if m.popup == nil || !m.popup.fsAsk {
		t.Fatalf("no question about a permission:\n%s", shown(m))
	}
	for range option {
		updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		m = updated.(model)
	}
	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return updated.(model)
}

func TestFsAsks(t *testing.T) {
	t.Run("FA-01 an ask waiting with the screen free opens its question by itself", func(t *testing.T) {
		m, uis, id, _ := fsAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = updated.(model)

		if m.popup == nil || !m.popup.fsAsk || !strings.Contains(m.popup.title, "UI 1 asks to edit") || !strings.Contains(m.popup.description, "note.txt") {
			t.Errorf("popup %+v\n%s", m.popup, shown(m))
		}
		m = chooseFsAsk(t, m, 0)
		<-done
	})

	t.Run("FA-02 allowed, the script goes on, the note says so, and the path stays allowed", func(t *testing.T) {
		m, uis, id, dir := fsAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = chooseFsAsk(t, updated.(model), 0)
		<-done

		data, err := os.ReadFile(filepath.Join(dir, "note.txt"))
		if err != nil || string(data) != "hola" || m.popup != nil || !strings.Contains(shown(m), "UI 1 allowed edit of") {
			t.Errorf("err %v data %q popup %v shown:\n%s", err, data, m.popup, shown(m))
		}

		done = fsAskFire(t, uis, id)
		<-done
		updated, _ = m.Update(uiChangedMsg{})
		m = updated.(model)
		if len(uis.FsPending()) != 0 || m.popup != nil {
			t.Errorf("pending %d popup %v", len(uis.FsPending()), m.popup)
		}
	})

	t.Run("FA-03 denied, the script stops, the note says so, and the path stays denied", func(t *testing.T) {
		m, uis, id, dir := fsAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = chooseFsAsk(t, updated.(model), 1)
		<-done

		if _, err := os.ReadFile(filepath.Join(dir, "note.txt")); err == nil || m.popup != nil || !strings.Contains(shown(m), "UI 1 denied edit of") {
			t.Errorf("err %v popup %v shown:\n%s", err, m.popup, shown(m))
		}

		done = fsAskFire(t, uis, id)
		<-done
		if len(uis.FsPending()) != 0 {
			t.Errorf("pending %d", len(uis.FsPending()))
		}
	})

	t.Run("FA-04 Esc puts the question off with a mark in the panel; the mark reopens it", func(t *testing.T) {
		m, uis, id, _ := fsAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = updated.(model)
		updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		m = updated.(model)

		asked := m.popup == nil
		marked := strings.Contains(ansi.Strip(m.View().Content), "⏸")
		updated, _ = m.Update(uiChangedMsg{})
		m = updated.(model)
		putOff := m.popup == nil
		m = clickOn(t, m, "Writer")

		if !asked || !marked || !putOff || m.popup == nil || !m.popup.fsAsk {
			t.Errorf("asked %v marked %v putOff %v popup %+v\n%s", asked, marked, putOff, m.popup, shown(m))
		}
		m = chooseFsAsk(t, m, 0)
		<-done
	})

	t.Run("FA-05 while the screen is held the question waits and tries again", func(t *testing.T) {
		m, uis, id, _ := fsAskModel(t)
		m.popup = &popup{title: "Elsewhere"}

		done := fsAskClick(t, uis, id)
		updated, cmd := m.Update(uiChangedMsg{})
		m = updated.(model)
		held := m.popup != nil && !m.popup.fsAsk && m.fsAskQ().retrying && cmd != nil

		m.popup = nil
		updated, _ = m.Update(fsAskRetryMsg{})
		m = updated.(model)

		if !held || m.popup == nil || !m.popup.fsAsk {
			t.Errorf("held %v popup %+v", held, m.popup)
		}
		m = chooseFsAsk(t, m, 0)
		<-done
	})

	t.Run("FA-06 an ask answered elsewhere closes the question left open", func(t *testing.T) {
		m, uis, id, _ := fsAskModel(t)

		done := fsAskClick(t, uis, id)
		updated, _ := m.Update(uiChangedMsg{})
		m = updated.(model)
		if m.popup == nil || !m.popup.fsAsk {
			t.Fatalf("no question:\n%s", shown(m))
		}
		ask := uis.FsPending()[0]
		if !uis.FsAnswer(ask.ID, true) {
			t.Fatal("FsAnswer refused the ask")
		}
		<-done

		updated, _ = m.Update(uiChangedMsg{})
		m = updated.(model)
		if m.popup != nil {
			t.Errorf("popup %+v stayed over an ask that is gone", m.popup)
		}
	})

	t.Run("FA-07 the interface's menu offers its permissions, listing the decisions kept", func(t *testing.T) {
		m, uis, id, _ := fsAskModel(t)
		uis.SetPerm(id, "edit:/home/user/note.txt", true)

		updated, _ := m.uiMenu(id)
		m = updated.(model)
		if !strings.Contains(menuView(m), "permissions") {
			t.Fatalf("menu:\n%s", menuView(m))
		}
		m = pick(t, m, "permissions")
		if !strings.Contains(menuView(m), "note.txt") || !strings.Contains(menuView(m), "allowed") {
			t.Errorf("permissions menu:\n%s", menuView(m))
		}
	})

	t.Run("FA-08 a click turns a decision around, allowed to denied, and keeps it", func(t *testing.T) {
		m, uis, id, _ := fsAskModel(t)
		const key = "edit:/home/user/note.txt"
		uis.SetPerm(id, key, true)

		updated, _ := m.uiMenu(id)
		m = updated.(model)
		m = pick(t, m, "permissions")
		m = pick(t, m, "allowed")

		ui, _ := uis.Get(id)
		if ui.Perms[key] || !strings.Contains(menuView(m), "denied") {
			t.Errorf("perms %+v menu:\n%s", ui.Perms, menuView(m))
		}
	})
}
