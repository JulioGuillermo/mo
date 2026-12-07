package tools

// Test Traceability Table
// | ID    | Category | Description                                                     | Priority |
// | MI-01 | Happy    | the index lists memos that have a summary, highest priority first | P0       |
// | MI-02 | Happy    | a memo without a summary stays out of the index                 | P1       |
// | MI-03 | Happy    | the item cap keeps the top memos and says how many are hidden; 0 is all | P1 |
// | MI-04 | Edge     | the char cap cuts a summary on a rune boundary                   | P2       |
// | MI-05 | Happy    | updated, created and name order the index too                    | P1       |
// | MI-06 | Edge     | global memos join the index; no memo at all gives nothing        | P2       |

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func putMemo(t *testing.T, env Env, scope, name, content string) string {
	t.Helper()
	dir, err := memoryScopeDir(env, scope)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".md")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMemoryIndex(t *testing.T) {
	t.Run("MI-01 the index lists memos that have a summary, highest priority first", func(t *testing.T) {
		env := memoryEnv(t)
		putMemo(t, env, "project", "low", "---\nsummary: low memo\npriority: 1\n---\n\nbody")
		putMemo(t, env, "project", "high", "---\nsummary: high memo\npriority: 5\n---\n\nbody")
		mid := putMemo(t, env, "project", "mid", "---\nsummary: mid memo\npriority: 5\n---\n\nbody")
		os.Chtimes(mid, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))

		idx := MemoryIndex(env, IndexOpts{Sort: "priority"})

		want := "Index of memo summaries (memory tool):\nproject/high: high memo\nproject/mid: mid memo\nproject/low: low memo"
		if idx != want {
			t.Errorf("index = %q", idx)
		}
	})

	t.Run("MI-02 a memo without a summary stays out of the index", func(t *testing.T) {
		env := memoryEnv(t)
		putMemo(t, env, "project", "plain", "just a body")
		putMemo(t, env, "project", "seen", "---\nsummary: in the index\n---\n\nbody")

		idx := MemoryIndex(env, IndexOpts{})

		want := "Index of memo summaries (memory tool):\nproject/seen: in the index"
		if idx != want {
			t.Errorf("index = %q", idx)
		}
	})

	t.Run("MI-03 the item cap keeps the top memos and says how many are hidden; 0 is all", func(t *testing.T) {
		env := memoryEnv(t)
		for _, memo := range []struct{ name, priority string }{{"a", "3"}, {"b", "2"}, {"c", "1"}} {
			putMemo(t, env, "project", memo.name, "---\nsummary: memo "+memo.name+"\npriority: "+memo.priority+"\n---\n\nbody")
		}

		capped := MemoryIndex(env, IndexOpts{MaxItems: 2})
		want := "Index of memo summaries (memory tool):\nproject/a: memo a\nproject/b: memo b\n…1 more memos not shown; merge memos or raise priority to fit"
		if capped != want {
			t.Errorf("capped = %q", capped)
		}

		all := MemoryIndex(env, IndexOpts{MaxItems: 0})
		want = "Index of memo summaries (memory tool):\nproject/a: memo a\nproject/b: memo b\nproject/c: memo c"
		if all != want {
			t.Errorf("all = %q", all)
		}
	})

	t.Run("MI-04 the char cap cuts a summary on a rune boundary", func(t *testing.T) {
		env := memoryEnv(t)
		putMemo(t, env, "project", "u", "---\nsummary: áéíóúüñ拉美\n---\n\nbody")

		idx := MemoryIndex(env, IndexOpts{MaxChars: 3})

		want := "Index of memo summaries (memory tool):\nproject/u: áéí…"
		if idx != want {
			t.Errorf("index = %q", idx)
		}
	})

	t.Run("MI-05 updated, created and name order the index too", func(t *testing.T) {
		env := memoryEnv(t)
		now := time.Now()
		zz := putMemo(t, env, "project", "zz", "---\nsummary: z memo\npriority: 9\ncreated: 2026-11-01\n---\n\nbody")
		mm := putMemo(t, env, "project", "mm", "---\nsummary: m memo\npriority: 5\ncreated: 2026-06-01\n---\n\nbody")
		aa := putMemo(t, env, "project", "aa", "---\nsummary: a memo\npriority: 1\ncreated: 2026-01-01\n---\n\nbody")
		os.Chtimes(zz, now.Add(-3*time.Hour), now.Add(-3*time.Hour))
		os.Chtimes(mm, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
		os.Chtimes(aa, now.Add(-time.Hour), now.Add(-time.Hour))

		updated := MemoryIndex(env, IndexOpts{Sort: "updated"})
		if want := "Index of memo summaries (memory tool):\nproject/aa: a memo\nproject/mm: m memo\nproject/zz: z memo"; updated != want {
			t.Errorf("updated = %q", updated)
		}

		created := MemoryIndex(env, IndexOpts{Sort: "created"})
		if want := "Index of memo summaries (memory tool):\nproject/zz: z memo\nproject/mm: m memo\nproject/aa: a memo"; created != want {
			t.Errorf("created = %q", created)
		}

		byName := MemoryIndex(env, IndexOpts{Sort: "name"})
		if want := "Index of memo summaries (memory tool):\nproject/aa: a memo\nproject/mm: m memo\nproject/zz: z memo"; byName != want {
			t.Errorf("name = %q", byName)
		}
	})

	t.Run("MI-06 global memos join the index; no memo at all gives nothing", func(t *testing.T) {
		env := memoryEnv(t)
		putMemo(t, env, "global", "g", "---\nsummary: global memo\npriority: 1\n---\n\nbody")
		putMemo(t, env, "project", "p", "---\nsummary: project memo\npriority: 2\n---\n\nbody")

		idx := MemoryIndex(env, IndexOpts{})

		want := "Index of memo summaries (memory tool):\nproject/p: project memo\nglobal/g: global memo"
		if idx != want {
			t.Errorf("index = %q", idx)
		}
		if empty := MemoryIndex(memoryEnv(t), IndexOpts{}); empty != "" {
			t.Errorf("empty = %q", empty)
		}
	})
}
