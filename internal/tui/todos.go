package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/tools"
)

const shownTodos = 8

// todoStore is the task list drawn: the store of the conversation, or the
// one of the subagent whose view is drawn. It is read live, so a change
// the model or the user makes shows at once; nil is no list.
func (m model) todoStore() *tools.Todos {
	if m.lensOf != 0 {
		return m.team().Todos(m.lensOf)
	}
	if m.session.Agent == nil {
		return nil
	}
	return m.session.Agent.Tools.Todos()
}

// todoPanel shows the list above the input while some task is left: the one
// in progress stands out, finished ones are struck through. A long list
// counts the finished ones and shows what is left.
func (m model) todoPanel() string {
	todos := m.todoStore().List("")
	done, _ := tools.TodoProgress(todos)
	if len(todos) == 0 || done == len(todos) || m.sidebarShown() {
		return ""
	}
	colors := statusPalette(m.printer == nil || m.printer.isDark())
	shown := todos
	var lines []string
	lines = append(lines, dimStyle.Render(fmt.Sprintf("  todo %d/%d", done, len(todos))))
	if len(shown) > shownTodos {
		var left []tools.Todo
		for _, todo := range shown {
			if todo.Status != tools.TodoCompleted {
				left = append(left, todo)
			}
		}
		if done > 0 {
			lines = append(lines, lipgloss.NewStyle().Foreground(colors.label).Render(fmt.Sprintf("  ✓ %d done", done)))
		}
		shown = left
	}
	hidden := max(len(shown)-shownTodos, 0)
	for _, todo := range shown[:len(shown)-hidden] {
		text := oneLine(todo.Text, max(m.mainWidth()-6, 20))
		switch todo.Status {
		case tools.TodoCompleted:
			lines = append(lines, lipgloss.NewStyle().Foreground(colors.label).Strikethrough(true).Render("  ✓ "+text))
		case tools.TodoInProgress:
			lines = append(lines, lipgloss.NewStyle().Foreground(colors.mid).Bold(true).Render("  ◐ "+text))
		default:
			lines = append(lines, "  ○ "+text)
		}
	}
	if hidden > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("    … +%d more", hidden)))
	}
	return onPanel(lines, max(m.mainWidth(), 20), sidebarPalette(m.printer == nil || m.printer.isDark()).background)
}

// onPanel puts lines on a background the whole width, as the side panel
// has: their own styles end where they do, so each is laid on it again.
func onPanel(lines []string, width int, background color.Color) string {
	base := lipgloss.NewStyle().Background(background)
	out := []string{base.Render(strings.Repeat(" ", width))}
	for _, line := range lines {
		line = strings.ReplaceAll(line, "\x1b[m", "\x1b[m"+backgroundCode(background))
		line = strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+backgroundCode(background))
		out = append(out, backgroundCode(background)+line+base.Render(strings.Repeat(" ", max(width-ansi.StringWidth(line), 0))))
	}
	return strings.Join(append(out, base.Render(strings.Repeat(" ", width))), "\n")
}

// backgroundCode is the sequence that sets a background colour.
func backgroundCode(background color.Color) string {
	r, g, b, _ := background.RGBA()
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r>>8, g>>8, b>>8)
}
