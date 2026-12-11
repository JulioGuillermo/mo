package tui

// Test Traceability Table
// | ID    | Category | Description                                                              | Priority |
// | CX-01 | Happy    | A cut of the context keeps the conversation as it was and goes on in a compact 1: one that names it | P0 |
// | CX-02 | Edge     | A second cut is numbered after the first, compact 2:, and names the one before | P1 |
// | CX-03 | Happy    | A fork and a rewind of it are titled fork 1: and fork 2: and the title of the one they came from | P0 |
// | CX-04 | Edge     | A title the user changed replaces the prefixes, and the prefixes do not stack | P0   |
// | CX-05 | Edge     | Between the cut and the step that follows, nothing of the old history is saved under the new one | P0 |
// | CX-06 | Happy    | The conversation as it was can be resumed whole                          | P0       |
// | CX-07 | Happy    | A cut repositions the asides: those whose messages stay draw in place on resume, the ones it took are not drawn but stay to read | P0 |
// | CX-08 | Happy    | Two forks of the same conversation are numbered, fork 1 and fork 2       | P1       |

import (
	"slices"
	"strings"
	"testing"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/config"
	"github.com/jg/mo/internal/llm"
	"github.com/jg/mo/internal/sessions"
	"github.com/jg/mo/internal/tools"
)

var summarized = []llm.Message{{Role: llm.RoleUser, Text: "Summary of the conversation so far:\nsix files, no tests"}}

func savedChat(t *testing.T) model {
	t.Helper()
	m := savedModel(t)
	m.session.Agent.History = chat
	m.running, m.cancel = true, func() {}
	updated, save := m.finishRun(nil)
	return run(t, updated.(model), save)
}

// cutOf is a cut of the history as it was before, with removed messages
// gone from its start, allGone when none was kept.
func cutOf(before []llm.Message, removed int, allGone bool) contextCutMsg {
	return contextCutMsg(agent.ContextCut{Before: before, Removed: removed, AllGone: allGone})
}

func saved(m model) []sessions.Info {
	infos, _ := sessions.List(config.SessionDir(), config.ProjectKey(m.session.WorkDir))
	return infos
}

func byTitle(infos []sessions.Info, title string) (sessions.Info, bool) {
	for _, info := range infos {
		if info.Title == title {
			return info, true
		}
	}
	return sessions.Info{}, false
}

