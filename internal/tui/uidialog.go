package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/render"
	"github.com/jg/mo/internal/tools"
)

const (
	uiDialogMaxWidth = 100
)

// uiChangedMsg says the model created, updated or removed an interface.
type uiChangedMsg struct{}

// uiFiredMsg carries what an interface's script led to, once the script
// has ended: the script runs off the screen's loop, as one waiting for a
// file-system permission answer must not hold the loop while it waits.
type uiFiredMsg struct {
	ui      int
	outcome tools.UIOutcome
}

// uiLive is where the focus is in an interface and how far it is
// scrolled; what was typed is kept with the interface.
type uiLive struct {
	focus  string
	scroll int
}

func (m model) uis() *tools.UIs {
	if m.session.Agent == nil || m.session.Agent.Tools == nil {
		return nil
	}
	return m.session.Agent.Tools.UIs()
}

// live is the state of an interface, made when first opened.
func (m *model) live(id int) *uiLive {
	if m.uiLives == nil {
		m.uiLives = map[int]*uiLive{}
	}
	state, ok := m.uiLives[id]
	if !ok {
		state = &uiLive{}
		m.uiLives[id] = state
	}
	return state
}

// dialogUIs are the interfaces the open dialog is among: the model's, or
// those of the plugins.
func (m model) dialogUIs() *tools.UIs {
	if m.uiStore != nil {
		return m.uiStore
	}
	return m.uis()
}

// openUI shows an interface of the model as a dialog over the screen.
func (m model) openUI(id int) (tea.Model, tea.Cmd) {
	return m.openUIIn(m.uis(), id)
}

// openPluginDialog shows a dialog a plugin opened.
func (m model) openPluginDialog(id int) (tea.Model, tea.Cmd) {
	return m.openUIIn(m.session.Plugins.Dialogs(), id)
}

func (m model) openUIIn(uis *tools.UIs, id int) (tea.Model, tea.Cmd) {
	if uis == nil {
		return m, nil
	}
	ui, ok := uis.Get(id)
	if !ok {
		return m.emit(m.printer.Note(fmt.Sprintf("UI %d is gone", id)))
	}
	uis.MarkSeen(id)
	m.uiStore = uis
	state := m.live(id)
	if ids := focusable(ui.Shown()); len(ids) > 0 && !slices.Contains(ids, state.focus) {
		state.focus = ids[0]
	}
	m.uiOpen = id
	return m, nil
}

// closesForGood tells a dialog esc closes for good: a plugin's not listed
// in the side panel, which could not be opened again.
func closesForGood(ui tools.UI) bool {
	return ui.Owner != "" && !ui.Listed
}

// hideUI is esc, the × or a click outside: the dialog hides, or, when it
// cannot be opened again, closes and its plugin hears so. The dialog closes
// off the screen's goroutine, which hears of the change.
func (m model) hideUI(ui tools.UI) (tea.Model, tea.Cmd) {
	m.uiOpen = 0
	if !closesForGood(ui) {
		return m, nil
	}
	delete(m.uiLives, ui.ID)
	uis := m.dialogUIs()
	return m, func() tea.Msg {
		uis.Dismiss(ui.ID)
		return nil
	}
}

// uiFrame is the open interface drawn in its dialog, where it goes, and
// its hits moved to the screen.
type uiFrame struct {
	lines []string
	x, y  int
	hits  []uiHit
}

