package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/jg/mo/internal/permissions"
	"github.com/jg/mo/internal/tools"
)

const (
	menuClose      = "\x00close"
	jobDialogLines = 30
	contextHelp    = "↑↓ choose · enter do it · esc close"
)

// showChoices opens a menu of what can be done with something, over the
// screen where the right click was: a list of options whose pick do
// runs; esc or a click outside closes it.
func (m model) showChoices(title, description string, options []huh.Option[string], do func(m model, choice string) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	return m.openPopup(title, description, options, do)
}

// modeMenu lists the permission modes to pick one for the session.
func (m model) modeMenu() (tea.Model, tea.Cmd) {
	policy := m.session.Agent.Permissions
	if policy == nil {
		return m, nil
	}
	options := slices.Clone(modeOptions)
	for i, option := range options {
		if permissions.Mode(option.Value) == policy.Mode() {
			options[i] = huh.NewOption(option.Key+"  ● now", option.Value)
		}
	}
	return m.showChoices("Permission mode", "kept until you pick another", options,
		func(m model, choice string) (tea.Model, tea.Cmd) {
			return m.setMode(permissions.Mode(choice))
		})
}

// jobMenu is what a right click on a background job offers.
func (m model) jobMenu(id int) (tea.Model, tea.Cmd) {
	jobs := m.jobs()
	if jobs == nil {
		return m, nil
	}
	status, _, err := jobs.Output(id, 0)
	if err != nil {
		return m.emitError(err)
	}
	options := []huh.Option[string]{huh.NewOption("watch its output live: scroll, search, copy", "watch"), huh.NewOption("see its last lines and how it stands", "show")}
	options = append(options, runningOptions(status)...)
	return m.showChoices(fmt.Sprintf("Job %d", id), oneLine(status.Command, max(m.width-4, 20)), options,
		func(m model, choice string) (tea.Model, tea.Cmd) {
			if updated, cmd, done := m.jobChoice(id, choice); done {
				return updated, cmd
			}
			return m.jobDialog(id)
		})
}

// jobDialog shows how a job stands, for how long, and its last lines; it
// can be refreshed, and killed while it runs.
func (m model) jobDialog(id int) (tea.Model, tea.Cmd) {
	jobs := m.jobs()
	if jobs == nil {
		return m, nil
	}
	lines := max(min(jobDialogLines, m.height-10), 3)
	status, output, err := jobs.Output(id, lines)
	if err != nil {
		return m.emitError(err)
	}
	if strings.TrimSpace(output) == "" {
		output = "(no output yet)"
	}
	options := []huh.Option[string]{huh.NewOption("refresh", "refresh"), huh.NewOption("watch its output live: scroll, search, copy", "watch")}
	options = append(options, runningOptions(status)...)
	description := status.Describe() + "\n\n" + dimStyle.Render(output)
	return m.showChoices(fmt.Sprintf("Job %d", id), description, options,
		func(m model, choice string) (tea.Model, tea.Cmd) {
			if updated, cmd, done := m.jobChoice(id, choice); done {
				return updated, cmd
			}
			return m.jobDialog(id)
		})
}

// runningOptions are what can be done to a job while it runs: send it to
// the background when it blocks the model, and kill it.
func runningOptions(status tools.JobStatus) []huh.Option[string] {
	if status.State != tools.JobRunning {
		return nil
	}
	var options []huh.Option[string]
	if status.Foreground {
		options = append(options, huh.NewOption("send it to the background, so the model goes on", "background"))
	}
	return append(options, huh.NewOption("kill it", "kill"))
}

// jobChoice does what was picked in a job's menu, when it is an action.
func (m model) jobChoice(id int, choice string) (tea.Model, tea.Cmd, bool) {
	switch choice {
	case "watch":
		updated, cmd := m.openViewer(id)
		return updated, cmd, true
	case "kill":
		updated, cmd := m.killFromMenu(id)
		return updated, cmd, true
	case "background":
		jobs := m.jobs()
		if err := jobs.DetachJob(id); err != nil {
			updated, cmd := m.emitError(err)
			return updated, cmd, true
		}
		tick := m.tickJobs()
		updated, cmd := m.emit(m.printer.Note(fmt.Sprintf("job %d goes on in the background", id)))
		return updated, tea.Batch(cmd, tick), true
	}
	return m, nil, false
}

func (m model) killFromMenu(id int) (tea.Model, tea.Cmd) {
	jobs := m.jobs()
	if err := jobs.Kill(id); err != nil {
		return m.emitError(err)
	}
	return m.emit(m.printer.Note(fmt.Sprintf("job %d killed", id)))
}

// taskMenu changes the state of one of the model's tasks or deletes it, in
// the list itself, and tells the model at its next step.
func (m model) taskMenu(index int) (tea.Model, tea.Cmd) {
	todos := m.todoStore().List("")
	if index >= len(todos) {
		return m, nil
	}
	todo := todos[index]
	var options []huh.Option[string]
	for _, state := range []struct{ status, label string }{
		{tools.TodoPending, "mark it pending"}, {tools.TodoInProgress, "mark it in progress"}, {tools.TodoCompleted, "mark it done"},
	} {
		if state.status != todo.Status {
			options = append(options, huh.NewOption(state.label, state.status))
		}
	}
	options = append(options, huh.NewOption("delete it", "delete"))
	return m.showChoices("Task", oneLine(todo.Text, max(m.width-4, 20)), options,
		func(m model, choice string) (tea.Model, tea.Cmd) {
			return m.editTask(index, choice)
		})
}

// editTask changes one task of the list itself, as the model's own todo
// calls do, and tells the model what the user did, with the list after it.
func (m model) editTask(index int, choice string) (tea.Model, tea.Cmd) {
	todos := m.todoStore().List("")
	if index >= len(todos) {
		return m, nil
	}
	todo := todos[index]
	what, err := m.changeTask(todo, choice)
	if err != nil {
		return m.emitError(err)
	}
	// The list is the model's own, so it reads the change at its next todo
	// call; the note says what happened, so it does not undo it.
	m.session.Agent.Tell("The user " + what + ". Your task list is now:\n" + todoList(m.todoStore().List("")) + "\nSend it whole with todo next time you change it.")
	return m, nil
}

// changeTask writes what the user picked for one task into the list, and
// says what was done, in words for the model.
func (m model) changeTask(todo tools.Todo, choice string) (string, error) {
	store := m.todoStore()
	if choice == "delete" {
		if _, err := store.Remove([]int{todo.ID}); err != nil {
			return "", err
		}
		return fmt.Sprintf("deleted the task #%d %q", todo.ID, todo.Text), nil
	}
	if _, err := store.Update([]tools.TodoItem{{ID: todo.ID, Status: choice}}); err != nil {
		return "", err
	}
	return fmt.Sprintf("marked the task #%d %q %s", todo.ID, todo.Text, choice), nil
}

// todoList is the task list as a note to the model: each task with its id,
// to name it in an update or a remove.
func todoList(todos []tools.Todo) string {
	if len(todos) == 0 {
		return "(empty)"
	}
	var lines []string
	for _, todo := range todos {
		lines = append(lines, fmt.Sprintf("#%d [%s] %s", todo.ID, todo.Status, todo.Text))
	}
	return strings.Join(lines, "\n")
}
