package tools

// Test Traceability Table
// | ID    | Category | Description                                                              | Priority |
// | SH-01 | Happy    | sh.run gives {code, out, err}: what the command printed and its code     | P0       |
// | SH-02 | Error    | sh.run raises on a denied command, and the error reaches the model       | P0       |
// | SH-03 | Happy    | a script runs a command a rule of the interface covers, without asking   | P0       |
// | SH-04 | Happy    | sh.run asks when no rule covers, and the rule of the answer is kept      | P0       |
// | SH-05 | Error    | sh.run refuses a timeout over the cap and options it does not know       | P0       |
// | SH-06 | Happy    | out and err carry the streams a command prints, code its exit            | P0       |
// | SH-07 | Happy    | a command that outlives the timeout is killed, answered code 124         | P0       |
// | SH-08 | Happy    | an answer or a long command lets the script go on past its deadline      | P0       |
// | SH-09 | Error    | sh.run says so when there is no one to ask                               | P1       |

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/jg/mo/internal/luabox"
)

// shState opens a sandbox with the sh table, asking ask for each command
// and running each one run.
func shState(t *testing.T, ask func(cmd string) error, run func(cmd string, timeout time.Duration) (shRun, error)) *lua.LState {
	t.Helper()
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	luabox.Sandbox(state)
	state.SetGlobal("sh", uiSh{permFn: ask, runFn: run}.table(state))
	t.Cleanup(func() { state.Close() })
	return state
}

// shUI creates an interface whose button runs a script's save function.
func shUI(t *testing.T, script string) (*UIs, int) {
	t.Helper()
	uis := NewUIs("", t.TempDir())
	uis.SetConversation("c1")
	tree := UINode{Type: UIPanel, Children: []UINode{
		{ID: "label", Type: UILabel, Text: "0"},
		{ID: "go", Type: UIButton, OnClick: "save"},
	}}
	id, err := uis.create("sh", script, tree)
	if err != nil {
		t.Fatalf("create: %s", err)
	}
	return uis, id
}

