package tools

// Test Traceability Table
// | ID    | Category | Description                                                              | Priority |
// | FS-01 | Happy    | fs.list lists a folder's entries, each {name, is_dir, size}              | P0       |
// | FS-02 | Error    | fs.list and fs.stat on a missing path answer nil and the reason          | P0       |
// | FS-03 | Happy    | fs.glob lists the paths a pattern matches, sorted                        | P1       |
// | FS-04 | Happy    | fs.read gives a file's content, relative paths from the working directory | P0       |
// | FS-05 | Error    | fs.read refuses a file over 50 MB, a length over the cap and a folder   | P0       |
// | FS-06 | Happy    | A script reads a file and shows it; a failing read reaches the model     | P0       |
// | FS-07 | Happy    | fs.read takes a chunk: offset, length, and a short read at the end     | P0       |
// | FS-08 | Happy    | fs.watch delivers a write to the function it names                     | P0       |
// | FS-09 | Happy    | fs.watch on a folder tells the create of an entry                      | P0       |
// | FS-10 | Error    | fs.watch refuses a missing path and a function the script lacks        | P0       |
// | FS-11 | Happy    | updating a script watches afresh, and removing stops the watching      | P0       |

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/jg/mo/internal/llm"
	"github.com/jg/mo/internal/luabox"
)

// fsState opens a sandbox with the fs table, as a script's state has it.
func fsState(t *testing.T, workDir string) *lua.LState {
	t.Helper()
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	luabox.Sandbox(state)
	state.SetGlobal("fs", uiFS{workDir: workDir}.table(state))
	t.Cleanup(func() { state.Close() })
	return state
}

// fsCall runs an expression and converts its answers to plain Go values.
func fsCall(t *testing.T, state *lua.LState, expr string) []any {
	t.Helper()
	if err := state.DoString("return " + expr); err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	answers := make([]any, state.GetTop())
	for i := range answers {
		value, err := luabox.ToGo(state.Get(i + 1))
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		answers[i] = value
	}
	state.SetTop(0)
	return answers
}

// fsWatchUI creates an interface with a script in a folder, to watch.
func fsWatchUI(t *testing.T, dir, script string) (*UIs, *UI) {
	t.Helper()
	uis := NewUIs("", dir)
	uis.SetConversation("c1")
	tree := UINode{Type: UIPanel, Children: []UINode{{ID: "label", Type: UILabel, Text: "0"}}}
	id, err := uis.create("watch", script, tree)
	if err != nil {
		t.Fatalf("create: %s", err)
	}
	return uis, fsLive(uis, id)
}

// fsLive finds an interface as the manager keeps it, not a copy.
func fsLive(uis *UIs, id int) *UI {
	uis.mu.Lock()
	defer uis.mu.Unlock()
	return uis.uiOf(id, "c1")
}

// fsLabel reads a label's text under the lock, as the pump writes it.
func fsLabel(uis *UIs, ui *UI) string {
	uis.mu.Lock()
	defer uis.mu.Unlock()
	node, _ := findUINode(ui.Shown(), "label")
	return node.Text
}