func (m model) uiFrame() (uiFrame, bool) {
	uis := m.dialogUIs()
	if uis == nil {
		return uiFrame{}, false
	}
	ui, ok := uis.Get(m.uiOpen)
	if !ok {
		return uiFrame{}, false
	}
	state := m.live(m.uiOpen)
	if ui.Bare {
		return m.bareFrame(ui, state), true
	}
	full := ui.Size == tools.DialogFull
	most := max(min(m.width-6, uiDialogMaxWidth), 20)
	room := max(m.height-4, 3)
	if full {
		most, room = max(m.width, 20), max(m.height-2, 3)
		if ui.Error != "" {
			room--
		}
	}
	tree := ui.Shown()
	body := m.dialogRenderer(ui, state).render(tree, uiRoom{width: most - 4, height: room, fillWidth: full}, "")
	state.scroll = min(max(state.scroll, 0), max(body.height()-room, 0))
	shown := body.lines[state.scroll:min(state.scroll+room, body.height())]

	// The title goes in the top edge, unless the interface's own card says
	// it; the number and × at its right; the keys in the bottom edge.
	title := ui.Title
	if tree.Type == tools.UICard && strings.TrimSpace(tree.Title) == strings.TrimSpace(ui.Title) {
		title = ""
	}
	tag := fmt.Sprintf(" UI %d · ", ui.ID)
	if ui.Owner != "" {
		tag = " " + ui.Owner + " · "
	}
	inner := body.width
	if title != "" {
		inner = max(inner, min(ansi.StringWidth(title)+ansi.StringWidth(tag)+6, most-4))
	}
	inner = max(inner, ansi.StringWidth(tag)+4)
	keys, short := uiKeys(tree, closesForGood(ui))
	inner = max(inner, min(ansi.StringWidth(short)+2, most-4))
	failure := ""
	if ui.Error != "" {
		failure = "script: " + ui.Error
		inner = max(inner, min(ansi.StringWidth(failure), most-4))
	}
	// The interface sits in the middle when the edges make the dialog wider.
	indent := (inner - body.width) / 2
	edge := lipgloss.NewStyle().Foreground(popupBorder())
	pad := func(line string, indent int) string {
		line = strings.Repeat(" ", indent) + line
		return edge.Render("│") + " " + line + strings.Repeat(" ", max(inner-ansi.StringWidth(line), 0)) + " " + edge.Render("│")
	}
	head := edge.Render("╭─")
	used := 2
	if title != "" {
		name := ansi.Truncate(title, max(inner-ansi.StringWidth(tag)-4, 4), "…")
		head += " " + toolName().Render(name) + " "
		used += ansi.StringWidth(name) + 2
	}
	right := dimStyle.Render(tag) + toolName().Render("×") + edge.Render(" ─╮")
	rightWidth := ansi.StringWidth(tag) + 1 + 3
	fill := max(inner+4-used-rightWidth, 1)
	head += edge.Render(strings.Repeat("─", fill)) + right
	closeAt := used + fill + ansi.StringWidth(tag)
	lines := []string{head}
	for _, line := range shown {
		lines = append(lines, pad(line, indent))
	}
	if failure != "" {
		lines = append(lines, pad(errorStyle().Render(ansi.Truncate(failure, inner, "…")), 0))
	}
	for full && len(lines) < m.height-1 {
		lines = append(lines, pad("", 0))
	}
	if ansi.StringWidth(keys) > inner-2 {
		keys = short
	}
	keys = ansi.Truncate(keys, max(inner-2, 1), "…")
	lines = append(lines, edge.Render("╰─ ")+dimStyle.Render(keys)+" "+edge.Render(strings.Repeat("─", max(inner-ansi.StringWidth(keys)-1, 0))+"╯"))

	x := max((m.width-ansi.StringWidth(lines[0]))/2, 0)
	y := max((m.height-len(lines))/2, 0)
	hits := []uiHit{{x0: x + closeAt, x1: x + closeAt + 1, y0: y, y1: y + 1, id: uiCloseHit}}
	for _, hit := range body.hits {
		top := hit.y0 - state.scroll
		if top < 0 || top >= len(shown) {
			continue
		}
		// The top edge comes before the body, the edge and a space beside it.
		hits = append(hits, hit.moved(x+2+indent, y+1-state.scroll))
	}
	return uiFrame{lines: lines, x: x, y: y, hits: hits}, true
}

