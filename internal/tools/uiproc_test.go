package tools

// Test Traceability Table
// | ID    | Category | Description                                                              | Priority |
// | PR-01 | Happy    | a started process answers wait with what it printed and its code         | P0       |
// | PR-02 | Happy    | lines queues each line, chunks each read, for their own framing          | P0       |
// | PR-03 | Happy    | write gives the process stdin, closeIn ends its input                    | P0       |
// | PR-04 | Happy    | a timeout ends the wait first, and the process goes on                   | P0       |
// | PR-05 | Happy    | stop ends the process, and wait answers the signal's end                 | P0       |
// | PR-06 | Error    | an empty command and an unknown mode are refused before starting         | P0       |
// | PR-07 | Happy    | the queue keeps the newest events when the oldest ones drop              | P1       |
// | PR-08 | Happy    | events go only to the handlers the script named                          | P0       |
// | PR-09 | Happy    | the end event names the code and comes after the output                  | P0       |
// | PR-10 | Happy    | a script's process sends its output to the function it names             | P0       |
// | PR-11 | Happy    | p:wait answers the process; a timeout answers timeout and lets it go on  | P0       |
// | PR-12 | Happy    | p:write and p:close_in give the process its input                        | P0       |
// | PR-13 | Happy    | p:kill ends the process, and wait answers the end of a signal            | P0       |
// | PR-14 | Error    | proc.start refuses options it does not know and a mode it lacks          | P0       |
// | PR-15 | Error    | a function proc.start names may come below the call, and must exist      | P0       |
// | PR-16 | Error    | a denied command raises, and the error reaches the model                 | P0       |
// | PR-17 | Happy    | removing the interface ends the processes it started                     | P0       |
// | PR-18 | Happy    | replacing the script ends the processes of the old one                   | P0       |
// | PR-19 | Happy    | CloseProcs ends every process, as mo exits                               | P0       |
// | PR-20 | Happy    | chunks framing gives the script the bytes as they came                   | P0       |

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/jg/mo/internal/luabox"
	"github.com/jg/mo/internal/proctree"
)

// procUI creates an interface for a process to belong to.
func procUI(t *testing.T) (*UIs, *UI) {
	t.Helper()
	uis := NewUIs("", t.TempDir())
	uis.SetConversation("c1")
	id, err := uis.create("proc", "", UINode{Type: UIPanel})
	if err != nil {
		t.Fatalf("create: %s", err)
	}
	return uis, fsLive(uis, id)
}

// procStart starts a process for the interface, as a script's call does,
// and ends it when the test does.
func procStart(t *testing.T, uis *UIs, ui *UI, cmd string, handlers procHandlers, mode string) *uiProc {
	t.Helper()
	uis.mu.Lock()
	p, err := uis.startProc(ui, cmd, handlers, mode)
	uis.mu.Unlock()
	if err != nil {
		t.Fatalf("startProc: %s", err)
	}
	t.Cleanup(p.stop)
	return p
}

// procQueue snapshots the events waiting for the pump, under the lock.
func procQueue(p *uiProc) []procEvent {
	p.uis.mu.Lock()
	defer p.uis.mu.Unlock()
	return slices.Clone(p.queue)
}

// procRule gives an interface rules letting its script's commands
// through, as the interface's own rules would.
func procRule(t *testing.T, uis *UIs, id int, rules ...string) {
	t.Helper()
	ui := fsLive(uis, id)
	uis.mu.Lock()
	ui.ExecRules = rules
	uis.mu.Unlock()
}

// procState opens a sandbox with the proc table, each process started
// by start.
func procState(t *testing.T, startFn func(cmd string, handlers procHandlers, mode string) (*procHandle, error)) *lua.LState {
	t.Helper()
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	luabox.Sandbox(state)
	state.SetGlobal("proc", uiProcs{startFn: startFn}.table(state))
	t.Cleanup(func() { state.Close() })
	return state
}

// waitProcGone waits for a process to end, the killing taking its time.
func waitProcGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !proctree.Alive(pid) {
			return
		}
	}
	t.Fatalf("the process %d is still alive", pid)
}

