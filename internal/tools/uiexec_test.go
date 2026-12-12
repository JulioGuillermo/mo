package tools

// Test Traceability Table
// | ID       | Category | Description                                                          | Priority |
// | EXEC-01 | Happy    | Exec rules and denials are kept on disk and come back on load         | P0       |
// | EXEC-02 | Happy    | A copy of an interface carries its own exec rules and denials         | P0       |
// | EXEC-03 | Happy    | A command every part of which a rule allows runs at once, no ask      | P0       |
// | EXEC-04 | Happy    | A command no rule covers waits, and the rule of the answer is kept    | P0       |
// | EXEC-05 | Happy    | A denial is remembered: the command fails at once the next time       | P0       |
// | EXEC-06 | Happy    | Of a compound command, only the parts no rule allows are asked        | P0       |
// | EXEC-07 | Error    | A denied part fails a compound command at once, without asking        | P0       |
// | EXEC-08 | Error    | Removing the interface cancels the exec ask waiting on it             | P0       |
// | EXEC-09 | Error    | A blocked rule keeps the command from running, without asking         | P0       |
// | EXEC-10 | Error    | A command that writes a file asks even where a rule matches           | P0       |
// | EXEC-11 | Happy    | A pipe and a write their own rules cover run without asking           | P1       |

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jg/mo/internal/sessions"
)

// execOnce runs execPermission under the lock as a script would; it is
// for the commands that need no answer, as the covered and the denied.
func execOnce(t *testing.T, uis *UIs, ui *UI, cmd string) error {
	t.Helper()
	uis.mu.Lock()
	defer uis.mu.Unlock()
	return uis.execPermission(ui, cmd)
}

// execPause starts execPermission under the lock as a script would and
// waits for its ask; the channel gives what execPermission answered.
func execPause(t *testing.T, uis *UIs, ui *UI, cmd string) <-chan error {
	t.Helper()
	answered := make(chan error, 1)
	go func() {
		uis.mu.Lock()
		err := uis.execPermission(ui, cmd)
		uis.mu.Unlock()
		answered <- err
	}()
	waitFS(t, "the exec ask", func() bool { return len(uis.FsPending()) == 1 })
	return answered
}

// execAskRun runs execPermission as a script would and answers its ask;
// it waits for what execPermission answered.
func execAskRun(t *testing.T, uis *UIs, ui *UI, cmd string, allow bool, rule string) error {
	t.Helper()
	answered := execPause(t, uis, ui, cmd)
	ask := uis.FsPending()[0]
	if !uis.FsAnswer(ask.ID, allow, rule) {
		t.Fatalf("FsAnswer refused the ask for %q", ask.Command)
	}
	select {
	case err := <-answered:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("execPermission did not answer after the reply")
		return nil
	}
}

func TestUIExecStorage(t *testing.T) {
	t.Run("EXEC-01 exec rules and denials are kept on disk and come back on load", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"ls *", "go test *"}
		ui.ExecDeny = []string{"rm /tmp/x"}
		uis.save()
		uis.mu.Unlock()
		kept, err := os.ReadFile(sessions.UIFile(uis.root, "c1"))
		if err != nil {
			t.Fatalf("uis.json: %s", err)
		}
		if !strings.Contains(string(kept), `"exec_rules":["ls *","go test *"]`) ||
			!strings.Contains(string(kept), `"exec_deny":["rm /tmp/x"]`) {
			t.Errorf("uis.json does not keep the exec decisions: %s", kept)
		}
		again := NewUIs(uis.root, uis.workDir)
		again.SetConversation("c1")
		loaded, ok := again.Get(ui.ID)
		if !ok {
			t.Fatal("the interface did not come back from the disk")
		}
		if !slices.Equal(loaded.ExecRules, []string{"ls *", "go test *"}) ||
			!slices.Equal(loaded.ExecDeny, []string{"rm /tmp/x"}) {
			t.Errorf("loaded exec decisions = %q, %q", loaded.ExecRules, loaded.ExecDeny)
		}
	})

	t.Run("EXEC-02 a copy of an interface carries its own exec rules and denials", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"ls *"}
		ui.ExecDeny = []string{"rm /tmp/x"}
		uis.mu.Unlock()
		first, ok := uis.Get(ui.ID)
		if !ok {
			t.Fatal("Get found no interface")
		}
		first.ExecRules[0] = "changed"
		first.ExecDeny[0] = "changed too"
		uis.mu.Lock()
		rules, denied := slices.Clone(ui.ExecRules), slices.Clone(ui.ExecDeny)
		uis.mu.Unlock()
		if rules[0] != "ls *" || denied[0] != "rm /tmp/x" {
			t.Errorf("the kept interface changed through its copy: %q, %q", rules, denied)
		}
	})
}

