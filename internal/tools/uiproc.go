package tools

// The processes the interfaces' scripts start: each runs apart from mo's
// terminal, its output going to functions of the script as it comes,
// while the script writes to its stdin and waits for it to end. A
// process ends when the script kills it, when the interface is removed or
// its script replaced, or when mo itself exits.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/jg/mo/internal/luabox"
	"github.com/jg/mo/internal/proctree"
)

const (
	// procQueueMax is how many events one process keeps waiting; over
	// it the oldest are dropped.
	procQueueMax = 256
	// procReadChunk is how many bytes one read of a stream takes.
	procReadChunk = 32 * 1024
)

// The two framings a process's output arrives in: lines queues each
// complete line, for logs; chunks queues each read as it came, for a
// script parsing a protocol of its own.
const (
	procLines  = "lines"
	procChunks = "chunks"
)

// The kinds of the events a process queues: what it printed on each
// stream, and its end.
const (
	procOut = "out"
	procErr = "err"
	procEnd = "end"
)

// procHandlers are the functions of the script a process's events go to,
// by stream and end; an empty name receives nothing.
type procHandlers struct {
	out, err, end string
}

// procEvent is one line or chunk of output, or the end, waiting for the
// pump.
type procEvent struct {
	handler string
	kind    string
	data    string
	code    int
}

// procRun is what a process answered: what it printed on each stream and
// its exit code, -1 when a signal ended it.
type procRun struct {
	code int
	out  string
	err  string
}

// uiProc is a process an interface's script started: the command, its
// stdin, what it printed so far, and the events waiting for the pump.
type uiProc struct {
	uis      *UIs
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	handlers procHandlers
	mode     string
	// outRead and errRead are the command's output pipes; the supervisor
	// closes them when the command ended but what it started kept them
	// open, so its readers end too.
	outRead, errRead *os.File
	outBuf, errBuf   *HeadTailBuffer
	// code is the exit code the process ended with, set before done
	// closes, so a waiter sees it once woken.
	code int
	// readers counts the two streams' readers, done before the end is
	// queued, so the output comes first.
	readers sync.WaitGroup
	queue   []procEvent
	done    chan struct{}
	// stopOnce keeps the ending asked once, whatever asks for it.
	stopOnce sync.Once
}

// startProc starts cmd for an interface, its output going to the script's
// functions in the framing it names. The permission to run was asked
// before, as sh.run asks it. The lock is held, as it is for every script
// that runs.
func (u *UIs) startProc(ui *UI, cmd string, handlers procHandlers, mode string) (*uiProc, error) {
	if strings.TrimSpace(cmd) == "" {
		return nil, errors.New("there is no command to run")
	}
	if mode != procLines && mode != procChunks {
		return nil, fmt.Errorf("mode %q: use %s or %s", mode, procLines, procChunks)
	}
	command := CurrentShell().Command(context.Background(), cmd)
	command.Dir = u.workDir
	stdin, outRead, errRead, err := openProcStreams(command)
	if err != nil {
		return nil, err
	}
	p := &uiProc{
		uis:      u,
		cmd:      command,
		stdin:    stdin,
		handlers: handlers,
		mode:     mode,
		outRead:  outRead,
		errRead:  errRead,
		outBuf:   NewHeadTailBuffer(bashKeptOutput),
		errBuf:   NewHeadTailBuffer(bashKeptOutput),
		done:     make(chan struct{}),
	}
	ui.procs = append(ui.procs, p)
	p.readers.Add(1)
	go p.readStream(outRead, p.outBuf, procOut)
	p.readers.Add(1)
	go p.readStream(errRead, p.errBuf, procErr)
	go p.supervise()
	u.startPump()
	return p, nil
}

// openProcStreams gives the command its stdin and its output pipes, and
// starts it. Every descriptor it made closes when the command does not
// start, and the error says why it could not.
func openProcStreams(command *exec.Cmd) (stdin io.WriteCloser, outRead, errRead *os.File, err error) {
	stdin, err = command.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	opens := []io.Closer{stdin}
	defer func() {
		if err == nil {
			return
		}
		for _, each := range opens {
			each.Close()
		}
	}()
	var outWrite, errWrite *os.File
	outRead, outWrite, err = os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	opens = append(opens, outRead, outWrite)
	errRead, errWrite, err = os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	opens = append(opens, errRead, errWrite)
	command.Stdout, command.Stderr = outWrite, errWrite
	detachFromTerminal(command)
	err = command.Start()
	if err != nil {
		return nil, nil, nil, err
	}
	// The command holds its copies of the output pipes; mo's write ends
	// close, or its streams never end.
	outWrite.Close()
	errWrite.Close()
	return stdin, outRead, errRead, nil
}