func TestContextCutConversations(t *testing.T) {
	t.Run("CX-01 a cut of the context keeps the conversation as it was and goes on in a compact 1: one that names it", func(t *testing.T) {
		m := savedChat(t)
		oldID := m.thread.id

		m.session.Agent.History = summarized
		updated, cmd := m.Update(cutOf(chat, len(chat), true))
		m = run(t, updated.(model), cmd)
		m = run(t, m, m.saveConversation())
		infos := saved(m)

		old, hasOld := byTitle(infos, "list the files")
		child, hasChild := byTitle(infos, "compact 1: list the files")
		if len(infos) != 2 || !hasOld || !hasChild || old.ID != oldID || child.Parent != oldID || child.ID == oldID {
			t.Fatalf("infos = %+v", infos)
		}
		whole, _ := sessions.Load(config.SessionDir(), old.ID)
		next, _ := sessions.Load(config.SessionDir(), child.ID)
		if len(whole.History) != 6 || whole.History[5].Text != "None." || len(next.History) != 1 || !strings.Contains(shown(m), "stays in /resume") {
			t.Errorf("old = %d messages, new = %d, screen:\n%s", len(whole.History), len(next.History), shown(m))
		}
	})

	t.Run("CX-02 a second cut is numbered after the first, compact 2:, and names the one before", func(t *testing.T) {
		m := savedChat(t)
		m.session.Agent.History = summarized
		updated, cmd := m.Update(cutOf(chat, len(chat), true))
		m = run(t, updated.(model), cmd)
		m = run(t, m, m.saveConversation())
		firstChild := m.thread.id

		m.session.Agent.History = append(summarized, llm.Message{Role: llm.RoleUser, Text: "and then?"}, llm.Message{Role: llm.RoleAssistant, Text: "this"})
		again := append([]llm.Message{}, m.session.Agent.History...)
		m.session.Agent.History = summarized
		updated, cmd = m.Update(cutOf(again, len(again), true))
		m = run(t, updated.(model), cmd)
		m = run(t, m, m.saveConversation())
		infos := saved(m)

		first, _ := sessions.Load(config.SessionDir(), firstChild)
		last, _ := sessions.Load(config.SessionDir(), m.thread.id)
		if len(infos) != 3 || first.Title != "compact 1: list the files" || last.Parent != firstChild || last.Title != "compact 2: list the files" {
			t.Errorf("infos = %+v first = %+v last = %+v", infos, first.Info, last.Info)
		}
	})

	t.Run("CX-03 a fork and a rewind of it are titled fork 1: and fork 2: and the title of the one they came from", func(t *testing.T) {
		m := savedChat(t)

		forked, cmd := m.fork()
		m = run(t, forked.(model), cmd)
		prompts := m.session.Agent.Prompts()
		rewound, _ := m.rewind(prompts[1])

		if m.thread.title != "fork 1: list the files" || rewound.(model).thread.title != "fork 2: list the files" {
			t.Errorf("fork %q rewind %q", m.thread.title, rewound.(model).thread.title)
		}
		if _, ok := byTitle(saved(m), "fork 1: list the files"); !ok {
			t.Errorf("not saved as fork: %+v", saved(m))
		}
	})

	t.Run("CX-04 a title the user changed replaces the prefixes, and the prefixes do not stack", func(t *testing.T) {
		cases := map[string]string{
			"list the files":                "fork 1: list the files",
			"compact: list the files":       "fork 1: list the files",
			"fork: compact: list the files": "fork 1: list the files",
			"compact 2: list the files":     "fork 1: list the files",
			"":                              "",
		}
		for title, want := range cases {
			if got := derivedTitle(forkKind, 1, title); got != want {
				t.Errorf("fork of %q = %q, want %q", title, got, want)
			}
		}
		if derivedTitle(compactKind, 1, "fork: x") != "compact 1: x" ||
			!derivedFrom("fork 2: x") || !derivedFrom("compact: x") || derivedFrom("my own name") {
			t.Error("prefixes read wrong")
		}

		m := savedChat(t)
		forked, cmd := m.fork()
		m = run(t, forked.(model), cmd)
		renamed, cmd := m.setTitle("auth rework")
		m = run(t, renamed.(model), cmd)
		if _, ok := byTitle(saved(m), "auth rework"); !ok || m.thread.title != "auth rework" {
			t.Errorf("renamed: %q in %+v", m.thread.title, saved(m))
		}
		again, cmd := m.fork()
		m = run(t, again.(model), cmd)
		if m.thread.title != "fork 1: auth rework" {
			t.Errorf("fork of the renamed: %q", m.thread.title)
		}
	})

	t.Run("CX-05 between the cut and the step that follows, nothing of the old history is saved under the new one", func(t *testing.T) {
		m := savedChat(t)
		m.running, m.stepHistory = true, chat

		updated, _ := m.Update(cutOf(chat, len(chat), true))
		cut := updated.(model)

		if cut.stepHistory != nil || cut.saveConversation() != nil || cut.thread.id == m.thread.id || cut.thread.parent != m.thread.id {
			t.Errorf("step history %v thread %+v", cut.stepHistory, cut.thread)
		}
	})

	t.Run("CX-06 the conversation as it was can be resumed whole", func(t *testing.T) {
		m := savedChat(t)
		oldID := m.thread.id
		m.session.Agent.History = summarized
		updated, cmd := m.Update(cutOf(chat, len(chat), true))
		m = run(t, updated.(model), cmd)

		fresh := m
		fresh.session.Agent = m.session.Agent
		fresh = run(t, fresh, loadConversation(oldID))

		if len(fresh.session.Agent.History) != 6 || fresh.thread.id != oldID || fresh.thread.title != "list the files" {
			t.Errorf("history %d thread %+v", len(fresh.session.Agent.History), fresh.thread)
		}
	})

	t.Run("CX-07 a cut repositions the asides: those whose messages stay draw in place on resume, the ones it took are not drawn but stay to read", func(t *testing.T) {
		m := savedModel(t)
		m.session.Agent.Tools = tools.NewRegistry(tools.Env{WorkDir: m.session.WorkDir, Asides: tools.NewAsides()}, tools.Options{})
		m.session.Agent.History = slices.Clone(chat)
		asides := m.session.Agent.Tools.Asides()
		asides.Add(sessions.Aside{Question: "early", After: 2})
		asides.Add(sessions.Aside{Question: "late", After: 5})
		m.running, m.cancel = true, func() {}
		updated, save := m.finishRun(nil)
		m = run(t, updated.(model), save)
		oldID := m.thread.id

		m.session.Agent.History = append(slices.Clone(summarized), chat[3:]...)
		updated, cmd := m.Update(cutOf(chat, 3, false))
		m = run(t, updated.(model), cmd)
		m = run(t, m, m.saveConversation())
		childID := m.thread.id

		whole, _ := sessions.Load(config.SessionDir(), oldID)
		child, _ := sessions.Load(config.SessionDir(), childID)
		if len(whole.History) != 6 || whole.Asides[0].After != 2 || whole.Asides[1].After != 5 {
			t.Errorf("the conversation as it was: %d messages, asides %+v", len(whole.History), whole.Asides)
		}
		if len(child.History) != 4 || child.Asides[0].After != -1 || child.Asides[1].After != 2 {
			t.Errorf("the new one: %d messages, asides %+v", len(child.History), child.Asides)
		}

		fresh := m
		fresh.session.Agent = m.session.Agent
		kid := run(t, fresh, loadConversation(childID))
		shownKid := shown(kid)
		if strings.Contains(shownKid, "btw #1") || strings.Contains(shownKid, "early") ||
			strings.Index(shownKid, "btw #2") < strings.Index(shownKid, "Six files.") ||
			strings.Index(shownKid, "btw #2") > strings.Index(shownKid, "and the tests?") {
			t.Errorf("resumed the cut one:\n%s", shownKid)
		}
		if kept := m.session.Agent.Tools.Asides().All(); len(kept) != 2 || kept[0].After != -1 {
			t.Errorf("the asides kept: %+v", kept)
		}

		fresh = m
		fresh.session.Agent = m.session.Agent
		back := run(t, fresh, loadConversation(oldID))
		shownBack := shown(back)
		if !strings.Contains(shownBack, "btw #1") || !strings.Contains(shownBack, "btw #2") ||
			strings.Index(shownBack, "btw #1") > strings.Index(shownBack, "btw #2") ||
			strings.Index(shownBack, "btw #2") > strings.Index(shownBack, "None.") {
			t.Errorf("resumed the conversation as it was:\n%s", shownBack)
		}
	})

	t.Run("CX-08 two forks of the same conversation are numbered, fork 1 and fork 2", func(t *testing.T) {
		m := savedChat(t)
		oldID := m.thread.id

		forked, cmd := m.fork()
		m = run(t, forked.(model), cmd)
		if _, ok := byTitle(saved(m), "fork 1: list the files"); !ok {
			t.Fatalf("first fork: %+v", saved(m))
		}

		back := m
		back.session.Agent = m.session.Agent
		back = run(t, back, loadConversation(oldID))
		forked, cmd = back.fork()
		back = run(t, forked.(model), cmd)

		if back.thread.title != "fork 2: list the files" {
			t.Errorf("second fork of the same: %q", back.thread.title)
		}
	})
}