// bareFrame is a dialog drawn without its frame: the interface alone,
// filling the screen when full, else centred, and what its code failed
// with on its last row.
func (m model) bareFrame(ui tools.UI, state *uiLive) uiFrame {
	full := ui.Size == tools.DialogFull
	width, room := max(min(m.width-2, uiDialogMaxWidth), 20), max(m.height-2, 3)
	if full {
		width, room = max(m.width, 1), max(m.height, 1)
	}
	if ui.Error != "" {
		room = max(room-1, 1)
	}
	body := m.dialogRenderer(ui, state).render(ui.Shown(), uiRoom{width: width, height: room, fillWidth: full, fillHeight: full}, "")
	state.scroll = min(max(state.scroll, 0), max(body.height()-room, 0))
	lines := slices.Clone(body.lines[state.scroll:min(state.scroll+room, body.height())])
	inner := body.width
	if full {
		inner = width
	}
	for len(lines) < room && full {
		lines = append(lines, "")
	}
	if ui.Error != "" {
		lines = append(lines, errorStyle().Render(ansi.Truncate("script: "+ui.Error, inner, "…")))
	}
	for i, line := range lines {
		lines[i] = line + strings.Repeat(" ", max(inner-ansi.StringWidth(line), 0))
	}
	x := max((m.width-inner)/2, 0)
	y := max((m.height-len(lines))/2, 0)
	var hits []uiHit
	for _, hit := range body.hits {
		if top := hit.y0 - state.scroll; top >= 0 && top < room {
			hits = append(hits, hit.moved(x, y-state.scroll))
		}
	}
	return uiFrame{lines: lines, x: x, y: y, hits: hits}
}

// dialogRenderer draws an interface with its focus, its svgs and its
// canvases.
func (m model) dialogRenderer(ui tools.UI, state *uiLive) uiRenderer {
	uis := m.dialogUIs()
	return uiRenderer{focus: state.focus, svgs: m.svgs, ui: ui.ID, canvasLines: func(id string, width, height int) []string {
		return uis.CanvasLines(ui.ID, id, width, height)
	}}
}

// uiCloseHit is the id of the × in the dialog's top edge.
const uiCloseHit = "\x00close"

