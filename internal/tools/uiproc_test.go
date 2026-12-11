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

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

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
}