func TestUIExecPermission(t *testing.T) {
	t.Run("EXEC-03 a command every part of which a rule allows runs at once, no ask", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"ls *", "go *"}
		uis.mu.Unlock()
		for _, cmd := range []string{"ls /a", "ls", "go test ./internal/tools/"} {
			if err := execOnce(t, uis, ui, cmd); err != nil {
				t.Errorf("execPermission(%q) = %v, want no ask and no error", cmd, err)
			}
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks = %+v", asks)
		}
	})

	t.Run("EXEC-04 a command no rule covers waits, and the rule of the answer is kept", func(t *testing.T) {
		uis, ui := permUI(t)
		if err := execAskRun(t, uis, ui, "ls /a", true, "ls *"); err != nil {
			t.Fatalf("execPermission = %v", err)
		}
		uis.mu.Lock()
		rules := slices.Clone(ui.ExecRules)
		uis.mu.Unlock()
		if !slices.Equal(rules, []string{"ls *"}) {
			t.Errorf("ExecRules = %q", rules)
		}
		if err := execOnce(t, uis, ui, "ls /b"); err != nil {
			t.Errorf("the kept rule does not cover ls /b: %v", err)
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks = %+v", asks)
		}
	})

	t.Run("EXEC-05 a denial is remembered: the command fails at once the next time", func(t *testing.T) {
		uis, ui := permUI(t)
		err := execAskRun(t, uis, ui, "rm /tmp/x", false, "")
		if err == nil || !strings.Contains(err.Error(), "denied") {
			t.Fatalf("execPermission = %v", err)
		}
		uis.mu.Lock()
		denied := slices.Clone(ui.ExecDeny)
		uis.mu.Unlock()
		if !slices.Equal(denied, []string{"rm /tmp/x"}) {
			t.Errorf("ExecDeny = %q", denied)
		}
		if err := execOnce(t, uis, ui, "rm  /tmp/x"); err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("execPermission on the denied command = %v, want the denial at once", err)
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks after the denial = %+v", asks)
		}
	})

	t.Run("EXEC-06 of a compound command, only the parts no rule allows are asked", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"ls *"}
		uis.mu.Unlock()
		answered := execPause(t, uis, ui, "ls /a && rm /b")
		ask := uis.FsPending()[0]
		if ask.Kind != ExecPerm || ask.Command != "ls /a && rm /b" || !slices.Equal(ask.Parts, []string{"rm /b"}) {
			t.Errorf("pending ask = %+v", ask)
		}
		if !uis.FsAnswer(ask.ID, true, "rm /b") {
			t.Fatalf("FsAnswer refused ask %d", ask.ID)
		}
		select {
		case err := <-answered:
			if err != nil {
				t.Errorf("execPermission = %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("execPermission did not answer after the reply")
		}
		uis.mu.Lock()
		rules := slices.Clone(ui.ExecRules)
		uis.mu.Unlock()
		if !slices.Equal(rules, []string{"ls *", "rm /b"}) {
			t.Errorf("ExecRules = %q", rules)
		}
	})

	t.Run("EXEC-07 a denied part fails a compound command at once, without asking", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecDeny = []string{"rm /b"}
		uis.mu.Unlock()
		err := execOnce(t, uis, ui, "ls /a && rm /b")
		if err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("execPermission = %v, want the denial of the part", err)
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks = %+v", asks)
		}
	})

	t.Run("EXEC-08 removing the interface cancels the exec ask waiting on it", func(t *testing.T) {
		uis, ui := permUI(t)
		answered := execPause(t, uis, ui, "ls /a")
		if err := uis.Remove(ui.ID); err != nil {
			t.Fatalf("Remove: %s", err)
		}
		select {
		case err := <-answered:
			if err == nil {
				t.Error("execPermission went on after the interface was removed")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("execPermission did not end after the removal")
		}
	})

	t.Run("EXEC-09 a blocked rule keeps the command from running, without asking", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"!!!rm *"}
		uis.mu.Unlock()
		err := execOnce(t, uis, ui, "rm /tmp/x")
		if err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Errorf("execPermission = %v, want the blocked rule", err)
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks = %+v", asks)
		}
	})

	t.Run("EXEC-10 a command that writes a file asks even where a rule matches", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"echo *"}
		uis.mu.Unlock()
		answered := execPause(t, uis, ui, "echo hi > out.txt")
		ask := uis.FsPending()[0]
		if !slices.Equal(ask.Parts, []string{"echo hi > out.txt"}) {
			t.Errorf("pending ask parts = %q", ask.Parts)
		}
		if !uis.FsAnswer(ask.ID, true, "echo hi") {
			t.Fatalf("FsAnswer refused ask %d", ask.ID)
		}
		select {
		case err := <-answered:
			if err != nil {
				t.Errorf("execPermission = %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("execPermission did not answer after the reply")
		}
	})

	t.Run("EXEC-11 a pipe and a write their own rules cover run without asking", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"ls *", "head *", "echo *", "* > out.txt"}
		uis.mu.Unlock()
		if err := execOnce(t, uis, ui, "ls | head"); err != nil {
			t.Errorf("execPermission = %v, want the safe reader to need no rule", err)
		}
		if err := execOnce(t, uis, ui, "echo hi > out.txt"); err != nil {
			t.Errorf("execPermission = %v, want the write rule to cover it", err)
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks = %+v", asks)
		}
	})
}