// uiKeys are the keys the interface takes, as its controls ask for, said
// whole and, for a narrow dialog, the keys alone.
func uiKeys(tree tools.UINode, closes bool) (string, string) {
	var buttons, inputs, lines, changes, ticks, canvas, keepsEsc bool
	var walk func(n tools.UINode)
	walk = func(n tools.UINode) {
		if !n.Shown() {
			return
		}
		switch n.Type {
		case tools.UIButton:
			buttons = true
		case tools.UIInput:
			inputs = true
		case tools.UITextarea:
			inputs, lines = true, true
		case tools.UICanvas:
			canvas, keepsEsc = true, keepsEsc || n.KeepEsc
		case tools.UISelect, tools.UISlider, tools.UIRadio:
			changes = true
		case tools.UICheckbox, tools.UISwitch:
			ticks = true
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(tree)
	var keys, short []string
	add := func(key, what string) {
		keys, short = append(keys, key+" "+what), append(short, key)
	}
	if len(focusable(tree)) > 1 {
		add("tab", "move")
	}
	if inputs {
		keys, short = append(keys, "type"), append(short, "type")
	}
	if buttons {
		add("enter", "press")
	}
	if lines && !buttons {
		add("enter", "new line")
	}
	if changes {
		add("←→", "change")
	}
	if ticks {
		add("space", "tick")
	}
	if canvas {
		keys, short = append(keys, "keys go to what has the focus"), append(short, "keys")
	}
	closeKey := "esc"
	if keepsEsc {
		closeKey = "ctrl+c"
	}
	if closes {
		add(closeKey, "closes")
	} else {
		add(closeKey, "hides")
	}
	return strings.Join(keys, " · "), strings.Join(short, " · ")
}

// forgetHiddenDialog tells the plugins none of their dialogs is on screen
// when the screen drawn shows none: none open, or another screen over it.
func (m model) forgetHiddenDialog() {
	dialogs := m.session.Plugins.Dialogs()
	shown := m.uiOpen != 0 && m.uiStore == dialogs && m.settings == nil && m.agentView == nil && m.viewer == nil
	if dialogs != nil && !shown {
		dialogs.SetShown(0, tools.UIBounds{})
	}
}

// overUI draws the open interface over the screen, and tells the plugins
// where their dialog is.
func (m model) overUI(screen string) string {
	frame, ok := m.uiFrame()
	if !ok {
		return screen
	}
	if dialogs := m.session.Plugins.Dialogs(); dialogs != nil && m.uiStore == dialogs {
		dialogs.SetShown(m.uiOpen, tools.UIBounds{X: frame.x, Y: frame.y, Width: ansi.StringWidth(frame.lines[0]), Height: len(frame.lines)})
	}
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(strings.Join(frame.lines, "\n")).X(frame.x).Y(frame.y).Z(1),
	).Render()
}

// updateUI is the open dialog taking keys and clicks.
func (m model) updateUI(msg tea.Msg) (tea.Model, tea.Cmd) {
	uis := m.dialogUIs()
	ui, ok := uis.Get(m.uiOpen)
	if !ok {
		m.uiOpen = 0
		return m, nil
	}
	state := m.live(ui.ID)
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.uiKey(ui, state, msg)
	case tea.MouseClickMsg:
		frame, _ := m.uiFrame()
		width := ansi.StringWidth(frame.lines[0])
		if msg.X < frame.x || msg.X >= frame.x+width || msg.Y < frame.y || msg.Y >= frame.y+len(frame.lines) {
			return m.hideUI(ui)
		}
		for _, hit := range frame.hits {
			if msg.X >= hit.x0 && msg.X < hit.x1 && msg.Y >= hit.y0 && msg.Y < hit.y1 {
				if hit.id == uiCloseHit {
					return m.hideUI(ui)
				}
				node, _ := findNode(ui.Shown(), hit.id)
				if node.Disabled {
					return m, nil
				}
				previous := state.focus
				switch node.Type {
				case tools.UIButton:
					state.focus = hit.id
					return m.uiFire(ui.ID, hit.id, "click")
				case tools.UISVG:
					return m.clickSVG(ui.ID, node, hit, msg.X, msg.Y)
				case tools.UICanvas:
					left, cmd := m.leaveInput(ui, previous, hit.id)
					clicked, more := left.(model).canvasMouse(ui.ID, node, hit, "click", "", msg.X, msg.Y)
					return clicked, tea.Batch(cmd, more)
				case tools.UIInput, tools.UITextarea:
					return m.leaveInput(ui, previous, hit.id)
				case tools.UISelect:
					if hit.part == uiSelectList {
						left, cmd := m.leaveInput(ui, previous, hit.id)
						after := left.(model)
						after.clickedAt, after.clicked = point{msg.X, msg.Y}, true
						listed, more := after.selectList(ui.ID, node)
						return listed, tea.Batch(cmd, more)
					}
				}
				value := clickedValue(node, hit, msg.X)
				left, cmd := m.leaveInput(ui, previous, hit.id)
				if after := left.(model); after.uiOpen == ui.ID {
					changed, more := after.uiChange(ui.ID, node, value)
					return changed, tea.Batch(cmd, more)
				}
				return left, cmd
			}
		}
		return m, nil
	case tea.MouseWheelMsg:
		if frame, ok := m.uiFrame(); ok {
			for _, hit := range frame.hits {
				node, found := findNode(ui.Shown(), hit.id)
				if found && node.Type == tools.UICanvas && msg.X >= hit.x0 && msg.X < hit.x1 && msg.Y >= hit.y0 && msg.Y < hit.y1 {
					way := "down"
					if msg.Button == tea.MouseWheelUp {
						way = "up"
					}
					return m.canvasMouse(ui.ID, node, hit, "wheel", way, msg.X, msg.Y)
				}
			}
		}
		if msg.Button == tea.MouseWheelUp {
			state.scroll -= 3
		} else {
			state.scroll += 3
		}
		return m, nil
	case tea.WindowSizeMsg:
		return m, m.resize(msg)
	}
	return m, nil
}