// readStream reads one of the command's streams until it ends, keeping
// what it prints for wait and queueing it for the pump.
func (p *uiProc) readStream(r io.Reader, buf *HeadTailBuffer, kind string) {
	defer p.readers.Done()
	if p.mode == procChunks {
		p.readChunks(r, buf, kind)
		return
	}
	p.readLines(r, buf, kind)
}

// readChunks queues each read of the stream as it came.
func (p *uiProc) readChunks(r io.Reader, buf *HeadTailBuffer, kind string) {
	chunk := make([]byte, procReadChunk)
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			p.queueEvent(kind, string(chunk[:n]), 0)
		}
		if err != nil {
			return
		}
	}
}

// readLines queues each complete line of the stream, and the last one,
// without its end, when the stream ends.
func (p *uiProc) readLines(r io.Reader, buf *HeadTailBuffer, kind string) {
	var pending []byte
	chunk := make([]byte, procReadChunk)
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			pending = append(pending, chunk[:n]...)
			pending = p.queueLines(pending, kind)
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(pending) > 0 {
				p.queueEvent(kind, lineOf(pending), 0)
			}
			return
		}
	}
}

// queueLines queues the complete lines of what is pending, and answers
// what is left of it: the part of a line that has not come whole.
func (p *uiProc) queueLines(pending []byte, kind string) []byte {
	for {
		cut := bytes.IndexByte(pending, '\n')
		if cut < 0 {
			return pending
		}
		p.queueEvent(kind, lineOf(pending[:cut]), 0)
		pending = pending[cut+1:]
	}
}

// lineOf is a line as the script sees it: without its carriage return.
func lineOf(line []byte) string {
	return strings.TrimSuffix(string(line), "\r")
}

// supervise waits for the command and its readers, then queues the end
// for the pump and wakes whoever waits for the process.
func (p *uiProc) supervise() {
	waitErr := p.cmd.Wait()
	p.code = exitCodeOf(waitErr)
	p.waitReaders()
	p.queueEvent(procEnd, "", p.code)
	close(p.done)
}

// waitReaders waits for the command's readers, up to a moment: a command
// that ended but left something holding its output does not keep the end
// from coming.
func (p *uiProc) waitReaders() {
	readers := make(chan struct{})
	go func() {
		p.readers.Wait()
		close(readers)
	}()
	select {
	case <-readers:
		return
	case <-time.After(bashWaitForOutput):
	}
	// The command ended, but something it started kept the pipes: what
	// was captured is all there is of its output.
	p.outBuf.Write([]byte("\n" + bashUncaptured))
	p.outRead.Close()
	p.errRead.Close()
}

// exitCodeOf is the code a command ended with: its exit code, 0 when it
// ended cleanly, and -1 when a signal ended it.
func exitCodeOf(waitErr error) int {
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		return exitErr.ExitCode()
	}
	if waitErr == nil {
		return 0
	}
	return -1
}

// queueEvent adds an event for the pump, dropping the oldest when the
// process has too many waiting. The lock is held, as it is for every
// writer of the queue.
func (p *uiProc) queueEvent(kind, data string, code int) {
	var handler string
	switch kind {
	case procOut:
		handler = p.handlers.out
	case procErr:
		handler = p.handlers.err
	case procEnd:
		handler = p.handlers.end
	}
	if handler == "" {
		return
	}
	p.uis.mu.Lock()
	defer p.uis.mu.Unlock()
	if len(p.queue) >= procQueueMax {
		p.queue = p.queue[1:]
	}
	p.queue = append(p.queue, procEvent{handler: handler, kind: kind, data: data, code: code})
	// The pump may have gone to sleep for want of work; this is work.
	p.uis.startPump()
}

// waitResult waits for the process to end, up to the timeout; it answers
// false when the timeout comes first, and the process goes on. The run
// it answers carries what the process printed so far, as wait gives it
// to the script either way; a wait the timeout came first has no end to
// read a code from, so it carries none.
func (p *uiProc) waitResult(timeout time.Duration) (procRun, bool) {
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			return p.captured(), false
		}
	} else {
		<-p.done
	}
	run := p.captured()
	// The code is safe to read once the process ended: the supervisor
	// sets it before closing done.
	run.code = p.code
	return run, true
}

// captured is what the process printed so far, as wait answers it while
// the process may still print; the buffers keep themselves apart from
// the readers.
func (p *uiProc) captured() procRun {
	return procRun{out: p.outBuf.String(), err: p.errBuf.String()}
}

