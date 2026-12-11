package tui

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/llm"
	"github.com/jg/mo/internal/tools"
)

const liveReasoningLines = 3

// block is a piece of the transcript. draw draws it again, at a new width or
// opened or folded; without it the text stays as printed. A foldable block
// (a reasoning, a tool call, a summary) opens with a click or ctrl+o.
type block struct {
	text string
	draw func(open bool) string
	// drawRows is draw for a block with many rows of code: the rows of its
	// text that the screen paints when it shows them, as lazy says.
	drawRows  func(open bool) (string, *lazyRows)
	lazy      *lazyRows
	foldable  bool
	open      bool
	reasoning string
	tool      *toolRun
	// speech is the key of the reply said that the block's line plays.
	speech string
	// btw is the side question the block shows.
	btw *btwAnswer
}

// redraw draws a block again, open or not, and keeps what the screen paints
// of it as it is now.
func (b *block) redraw(open bool) {
	if b.drawRows != nil {
		b.text, b.lazy = b.drawRows(open)
		return
	}
	b.text = b.draw(open)
}

// toolRun is a tool call shown in the transcript, filled in when it ends.
type toolRun struct {
	id, name, summary, output string
	isError, done             bool
	args                      json.RawMessage
}

type reasoningMsg string

// drawMsg prints what draw returns, and draws it again at a new width.
type drawMsg func() string

type toolStartMsg struct {
	call    llm.ToolCall
	summary string
}

type toolDoneMsg struct {
	id      string
	output  string
	isError bool
}

// redrawMsg asks for the redraw it numbers, done only if no resize came
// after it.
type redrawMsg int

const redrawDelay = 120 * time.Millisecond

func drawText(draw func() string) tea.Cmd {
	return func() tea.Msg { return drawMsg(draw) }
}

// sendRaw sends the terminal what it must get as it is, as kitty uploads;
// nothing for nothing.
func sendRaw(text string) tea.Cmd {
	if text == "" {
		return nil
	}
	return tea.Raw(text)
}

// emitDrawn adds a block that can be drawn again. One that uploads kitty
// images stays as first drawn, so the images are sent only once.
func (m model) emitDrawn(draw drawMsg) (tea.Model, tea.Cmd) {
	text := draw()
	if kittyUploads.MatchString(text) {
		return m.emit(text)
	}
	m.blocks = append(m.blocks, block{text: text, draw: func(bool) string { return draw() }})
	return m, nil
}

// addFoldable adds a block that opens and folds, open or not as the last
// ctrl+o left them.
func (m *model) addFoldable(b block) {
	b.foldable, b.open = true, m.showDetails
	b.redraw(b.open)
	m.blocks = append(m.blocks, b)
}

// errorFoldLines is how many lines an error may have before it is folded.
const errorFoldLines = 2

// longError tells an error too long to show whole by default, such as a
// provider's JSON.
func longError(err error) bool {
	text := err.Error()
	return strings.Count(text, "\n") >= errorFoldLines || len(text) > 300
}

// emitError shows an error: whole when short, else folded to its first
// line, opened like reasoning with ctrl+o or a click.
func (m model) emitError(err error) (tea.Model, tea.Cmd) {
	if !longError(err) {
		return m.emit(m.printer.Error(err))
	}
	m.addError(err)
	return m, nil
}

func (m *model) addError(err error) {
	printer := m.printer
	m.addFoldable(block{draw: func(open bool) string { return printer.FoldedError(err, open) }})
}

// addReasoning adds a reasoning of the model, folded to one line.
func (m *model) addReasoning(text string) {
	if text = strings.TrimSpace(text); text != "" {
		printer := m.printer
		m.addFoldable(block{reasoning: text, draw: func(open bool) string { return printer.fold("reasoning", text, open, false) }})
	}
}

// toolBlock is a tool call as a block that opens and folds: drawn by the
// printer, which says where it has many rows of code.
func toolBlock(printer *printer, run *toolRun) block {
	return block{tool: run,
		draw:     func(open bool) string { return printer.Tool(*run, open) },
		drawRows: func(open bool) (string, *lazyRows) { return printer.toolLazy(*run, open) },
	}
}

// addTool adds a tool call, its result to come.
func (m *model) addTool(call llm.ToolCall, summary string) {
	run := &toolRun{id: call.ID, name: call.Name, summary: summary, args: call.Args}
	printer := m.printer
	m.addFoldable(toolBlock(printer, run))
}