func TestUISh(t *testing.T) {
	t.Run("SH-01 sh.run gives {code, out, err}: what the command printed and its code", func(t *testing.T) {
		asks := []string{}
		timeouts := []time.Duration{}
		state := shState(t,
			func(cmd string) error {
				asks = append(asks, cmd)
				return nil
			},
			func(cmd string, timeout time.Duration) (shRun, error) {
				timeouts = append(timeouts, timeout)
				return shRun{code: 0, out: "hi\n", err: ""}, nil
			})
		answers := fsCall(t, state, `sh.run("ls")`)
		given, ok := answers[0].(map[string]any)
		if !ok || fmt.Sprint(given["code"]) != "0" || given["out"] != "hi\n" || given["err"] != "" {
			t.Fatalf("sh.run = %+v, want {code = 0, out = \"hi\\n\", err = \"\"}", answers[0])
		}
		fsCall(t, state, `sh.run("ls", {timeout = 60})`)
		if !slices.Equal(asks, []string{"ls", "ls"}) {
			t.Errorf("asks = %q", asks)
		}
		if len(timeouts) != 2 || timeouts[0] != uiShDefaultTimeout || timeouts[1] != 60*time.Second {
			t.Errorf("timeouts = %s, want the default and 60s", timeouts)
		}
	})

	t.Run("SH-02 sh.run raises on a denied command, and the error reaches the model", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	local r = sh.run("printf hi")
	ui.set("label", {text = "code " .. r.code})
end`)
		done := make(chan struct{})
		go func() {
			uis.Fire(id, "go", "click")
			close(done)
		}()
		waitFS(t, "the ask", func() bool { return len(uis.FsPending()) > 0 })
		ask := uis.FsPending()[0]
		if !uis.FsAnswer(ask.ID, false, "") {
			t.Fatalf("FsAnswer refused the ask")
		}
		<-done
		ui, _ := uis.Get(id)
		if !strings.Contains(ui.Error, "denied") {
			t.Errorf("UI error = %q, want the denial", ui.Error)
		}
	})

	t.Run("SH-03 a script runs a command a rule of the interface covers, without asking", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	local r = sh.run("printf hi")
	ui.set("label", {text = "code " .. r.code .. ": " .. r.out})
end`)
		ui := fsLive(uis, id)
		uis.mu.Lock()
		ui.ExecRules = []string{"printf *"}
		uis.mu.Unlock()
		uis.Fire(id, "go", "click")
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks = %+v, want none", asks)
		}
		if text := fsLabel(uis, ui); text != "code 0: hi" {
			t.Errorf("label text = %q, want %q", text, "code 0: hi")
		}
	})

	t.Run("SH-04 sh.run asks when no rule covers, and the rule of the answer is kept", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	local r = sh.run("printf hi")
	ui.set("label", {text = "code " .. r.code})
end`)
		done := make(chan struct{})
		go func() {
			uis.Fire(id, "go", "click")
			close(done)
		}()
		waitFS(t, "the ask", func() bool { return len(uis.FsPending()) > 0 })
		ask := uis.FsPending()[0]
		if ask.Kind != ExecPerm || ask.Command != "printf hi" {
			t.Errorf("pending ask = %+v", ask)
		}
		if !uis.FsAnswer(ask.ID, true, "printf *") {
			t.Fatalf("FsAnswer refused the ask")
		}
		<-done
		// The rule is kept, so the next run needs no ask.
		uis.Fire(id, "go", "click")
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks after the rule = %+v, want none", asks)
		}
		ui, _ := uis.Get(id)
		if !slices.Equal(ui.ExecRules, []string{"printf *"}) {
			t.Errorf("ExecRules = %q", ui.ExecRules)
		}
		if text := fsLabel(uis, fsLive(uis, id)); text != "code 0" {
			t.Errorf("label text = %q, want %q", text, "code 0")
		}
	})

	t.Run("SH-05 sh.run refuses a timeout over the cap and options it does not know", func(t *testing.T) {
		state := shState(t,
			func(cmd string) error { return nil },
			func(cmd string, timeout time.Duration) (shRun, error) { return shRun{}, nil })
		for expr, want := range map[string]string{
			`sh.run("ls", {timeout = 601})`: "at most",
			`sh.run("ls", {timeoutr = 60})`: "cannot be set",
			`sh.run("ls", {timeout = 0})`:   "over 0",
		} {
			err := state.DoString("return " + expr)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s = %v, want a refusal mentioning %q", expr, err, want)
			}
		}
	})

	t.Run("SH-06 out and err carry the streams a command prints, code its exit", func(t *testing.T) {
		result, err := runScriptCommand(t.TempDir(), "printf out; printf err >&2; exit 3", 30*time.Second)
		if err != nil {
			t.Fatalf("runScriptCommand: %s", err)
		}
		if result.code != 3 || result.out != "out" || result.err != "err" {
			t.Errorf("result = %+v, want {code 3, out \"out\", err \"err\"}", result)
		}
	})

	t.Run("SH-07 a command that outlives the timeout is killed, answered code 124", func(t *testing.T) {
		started := time.Now()
		result, err := runScriptCommand(t.TempDir(), "printf start; sleep 30", 500*time.Millisecond)
		if err != nil {
			t.Fatalf("runScriptCommand: %s", err)
		}
		if result.code != 124 || result.out != "start" {
			t.Errorf("result = %+v, want {code 124, out \"start\"}", result)
		}
		if took := time.Since(started); took > 10*time.Second {
			t.Errorf("the command went %s on, want it killed at the timeout", took.Round(time.Second))
		}
	})

	t.Run("SH-08 an answer or a long command lets the script go on past its deadline", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	local r = sh.run("sleep 1", {timeout = 10})
	ui.set("label", {text = "code " .. r.code})
end`)
		done := make(chan struct{})
		go func() {
			uis.Fire(id, "go", "click")
			close(done)
		}()
		waitFS(t, "the ask", func() bool { return len(uis.FsPending()) > 0 })
		// The event's deadline runs out while the script waits, and the
		// command outlives it too: neither may find the script's time
		// run out.
		time.Sleep(uiScriptEventTimeout + 200*time.Millisecond)
		ask := uis.FsPending()[0]
		if !uis.FsAnswer(ask.ID, true, "sleep *") {
			t.Fatalf("FsAnswer refused the ask")
		}
		<-done
		ui, _ := uis.Get(id)
		if ui.Error != "" {
			t.Errorf("UI error = %q", ui.Error)
		}
		if text := fsLabel(uis, fsLive(uis, id)); text != "code 0" {
			t.Errorf("label text = %q, want %q", text, "code 0")
		}
	})

	t.Run("SH-09 sh.run says so when there is no one to ask", func(t *testing.T) {
		state := shState(t, nil, nil)
		err := state.DoString(`return sh.run("ls")`)
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Errorf("sh.run = %v, want the refusal", err)
		}
	})
}