func (m model) uiKey(ui tools.UI, state *uiLive, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	shown := ui.Shown()
	ids := focusable(shown)
	at := slices.Index(ids, state.focus)
	move := func(by int) (tea.Model, tea.Cmd) {
		if len(ids) == 0 {
			return m, nil
		}
		next := ids[(max(at, 0)+by+len(ids))%len(ids)]
		return m.leaveInput(ui, state.focus, next)
	}
	node, _ := findNode(shown, state.focus)
	if node.Type == tools.UICanvas {
		return m.canvasKey(ui, node, msg)
	}
	switch msg.String() {
	case "esc", "ctrl+c":
		return m.hideUI(ui)
	case "tab", "down":
		return move(1)
	case "shift+tab", "up":
		return move(-1)
	case "pgup":
		state.scroll -= max(m.height-8, 1)
		return m, nil
	case "pgdown":
		state.scroll += max(m.height-8, 1)
		return m, nil
	case "enter":
		switch node.Type {
		case tools.UIButton:
			return m.uiFire(ui.ID, node.ID, "click")
		case tools.UICheckbox, tools.UISwitch:
			return m.uiChange(ui.ID, node, node.Toggled())
		case tools.UISelect:
			return m.selectList(ui.ID, node)
		case tools.UIRadio:
			return m.uiChange(ui.ID, node, node.Moved(1))
		case tools.UITextarea:
			m.dialogUIs().SetValue(ui.ID, node.ID, node.Current()+"\n")
			return m.uiFire(ui.ID, node.ID, "input")
		case tools.UIInput:
			updated, cmd := m.uiFire(ui.ID, node.ID, "change")
			if next := updated.(model); next.uiOpen == ui.ID {
				after, more := next.focusNext(ui.ID)
				return after, tea.Batch(cmd, more)
			}
			return updated, cmd
		}
		return m, nil
	}
	if node.HasValue() && !node.TakesText() {
		switch msg.String() {
		case "left":
			return m.uiChange(ui.ID, node, node.Moved(-1))
		case "right":
			return m.uiChange(ui.ID, node, node.Moved(1))
		case "home":
			return m.uiChange(ui.ID, node, node.AtFraction(0))
		case "end":
			return m.uiChange(ui.ID, node, node.AtFraction(1))
		case "space":
			if node.Type == tools.UICheckbox || node.Type == tools.UISwitch {
				return m.uiChange(ui.ID, node, node.Toggled())
			}
			return m.uiChange(ui.ID, node, node.Moved(1))
		}
		return m, nil
	}
	if !node.TakesText() {
		return m, nil
	}
	value := node.Value
	switch msg.String() {
	case "backspace":
		if runes := []rune(value); len(runes) > 0 {
			value = string(runes[:len(runes)-1])
		}
	case "ctrl+u":
		value = ""
	default:
		if msg.Text == "" {
			return m, nil
		}
		value += msg.Text
	}
	m.dialogUIs().SetValue(ui.ID, node.ID, value)
	return m.uiFire(ui.ID, node.ID, "input")
}

// uiChange keeps a control's new value and tells its on_change, when the
// value is new; a select, radio or slider at its end stays as it was.
func (m model) uiChange(id int, node tools.UINode, value string) (tea.Model, tea.Cmd) {
	if node.Type == tools.UISlider || node.Type == tools.UISelect || node.Type == tools.UIRadio {
		if value == "" {
			return m, nil
		}
	}
	if value == node.Current() {
		return m, nil
	}
	m.dialogUIs().SetValue(id, node.ID, value)
	return m.uiFire(id, node.ID, "change")
}

