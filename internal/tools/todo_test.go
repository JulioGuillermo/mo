package tools

// Test Traceability Table
// | ID    | Category | Description                                                                       | Priority |
// | TD-01 | Happy    | set writes the list; the answer shows every item with its id and how much is done | P0       |
// | TD-02 | Happy    | add appends, update and remove act on single items by id, ids stay stable         | P0       |
// | TD-03 | Edge     | Common other names for a status are taken; unknown ones are refused               | P1       |
// | TD-04 | Happy    | list shows the list; status filters to one state, archived only when asked for    | P0       |
// | TD-05 | Edge     | An id the list does not know is refused, naming the ids it has                    | P1       |
// | TD-06 | Happy    | order: set takes the place given, a middle value inserts, add left out goes last  | P0       |
// | TD-07 | Edge     | An empty set clears the list; add, update or remove without items is refused      | P1       |
// | TD-08 | Happy    | archived is a soft delete: out of the answers, back with update, gone with remove | P0       |
// | TD-09 | Happy    | help explains each action, and one topic whole                                    | P2       |
// | TD-10 | Happy    | The summary is the progress of a whole list, the action for the rest              | P2       |
// | TD-11 | Happy    | A list put back keeps its items and ids; the next id goes past them               | P1       |
// | TD-12 | Edge     | Without a list in the environment there is no todo tool                           | P1       |
// | TD-13 | Happy    | Note is the list as the model reads it, and nothing when there is none to do      | P1       |

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jg/mo/internal/llm"
)

func todoRegistry(t *testing.T) *Registry {
	t.Helper()
	return NewRegistry(Env{WorkDir: t.TempDir(), Todos: NewTodos()}, Options{MaxOutput: 1000})
}

func todoRun(t *testing.T, registry *Registry, args string) (string, bool) {
	t.Helper()
	return registry.Run(context.Background(), llm.ToolCall{Name: "todo", Args: json.RawMessage(args)})
}

