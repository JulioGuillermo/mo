package agent

import (
	"github.com/jg/mo/internal/llm"
)

// TodoInject is when the task list of the todo tool goes back to the model
// with the conversation: TodoInjectOff never, TodoInjectCompact when the
// context is made room for, TodoInjectTurn with every request.
type TodoInject string

const (
	TodoInjectOff     TodoInject = "off"
	TodoInjectCompact TodoInject = "compact"
	TodoInjectTurn    TodoInject = "turn"
)

// todoNote is the task list as it goes back to the model, empty when there
// is no list or nothing left to do in it: no tokens for a list with nothing
// to say.
func (a *Agent) todoNote() string {
	list := a.Tools.Todos()
	note := list.Note()
	if note == "" {
		return ""
	}
	return "Your task list is:\n" + note
}

// tellTodos puts the task list into the history as a note, of the last
// message of the user's or as one of their own, when the history lost it:
// after a compaction, which sums the conversation up and leaves the list
// out of it.
func (a *Agent) tellTodos() {
	if a.TodoInject != TodoInjectCompact {
		return
	}
	note := a.todoNote()
	if note == "" {
		return
	}
	a.Tell(note)
	a.tellNotes()
}

// sentTodos is the task list as a message at the end of the history the
// model gets, nil when there is nothing to send. It is left out of the
// history itself: the list changes from one step to the next, and keeping
// it would send it as many times as there are steps, and break the cache
// of what came before with every change.
func (a *Agent) sentTodos() []llm.Message {
	if a.TodoInject != TodoInjectTurn {
		return nil
	}
	note := a.todoNote()
	if note == "" {
		return nil
	}
	return []llm.Message{{Role: llm.RoleUser, Text: moNotePrefix + note}}
}
