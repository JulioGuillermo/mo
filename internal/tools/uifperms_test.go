package tools

// Test Traceability Table
// | ID       | Category | Description                                                          | Priority |
// | PERM-01 | Happy    | A writing ask waits, FsPending shows it, the answer is kept on disk   | P0       |
// | PERM-02 | Happy    | A denial is remembered: the next ask for the path is refused at once  | P0       |
// | PERM-03 | Error    | Removing the interface cancels the ask waiting on it                  | P0       |
// | PERM-04 | Error    | FsAnswer on a number no ask waits by answers false                    | P0       |
// | PERM-05 | Error    | Replacing the script cancels the ask waiting on it                    | P0       |
// | PERM-06 | Happy    | A busy interface takes no click and keeps file changes queued         | P0       |
// | PERM-07 | Happy    | An answer after the event's deadline still lets the script go on      | P0       |

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jg/mo/internal/sessions"
)

// permResult is what fsPermission answered, and the ask's number.
type permResult struct {
	id    int
	allow bool
	err   error
}

// permUI creates an interface in a conversation with a session folder, so
// its permissions are kept on disk.
func permUI(t *testing.T) (*UIs, *UI) {
	t.Helper()
	root := t.TempDir()
	uis := NewUIs(root, root)
	uis.SetConversation("c1")
	tree := UINode{Type: UIPanel, Children: []UINode{{ID: "label", Type: UILabel, Text: "0"}}}
	id, err := uis.create("perm", "", tree)
	if err != nil {
		t.Fatalf("create: %s", err)
	}
	return uis, fsLive(uis, id)
}

// permAsk runs fsPermission as a script would, under the lock, and
// answers its ask; it waits for what fsPermission answered.
func permAsk(t *testing.T, uis *UIs, ui *UI, kind, path string, allow bool) permResult {
	t.Helper()
	answered := permPause(t, uis, ui, kind, path)
	ask := uis.FsPending()[0]
	if !uis.FsAnswer(ask.ID, allow, "") {
		t.Fatalf("FsAnswer refused the ask for %s of %s", kind, path)
	}
	select {
	case result := <-answered:
		result.id = ask.ID
		return result
	case <-time.After(3 * time.Second):
		t.Fatal("fsPermission did not answer after the reply")
		return permResult{}
	}
}

// permPause starts fsPermission under the lock and returns once its ask
// waits, with the channel the answer comes on.
func permPause(t *testing.T, uis *UIs, ui *UI, kind, path string) chan permResult {
	t.Helper()
	answered := make(chan permResult, 1)
	go func() {
		uis.mu.Lock()
		allowed, err := uis.fsPermission(ui, kind, path)
		uis.mu.Unlock()
		answered <- permResult{allow: allowed, err: err}
	}()
	waitFS(t, "the ask", func() bool { return len(uis.FsPending()) == 1 })
	return answered
}