// selectList opens the list of a select's options over the interface,
// the one it holds marked and selected; taking one sets it.
func (m model) selectList(id int, node tools.UINode) (tea.Model, tea.Cmd) {
	current := node.Current()
	options := make([]huh.Option[string], len(node.Options))
	at := 0
	for i, option := range node.Options {
		label := option
		if option == current {
			label, at = option+"  ●", i
		}
		options[i] = huh.NewOption(label, option)
	}
	title := orDefault(node.Label, node.ID)
	updated, cmd := m.openPopup(title, "", options, func(m model, choice string) (tea.Model, tea.Cmd) {
		ui, ok := m.dialogUIs().Get(id)
		if !ok {
			return m, nil
		}
		fresh, found := findNode(ui.Shown(), node.ID)
		if !found {
			return m, nil
		}
		return m.uiChange(id, fresh, choice)
	})
	listed := updated.(model)
	listed.popup.selected = at
	return listed, cmd
}

// clickedValue is the value a click on a control gives it: the option
// clicked, the arrow's way, where on a slider, or a tick flipped.
func clickedValue(node tools.UINode, hit uiHit, x int) string {
	switch node.Type {
	case tools.UIRadio:
		if hit.part >= 1 && hit.part <= len(node.Options) {
			return node.Options[hit.part-1]
		}
	case tools.UISelect:
		if hit.part == uiSelectEarlier {
			return node.Moved(-1)
		}
		return node.Moved(1)
	case tools.UISlider:
		return node.AtFraction(float64(x-hit.x0) / float64(max(hit.x1-hit.x0-1, 1)))
	case tools.UICheckbox, tools.UISwitch:
		return node.Toggled()
	}
	return node.Current()
}

// focusNext moves the focus one place on, as tab does.
func (m model) focusNext(id int) (tea.Model, tea.Cmd) {
	ui, ok := m.dialogUIs().Get(id)
	if !ok {
		return m, nil
	}
	state := m.live(id)
	ids := focusable(ui.Shown())
	if at := slices.Index(ids, state.focus); at >= 0 && len(ids) > 1 {
		state.focus = ids[(at+1)%len(ids)]
	}
	return m, nil
}

// leaveInput moves the focus, telling a change of the input it leaves.
func (m model) leaveInput(ui tools.UI, from, to string) (tea.Model, tea.Cmd) {
	state := m.live(ui.ID)
	state.focus = to
	if from == to || from == "" {
		return m, nil
	}
	m.canvasFocus(ui, from, to)
	if node, ok := findNode(ui.Shown(), from); ok && node.TakesText() && node.OnChange != "" {
		return m.uiFire(ui.ID, from, "change")
	}
	return m, nil
}

// uiFireReq is one event for an interface's script, waiting its turn:
// only one script runs at a time, so the events that arrive while one
// does keep the order they arrived in.
type uiFireReq struct {
	id      int
	element string
	event   string
	x, y    float64
	at      bool
}

// uiFire lets the interface do what an element names for an event; what
// came of it is followed once the script has ended, off the loop.
func (m model) uiFire(id int, element, event string) (tea.Model, tea.Cmd) {
	return m.uiFireAt(id, element, event, 0, 0, false)
}

// uiFireAt queues an event, carrying a point in the interface's own units
// when it has one, and starts the queue's turn when no script runs.
func (m model) uiFireAt(id int, element, event string, x, y float64, at bool) (tea.Model, tea.Cmd) {
	m.uiFireQueue = append(m.uiFireQueue, uiFireReq{id: id, element: element, event: event, x: x, y: y, at: at})
	return m.uiFireNext()
}

// uiFireNext starts the queued event whose turn it is, when no script
// runs; what the script leads to comes back as a uiFiredMsg.
func (m model) uiFireNext() (tea.Model, tea.Cmd) {
	if m.uiFiring || len(m.uiFireQueue) == 0 {
		return m, nil
	}
	req := m.uiFireQueue[0]
	m.uiFireQueue = m.uiFireQueue[1:]
	m.uiFiring = true
	uis := m.dialogUIs()
	return m, func() tea.Msg {
		var outcome tools.UIOutcome
		if req.at {
			outcome = uis.FireAt(req.id, req.element, req.event, req.x, req.y)
		} else {
			outcome = uis.Fire(req.id, req.element, req.event)
		}
		return uiFiredMsg{ui: req.id, outcome: outcome}
	}
}

