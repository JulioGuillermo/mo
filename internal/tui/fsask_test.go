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
// | FA-09 | Happy    | The question goes over the interface's dialog; the answer frees it        | P0       |
// | FA-10 | Edge     | An event arriving while the script waits keeps its turn, not lost         | P1       |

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
	return fsAskModelWithScript(t, `function save() return fs.write("note.txt", "hola") end`)
}

// fsAskModelWithScript makes a model with one interface whose button runs
// the script's save function when clicked, and the folder it works in.
func fsAskModelWithScript(t *testing.T, script string) (model, *tools.UIs, int, string) {
	t.Helper()
	m := sidebarModel(t, 140)
	dir := t.TempDir()
	uis := tools.NewUIs("", dir)
	uis.SetConversation("c1")
	m.session.Agent = &agent.Agent{Tools: tools.NewRegistry(tools.Env{WorkDir: dir, Jobs: m.jobs(), UIs: uis}, tools.Options{})}
	m.running = true
	tree := `{"type":"panel","children":[{"type":"button","id":"go","label":"Go","on_click":"save"}]}`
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

// pointOn finds the first place on screen showing text, as a click would.
func pointOn(t *testing.T, m model, text string) tea.Mouse {
	t.Helper()
	view := ansi.Strip(m.View().Content)
	for y, line := range strings.Split(view, "\n") {
		if x := strings.Index(line, text); x >= 0 {
			return tea.Mouse{X: ansi.StringWidth(line[:x]) + 1, Y: y, Button: tea.MouseLeft}
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, view)
	return tea.Mouse{}
}

// updateSoon feeds a message to the model and fails when the model does not
// take it in a moment: no message, a script waiting for a permission answer
// among them, may hold the screen's loop.
func updateSoon(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	type taken struct {
		m   model
		cmd tea.Cmd
	}
	done := make(chan taken, 1)
	go func() {
		updated, cmd := m.Update(msg)
		done <- taken{updated.(model), cmd}
	}()
	select {
	case r := <-done:
		return r.m, r.cmd
	case <-time.After(5 * time.Second):
		t.Fatal("the model did not take the message; something holds its loop")
		return m, nil
	}
}

// offLoop runs a command's messages as the program would, off the test's own
// goroutine, so a script that waits for the answer does not stall the test.
func offLoop(t *testing.T, cmd tea.Cmd) <-chan tea.Msg {
	t.Helper()
	msgs := make(chan tea.Msg, 16)
	var pump func(cmd tea.Cmd, depth int)
	pump = func(cmd tea.Cmd, depth int) {
		if cmd == nil || depth > 6 {
			return
		}
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, each := range batch {
				pump(each, depth+1)
			}
			return
		}
		if msg != nil {
			msgs <- msg
		}
	}
	go pump(cmd, 0)
	return msgs
}

// awaitFired waits for what a script led to among the messages it sent.
func awaitFired(t *testing.T, msgs <-chan tea.Msg) tea.Msg {
	t.Helper()
	for {
		select {
		case msg := <-msgs:
			if fired, ok := msg.(uiFiredMsg); ok {
				return fired
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the script's outcome never came")
			return nil
		}
	}
}

// fsAskDialog opens the test interface as its dialog and clicks its button
// as a user would, returning the model and the command running the script.
func fsAskDialog(t *testing.T, m model) (model, tea.Cmd) {
	t.Helper()
	m = clickOnFor(t, m, "Writer", 3)
	if m.uiOpen == 0 {
		t.Fatalf("the interface is not open as a dialog")
	}
	m, cmd := updateSoon(t, m, tea.MouseClickMsg(pointOn(t, m, "Go")))
	if cmd == nil {
		t.Fatal("the click started no script")
	}
	return m, cmd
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
		if !uis.FsAnswer(ask.ID, true, "") {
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

	t.Run("FA-09 the question goes over the interface's dialog; the answer frees it", func(t *testing.T) {
		m, uis, id, dir := fsAskModel(t)
		m, cmd := fsAskDialog(t, m)

		// The script waits for the answer while the test goes on: the
		// question must open over the interface's own dialog, which holds
		// the screen the way any other screen holder does not.
		fired := offLoop(t, cmd)
		deadline := time.Now().Add(5 * time.Second)
		for len(uis.FsPending()) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the script's ask never waited")
			}
			time.Sleep(10 * time.Millisecond)
		}
		updated, _ := m.Update(uiChangedMsg{})
		m = updated.(model)
		if m.uiOpen != id {
			t.Fatalf("the interface's dialog is not open: %d", m.uiOpen)
		}
		if m.popup == nil || !m.popup.fsAsk {
			t.Fatalf("no question over the open dialog:\n%s", shown(m))
		}

		m = chooseFsAsk(t, m, 0)
		updated, _ = m.Update(awaitFired(t, fired))
		m = updated.(model)
		if data, err := os.ReadFile(filepath.Join(dir, "note.txt")); err != nil || string(data) != "hola" {
			t.Errorf("err %v data %q", err, data)
		}
		if m.uiOpen != id {
			t.Errorf("the interface's dialog closed after the answer: %d", m.uiOpen)
		}
	})

	t.Run("FA-10 an event arriving while the script waits keeps its turn, not lost", func(t *testing.T) {
		m, uis, id, dir := fsAskModel(t)
		m, cmd := fsAskDialog(t, m)
		fired := offLoop(t, cmd)
		deadline := time.Now().Add(5 * time.Second)
		for len(uis.FsPending()) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the script's ask never waited")
			}
			time.Sleep(10 * time.Millisecond)
		}

		// A second click while the script waits is kept for its turn: not
		// run over the first, and not lost.
		updated, now := m.uiFire(id, "go", "click")
		m = updated.(model)
		if now != nil {
			t.Error("a second script started while the first waits")
		}

		updated, _ = m.Update(uiChangedMsg{})
		m = updated.(model)
		m = chooseFsAsk(t, m, 0)
		updated, second := m.Update(awaitFired(t, fired))
		m = updated.(model)
		if second == nil {
			t.Fatal("the event kept for its turn never ran")
		}
		updated, _ = m.Update(awaitFired(t, offLoop(t, second)))
		m = updated.(model)
		if _, err := os.ReadFile(filepath.Join(dir, "note.txt")); err != nil {
			t.Errorf("err %v", err)
		}
		if len(uis.FsPending()) != 0 || m.popup != nil {
			t.Errorf("pending %d popup %v", len(uis.FsPending()), m.popup)
		}
	})
}
