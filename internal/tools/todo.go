package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/jg/mo/internal/sessions"
)

// Todo statuses, as models know them from other agents, and archived: a
// soft delete, out of the list and the user's view until it is asked for.
const (
	TodoPending    = "pending"
	TodoInProgress = "in_progress"
	TodoCompleted  = "completed"
	TodoArchived   = "archived"
)

const todoToolName = "todo"

// Todo is one task of the model's list: an id the other actions refer to,
// its text, its status, and where it sits, by its order. It is the type a
// conversation is saved with, so a record holds a list without importing
// tools.
type Todo = sessions.Todo

// TodoItem is one item as a call writes it: the id says which item an
// update or a remove acts on; add and set leave it out, the list gives
// ids. An order left out is the place given in set, and joins at the
// end in add.
type TodoItem struct {
	ID     int      `json:"id"`
	Text   string   `json:"text"`
	Status string   `json:"status"`
	Order  *float64 `json:"order"`
}

// todoStatus is a status as a call writes it: the common other names are
// taken, one left out is pending, an unknown one is refused.
func todoStatus(status string) (string, error) {
	switch status {
	case "", TodoPending:
		return TodoPending, nil
	case TodoInProgress, TodoCompleted, TodoArchived:
		return status, nil
	case "done", "complete":
		return TodoCompleted, nil
	case "active", "doing", "in progress":
		return TodoInProgress, nil
	default:
		return "", fmt.Errorf("status %q: use pending, in_progress, completed or archived", status)
	}
}

// checkItems makes the items of a call whole, each in turn: its text
// trimmed and not empty, its status known, its order the one given or,
// when left out, the one def gives for its place.
func checkItems(items []TodoItem, def func(i int) float64) ([]Todo, error) {
	checked := make([]Todo, 0, len(items))
	for i, item := range items {
		text := strings.TrimSpace(item.Text)
		if text == "" {
			return nil, fmt.Errorf("todo %d has no text", i+1)
		}
		status, err := todoStatus(item.Status)
		if err != nil {
			return nil, fmt.Errorf("todo %d: %w", i+1, err)
		}
		order := def(i)
		if item.Order != nil {
			order = *item.Order
		}
		checked = append(checked, Todo{Text: text, Status: status, Order: order})
	}
	return checked, nil
}

// place is the order an item left out takes in a whole-list call: its
// place in the list given, the first one 0.
func place(i int) float64 { return float64(i) }

// Todos is the task list of one conversation: the list in force, which
// every action works on and every answer shows the rest of. Ids are given
// as items join, and never reused. A nil *Todos is no list: it reads as an
// empty one, as a conversation without one reads.
type Todos struct {
	mu    sync.Mutex
	items []Todo
	next  int
}

// NewTodos makes an empty list.
func NewTodos() *Todos { return &Todos{next: 1} }

// Restore puts back the list of a conversation resumed, none for a new one.
// The items keep their ids, and the next id goes past the highest of them,
// so no id is given twice.
func (s *Todos) Restore(items []Todo) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = slices.Clone(items)
	s.next = 1
	for _, todo := range s.items {
		s.next = max(s.next, todo.ID+1)
	}
}

// Set replaces the whole list, an empty one clearing it; every item takes
// a new id, so the ids of the list before go with it. An order left out
// is the item's place in the list given.
func (s *Todos) Set(items []TodoItem) ([]Todo, error) {
	checked, err := checkItems(items, place)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = byOrder(checked)
	for i := range s.items {
		s.items[i].ID = s.next
		s.next++
	}
	return slices.Clone(s.items), nil
}

// Add appends items to the list, each taking a new id; one without an
// order joins at the end, past every order the list has.
func (s *Todos) Add(items []TodoItem) ([]Todo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	end := s.endOrderLocked()
	checked, err := checkItems(items, func(int) float64 { return end })
	if err != nil {
		return nil, err
	}
	for i := range checked {
		checked[i].ID = s.next
		s.next++
		s.items = append(s.items, checked[i])
	}
	return slices.Clone(s.sortedLocked()), nil
}