// finishTool puts a result into the latest call with its id still running.
func (m *model) finishTool(id, output string, isError bool) {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		run := m.blocks[i].tool
		if run == nil || run.id != id || run.done {
			continue
		}
		m.blocks = slices.Clone(m.blocks)
		finished := *run
		finished.output, finished.isError, finished.done = output, isError, true
		m.blocks[i].tool = &finished
		drawn := toolBlock(m.printer, &finished)
		m.blocks[i].draw, m.blocks[i].drawRows = drawn.draw, drawn.drawRows
		m.blocks[i].redraw(m.blocks[i].open)
		return
	}
}

// scheduleRedraw redraws the transcript once the resizing has stopped for
// a moment, not at every step of it.
func (m *model) scheduleRedraw() tea.Cmd {
	m.redraws++
	number := m.redraws
	return tea.Tick(redrawDelay, func(time.Time) tea.Msg { return redrawMsg(number) })
}

// redrawDrawings draws again the blocks with a wide diagram, moved across.
func (m *model) redrawDrawings() {
	m.blocks = slices.Clone(m.blocks)
	for i, b := range m.blocks {
		if b.draw != nil && strings.Contains(b.text, "ctrl+←→ moves across") {
			m.blocks[i].redraw(b.open)
		}
	}
}

func (m *model) redraw() {
	m.blocks = slices.Clone(m.blocks)
	for i, b := range m.blocks {
		if b.draw != nil {
			m.blocks[i].redraw(b.open)
		}
	}
}

// reasoningStyle is the grey of reasoning, darker than the faint of notes.
func (p *printer) reasoningStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(col(ui(p.isDark()).faint))
}

// fold is a blank line and a grey header naming what is folded, then all of
// it when open; while a reasoning is being written, its last lines.
func (p *printer) fold(title, text string, open, live bool) string {
	style := p.reasoningStyle()
	p.mu.Lock()
	width := p.width
	p.mu.Unlock()
	wrap := lipgloss.NewStyle().Width(max(width-6, 20)).PaddingLeft(4)
	var header string
	switch {
	case live:
		header = "  " + spark() + " thinking…"
	case open:
		header = "  ▾ " + title + " · ctrl+o or click to fold"
	default:
		header = fmt.Sprintf("  ▸ %s · %d lines · ctrl+o or click to open", title, strings.Count(text, "\n")+1)
	}
	shown := ""
	switch {
	case open:
		shown = wrap.Render(text)
	case live:
		all := strings.Split(wrap.Render(text), "\n")
		shown = strings.Join(all[max(len(all)-liveReasoningLines, 0):], "\n")
	}
	if shown == "" {
		return "\n" + style.Render(header)
	}
	return "\n" + style.Render(header+"\n"+shown)
}

// transcript is the text of every block, and the block each line of a
// foldable one belongs to, to open it with a click.
func (m model) transcript() (string, map[int]int) {
	var out strings.Builder
	foldable := map[int]int{}
	line := 0
	for i, b := range m.blocks {
		lines := strings.Count(b.text, "\n") + 1
		if b.foldable {
			for row := line; row < line+lines; row++ {
				foldable[row] = i
			}
		}
		out.WriteString(b.text)
		out.WriteByte('\n')
		line += lines
	}
	return out.String(), foldable
}

// toggleDetails opens or folds every reasoning and tool call, and the ones
// to come.
func (m *model) toggleDetails() {
	m.showDetails = !m.showDetails
	m.blocks = slices.Clone(m.blocks)
	for i, b := range m.blocks {
		if b.foldable {
			m.blocks[i].open = m.showDetails
			m.blocks[i].redraw(m.showDetails)
		}
	}
}

// clickDetails opens or folds the block at row y of the screen, and tells
// whether there was one there.
// runningCommandAt is the job of the bash command still running in the
// tool call drawn at row y of the conversation.
func (m model) runningCommandAt(y int) (int, bool) {
	jobs := m.jobs()
	if jobs == nil {
		return 0, false
	}
	conversation := m.conversation(m.conversationHeight())
	i, found := m.conversationLines().blockAt(y + conversation.YOffset())
	if !found || !m.blocks[i].foldable || m.blocks[i].tool == nil {
		return 0, false
	}
	run := m.blocks[i].tool
	var args struct {
		Command string `json:"command"`
	}
	if !tools.IsShell(run.name) || run.done || json.Unmarshal(run.args, &args) != nil || args.Command == "" {
		return 0, false
	}
	return jobs.RunningCommand(args.Command)
}

