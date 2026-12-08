package tools

// Test Traceability Table
// | ID    | Category | Description                                                       | Priority |
// | ME-01 | Happy    | write, read, list and delete a project memory                     | P0       |
// | ME-02 | Happy    | global and project scopes live in separate folders                | P1       |
// | ME-03 | Security | a name with a path or dots is refused                             | P0       |
// | ME-04 | Happy    | list shows scope/name: first line, stripping # from titles        | P1       |
// | ME-05 | Security | write and edit on the memory folder ask, as a protected path      | P0       |
// | ME-06 | Edge     | projects in different folders do not share memories               | P1       |
// | ME-07 | Security | writing or deleting a global memory asks; project ones do not     | P0       |
// | ME-08 | Edge     | /x/a-b and /x/a/b get different project folders                   | P1       |
// | ME-09 | Happy    | list shows every memory, however many there are                   | P2       |
// | ME-10 | Edge     | a project folder with [ ] in its name still lists its memories    | P2       |
// | ME-11 | Happy    | write saves an optional summary and priority as frontmatter       | P1       |
// | ME-12 | Happy    | a rewrite replaces summary and priority, keeps created            | P1       |
// | ME-13 | Edge     | a summary over one line is refused                                | P2       |
// | ME-14 | Edge     | frontmatter parsing: no block, unclosed block, unknown keys       | P2       |
// | ME-15 | Edge     | an over-length summary warns that the index will cut it           | P2       |
// | ME-16 | Edge     | a memo missing the top warns and says how to get it in            | P2       |
// | ME-17 | Happy    | a fitting memo, an off index and unlimited caps stay silent       | P2       |
// | ME-18 | Happy    | read accepts the index's scope/name form without the m: prefix    | P1       |
// | ME-19 | Happy    | list scopes: project, global, projects and one project's memos    | P1       |

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jg/mo/internal/llm"
)

func memoryEnv(t *testing.T) Env {
	t.Helper()
	return Env{WorkDir: t.TempDir(), MemoryDir: t.TempDir()}
}

func memory(t *testing.T, env Env, fields map[string]any) (string, error) {
	t.Helper()
	return runMemory(context.Background(), env, args(t, fields))
}