// stop ends the process and everything it started: it asks the command to
// end, and ends it at once when it does not within the wait. It can be
// called as often as wanted; ending the interface is what calls it.
func (p *uiProc) stop() {
	p.stopOnce.Do(func() {
		pid := p.cmd.Process.Pid
		_ = proctree.Terminate(pid)
		go p.escalate(pid)
	})
}

// escalate ends the process at once when asking it to end did not work
// within the wait.
func (p *uiProc) escalate(pid int) {
	select {
	case <-p.done:
	case <-time.After(jobStopWait):
		_ = proctree.Kill(pid)
	}
}

// write gives the process data on its stdin.
func (p *uiProc) write(data string) (int, error) {
	return p.stdin.Write([]byte(data))
}

// closeIn closes the process's stdin, its input at an end.
func (p *uiProc) closeIn() error {
	return p.stdin.Close()
}

// stopUIProcs ends every process an interface started; the lock is held.
func (u *UIs) stopUIProcs(ui *UI) {
	stopProcs(ui.procs)
	ui.procs = nil
}

// stopProcs ends the given processes and everything they started.
func stopProcs(procs []*uiProc) {
	for _, p := range procs {
		p.stop()
	}
}

// CloseProcs ends every process the interfaces started, as mo exits.
func (u *UIs) CloseProcs() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, ui := range u.uis {
		u.stopUIProcs(ui)
	}
}

// uiProcs is the proc a script sees: proc.start(cmd, options) starts a
// process apart from mo's terminal, its output going to functions of the
// script as it comes, and answers a handle to its streams.
type uiProcs struct {
	// startFn starts a process the user let through and answers its
	// handle; a proc without one cannot start. Its error says why the
	// command may not go or could not start.
	startFn func(cmd string, handlers procHandlers, mode string) (*procHandle, error)
}

// table is the proc a script sees: proc.start(cmd) starts a command, and
// proc.start(cmd, {on_out = "on_log", on_err = "on_err", on_end =
// "on_done", mode = "lines"}) says which functions of the script its
// output goes to and in what framing it arrives.
func (s uiProcs) table(state *lua.LState) *lua.LTable {
	table := state.NewTable()
	table.RawSetString("start", state.NewFunction(s.start))
	return table
}

// start is proc.start: it raises when the options make no sense, the
// command may not run, or the command could not start.
func (s uiProcs) start(state *lua.LState) int {
	cmd := state.CheckString(1)
	handlers, mode := procOptions(state, cmd)
	if s.startFn == nil {
		state.RaiseError("proc.start: starting processes is not available here")
	}
	handle, err := s.startFn(cmd, handlers, mode)
	if err != nil {
		state.RaiseError("proc.start: %s", err)
	}
	pushProc(state, handle)
	return 1
}

// procOptions reads the options of a proc.start: the functions the
// output goes to, by stream and end, and the framing it arrives in,
// lines by default.
func procOptions(state *lua.LState, cmd string) (procHandlers, string) {
	handlers := procHandlers{}
	mode := procLines
	if state.GetTop() < 2 || state.Get(2) == lua.LNil {
		return handlers, mode
	}
	value, err := luabox.ToGo(state.CheckTable(2))
	options, ok := value.(map[string]any)
	if err != nil || !ok {
		state.RaiseError("proc.start(%q, options): options is a table, as {on_out = \"on_log\", mode = \"chunks\"}", cmd)
	}
	for name, given := range options {
		switch name {
		case "on_out":
			handlers.out = procOptionText(state, name, given)
		case "on_err":
			handlers.err = procOptionText(state, name, given)
		case "on_end":
			handlers.end = procOptionText(state, name, given)
		case "mode":
			mode = procOptionMode(state, given)
		default:
			state.RaiseError("proc.start: %q cannot be set: use on_out, on_err, on_end or mode", name)
		}
	}
	return handlers, mode
}

// procOptionText is the name of a function a proc.start option gave.
func procOptionText(state *lua.LState, option string, given any) string {
	text, ok := given.(string)
	if !ok {
		state.RaiseError("proc.start: %s is the name of a function", option)
	}
	return text
}

// procOptionMode is the framing a proc.start option named.
func procOptionMode(state *lua.LState, given any) string {
	text, ok := given.(string)
	if !ok {
		state.RaiseError("proc.start: mode is lines or chunks")
	}
	if text != procLines && text != procChunks {
		state.RaiseError("proc.start: mode %q: use lines or chunks", text)
	}
	return text
}

