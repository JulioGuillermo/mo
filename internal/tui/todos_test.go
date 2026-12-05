package tui

// Test Traceability Table
// | ID    | Category | Description                                                                | Priority |
// | TP-01 | Happy    | The list the conversation keeps shows above the input, and goes when done  | P0       |
// | TP-02 | Happy    | A saved conversation takes its list back, ids and all; /new drops it       | P1       |
// | TP-03 | Edge     | A long list counts the finished tasks and shows what is left               | P2       |
// | TP-04 | Edge     | Archived tasks are out of the panel, and out of its count                  | P1       |

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/tools"
)

// todoModel is a conversation whose task list holds items, as the todo tool
// would have left it.
func todoModel(t *testing.T, items ...tools.TodoItem) model {
	t.Helper()
	m := conversationModel()
	m.session.Agent = &agent.Agent{Tools: tools.NewRegistry(tools.Env{WorkDir: t.TempDir(), Todos: tools.NewTodos()}, tools.Options{})}
	setTodos(t, m.todoStore(), items...)
	return m
}

// setTodos writes items into a task list, as a whole-list todo call does.
func setTodos(t *testing.T, store *tools.Todos, items ...tools.TodoItem) {
	t.Helper()
	if _, err := store.Set(items); err != nil {
		t.Fatal(err)
	}
}

func TestTodoPanel(t *testing.T) {
	t.Run("TP-01 the list the conversation keeps shows above the input, and goes when done", func(t *testing.T) {
		m := todoModel(t,
			tools.TodoItem{Text: "parse", Status: "completed"},
			tools.TodoItem{Text: "render", Status: "in_progress"},
			tools.TodoItem{Text: "test", Status: "pending"})

		bottom := ansi.Strip(m.bottom())
		if !strings.Contains(bottom, "todo 1/3") || !strings.Contains(bottom, "✓ parse") || !strings.Contains(bottom, "◐ render") || !strings.Contains(bottom, "○ test") {
			t.Errorf("bottom:\n%s", bottom)
		}

		// The panel reads the list where the todo tool keeps it, so what it
		// writes shows at once.
		if _, err := m.todoStore().Update([]tools.TodoItem{{ID: 1, Status: "completed"}, {ID: 2, Status: "completed"}, {ID: 3, Status: "completed"}}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(ansi.Strip(m.bottom()), "todo") {
			t.Error("a finished list stayed")
		}
	})

	t.Run("TP-02 a saved conversation takes its list back, ids and all; /new drops it", func(t *testing.T) {
		m := todoModel(t, tools.TodoItem{Text: "step one", Status: "in_progress"}, tools.TodoItem{Text: "step two", Status: "pending"})
		m.session.Agent.History = chat
		record, saved := m.conversationRecord(m.session.Agent.History)
		if !saved || len(record.Todos) != 2 || record.Todos[0].ID != 1 || record.Todos[1].Text != "step two" {
			t.Fatalf("saved %+v, %v", record.Todos, saved)
		}
		m.todoStore().Restore(nil)

		resumed, _ := m.resume(resumedMsg{record: record})
		after := resumed.(model)
		list := after.todoStore().List("")
		if len(list) != 2 || list[0].ID != 1 || list[0].Status != "in_progress" || !strings.Contains(ansi.Strip(after.bottom()), "step one") {
			t.Errorf("resumed %+v", list)
		}

		cleared, _ := after.runCommand("/new")
		if kept := cleared.(model).todoStore().List(""); len(kept) != 0 {
			t.Errorf("/new kept %+v", kept)
		}
	})

	t.Run("TP-03 a long list counts the finished tasks and shows what is left", func(t *testing.T) {
		var items []tools.TodoItem
		for i := range 12 {
			status := "pending"
			if i < 5 {
				status = "completed"
			}
			items = append(items, tools.TodoItem{Text: fmt.Sprint("task ", i), Status: status})
		}
		m := todoModel(t, items...)

		panel := ansi.Strip(m.todoPanel())

		if !strings.Contains(panel, "✓ 5 done") || strings.Contains(panel, "task 0") || !strings.Contains(panel, "task 11") || strings.Count(panel, "\n") > shownTodos+2 {
			t.Errorf("panel:\n%s", panel)
		}
	})

	t.Run("TP-04 archived tasks are out of the panel, and out of its count", func(t *testing.T) {
		m := todoModel(t,
			tools.TodoItem{Text: "parse", Status: "completed"},
			tools.TodoItem{Text: "render", Status: "in_progress"},
			tools.TodoItem{Text: "an old idea", Status: "archived"})

		panel := ansi.Strip(m.todoPanel())
		if strings.Contains(panel, "old idea") || !strings.Contains(panel, "todo 1/2") {
			t.Errorf("panel:\n%s", panel)
		}
	})
}