func TestMemory(t *testing.T) {
	t.Run("ME-01 write, read, list and delete a project memory", func(t *testing.T) {
		env := memoryEnv(t)

		if _, err := memory(t, env, map[string]any{"action": "write", "name": "build", "content": "Build with make\nthen run ./mo"}); err != nil {
			t.Fatal(err)
		}
		content, err := memory(t, env, map[string]any{"action": "read", "name": "build"})
		if err != nil || !strings.HasPrefix(content, "Build with make") {
			t.Errorf("read = %q err = %v", content, err)
		}
		list, _ := memory(t, env, map[string]any{"action": "list"})
		if strings.TrimSpace(list) != "project/build: Build with make" {
			t.Errorf("list = %q", list)
		}
		if _, err := memory(t, env, map[string]any{"action": "delete", "name": "build"}); err != nil {
			t.Fatal(err)
		}
		if list, _ := memory(t, env, map[string]any{"action": "list"}); list != "no memories" {
			t.Errorf("after delete list = %q", list)
		}
	})

	t.Run("ME-02 global and project scopes live in separate folders", func(t *testing.T) {
		env := memoryEnv(t)

		memory(t, env, map[string]any{"action": "write", "name": "style", "content": "tabs", "scope": "global"})
		memory(t, env, map[string]any{"action": "write", "name": "style", "content": "spaces"})

		global, _ := memory(t, env, map[string]any{"action": "read", "name": "style", "scope": "global"})
		project, _ := memory(t, env, map[string]any{"action": "read", "name": "style"})
		if global != "tabs" || project != "spaces" {
			t.Errorf("global = %q project = %q", global, project)
		}
	})

	t.Run("ME-03 a name with a path or dots is refused", func(t *testing.T) {
		env := memoryEnv(t)

		for _, name := range []string{"../escape", "a/b", "..", "UPPER", ""} {
			_, err := memory(t, env, map[string]any{"action": "write", "name": name, "content": "x"})
			if err == nil {
				t.Errorf("name %q was accepted", name)
			}
		}
	})

	t.Run("ME-04 list shows scope/name: first line, stripping # from titles", func(t *testing.T) {
		env := memoryEnv(t)
		memory(t, env, map[string]any{"action": "write", "name": "lab", "content": "# Lab network\nIPs..."})
		memory(t, env, map[string]any{"action": "write", "name": "me", "content": "Prefers Spanish", "scope": "global"})

		index, _ := memoryList(env, "")

		if index != "project/lab: Lab network\nglobal/me: Prefers Spanish" {
			t.Errorf("index = %q", index)
		}
	})

	t.Run("ME-05 write and edit on the memory folder ask, as a protected path", func(t *testing.T) {
		env := memoryEnv(t)
		env.WorkDir = filepath.Dir(env.MemoryDir)
		env.ProtectedPaths = []string{env.MemoryDir}
		registry := NewRegistry(env, Options{})

		call := llm.ToolCall{Name: "write", Args: args(t, map[string]any{"path": filepath.Join(env.MemoryDir, "global", "x.md")})}

		if warning := registry.Warning(call); warning != warningProtectedPath {
			t.Errorf("warning = %q", warning)
		}
	})

	t.Run("ME-06 projects in different folders do not share memories", func(t *testing.T) {
		first := memoryEnv(t)
		second := Env{WorkDir: t.TempDir(), MemoryDir: first.MemoryDir}
		memory(t, first, map[string]any{"action": "write", "name": "secret", "content": "first only"})

		_, err := memory(t, second, map[string]any{"action": "read", "name": "secret"})

		if !os.IsNotExist(err) {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("ME-11 write saves an optional summary and priority as frontmatter", func(t *testing.T) {
		env := memoryEnv(t)
		memory(t, env, map[string]any{"action": "write", "name": "auth", "content": "# Auth\nlong body", "summary": "how tokens are adopted", "priority": 3})

		content, _ := memory(t, env, map[string]any{"action": "read", "name": "auth"})
		front, body := parseMemoFront(content)
		if front.Summary != "how tokens are adopted" || front.Priority != 3 || front.Created == "" {
			t.Errorf("front = %+v", front)
		}
		if strings.TrimSpace(body) != "# Auth\nlong body" {
			t.Errorf("body = %q", body)
		}
		if list, _ := memory(t, env, map[string]any{"action": "list"}); list != "project/auth: how tokens are adopted" {
			t.Errorf("list = %q", list)
		}
	})

	t.Run("ME-12 a rewrite replaces summary and priority, keeps created", func(t *testing.T) {
		env := memoryEnv(t)
		memory(t, env, map[string]any{"action": "write", "name": "x", "content": "one", "summary": "first", "priority": 2})
		old, _ := memory(t, env, map[string]any{"action": "read", "name": "x"})
		oldFront, _ := parseMemoFront(old)
		created := oldFront.Created

		memory(t, env, map[string]any{"action": "write", "name": "x", "content": "two", "summary": "second"})
		again, _ := memory(t, env, map[string]any{"action": "read", "name": "x"})
		front, body := parseMemoFront(again)
		if front.Summary != "second" || front.Priority != 0 || front.Created != created || created == "" {
			t.Errorf("front = %+v, created was %q", front, created)
		}
		if strings.TrimSpace(body) != "two" {
			t.Errorf("body = %q", body)
		}

		memory(t, env, map[string]any{"action": "write", "name": "x", "content": "three"})
		if plain, _ := memory(t, env, map[string]any{"action": "read", "name": "x"}); plain != "three" {
			t.Errorf("a write with no summary drops the frontmatter: %q", plain)
		}
	})

	t.Run("ME-13 a summary over one line is refused", func(t *testing.T) {
		env := memoryEnv(t)
		if _, err := memory(t, env, map[string]any{"action": "write", "name": "x", "content": "y", "summary": "first\nsecond"}); err == nil {
			t.Error("a multiline summary was accepted")
		}
	})

	t.Run("ME-15 an over-length summary warns that the index will cut it", func(t *testing.T) {
		env := memoryEnv(t)
		env.MemoryIndexOn = true
		env.MemoryIndex = IndexOpts{MaxChars: 10, Sort: "priority"}

		got, err := memory(t, env, map[string]any{"action": "write", "name": "x", "content": "y", "summary": strings.Repeat("s", 20)})
		want := "saved — summary is 20 chars, over the 10-char index limit; it will be cut, shorten it if the meaning matters"
		if err != nil || got != want {
			t.Errorf("got = %q err = %v", got, err)
		}
		content, _ := memory(t, env, map[string]any{"action": "read", "name": "x"})
		if front, _ := parseMemoFront(content); front.Summary != strings.Repeat("s", 20) {
			t.Errorf("the file keeps the whole summary: %+v", front)
		}
	})

	t.Run("ME-16 a memo missing the top warns and says how to get it in", func(t *testing.T) {
		env := memoryEnv(t)
		env.MemoryIndexOn = true
		env.MemoryIndex = IndexOpts{MaxItems: 1, Sort: "priority"}

		memory(t, env, map[string]any{"action": "write", "name": "high", "content": "y", "summary": "important", "priority": 5})
		got, err := memory(t, env, map[string]any{"action": "write", "name": "low", "content": "y", "summary": "later", "priority": 0})
		want := "saved — outside the top 1 of the index; merge memos or raise its priority to get it in"
		if err != nil || got != want {
			t.Errorf("got = %q err = %v", got, err)
		}
		if content, _ := memory(t, env, map[string]any{"action": "read", "name": "low"}); !strings.Contains(content, "later") {
			t.Errorf("the file is saved anyway: %q", content)
		}
	})

	t.Run("ME-17 a fitting memo, an off index and unlimited caps stay silent", func(t *testing.T) {
		env := memoryEnv(t)
		env.MemoryIndexOn = true
		env.MemoryIndex = IndexOpts{MaxItems: 2, MaxChars: 5, Sort: "priority"}
		if got, _ := memory(t, env, map[string]any{"action": "write", "name": "x", "content": "y", "summary": "first"}); got != "saved" {
			t.Errorf("a memo that fits warns: %q", got)
		}

		off := memoryEnv(t)
		off.MemoryIndex = env.MemoryIndex
		if got, _ := memory(t, off, map[string]any{"action": "write", "name": "x", "content": "y", "summary": "first"}); got != "saved" {
			t.Errorf("an off index warns: %q", got)
		}

		free := memoryEnv(t)
		free.MemoryIndexOn = true
		if got, _ := memory(t, free, map[string]any{"action": "write", "name": "x", "content": "y", "summary": strings.Repeat("s", 20)}); got != "saved" {
			t.Errorf("unlimited caps warn: %q", got)
		}
	})

	t.Run("ME-18 read accepts the index's scope/name form without the m: prefix", func(t *testing.T) {
		env := memoryEnv(t)
		memory(t, env, map[string]any{"action": "write", "name": "build", "content": "project build"})
		memory(t, env, map[string]any{"action": "write", "name": "style", "content": "global style", "scope": "global"})
		other := filepath.Join(env.MemoryDir, "projects", "other-proj")
		os.MkdirAll(other, 0o700)
		os.WriteFile(filepath.Join(other, "notes.md"), []byte("other project"), 0o600)

		for name, want := range map[string]string{
			"project/build":    "project build",
			"global/style":     "global style",
			"other-proj/notes": "other project",
			"m:global/style":   "global style",
			"build":            "project build",
		} {
			got, err := memory(t, env, map[string]any{"action": "read", "name": name})
			if err != nil || !strings.HasPrefix(got, want) {
				t.Errorf("read %q = %q err = %v", name, got, err)
			}
		}

		for _, name := range []string{"other-proj/UPPER", "other-proj/..", "nosuchscope/x", "project/UPPER"} {
			if _, err := memory(t, env, map[string]any{"action": "read", "name": name}); err == nil {
				t.Errorf("read %q was accepted", name)
			}
		}

		if _, err := memory(t, env, map[string]any{"action": "write", "name": "global/x", "content": "y"}); err == nil {
			t.Error("write still refuses the scope/name form")
		}
		if _, err := memory(t, env, map[string]any{"action": "delete", "name": "global/style"}); err == nil {
			t.Error("delete still refuses the scope/name form")
		}
	})

	t.Run("ME-19 list scopes: project, global, projects and one project's memos", func(t *testing.T) {
		env := memoryEnv(t)
		slug := projectSlug(env.WorkDir)
		memory(t, env, map[string]any{"action": "write", "name": "build", "content": "project build"})
		memory(t, env, map[string]any{"action": "write", "name": "style", "content": "global style", "scope": "global"})
		other := filepath.Join(env.MemoryDir, "projects", "other-proj")
		os.MkdirAll(other, 0o700)
		os.WriteFile(filepath.Join(other, "notes.md"), []byte("other notes"), 0o600)
		os.WriteFile(filepath.Join(other, "ideas.md"), []byte("other ideas"), 0o600)

		for scope, want := range map[string]string{
			"":           "project/build: project build\nglobal/style: global style",
			"all":        "project/build: project build\nglobal/style: global style",
			"project":    "project/build: project build",
			"global":     "global/style: global style",
			slug:         "project/build: project build",
			"other-proj": "other-proj/ideas: other ideas\nother-proj/notes: other notes",
		} {
			got, err := memory(t, env, map[string]any{"action": "list", "scope": scope})
			if err != nil || got != want {
				t.Errorf("list scope %q = %q err = %v", scope, got, err)
			}
		}

		projects, err := memory(t, env, map[string]any{"action": "list", "scope": "projects"})
		if err != nil || projects != "other-proj: 2 memos\n"+fmt.Sprintf("%s: 1 memo", slug) {
			t.Errorf("projects = %q err = %v", projects, err)
		}

		if _, err := memory(t, env, map[string]any{"action": "list", "scope": "nosuch"}); err == nil {
			t.Error("list of a project that does not exist was accepted")
		}
		if _, err := memory(t, env, map[string]any{"action": "write", "name": "x", "content": "y", "scope": "other-proj"}); err == nil {
			t.Error("write still refuses a project slug as scope")
		}
	})
}

func TestMemoFront(t *testing.T) {
	t.Run("ME-14 frontmatter parsing: no block, unclosed block, unknown keys", func(t *testing.T) {
		front, body := parseMemoFront("plain memo\nbody")
		if front != (memoFront{}) || body != "plain memo\nbody" {
			t.Errorf("no block: %+v %q", front, body)
		}

		front, body = parseMemoFront("---\nsummary: s\n")
		if front != (memoFront{}) || body != "---\nsummary: s\n" {
			t.Errorf("unclosed block: %+v %q", front, body)
		}

		front, body = parseMemoFront("---\nsummary: s\nother: x\npriority: bad\ncreated: 2026-01-02\n---\nbody")
		if front.Summary != "s" || front.Priority != 0 || front.Created != "2026-01-02" || body != "body" {
			t.Errorf("front = %+v body = %q", front, body)
		}
	})
}

func TestMemoryGuards(t *testing.T) {
	t.Run("ME-07 writing or deleting a global memory asks; project ones do not", func(t *testing.T) {
		registry := NewRegistry(memoryEnv(t), Options{})
		cases := []struct {
			fields map[string]any
			asks   bool
		}{
			{map[string]any{"action": "write", "name": "x", "content": "y", "scope": "global"}, true},
			{map[string]any{"action": "delete", "name": "x", "scope": "global"}, true},
			{map[string]any{"action": "read", "name": "x", "scope": "global"}, false},
			{map[string]any{"action": "write", "name": "x", "content": "y"}, false},
		}
		for _, c := range cases {
			call := llm.ToolCall{Name: "memory", Args: args(t, c.fields)}
			if asks := registry.Warning(call) != ""; asks != c.asks {
				t.Errorf("%v: asks = %v", c.fields, asks)
			}
		}
	})

	t.Run("ME-08 /x/a-b and /x/a/b get different project folders", func(t *testing.T) {
		if projectSlug("/x/a-b") == projectSlug("/x/a/b") {
			t.Errorf("both are %q", projectSlug("/x/a-b"))
		}
		if !strings.HasPrefix(projectSlug("/home/jg/mo"), "mo-") {
			t.Errorf("slug = %q", projectSlug("/home/jg/mo"))
		}
	})

	t.Run("ME-09 list shows every memory, however many there are", func(t *testing.T) {
		env := memoryEnv(t)
		for i := range 53 {
			memory(t, env, map[string]any{"action": "write", "name": fmt.Sprintf("note-%02d", i), "content": "n"})
		}

		list, _ := memory(t, env, map[string]any{"action": "list"})

		if strings.Count(list, "\n")+1 != 53 {
			t.Errorf("list has %d lines", strings.Count(list, "\n")+1)
		}
	})
}

func TestMemoryOddFolderNames(t *testing.T) {
	t.Run("ME-10 a project folder with [ ] in its name still lists its memories", func(t *testing.T) {
		env := Env{WorkDir: filepath.Join(t.TempDir(), "proj[1]"), MemoryDir: t.TempDir()}
		memory(t, env, map[string]any{"action": "write", "name": "note", "content": "kept"})

		if index, _ := memoryList(env, ""); index != "project/note: kept" {
			t.Errorf("index = %q", index)
		}
	})
}