// procHandlerCheck tells whether the functions a proc.start named are
// functions of the script; an empty name receives nothing.
func procHandlerCheck(state *lua.LState, handlers procHandlers) error {
	for _, each := range []struct{ option, name string }{{"on_out", handlers.out}, {"on_err", handlers.err}, {"on_end", handlers.end}} {
		if each.name == "" {
			continue
		}
		if _, ok := state.GetGlobal(each.name).(*lua.LFunction); !ok {
			return fmt.Errorf("%s names %q, and the script defines no function", each.option, each.name)
		}
	}
	return nil
}

// procHandle is what proc.start gives the script: the process it
// started, and the script and the manager its wait goes through.
type procHandle struct {
	p      *uiProc
	script *uiScript
	uis    *UIs
}

// pushProc gives a process its handle to the script: a userdata whose
// methods are write, close_in, kill and wait.
func pushProc(state *lua.LState, handle *procHandle) {
	ud := state.NewUserData()
	ud.Value = handle
	methods := state.NewTable()
	for name, fn := range map[string]lua.LGFunction{
		"write": procWrite, "close_in": procCloseIn, "kill": procKill, "wait": procWait,
	} {
		methods.RawSetString(name, state.NewFunction(fn))
	}
	metatable := state.NewTable()
	metatable.RawSetString("__index", methods)
	ud.Metatable = metatable
	state.Push(ud)
}

// procHandleOf is the handle of a method call, raising on anything else.
func procHandleOf(state *lua.LState) *procHandle {
	handle, ok := state.CheckUserData(1).Value.(*procHandle)
	if !ok {
		state.RaiseError("this is not a process proc.start gave")
	}
	return handle
}

// procWrite is p:write(data): the process gets data on its stdin; the
// answer is how many bytes it took.
func procWrite(state *lua.LState) int {
	data := state.CheckString(2)
	n, err := procHandleOf(state).p.write(data)
	if err != nil {
		state.RaiseError("p:write: %s", err)
	}
	state.Push(lua.LNumber(n))
	return 1
}

// procCloseIn is p:close_in(): the process's stdin ends.
func procCloseIn(state *lua.LState) int {
	if err := procHandleOf(state).p.closeIn(); err != nil {
		state.RaiseError("p:close_in: %s", err)
	}
	return 0
}

// procKill is p:kill(): the process and everything it started end.
func procKill(state *lua.LState) int {
	procHandleOf(state).p.stop()
	return 0
}

// procWait is p:wait(), or p:wait({timeout = 30}): the process ends and
// it answers {code, out, err}; when the timeout comes first it answers
// what the process printed so far with timeout true, and the process
// goes on.
func procWait(state *lua.LState) int {
	handle := procHandleOf(state)
	timeout := procWaitTimeout(state)
	// The wait runs with no lock held, as sh.run's command does; while
	// it does the pump and the user's clicks keep off this script, and
	// the rest of mo goes on.
	handle.uis.mu.Unlock()
	run, done := handle.p.waitResult(timeout)
	handle.uis.mu.Lock()
	// The process's time was not the event's either: once the wait ends
	// the script gets its deadline again.
	handle.script.renewDeadline()
	state.Push(procRunTable(state, run, done))
	return 1
}

// procWaitTimeout is the timeout a p:wait option named; with none it is
// 0, and the wait lasts as long as the process.
func procWaitTimeout(state *lua.LState) time.Duration {
	if state.GetTop() < 2 || state.Get(2) == lua.LNil {
		return 0
	}
	value, err := luabox.ToGo(state.CheckTable(2))
	options, ok := value.(map[string]any)
	if err != nil || !ok {
		state.RaiseError("p:wait(options): options is a table, as {timeout = 30}")
	}
	timeout := time.Duration(0)
	for name, given := range options {
		if name != "timeout" {
			state.RaiseError("p:wait: %q cannot be set: use timeout", name)
		}
		seconds, isNumber := asFloat(given)
		if !isNumber || seconds <= 0 {
			state.RaiseError("p:wait: timeout is a number of seconds over 0")
		}
		timeout = time.Duration(seconds * float64(time.Second))
	}
	if timeout > uiShMaxTimeout {
		state.RaiseError("p:wait: timeout is at most %d seconds", int(uiShMaxTimeout.Seconds()))
	}
	return timeout
}

// procRunTable is what p:wait answers: {code, out, err} once the
// process ended, and what it printed so far with timeout true when the
// timeout came first.
func procRunTable(state *lua.LState, run procRun, done bool) *lua.LTable {
	table := state.NewTable()
	table.RawSetString("out", lua.LString(run.out))
	table.RawSetString("err", lua.LString(run.err))
	if done {
		table.RawSetString("code", lua.LNumber(run.code))
	} else {
		table.RawSetString("timeout", lua.LBool(true))
	}
	return table
}
