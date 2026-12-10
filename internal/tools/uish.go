package tools

// The shell the interfaces' scripts reach: running commands, each one
// asked of the user when no rule of the interface covers it. The rules
// are written in the language of the agent's command rules, where *
// stands for anything.

import (
	"context"
	"errors"
	"os/exec"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/jg/mo/internal/luabox"
)

const (
	// uiShDefaultTimeout is how long a command may run when the script
	// names no other.
	uiShDefaultTimeout = 30 * time.Second
	// uiShMaxTimeout is the longest a command may run, whatever the
	// script asks for.
	uiShMaxTimeout = 10 * time.Minute
)

// uiSh is the sh a script sees.
type uiSh struct {
	// permFn tells whether the script may run cmd, asking the user when
	// no rule of the interface covers it; a sh without one cannot run.
	// Its error says why the command may not go.
	permFn func(cmd string) error
	// runFn runs a command the user let through, until it ends or the
	// timeout; a sh without one cannot run. Its error says the command
	// could not run at all.
	runFn func(cmd string, timeout time.Duration) (shRun, error)
}

// shRun is what a command answered: what it printed on each stream and
// its exit code, 124 when it outlived the timeout and was killed, as
// timeout(1) answers it.
type shRun struct {
	code int
	out  string
	err  string
}

// table is the sh a script sees: sh.run(cmd) gives {code, out, err}, and
// sh.run(cmd, {timeout = 60}) lets the command run up to 60 seconds,
// 30 by default and 600 at most.
func (s uiSh) table(state *lua.LState) *lua.LTable {
	table := state.NewTable()
	table.RawSetString("run", state.NewFunction(s.run))
	return table
}

// run gives {code, out, err} of a command: what it printed and how it
// ended. It raises when the command may not run at all, as the user
// denied it, or the options make no sense.
func (s uiSh) run(state *lua.LState) int {
	cmd := state.CheckString(1)
	timeout := uiShDefaultTimeout
	if state.GetTop() >= 2 && state.Get(2) != lua.LNil {
		value, err := luabox.ToGo(state.CheckTable(2))
		options, ok := value.(map[string]any)
		if err != nil || !ok {
			state.RaiseError("sh.run(%q, options): options is a table, as {timeout = 60}", cmd)
		}
		for name, given := range options {
			if name != "timeout" {
				state.RaiseError("sh.run: %q cannot be set: use timeout", name)
			}
			seconds, isNumber := asFloat(given)
			if !isNumber || seconds <= 0 {
				state.RaiseError("sh.run: timeout is a number of seconds over 0")
			}
			timeout = time.Duration(seconds * float64(time.Second))
		}
	}
	if timeout > uiShMaxTimeout {
		state.RaiseError("sh.run: timeout is at most %d seconds", int(uiShMaxTimeout.Seconds()))
	}
	if s.permFn == nil || s.runFn == nil {
		state.RaiseError("sh.run: running commands is not available here")
	}
	if err := s.permFn(cmd); err != nil {
		state.RaiseError("sh.run: %s", err)
	}
	result, err := s.runFn(cmd, timeout)
	if err != nil {
		state.RaiseError("sh.run: %s", err)
	}
	table := state.NewTable()
	table.RawSetString("code", lua.LNumber(result.code))
	table.RawSetString("out", lua.LString(result.out))
	table.RawSetString("err", lua.LString(result.err))
	state.Push(table)
	return 1
}

// runScriptCommand runs a command in dir until it ends or the timeout,
// keeping the head and the tail of what it prints on each stream. A
// command that outlives the timeout is killed, answered with code 124;
// an error says the command could not run at all.
func runScriptCommand(dir, command string, timeout time.Duration) (shRun, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := CurrentShell().Command(ctx, command)
	cmd.Dir = dir
	stdout := NewHeadTailBuffer(bashKeptOutput)
	stderr := NewHeadTailBuffer(bashKeptOutput)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	detachFromTerminal(cmd)
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return shRun{code: 124, out: stdout.String(), err: stderr.String()}, nil
	}
	if errors.Is(runErr, exec.ErrWaitDelay) {
		// The command ended, but something it started kept the pipes:
		// what was captured is all there is of its output.
		return shRun{out: stdout.String() + "\n" + bashUncaptured, err: stderr.String()}, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return shRun{code: exitErr.ExitCode(), out: stdout.String(), err: stderr.String()}, nil
	}
	if runErr != nil {
		return shRun{}, runErr
	}
	return shRun{out: stdout.String(), err: stderr.String()}, nil
}