func TestUIProc(t *testing.T) {
	t.Run("PR-01 a started process answers wait with what it printed and its code", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "printf out; printf err >&2; exit 3", procHandlers{out: "o", err: "e", end: "x"}, procLines)
		run, ok := p.waitResult(10 * time.Second)
		if !ok {
			t.Fatalf("wait did not end")
		}
		if run.code != 3 || run.out != "out" || run.err != "err" {
			t.Errorf("run = %+v, want {code 3, out \"out\", err \"err\"}", run)
		}
	})

	t.Run("PR-02 lines queues each line, chunks each read, for their own framing", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "printf 'a\\nb\\n'", procHandlers{out: "o"}, procLines)
		if _, ok := p.waitResult(10 * time.Second); !ok {
			t.Fatalf("wait did not end")
		}
		events := procQueue(p)
		if len(events) != 2 || events[0].data != "a" || events[1].data != "b" {
			t.Errorf("lines events = %+v, want one event per line", events)
		}
		p = procStart(t, uis, ui, "printf 'a\\nb\\n'", procHandlers{out: "o"}, procChunks)
		if _, ok := p.waitResult(10 * time.Second); !ok {
			t.Fatalf("wait did not end")
		}
		events = procQueue(p)
		var joined strings.Builder
		for _, each := range events {
			joined.WriteString(each.data)
		}
		if len(events) == 0 || joined.String() != "a\nb\n" {
			t.Errorf("chunks events = %+v, want the bytes as they came", events)
		}
	})

	t.Run("PR-03 write gives the process stdin, closeIn ends its input", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "cat", procHandlers{out: "o"}, procLines)
		n, err := p.write("hi\n")
		if err != nil || n != 3 {
			t.Fatalf("write = %d, %v", n, err)
		}
		if err := p.closeIn(); err != nil {
			t.Fatalf("closeIn: %s", err)
		}
		run, ok := p.waitResult(10 * time.Second)
		if !ok || run.code != 0 || run.out != "hi\n" {
			t.Errorf("run = %+v, ok = %v, want the echoed line and code 0", run, ok)
		}
	})

	t.Run("PR-04 a timeout ends the wait first, and the process goes on", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "sleep 30", procHandlers{}, procLines)
		if run, ok := p.waitResult(200 * time.Millisecond); ok {
			t.Errorf("wait ended with %+v, want the timeout first", run)
		}
		if !proctree.Alive(p.cmd.Process.Pid) {
			t.Errorf("the process ended with the wait")
		}
	})

	t.Run("PR-05 stop ends the process, and wait answers the signal's end", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "sleep 30", procHandlers{end: "x"}, procLines)
		time.Sleep(100 * time.Millisecond)
		p.stop()
		p.stop()
		run, ok := p.waitResult(10 * time.Second)
		if !ok {
			t.Fatalf("wait did not end")
		}
		if run.code >= 0 {
			t.Errorf("code = %d, want the end of a signal", run.code)
		}
	})

	t.Run("PR-06 an empty command and an unknown mode are refused before starting", func(t *testing.T) {
		uis, ui := procUI(t)
		uis.mu.Lock()
		defer uis.mu.Unlock()
		if _, err := uis.startProc(ui, "  ", procHandlers{}, procLines); err == nil || !strings.Contains(err.Error(), "no command") {
			t.Errorf("startProc(\"\") = %v, want the refusal", err)
		}
		if _, err := uis.startProc(ui, "true", procHandlers{}, "rows"); err == nil || !strings.Contains(err.Error(), "rows") {
			t.Errorf("startProc(mode \"rows\") = %v, want the refusal naming the mode", err)
		}
		if len(ui.procs) != 0 {
			t.Errorf("procs = %+v, want none started", ui.procs)
		}
	})

	t.Run("PR-07 the queue keeps the newest events when the oldest ones drop", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "sleep 30", procHandlers{out: "o"}, procLines)
		for i := range procQueueMax + 1 {
			p.queueEvent(procOut, fmt.Sprint(i), 0)
		}
		events := procQueue(p)
		if len(events) != procQueueMax {
			t.Fatalf("queue holds %d events, want %d", len(events), procQueueMax)
		}
		if events[0].data != "1" || events[len(events)-1].data != fmt.Sprint(procQueueMax) {
			t.Errorf("queue holds %q to %q, want the oldest dropped", events[0].data, events[len(events)-1].data)
		}
	})

	t.Run("PR-08 events go only to the handlers the script named", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "printf out; printf err >&2", procHandlers{out: "o"}, procLines)
		if _, ok := p.waitResult(10 * time.Second); !ok {
			t.Fatalf("wait did not end")
		}
		events := procQueue(p)
		if len(events) != 1 || events[0].kind != procOut || events[0].data != "out" {
			t.Errorf("events = %+v, want only what the out handler names", events)
		}
	})

	t.Run("PR-09 the end event names the code and comes after the output", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "printf 'a\\n'; exit 7", procHandlers{out: "o", end: "x"}, procLines)
		if _, ok := p.waitResult(10 * time.Second); !ok {
			t.Fatalf("wait did not end")
		}
		events := procQueue(p)
		if len(events) != 2 || events[0].data != "a" {
			t.Fatalf("events = %+v, want the line first", events)
		}
		end := events[1]
		if end.kind != procEnd || end.code != 7 {
			t.Errorf("end event = %+v, want the code 7", end)
		}
	})

	t.Run("PR-10 a script's process sends its output to the function it names", func(t *testing.T) {
		uis, id := shUI(t, `
lines = {}
function save(e)
	proc.start("echo a; echo b; exit 5", {on_out = "on_log", on_end = "on_done"})
end
function on_log(e)
	table.insert(lines, e.type .. ":" .. e.data)
end
function on_done(e)
	ui.set("label", {text = table.concat(lines, ",") .. " code " .. e.code})
end`)
		procRule(t, uis, id, "echo *", "exit *")
		uis.Fire(id, "go", "click")
		ui := fsLive(uis, id)
		waitFS(t, "the output", func() bool { return fsLabel(uis, ui) == "out:a,out:b code 5" })
	})

	t.Run("PR-11 p:wait answers the process; a timeout answers timeout and lets it go on", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	local p = proc.start("sleep 1; printf done")
	local first = p:wait({timeout = 0.2})
	local r = p:wait()
	ui.set("label", {text = tostring(first.timeout) .. " " .. r.out .. " " .. r.code})
end`)
		procRule(t, uis, id, "sleep *", "printf *")
		uis.Fire(id, "go", "click")
		ui := fsLive(uis, id)
		if text := fsLabel(uis, ui); text != "true done 0" {
			t.Errorf("label text = %q, want %q", text, "true done 0")
		}
	})

	t.Run("PR-12 p:write and p:close_in give the process its input", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	local p = proc.start("cat")
	p:write("hi\n")
	p:close_in()
	local r = p:wait()
	if r.code == 0 and r.out == "hi\n" then
		ui.set("label", {text = "echoed"})
	else
		ui.set("label", {text = "wrong"})
	end
end`)
		procRule(t, uis, id, "cat")
		uis.Fire(id, "go", "click")
		ui := fsLive(uis, id)
		if text := fsLabel(uis, ui); text != "echoed" {
			t.Errorf("label text = %q, want %q", text, "echoed")
		}
	})

	t.Run("PR-13 p:kill ends the process, and wait answers the end of a signal", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	local p = proc.start("sleep 30")
	p:kill()
	local r = p:wait()
	ui.set("label", {text = "code " .. r.code})
end`)
		procRule(t, uis, id, "sleep *")
		uis.Fire(id, "go", "click")
		ui := fsLive(uis, id)
		if text := fsLabel(uis, ui); text != "code -1" {
			t.Errorf("label text = %q, want %q", text, "code -1")
		}
	})

	t.Run("PR-14 proc.start refuses options it does not know and a mode it lacks", func(t *testing.T) {
		var given procHandlers
		var mode string
		state := procState(t, func(cmd string, handlers procHandlers, m string) (*procHandle, error) {
			given, mode = handlers, m
			return &procHandle{}, nil
		})
		expr := `proc.start("true", {on_out = "o", on_err = "e", on_end = "x", mode = "chunks"})`
		if err := state.DoString(expr); err != nil {
			t.Fatalf("%s: %s", expr, err)
		}
		if given.out != "o" || given.err != "e" || given.end != "x" || mode != procChunks {
			t.Errorf("options = %+v, mode = %q, want what the table named", given, mode)
		}
		for _, expr := range []string{
			`proc.start("true", {nope = 1})`,
			`proc.start("true", {mode = "rows"})`,
			`proc.start("true", {on_out = 5})`,
			`proc.start("true", {timeout = 1})`,
		} {
			if err := state.DoString(expr); err == nil || !strings.Contains(err.Error(), "proc.start") {
				t.Errorf("%s = %v, want the refusal", expr, err)
			}
		}
		if err := state.DoString(`proc.start("true", "nope")`); err == nil {
			t.Errorf(`proc.start("true", "nope") went through, want the refusal`)
		}
	})

	t.Run("PR-15 a function proc.start names may come below the call, and must exist", func(t *testing.T) {
		uis := NewUIs("", t.TempDir())
		uis.SetConversation("c1")
		tree := UINode{Type: UIPanel, Children: []UINode{{ID: "label", Type: UILabel, Text: "0"}}}
		script := `
proc.start("echo a", {on_out = "on_log"})
function on_log(e)
	ui.set("label", {text = "saw " .. e.data})
end`
		type created struct {
			id  int
			err error
		}
		made := make(chan created, 1)
		go func() {
			id, err := uis.create("proc", script, tree)
			made <- created{id, err}
		}()
		waitFS(t, "the ask", func() bool { return len(uis.FsPending()) > 0 })
		ask := uis.FsPending()[0]
		if ask.Kind != ExecPerm || ask.Command != "echo a" {
			t.Errorf("pending ask = %+v, want the command asked", ask)
		}
		if !uis.FsAnswer(ask.ID, true, "echo *") {
			t.Fatalf("FsAnswer refused the ask")
		}
		got := <-made
		if got.err != nil {
			t.Fatalf("create: %s", got.err)
		}
		ui := fsLive(uis, got.id)
		waitFS(t, "the output", func() bool { return fsLabel(uis, ui) == "saw a" })

		// The function a later script names must be there when it loads.
		bad := `proc.start("echo a", {on_out = "nope"})`
		err := uis.update(got.id, "", nil, &bad)
		if err == nil || !strings.Contains(err.Error(), `names "nope", and the script defines no function`) {
			t.Errorf("update = %v, want the refusal naming the function", err)
		}
	})

	t.Run("PR-16 a denied command raises, and the error reaches the model", func(t *testing.T) {
		uis, id := shUI(t, `
function save(e)
	proc.start("printf hi")
	ui.set("label", {text = "started"})
end`)
		done := make(chan struct{})
		go func() {
			uis.Fire(id, "go", "click")
			close(done)
		}()
		waitFS(t, "the ask", func() bool { return len(uis.FsPending()) > 0 })
		ask := uis.FsPending()[0]
		if ask.Kind != ExecPerm || ask.Command != "printf hi" {
			t.Errorf("pending ask = %+v, want the command asked", ask)
		}
		if !uis.FsAnswer(ask.ID, false, "") {
			t.Fatalf("FsAnswer refused the ask")
		}
		<-done
		ui, _ := uis.Get(id)
		if !strings.Contains(ui.Error, "denied") {
			t.Errorf("UI error = %q, want the denial", ui.Error)
		}
	})

	t.Run("PR-17 removing the interface ends the processes it started", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "sleep 30", procHandlers{}, procLines)
		pid := p.cmd.Process.Pid
		if err := uis.Remove(ui.ID); err != nil {
			t.Fatalf("remove: %s", err)
		}
		waitProcGone(t, pid)
	})

	t.Run("PR-18 replacing the script ends the processes of the old one", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "sleep 30", procHandlers{}, procLines)
		pid := p.cmd.Process.Pid
		script := "function save(e) end"
		if err := uis.update(ui.ID, "", nil, &script); err != nil {
			t.Fatalf("update: %s", err)
		}
		waitProcGone(t, pid)
		if live := fsLive(uis, ui.ID); len(live.procs) != 0 {
			t.Errorf("procs = %+v, want none kept", live.procs)
		}
	})

	t.Run("PR-19 CloseProcs ends every process, as mo exits", func(t *testing.T) {
		uis, ui := procUI(t)
		p := procStart(t, uis, ui, "sleep 30", procHandlers{}, procLines)
		pid := p.cmd.Process.Pid
		uis.CloseProcs()
		waitProcGone(t, pid)
	})

	t.Run("PR-20 chunks framing gives the script the bytes as they came", func(t *testing.T) {
		uis, id := shUI(t, `
chunks = {}
function save(e)
	proc.start("printf 'x\\ny'", {on_out = "on_log", mode = "chunks"})
end
function on_log(e)
	table.insert(chunks, e.data)
	ui.set("label", {text = table.concat(chunks)})
end`)
		procRule(t, uis, id, "printf *")
		uis.Fire(id, "go", "click")
		ui := fsLive(uis, id)
		waitFS(t, "the chunks", func() bool { return fsLabel(uis, ui) == "x\ny" })
	})
}