func (m *model) clickDetails(y int) bool {
	conversation := m.conversation(m.conversationHeight())
	row := y + conversation.YOffset()
	i, found := m.conversationLines().blockAt(row)
	if !found {
		return m.clickLiveReasoning(row)
	}
	if !m.blocks[i].foldable {
		return false
	}
	m.blocks = slices.Clone(m.blocks)
	m.blocks[i].open = !m.blocks[i].open
	m.blocks[i].redraw(m.blocks[i].open)
	return true
}

// clickLiveReasoning opens or folds the reasoning being written when the row
// is among its lines, and tells whether it was. It is not a block: the reply
// being written is the last part of the conversation, and its reasoning shows
// at the head of it, open or folded as ctrl+o left it.
func (m *model) clickLiveReasoning(row int) bool {
	reasoning := strings.TrimSpace(m.reasoning)
	if reasoning == "" {
		return false
	}
	live := m.stream == "" && m.formingView() == ""
	fold := m.printer.fold("reasoning", reasoning, m.showDetails, live)
	lines := m.conversationLines()
	start := lines.starts[len(lines.starts)-1]
	if row < start || row >= start+strings.Count(fold, "\n")+1 {
		return false
	}
	m.showDetails = !m.showDetails
	return true
}

// replay draws a conversation again from its history, as after a resume or
// going back: prompts, reasonings, answers and tool calls with their
// results. mo's own notes to the model are left out.
//
// It returns the kitty uploads of the images drawn, to send the terminal
// once: their blocks keep only the placeholders and stay as first drawn,
// as emitDrawn keeps live answers.
func (m *model) replay(history []llm.Message) string {
	var uploads strings.Builder
	m.blocks = nil
	printer := m.printer
	for i, message := range history {
		m.replayAsides(i, i+1)
		switch {
		case agent.IsSummary(message):
			summary := agent.Summary(message)
			m.addFoldable(block{draw: func(open bool) string {
				return printer.fold("summary of the earlier conversation", summary, open, false)
			}})
		case message.Role == llm.RoleUser && agent.IsPrompt(message):
			prompt := agent.PromptText(message)
			m.blocks = append(m.blocks, block{text: printer.User(prompt), draw: func(bool) string { return printer.User(prompt) }})
			if drawn := printer.Thumbnails(promptImages(agent.SentPrompt(message))); drawn != "" {
				uploads.WriteString(strings.Join(kittyUploads.FindAllString(drawn, -1), ""))
				m.blocks = append(m.blocks, block{text: kittyUploads.ReplaceAllString(drawn, "")})
			}
		case message.Role == llm.RoleAssistant:
			m.addReasoning(message.Reasoning)
			if text := strings.TrimSpace(message.Text); text != "" {
				drawn := printer.Answer(text)
				if found := kittyUploads.FindAllString(drawn, -1); len(found) > 0 {
					uploads.WriteString(strings.Join(found, ""))
					m.blocks = append(m.blocks, block{text: kittyUploads.ReplaceAllString(drawn, "")})
				} else {
					m.blocks = append(m.blocks, block{text: drawn, draw: func(bool) string { return printer.Answer(text) }})
				}
			}
			if path := m.speechPath(message.SpeechFile); path != "" {
				if seconds, kept := savedSpeechSeconds(path); kept {
					m.addSpeechLine(path, seconds)
				}
			}
			for _, call := range message.ToolCalls {
				call = m.unwrap(call)
				m.addTool(call, m.toolSummary(call))
			}
		case message.Role == llm.RoleTool:
			m.finishTool(message.ToolCallID, message.Text, message.IsError)
		}
	}
	m.replayAsides(len(history), math.MaxInt)
	return uploads.String()
}

// unwrap shows a tool_call as the tool it ran, the way it was shown live.
func (m model) unwrap(call llm.ToolCall) llm.ToolCall {
	if m.session.Agent == nil || m.session.Agent.Tools == nil {
		return call
	}
	if inner, _, err := m.session.Agent.Tools.Unwrap(call); err == nil {
		return inner
	}
	return call
}

func (m model) toolSummary(call llm.ToolCall) string {
	if m.session.Agent == nil || m.session.Agent.Tools == nil {
		return string(call.Args)
	}
	return m.session.Agent.Tools.Summary(call)
}
