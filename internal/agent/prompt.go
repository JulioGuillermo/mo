package agent

import (
	"fmt"
	"runtime"
	"time"

	"github.com/jg/mo/internal/tools"
)

// callOrder lets the model chain calls that depend on each other in one
// reply.
const callOrder = "The calls of one reply run one after another, in the order you write them."

const DefaultSystemPrompt = `You are mo, a coding agent in the user's terminal.
Use the tools to inspect and change files and run commands. Never guess what a file or directory contains: look first.
Read a file before editing it; use edit, not write, to change existing files.
The user sees your tool calls, so do not narrate them. Answer briefly.`

// SystemPrompt returns custom when set, the built-in prompt otherwise,
// followed by the facts the model cannot find out alone, how to see a part
// of a tool's output, the memo index when index is not empty, and the
// instructions files found. The index lists the memos that have a summary;
// the model still reads and searches the rest with the memory tool.
func SystemPrompt(custom, workDir string, instructions []Instruction, index string) string {
	prompt := DefaultSystemPrompt
	if custom != "" {
		prompt = custom
	}
	prompt = fmt.Sprintf("%s\n\nWorking directory: %s\nOS: %s\nDate: %s\n\n%s\n%s",
		prompt, workDir, runtime.GOOS, time.Now().Format("2006-01-02"), tools.ViewGuide, callOrder)
	if index != "" {
		prompt += "\n\n" + index
	}
	return prompt + instructionsText(instructions)
}
