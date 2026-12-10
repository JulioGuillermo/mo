package tools

// Test Traceability Table
// | ID       | Category | Description                                                          | Priority |
// | EXEC-01 | Happy    | Exec rules and denials are kept on disk and come back on load         | P0       |
// | EXEC-02 | Happy    | A copy of an interface carries its own exec rules and denials         | P0       |

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jg/mo/internal/sessions"
)

func TestUIExecStorage(t *testing.T) {
	t.Run("EXEC-01 exec rules and denials are kept on disk and come back on load", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"ls *", "go test *"}
		ui.ExecDeny = []string{"rm /tmp/x"}
		uis.save()
		uis.mu.Unlock()
		kept, err := os.ReadFile(sessions.UIFile(uis.root, "c1"))
		if err != nil {
			t.Fatalf("uis.json: %s", err)
		}
		if !strings.Contains(string(kept), `"exec_rules":["ls *","go test *"]`) ||
			!strings.Contains(string(kept), `"exec_deny":["rm /tmp/x"]`) {
			t.Errorf("uis.json does not keep the exec decisions: %s", kept)
		}
		again := NewUIs(uis.root, uis.workDir)
		again.SetConversation("c1")
		loaded, ok := again.Get(ui.ID)
		if !ok {
			t.Fatal("the interface did not come back from the disk")
		}
		if !slices.Equal(loaded.ExecRules, []string{"ls *", "go test *"}) ||
			!slices.Equal(loaded.ExecDeny, []string{"rm /tmp/x"}) {
			t.Errorf("loaded exec decisions = %q, %q", loaded.ExecRules, loaded.ExecDeny)
		}
	})

	t.Run("EXEC-02 a copy of an interface carries its own exec rules and denials", func(t *testing.T) {
		uis, ui := permUI(t)
		uis.mu.Lock()
		ui.ExecRules = []string{"ls *"}
		ui.ExecDeny = []string{"rm /tmp/x"}
		uis.mu.Unlock()
		first, ok := uis.Get(ui.ID)
		if !ok {
			t.Fatal("Get found no interface")
		}
		first.ExecRules[0] = "changed"
		first.ExecDeny[0] = "changed too"
		uis.mu.Lock()
		rules, denied := slices.Clone(ui.ExecRules), slices.Clone(ui.ExecDeny)
		uis.mu.Unlock()
		if rules[0] != "ls *" || denied[0] != "rm /tmp/x" {
			t.Errorf("the kept interface changed through its copy: %q, %q", rules, denied)
		}
	})
}