// endOrderLocked is where an item added without an order joins: past the
// order of every item the list has, so it goes at the end. The caller
// holds the lock.
func (s *Todos) endOrderLocked() float64 {
	if len(s.items) == 0 {
		return 0
	}
	end := s.items[0].Order
	for _, todo := range s.items[1:] {
		end = max(end, todo.Order)
	}
	return end + 1
}

// Update changes what the items an id names say: the text and the status
// given, the order when an item carries one. An id the list does not know
// is refused, and nothing changes when one is.
func (s *Todos) Update(items []TodoItem) ([]Todo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range items {
		if err := s.checkPatch(item); err != nil {
			return nil, err
		}
	}
	for _, item := range items {
		s.writePatch(item)
	}
	return slices.Clone(s.sortedLocked()), nil
}

// checkPatch refuses an update the list will not take: no id, an id it
// does not know, or a status it does not know.
func (s *Todos) checkPatch(item TodoItem) error {
	if item.ID == 0 {
		return errors.New("update: every item needs an id")
	}
	if !s.has(item.ID) {
		return s.noTodo(item.ID)
	}
	if item.Status == "" {
		return nil
	}
	if _, err := todoStatus(item.Status); err != nil {
		return fmt.Errorf("todo %d: %w", item.ID, err)
	}
	return nil
}

// writePatch writes a checked update onto the item it names: the text and
// the status given, the order when it carries one.
func (s *Todos) writePatch(item TodoItem) {
	i := s.indexOf(item.ID)
	if i < 0 {
		return
	}
	if text := strings.TrimSpace(item.Text); text != "" {
		s.items[i].Text = text
	}
	if item.Status != "" {
		s.items[i].Status, _ = todoStatus(item.Status)
	}
	if item.Order != nil {
		s.items[i].Order = *item.Order
	}
}

// Remove takes the items an id names out of the list, archived ones too.
func (s *Todos) Remove(ids []int) ([]Todo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if id == 0 {
			return nil, errors.New("remove: every item needs an id")
		}
		if !s.has(id) {
			return nil, s.noTodo(id)
		}
	}
	s.items = slices.DeleteFunc(s.items, func(todo Todo) bool { return slices.Contains(ids, todo.ID) })
	return slices.Clone(s.sortedLocked()), nil
}

// Renumber writes the order of the list as whole numbers, 0, 1, 2…, where
// it stands; the ids are kept.
func (s *Todos) Renumber() []Todo {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = s.sortedLocked()
	for i := range s.items {
		s.items[i].Order = float64(i)
	}
	return slices.Clone(s.items)
}

// List is the list in order: all of it but the archived, or only the items
// of one status when one is named.
func (s *Todos) List(status string) []Todo {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items := s.sortedLocked()
	if status == "" {
		return slices.DeleteFunc(items, func(todo Todo) bool { return todo.Status == TodoArchived })
	}
	return slices.DeleteFunc(items, func(todo Todo) bool { return todo.Status != status })
}

// All is the whole list, the archived included, in order: what a resumed
// conversation takes back.
func (s *Todos) All() []Todo {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedLocked()
}

// Note is the list as the model reads it, for the conversation to carry it
// along when the history alone may lose it: what the model sees, the
// archived out, with how much is done. It is empty when there is nothing
// left to do, as a list with nothing to say carries no tokens.
func (s *Todos) Note() string {
	shown := s.List("")
	done, _ := TodoProgress(shown)
	if len(shown) == 0 || done == len(shown) {
		return ""
	}
	return renderTodos(shown, s.Total()-len(shown))
}

// Total is how many items the list holds, the archived included.
func (s *Todos) Total() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

// has tells whether the list holds an id; the caller holds the lock.
func (s *Todos) has(id int) bool {
	return s.indexOf(id) >= 0
}

// indexOf is the place of an id in the list, or -1 when it is not there;
// the caller holds the lock.
func (s *Todos) indexOf(id int) int {
	return slices.IndexFunc(s.items, func(todo Todo) bool { return todo.ID == id })
}