// waitFS waits for what to come, the pump taking its time.
func waitFS(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ready() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func uiFSRegistry(t *testing.T) (*Registry, *UIs, string) {
	t.Helper()
	dir := t.TempDir()
	uis := NewUIs("", dir)
	uis.SetConversation("c1")
	return NewRegistry(Env{WorkDir: dir, UIs: uis}, Options{}), uis, dir
}

func TestUIFS(t *testing.T) {
	t.Run("FS-01 fs.list lists a folder's entries, each {name, is_dir, size}", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "one.txt"), []byte("hi"), 0o644)
		os.Mkdir(filepath.Join(dir, "sub"), 0o755)
		state := fsState(t, dir)

		answers := fsCall(t, state, `fs.list(".")`)
		entries, ok := answers[0].([]any)
		if !ok || len(entries) != 2 {
			t.Fatalf("fs.list = %+v", answers)
		}
		file, sub := entries[0].(map[string]any), entries[1].(map[string]any)
		if file["name"] != "one.txt" || file["is_dir"] != false || file["size"] != int64(2) {
			t.Errorf("first entry = %+v", file)
		}
		if sub["name"] != "sub" || sub["is_dir"] != true {
			t.Errorf("second entry = %+v", sub)
		}
	})

	t.Run("FS-02 fs.list and fs.stat on a missing path answer nil and the reason", func(t *testing.T) {
		state := fsState(t, t.TempDir())
		for _, expr := range []string{`fs.list("gone")`, `fs.stat("gone")`} {
			answers := fsCall(t, state, expr)
			if len(answers) != 2 || answers[0] != nil || !strings.Contains(answers[1].(string), "no such file") {
				t.Errorf("%s = %+v", expr, answers)
			}
		}
	})

	t.Run("FS-03 fs.glob lists the paths a pattern matches, sorted", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"b.txt", "a.txt", "c.go"} {
			os.WriteFile(filepath.Join(dir, name), nil, 0o644)
		}
		state := fsState(t, dir)

		answers := fsCall(t, state, `fs.glob("*.txt")`)
		if !reflect.DeepEqual(answers[0], []any{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")}) {
			t.Errorf("fs.glob = %+v", answers)
		}
	})

	t.Run("FS-04 fs.read gives a file's content, relative paths from the working directory", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "note.txt"), []byte("hola"), 0o644)
		state := fsState(t, dir)

		answers := fsCall(t, state, `fs.read("note.txt")`)
		if len(answers) != 1 || answers[0] != "hola" {
			t.Errorf("fs.read = %+v", answers)
		}
	})

	t.Run("FS-05 fs.read refuses a file over 50 MB, a length over the cap and a folder", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "big.txt"), make([]byte, uiFSReadMax+1), 0o644)
		os.Mkdir(filepath.Join(dir, "sub"), 0o755)
		state := fsState(t, dir)

		for expr, want := range map[string]string{
			`fs.read("big.txt")`:              "over 50 MB",
			`fs.read("big.txt", 0, 52428801)`: "length is between 1",
			`fs.read("sub")`:                  "is a directory",
		} {
			answers := fsCall(t, state, expr)
			if len(answers) != 2 || answers[0] != nil || !strings.Contains(answers[1].(string), want) {
				t.Errorf("%s = %+v, want the reason to say %q", expr, answers, want)
			}
		}
	})

	t.Run("FS-06 a script reads a file and shows it; a failing read reaches the model", func(t *testing.T) {
		registry, uis, dir := uiFSRegistry(t)
		os.WriteFile(filepath.Join(dir, "note.txt"), []byte("hola"), 0o644)
		tree := map[string]any{"type": "panel", "children": []any{
			map[string]any{"type": "label", "id": "body"},
			map[string]any{"type": "button", "id": "go", "on_click": "show"},
		}}
		script := `
function show(e)
  local ok, why = fs.read("note.txt")
  if ok then ui.set("body", {text = ok}) else ui.notify(why) end
end`
		created, isError := registry.Run(context.Background(), llm.ToolCall{Name: "ui", Args: args(t, map[string]any{
			"action": "create", "title": "Note", "tree": tree, "script": script,
		})})
		if isError {
			t.Fatalf("create: %s", created)
		}
		uis.Fire(1, "go", "click")
		ui, _ := uis.Get(1)
		body, _ := findUINode(ui.Shown(), "body")
		if body.Text != "hola" {
			t.Errorf("label text = %q", body.Text)
		}

		os.Remove(filepath.Join(dir, "note.txt"))
		updated, isError := registry.Run(context.Background(), llm.ToolCall{Name: "ui", Args: args(t, map[string]any{
			"action": "update", "id": 1, "script": `local ok, why = fs.read("note.txt") if not ok then error(why) end`,
		})})
		if !isError || !strings.Contains(updated, "no such file") {
			t.Errorf("update with a failing read: isError = %v output = %q", isError, updated)
		}
	})

	t.Run("FS-07 fs.read takes a chunk: offset, length, and a short read at the end", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "digits.txt"), []byte("0123456789"), 0o644)
		state := fsState(t, dir)

		for expr, want := range map[string]string{
			`fs.read("digits.txt")`:        "0123456789",
			`fs.read("digits.txt", 2, 3)`:  "234",
			`fs.read("digits.txt", 8, 10)`: "89",
			`fs.read("digits.txt", 20, 3)`: "",
		} {
			answers := fsCall(t, state, expr)
			if len(answers) != 1 || answers[0] != want {
				t.Errorf("%s = %+v, want %q", expr, answers, want)
			}
		}
		answers := fsCall(t, state, `fs.read("digits.txt", -1, 3)`)
		if len(answers) != 2 || !strings.Contains(answers[1].(string), "negative") {
			t.Errorf("negative offset = %+v", answers)
		}
	})

	t.Run("FS-08 fs.watch delivers a write to the function it names", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "log.txt"), []byte("a"), 0o644)
		uis, ui := fsWatchUI(t, dir, `fs.watch("log.txt", "onchange")
function onchange(e)
	ui.set("label", {text = e.op})
end`)
		os.WriteFile(filepath.Join(dir, "log.txt"), []byte("ab"), 0o644)
		waitFS(t, "the write", func() bool { return fsLabel(uis, ui) == "write" })
	})

	t.Run("FS-09 fs.watch on a folder tells the create of an entry", func(t *testing.T) {
		dir := t.TempDir()
		uis, ui := fsWatchUI(t, dir, `local seen = {}
fs.watch(".", "onchange")
function onchange(e)
	table.insert(seen, e.op)
	ui.set("label", {text = table.concat(seen, ",")})
end`)
		os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o644)
		waitFS(t, "the create", func() bool { return strings.Contains(fsLabel(uis, ui), "create") })
	})

	t.Run("FS-10 fs.watch refuses a missing path and a function the script lacks", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "log.txt"), []byte("a"), 0o644)
		uis := NewUIs("", dir)
		uis.SetConversation("c1")
		tree := UINode{Type: UIPanel, Children: []UINode{{ID: "label", Type: UILabel}}}
		for script, want := range map[string]string{
			`function f() end local ok, why = fs.watch("missing.txt", "f") if not ok then error(why) end`: "no such file",
			`fs.watch("log.txt", "nope")`: "defines no function",
		} {
			if _, err := uis.create("watch", script, tree); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("create with %q: err = %v, want %q", script, err, want)
			}
		}
	})

	t.Run("FS-11 updating a script watches afresh, and removing stops it", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "log.txt"), []byte("a"), 0o644)
		old := `fs.watch("log.txt", "onchange")
function onchange(e)
	ui.set("label", {text = "old"})
end`
		fresh := `fs.watch("log.txt", "onchange")
function onchange(e)
	ui.set("label", {text = "new"})
end`
		uis, ui := fsWatchUI(t, dir, old)
		if err := uis.update(ui.ID, "", nil, &fresh); err != nil {
			t.Fatalf("update: %s", err)
		}
		os.WriteFile(filepath.Join(dir, "log.txt"), []byte("ab"), 0o644)
		waitFS(t, "the new function", func() bool { return fsLabel(uis, ui) == "new" })
		if err := uis.Remove(ui.ID); err != nil {
			t.Fatalf("remove: %s", err)
		}
		if len(uis.fsWatches) != 0 {
			t.Errorf("fsWatches after remove = %+v", uis.fsWatches)
		}
	})
}