// clickSVG tells an svg's on_click where it was clicked, in the svg's own
// units; a click in the margin around its picture is none.
func (m model) clickSVG(id int, node tools.UINode, hit uiHit, x, y int) (tea.Model, tea.Cmd) {
	cols, rows := hit.x1-hit.x0, hit.y1-hit.y0
	fx := (float64(x-hit.x0) + 0.5) / float64(max(cols, 1))
	fy := (float64(y-hit.y0) + 0.5) / float64(max(rows, 1))
	at, down, inside := render.SVGPoint([]byte(node.SVG), cols, rows, m.svgs != nil && m.svgs.kitty, fx, fy)
	if !inside {
		return m, nil
	}
	return m.uiFireAt(id, node.ID, "click", at, down, true)
}

// uiFollow follows what an event led to. A dialog hidden that could not
// be opened again closes.
func (m model) uiFollow(id int, outcome tools.UIOutcome) (tea.Model, tea.Cmd) {
	if outcome.Submitted || outcome.Hidden || outcome.Removed {
		m.uiOpen = 0
	}
	var closing tea.Cmd
	if ui, ok := m.dialogUIs().Get(id); ok && outcome.Hidden && closesForGood(ui) {
		uis := m.dialogUIs()
		closing = func() tea.Msg {
			_ = uis.Close(id)
			return nil
		}
		outcome.Removed = true
	}
	if outcome.Removed {
		delete(m.uiLives, id)
	}
	if !outcome.Told || m.running {
		return m, closing
	}
	reacted, cmd := m.reactToJobs()
	return reacted, tea.Batch(closing, cmd)
}

// uiMenu is what a right click on an interface in the side panel offers.
func (m model) uiMenu(id int) (tea.Model, tea.Cmd) {
	ui, ok := m.uis().Get(id)
	if !ok {
		return m, nil
	}
	options := []huh.Option[string]{
		huh.NewOption("open it", "open"),
		huh.NewOption("permissions", "perms"),
		huh.NewOption("remove it", "remove"),
	}
	return m.showChoices(fmt.Sprintf("UI %d", id), ui.Title, options, func(m model, choice string) (tea.Model, tea.Cmd) {
		switch choice {
		case "perms":
			return m.uiPermsMenu(id)
		case "remove":
			_ = m.uis().Remove(id)
			delete(m.uiLives, id)
			if m.uiOpen == id {
				m.uiOpen = 0
			}
			return m.emit(m.printer.Note(fmt.Sprintf("UI %d removed", id)))
		}
		return m.openUI(id)
	})
}

// uiPermsMenu lists the decisions the interface's scripts hold on paths,
// each turned around by a click so the script asks again or not for it.
func (m model) uiPermsMenu(id int) (tea.Model, tea.Cmd) {
	ui, ok := m.uis().Get(id)
	if !ok {
		return m, nil
	}
	if len(ui.Perms) == 0 {
		return m.emit(m.printer.Note(fmt.Sprintf("UI %d keeps no permissions", id)))
	}
	keys := make([]string, 0, len(ui.Perms))
	for key := range ui.Perms {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	options := make([]huh.Option[string], 0, len(keys))
	for _, key := range keys {
		kind, path, _ := strings.Cut(key, ":")
		state := "denied"
		if ui.Perms[key] {
			state = "allowed"
		}
		options = append(options, huh.NewOption(fmt.Sprintf("%s %s · %s", kind, path, state), key))
	}
	return m.showChoices(fmt.Sprintf("UI %d permissions", id), "a click turns the decision around", options,
		func(m model, choice string) (tea.Model, tea.Cmd) {
			m.uis().SetPerm(id, choice, !ui.Perms[choice])
			return m.uiPermsMenu(id)
		})
}