// noTodo refuses an id the list does not know, naming the ids it has.
func (s *Todos) noTodo(id int) error {
	ids := make([]string, 0, len(s.items))
	for _, todo := range s.sortedLocked() {
		ids = append(ids, strconv.Itoa(todo.ID))
	}
	if len(ids) == 0 {
		return fmt.Errorf("todo %d: the list is empty", id)
	}
	return fmt.Errorf("todo %d: no such id; the list has %s", id, strings.Join(ids, ", "))
}

// sortedLocked is the list in order, equals by id; the caller holds the lock.
func (s *Todos) sortedLocked() []Todo {
	items := slices.Clone(s.items)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Order != items[j].Order {
			return items[i].Order < items[j].Order
		}
		return items[i].ID < items[j].ID
	})
	return items
}

// byOrder sorts items by their order, equals keeping the order given.
func byOrder(items []Todo) []Todo {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Order < items[j].Order })
	return items
}

// TodoProgress counts the completed tasks and names the one in progress.
func TodoProgress(todos []Todo) (done int, current string) {
	for _, todo := range todos {
		switch todo.Status {
		case TodoCompleted:
			done++
		case TodoInProgress:
			if current == "" {
				current = todo.Text
			}
		}
	}
	return done, current
}

var todoHelp = []helpTopic{
	{name: "set", text: "replace the whole list; every item takes a new id; an empty list clears it"},
	{name: "add", text: "append items: text, status left out is pending, an order left out goes at the end"},
	{name: "update", text: "change the text, the status or the order of the items an id names"},
	{name: "remove", text: "take the items an id names out of the list, archived ones too"},
	{name: "list", text: "show the list; status filters to one state, archived included"},
	{name: "renumber", text: "write order as 0, 1, 2… where the list stands; the ids are kept"},
	{name: "order", text: "the list sorts by it; a middle value inserts between; left out, set takes the place given and add goes at the end"},
	{name: "archived", text: "a soft delete: out of the list and the user's view, shown when asked for, back with update"},
}

func todoTool() Tool {
	return Tool{
		Name:        todoToolName,
		Description: "Your task list for work of several steps. set writes the whole list; add, update, remove, list and renumber act on items by id. " + `{"action":"help"} explains each action.`,
		Schema: json.RawMessage(`{"type":"object","properties":{
"action":{"type":"string","enum":["list","add","update","remove","set","renumber","help"]},
"todos":{"type":"array","items":{"type":"object","properties":{"id":{"type":"integer"},"text":{"type":"string"},"status":{"type":"string","enum":["pending","in_progress","completed","archived"]},"order":{"type":"number"}}}},
"status":{"type":"string","enum":["pending","in_progress","completed","archived"]},"topic":{"type":"string"}},"required":["action"]}`),
		Run:     runTodo,
		Summary: todoSummary,
	}
}