func TestTodo(t *testing.T) {
	t.Run("TD-01 set writes the list; the answer shows every item with its id and how much is done", func(t *testing.T) {
		registry := todoRegistry(t)
		output, isError := todoRun(t, registry, `{"action":"set","todos":[
			{"text":"read the code","status":"completed"},
			{"text":"write the tool","status":"in_progress"},
			{"text":"test it","status":"pending"}]}`)

		want := "#1 [x] read the code\n#2 [>] write the tool\n#3 [ ] test it\n1 of 3 done"
		if isError || output != want {
			t.Errorf("output = %q, isError = %v", output, isError)
		}
	})

	t.Run("TD-02 add appends, update and remove act on single items by id, ids stay stable", func(t *testing.T) {
		registry := todoRegistry(t)
		todoRun(t, registry, `{"action":"set","todos":[{"text":"one","status":"pending"},{"text":"two","status":"pending"}]}`)

		updated, _ := todoRun(t, registry, `{"action":"update","todos":[{"id":2,"status":"completed"}]}`)
		if !strings.Contains(updated, "#1 [ ] one") || !strings.Contains(updated, "#2 [x] two") || !strings.Contains(updated, "1 of 2 done") {
			t.Errorf("update = %q", updated)
		}

		added, _ := todoRun(t, registry, `{"action":"add","todos":[{"text":"three"}]}`)
		if !strings.Contains(added, "#3 [ ] three") || !strings.Contains(added, "1 of 3 done") {
			t.Errorf("add = %q", added)
		}

		removed, _ := todoRun(t, registry, `{"action":"remove","todos":[{"id":1}]}`)
		if strings.Contains(removed, "#1") || !strings.Contains(removed, "#2") || !strings.Contains(removed, "#3") {
			t.Errorf("remove = %q", removed)
		}
	})

	t.Run("TD-03 common other names for a status are taken; unknown ones are refused", func(t *testing.T) {
		registry := todoRegistry(t)
		shown, err := todoRun(t, registry, `{"todos":[{"text":"a","status":"done"},{"text":"b","status":"doing"}]}`)
		refused, unknown := todoRun(t, registry, `{"todos":[{"text":"a","status":"maybe"}]}`)
		blank, empty := todoRun(t, registry, `{"todos":[{"text":" ","status":"pending"}]}`)

		if err || !strings.Contains(shown, "#1 [x] a") || !strings.Contains(shown, "#2 [>] b") {
			t.Errorf("shown = %q err = %v", shown, err)
		}
		if !unknown || !strings.Contains(refused, "use pending, in_progress, completed or archived") {
			t.Errorf("refused = %q", refused)
		}
		if !empty || !strings.Contains(blank, "todo 1 has no text") {
			t.Errorf("blank = %q", blank)
		}
	})

	t.Run("TD-04 list shows the list; status filters to one state, archived only when asked for", func(t *testing.T) {
		registry := todoRegistry(t)
		todoRun(t, registry, `{"action":"set","todos":[
			{"text":"done one","status":"completed"},
			{"text":"waiting","status":"pending"},
			{"text":"kept away","status":"archived"}]}`)

		all, _ := todoRun(t, registry, `{"action":"list"}`)
		if !strings.Contains(all, "#2 [ ] waiting") || strings.Contains(all, "kept away") || !strings.Contains(all, "(1 more not shown)") {
			t.Errorf("list = %q", all)
		}

		archived, _ := todoRun(t, registry, `{"action":"list","status":"archived"}`)
		if !strings.Contains(archived, "#3 [~] kept away") || strings.Contains(archived, "waiting") {
			t.Errorf("list archived = %q", archived)
		}

		pending, _ := todoRun(t, registry, `{"action":"list","status":"pending"}`)
		if !strings.Contains(pending, "#2 [ ] waiting") || strings.Contains(pending, "done one") || strings.Contains(pending, "kept away") {
			t.Errorf("list pending = %q", pending)
		}
	})

	t.Run("TD-05 an id the list does not know is refused, naming the ids it has", func(t *testing.T) {
		registry := todoRegistry(t)
		todoRun(t, registry, `{"action":"set","todos":[{"text":"one"},{"text":"two"}]}`)

		_, isError := todoRun(t, registry, `{"action":"update","todos":[{"id":9,"status":"completed"}]}`)
		output, _ := todoRun(t, registry, `{"action":"remove","todos":[{"id":9}]}`)
		if !isError {
			t.Errorf("update of an unknown id was not refused: %q", output)
		}
		if !strings.Contains(output, "todo 9: no such id; the list has 1, 2") {
			t.Errorf("remove = %q", output)
		}

		_, missing := todoRun(t, registry, `{"action":"update","todos":[{"status":"completed"}]}`)
		if !missing {
			t.Errorf("update without an id was not refused")
		}
		todoRun(t, registry, `{"action":"remove","todos":[{"id":1},{"id":2}]}`)
		empty, _ := todoRun(t, registry, `{"action":"remove","todos":[{"id":1}]}`)
		if !strings.Contains(empty, "the list is empty") {
			t.Errorf("remove on the empty list = %q", empty)
		}
	})

	t.Run("TD-06 order: set takes the place given, a middle value inserts, add left out goes last", func(t *testing.T) {
		list := todoRegistry(t)
		todoRun(t, list, `{"action":"set","todos":[{"text":"a"},{"text":"b"},{"text":"c"}]}`)

		moved, _ := todoRun(t, list, `{"action":"update","todos":[{"id":3,"order":0.5}]}`)
		if order := itemOrder(moved); order != "1 3 2" {
			t.Errorf("moved = %q", moved)
		}

		appended, _ := todoRun(t, list, `{"action":"add","todos":[{"text":"d"}]}`)
		if order := itemOrder(appended); order != "1 3 2 4" {
			t.Errorf("appended = %q", appended)
		}

		renumbered, _ := todoRun(t, list, `{"action":"renumber"}`)
		if order := itemOrder(renumbered); order != "1 3 2 4" {
			t.Errorf("renumbered = %q", renumbered)
		}
		orders := ordersOf(list)
		if len(orders) != 4 || orders[0] != 0 || orders[3] != 3 {
			t.Errorf("orders after renumber = %v", orders)
		}
	})

	t.Run("TD-07 an empty set clears the list; add, update or remove without items is refused", func(t *testing.T) {
		registry := todoRegistry(t)
		todoRun(t, registry, `{"action":"set","todos":[{"text":"one"}]}`)

		cleared, _ := todoRun(t, registry, `{"action":"set","todos":[]}`)
		if cleared != "the list is empty" {
			t.Errorf("cleared = %q", cleared)
		}
		for action := range map[string]string{"add": "add: no items", "update": "update: no items", "remove": "remove: no items"} {
			output, isError := todoRun(t, registry, `{"action":"`+action+`"}`)
			if !isError || !strings.Contains(output, action+": no items") {
				t.Errorf("%s without items = %q", action, output)
			}
		}
	})

	t.Run("TD-08 archived is a soft delete: out of the answers, back with update, gone with remove", func(t *testing.T) {
		list := todoRegistry(t)
		todoRun(t, list, `{"action":"set","todos":[{"text":"first"},{"text":"second"}]}`)

		archived, _ := todoRun(t, list, `{"action":"update","todos":[{"id":1,"status":"archived"}]}`)
		if strings.Contains(archived, "first") || !strings.Contains(archived, "(1 more not shown)") {
			t.Errorf("archived = %q", archived)
		}

		restored, _ := todoRun(t, list, `{"action":"update","todos":[{"id":1,"status":"pending"}]}`)
		if !strings.Contains(restored, "#1 [ ] first") {
			t.Errorf("restored = %q", restored)
		}

		todoRun(t, list, `{"action":"update","todos":[{"id":1,"status":"archived"},{"id":2,"status":"archived"}]}`)
		kept, _ := todoRun(t, list, `{"action":"list"}`)
		if kept != "the list is empty; 2 archived hidden" {
			t.Errorf("kept = %q", kept)
		}

		gone, _ := todoRun(t, list, `{"action":"remove","todos":[{"id":1},{"id":2}]}`)
		if gone != "the list is empty" {
			t.Errorf("gone = %q", gone)
		}
	})

	t.Run("TD-09 help explains each action, and one topic whole", func(t *testing.T) {
		registry := todoRegistry(t)
		all, isError := todoRun(t, registry, `{"action":"help"}`)
		if isError || !strings.Contains(all, "set:") || !strings.Contains(all, "renumber:") || !strings.Contains(all, "archived:") {
			t.Errorf("help = %q", all)
		}

		topic, _ := todoRun(t, registry, `{"action":"help","topic":"order"}`)
		if topic == "" || strings.Contains(topic, "set:") {
			t.Errorf("topic = %q", topic)
		}

		unknown, isError := todoRun(t, registry, `{"action":"help","topic":"nope"}`)
		if !isError || !strings.Contains(unknown, `no help on "nope"`) {
			t.Errorf("unknown topic = %q", unknown)
		}
	})

	t.Run("TD-10 the summary is the progress of a whole list, the action for the rest", func(t *testing.T) {
		registry := todoRegistry(t)
		summary := func(args string) string {
			return registry.Summary(llm.ToolCall{Name: "todo", Args: json.RawMessage(args)})
		}
		if got := summary(`{"action":"set","todos":[{"text":"a","status":"completed"},{"text":"b","status":"in_progress"}]}`); got != "1/2 · b" {
			t.Errorf("set summary = %q", got)
		}
		for args, want := range map[string]string{
			`{"action":"add","todos":[{"text":"a"},{"text":"b"}]}`: "add 2",
			`{"action":"update","todos":[{"id":2}]}`:               "update #2",
			`{"action":"remove","todos":[{"id":1}]}`:               "remove #1",
			`{"action":"list","status":"archived"}`:                "list archived",
			`{"action":"renumber"}`:                                "renumber",
			`{"action":"help"}`:                                    "help",
		} {
			if got := summary(args); got != want {
				t.Errorf("summary of %s = %q, want %q", args, got, want)
			}
		}
		if !strings.Contains(summary(`{"todos":1}`), "invalid") {
			t.Errorf("garbage summary = %q", summary(`{"todos":1}`))
		}
	})

	t.Run("TD-11 a list put back keeps its items and ids; the next id goes past them", func(t *testing.T) {
		saved := NewTodos()
		if _, err := saved.Set([]TodoItem{{Text: "one"}, {Text: "two"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := saved.Update([]TodoItem{{ID: 2, Status: TodoArchived}}); err != nil {
			t.Fatal(err)
		}
		kept := saved.All()

		fresh := NewTodos()
		fresh.Restore(kept)
		if len(fresh.List("")) != 1 || fresh.List("")[0].ID != 1 || fresh.Total() != 2 {
			t.Errorf("put back %+v", fresh.All())
		}
		added, err := fresh.Add([]TodoItem{{Text: "three"}})
		if err != nil || added[2].ID != 3 {
			t.Errorf("added %+v err = %v", added, err)
		}
	})

	t.Run("TD-12 without a list in the environment there is no todo tool", func(t *testing.T) {
		bare := NewRegistry(Env{WorkDir: t.TempDir()}, Options{})
		output, isError := todoRun(t, bare, `{"action":"list"}`)
		if !isError || !strings.Contains(output, `unknown tool "todo"`) {
			t.Errorf("bare = %q", output)
		}
	})

	t.Run("TD-13 note is the list as the model reads it, and nothing when there is none to do", func(t *testing.T) {
		store := NewTodos()
		if _, err := store.Set([]TodoItem{{Text: "done one", Status: TodoCompleted}, {Text: "waiting"}, {Text: "kept away", Status: TodoArchived}}); err != nil {
			t.Fatal(err)
		}
		note := store.Note()
		if !strings.Contains(note, "#2 [ ] waiting") || strings.Contains(note, "kept away") || !strings.Contains(note, "1 of 2 done") {
			t.Errorf("note = %q", note)
		}

		for name, list := range map[string]*Todos{"empty": NewTodos(), "all done": func() *Todos {
			done := NewTodos()
			if _, err := done.Set([]TodoItem{{Text: "done one", Status: TodoCompleted}}); err != nil {
				t.Fatal(err)
			}
			return done
		}()} {
			if text := list.Note(); text != "" {
				t.Errorf("%s note = %q", name, text)
			}
		}
		if text := (*Todos)(nil).Note(); text != "" {
			t.Errorf("no list note = %q", text)
		}
	})
}

// itemOrder is the order the ids stand in an answer, for the tests of the
// order of the list.
func itemOrder(output string) string {
	var ids []string
	for line := range strings.SplitSeq(output, "\n") {
		if id, ok := strings.CutPrefix(line, "#"); ok {
			ids = append(ids, strings.SplitN(id, " ", 2)[0])
		}
	}
	return strings.Join(ids, " ")
}

// ordersOf is the order of every item of the list, in the order they stand.
func ordersOf(registry *Registry) []float64 {
	todos := registry.env.Todos.List("")
	orders := make([]float64, 0, len(todos))
	for _, todo := range todos {
		orders = append(orders, todo.Order)
	}
	return orders
}