func TestUIFsPerms(t *testing.T) {
	t.Run("PERM-01 a writing ask waits, FsPending shows it, the answer is kept on disk", func(t *testing.T) {
		uis, ui := permUI(t)
		path := filepath.Join(uis.workDir, "note.txt")

		answered := permPause(t, uis, ui, fsPermEdit, path)
		ask := uis.FsPending()[0]
		if ask.ID == 0 || ask.UI != ui.ID || ask.Conv != "c1" || ask.Kind != fsPermEdit || ask.Path != path {
			t.Errorf("pending ask = %+v", ask)
		}
		if !uis.FsAnswer(ask.ID, true, "") {
			t.Fatalf("FsAnswer refused ask %d", ask.ID)
		}
		select {
		case result := <-answered:
			if !result.allow || result.err != nil {
				t.Errorf("fsPermission = %+v", result)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("fsPermission did not answer after the reply")
		}
		if !ui.Perms[fsPermKey(fsPermEdit, path)] {
			t.Errorf("perms = %+v", ui.Perms)
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks after the answer = %+v", asks)
		}
		kept, err := os.ReadFile(sessions.UIFile(uis.root, "c1"))
		if err != nil {
			t.Fatalf("uis.json: %s", err)
		}
		if !strings.Contains(string(kept), `"`+fsPermKey(fsPermEdit, path)+`":true`) {
			t.Errorf("uis.json does not keep the decision: %s", kept)
		}
	})

	t.Run("PERM-02 a denial is remembered: the next ask for the path is refused at once", func(t *testing.T) {
		uis, ui := permUI(t)
		path := filepath.Join(uis.workDir, "note.txt")

		result := permAsk(t, uis, ui, fsPermRemove, path, false)
		if result.allow || result.err == nil || !strings.Contains(result.err.Error(), "denied") {
			t.Fatalf("fsPermission = %+v", result)
		}
		uis.mu.Lock()
		allowed, err := uis.fsPermission(ui, fsPermRemove, path)
		uis.mu.Unlock()
		if allowed || err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("fsPermission on the denied path = %v, %v", allowed, err)
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks after the denial = %+v", asks)
		}
	})

	t.Run("PERM-03 removing the interface cancels the ask waiting on it", func(t *testing.T) {
		uis, ui := permUI(t)
		path := filepath.Join(uis.workDir, "note.txt")

		answered := permPause(t, uis, ui, fsPermEdit, path)
		if err := uis.Remove(ui.ID); err != nil {
			t.Fatalf("remove: %s", err)
		}
		select {
		case result := <-answered:
			if result.allow || result.err == nil || !strings.Contains(result.err.Error(), "removed") {
				t.Errorf("fsPermission = %+v", result)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("fsPermission did not answer after the removal")
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks after the removal = %+v", asks)
		}
	})

	t.Run("PERM-04 FsAnswer on a number no ask waits by answers false", func(t *testing.T) {
		uis, ui := permUI(t)
		path := filepath.Join(uis.workDir, "note.txt")
		if uis.FsAnswer(999, true, "") {
			t.Error("FsAnswer answered an ask that does not wait")
		}

		result := permAsk(t, uis, ui, fsPermEdit, path, true)
		if !result.allow || result.err != nil {
			t.Fatalf("fsPermission = %+v", result)
		}
		if uis.FsAnswer(result.id, true, "") {
			t.Error("FsAnswer answered an ask already answered")
		}
	})

	t.Run("PERM-05 replacing the script cancels the ask waiting on it", func(t *testing.T) {
		uis, ui := permUI(t)
		path := filepath.Join(uis.workDir, "note.txt")

		answered := permPause(t, uis, ui, fsPermEdit, path)
		fresh := `function go() end`
		if err := uis.update(ui.ID, "", nil, &fresh); err != nil {
			t.Fatalf("update: %s", err)
		}
		select {
		case result := <-answered:
			if result.allow || result.err == nil || !strings.Contains(result.err.Error(), "replaced") {
				t.Errorf("fsPermission = %+v", result)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("fsPermission did not answer after the update")
		}
		if asks := uis.FsPending(); len(asks) != 0 {
			t.Errorf("asks after the update = %+v", asks)
		}
	})

	t.Run("PERM-06 a busy interface takes no click and keeps file changes queued", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "log.txt"), []byte("a"), 0o644)
		uis := NewUIs("", dir)
		uis.SetConversation("c1")
		tree := UINode{Type: UIPanel, Children: []UINode{
			{ID: "label", Type: UILabel, Text: "0"},
			{ID: "go", Type: UIButton, OnClick: "go"},
		}}
		script := `fs.watch("log.txt", "onchange")
function onchange(e)
	ui.set("label", {text = e.op})
end
function go()
	ui.set("label", {text = "clicked"})
end`
		id, err := uis.create("busy", script, tree)
		if err != nil {
			t.Fatalf("create: %s", err)
		}
		ui := fsLive(uis, id)
		uis.mu.Lock()
		ui.script.busy = true
		uis.mu.Unlock()

		if outcome := uis.Fire(id, "go", "click"); outcome != (UIOutcome{}) {
			t.Errorf("fire while busy = %+v", outcome)
		}
		os.WriteFile(filepath.Join(dir, "log.txt"), []byte("ab"), 0o644)
		time.Sleep(2 * fsPumpInterval)
		if text := fsLabel(uis, ui); text != "0" {
			t.Errorf("label while busy = %q, the change should wait", text)
		}

		uis.mu.Lock()
		ui.script.busy = false
		uis.mu.Unlock()
		waitFS(t, "the queued change", func() bool { return fsLabel(uis, ui) == "write" })
		uis.Fire(id, "go", "click")
		if text := fsLabel(uis, ui); text != "clicked" {
			t.Errorf("label after the click = %q", text)
		}
	})

	t.Run("PERM-07 an answer after the event's deadline still lets the script go on", func(t *testing.T) {
		dir := t.TempDir()
		uis := NewUIs("", dir)
		uis.SetConversation("c1")
		tree := UINode{Type: UIPanel, Children: []UINode{
			{ID: "label", Type: UILabel, Text: "0"},
			{ID: "go", Type: UIButton, OnClick: "save"},
		}}
		script := `
function save(e)
	local ok, why = fs.write("note.txt", "hola")
	if ok then ui.set("label", {text = "written"}) else ui.set("label", {text = why}) end
end`
		id, err := uis.create("late", script, tree)
		if err != nil {
			t.Fatalf("create: %s", err)
		}
		// Fire blocks while the script waits for the permission answer.
		done := make(chan struct{})
		go func() {
			uis.Fire(id, "go", "click")
			close(done)
		}()
		waitFS(t, "the ask", func() bool { return len(uis.FsPending()) > 0 })
		// The event's deadline runs out while the script waits: the answer
		// must not find the script's time expired.
		time.Sleep(uiScriptEventTimeout + 200*time.Millisecond)
		ask := uis.FsPending()[0]
		if !uis.FsAnswer(ask.ID, true, "") {
			t.Fatalf("FsAnswer refused the ask")
		}
		<-done
		ui, _ := uis.Get(id)
		if ui.Error != "" {
			t.Errorf("UI error = %q", ui.Error)
		}
		if text := fsLabel(uis, fsLive(uis, id)); text != "written" {
			t.Errorf("label text = %q, want %q", text, "written")
		}
		data, err := os.ReadFile(filepath.Join(dir, "note.txt"))
		if err != nil || string(data) != "hola" {
			t.Errorf("note.txt = %q, %v", data, err)
		}
	})
}