func runTodo(_ context.Context, env Env, raw json.RawMessage) (string, error) {
	if env.Todos == nil {
		return "", errors.New("todo is not available here")
	}
	var args struct {
		Action string     `json:"action"`
		Todos  []TodoItem `json:"todos"`
		Status string     `json:"status"`
		Topic  string     `json:"topic"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return "", err
	}
	// A call that names no action but carries a list means set: the way the
	// list was written before the actions existed.
	if args.Action == "" && len(args.Todos) > 0 {
		args.Action = "set"
	}
	switch args.Action {
	case "help":
		return help(todoHelp, args.Topic)
	case "list":
		status := ""
		if args.Status != "" {
			found, err := todoStatus(args.Status)
			if err != nil {
				return "", err
			}
			status = found
		}
		shown := env.Todos.List(status)
		return renderTodos(shown, env.Todos.Total()-len(shown)), nil
	case "set":
		items, err := env.Todos.Set(args.Todos)
		if err != nil {
			return "", err
		}
		return echoTodos(items), nil
	case "add":
		if len(args.Todos) == 0 {
			return "", errors.New("add: no items")
		}
		items, err := env.Todos.Add(args.Todos)
		if err != nil {
			return "", err
		}
		return echoTodos(items), nil
	case "update":
		if len(args.Todos) == 0 {
			return "", errors.New("update: no items")
		}
		items, err := env.Todos.Update(args.Todos)
		if err != nil {
			return "", err
		}
		return echoTodos(items), nil
	case "remove":
		if len(args.Todos) == 0 {
			return "", errors.New("remove: no items")
		}
		ids := make([]int, 0, len(args.Todos))
		for _, item := range args.Todos {
			ids = append(ids, item.ID)
		}
		items, err := env.Todos.Remove(ids)
		if err != nil {
			return "", err
		}
		return echoTodos(items), nil
	case "renumber":
		return echoTodos(env.Todos.Renumber()), nil
	default:
		return "", fmt.Errorf("action %q: use list, add, update, remove, set, renumber or help", args.Action)
	}
}

// echoTodos is what an action answers with: the list as the model sees it,
// the archived kept out and counted.
func echoTodos(items []Todo) string {
	shown := slices.DeleteFunc(slices.Clone(items), func(todo Todo) bool { return todo.Status == TodoArchived })
	return renderTodos(shown, len(items)-len(shown))
}

// renderTodos shows items as the model reads them: each with its id and
// its mark, and how much is done under them. Hidden is what the view
// leaves out, said so the model knows there is more.
func renderTodos(items []Todo, hidden int) string {
	if len(items) == 0 {
		if hidden > 0 {
			return fmt.Sprintf("the list is empty; %d archived hidden", hidden)
		}
		return "the list is empty"
	}
	var out strings.Builder
	done := 0
	for _, todo := range items {
		mark := map[string]string{TodoPending: "[ ] ", TodoInProgress: "[>] ", TodoCompleted: "[x] ", TodoArchived: "[~] "}[todo.Status]
		fmt.Fprintf(&out, "#%d %s%s\n", todo.ID, mark, todo.Text)
		if todo.Status == TodoCompleted {
			done++
		}
	}
	if hidden > 0 {
		fmt.Fprintf(&out, "(%d more not shown)\n", hidden)
	}
	if done == len(items) {
		out.WriteString("all done")
	} else {
		fmt.Fprintf(&out, "%d of %d done", done, len(items))
	}
	return out.String()
}

// todoSummary is the line a todo call shows in the user's view: what it
// does, or the progress of a whole list.
func todoSummary(raw json.RawMessage) string {
	var args struct {
		Action string     `json:"action"`
		Todos  []TodoItem `json:"todos"`
		Status string     `json:"status"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return err.Error()
	}
	if args.Action == "" && len(args.Todos) > 0 {
		args.Action = "set"
	}
	switch args.Action {
	case "set":
		done, current := 0, ""
		for _, item := range args.Todos {
			status, err := todoStatus(item.Status)
			if err != nil {
				return err.Error()
			}
			if status == TodoCompleted {
				done++
			}
			if status == TodoInProgress && current == "" {
				current = strings.TrimSpace(item.Text)
			}
		}
		summary := fmt.Sprintf("%d/%d", done, len(args.Todos))
		if current != "" {
			summary += " · " + current
		}
		return summary
	case "add":
		return fmt.Sprintf("add %d", len(args.Todos))
	case "update":
		return "update " + todoIDs(args.Todos)
	case "remove":
		return "remove " + todoIDs(args.Todos)
	case "list":
		if args.Status != "" {
			return "list " + args.Status
		}
		return "list"
	case "renumber":
		return "renumber"
	case "help":
		return "help"
	default:
		return fmt.Sprintf("action %q: use list, add, update, remove, set, renumber or help", args.Action)
	}
}

// todoIDs names the ids of the items of a call, for its line in the view.
func todoIDs(items []TodoItem) string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, "#"+strconv.Itoa(item.ID))
	}
	return strings.Join(ids, " ")
}
