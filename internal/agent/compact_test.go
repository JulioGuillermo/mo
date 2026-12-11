package agent

// Test Traceability Table
// | ID    | Category | Description                                                            | Priority |
// | CP-01 | Happy    | Past compact_at the run compacts first and keeps the current turn      | P0       |
// | CP-02 | Happy    | A current turn too big to keep is summarized, its request kept         | P0       |
// | CP-03 | Happy    | Below compact_at nothing is compacted                                  | P1       |
// | CP-04 | Error    | An empty summary fails the compaction and keeps the history            | P1       |
// | CP-05 | Happy    | The summary request carries the custom prompt and ends asking for it   | P1       |
// | CP-06 | Edge     | Compacting an empty conversation does nothing                          | P2       |
// | CP-07 | Happy    | Messages added since the last response count toward compaction        | P0       |
// | CP-08 | Happy    | The summary request is a plain transcript without tools                | P0       |
// | CP-09 | Edge     | A compaction that cannot shrink enough is not retried every request    | P0       |
// | CP-10 | Error    | A failed auto compaction lets the turn go on and says so               | P0       |
// | CP-11 | Happy    | Without usage from the provider the size is estimated                  | P1       |
// | CP-12 | Edge     | Two full compactions in one turn do not nest their summaries           | P0       |
// | CP-13 | Error    | A full window compacts again even right after a failed attempt         | P0       |
// | CP-14 | Happy    | Budget lists the system prompt, then each tool the model sees          | P2       |
// | CP-15 | Happy    | An instruction goes under the summary prompt, which stays as it is; without one nothing is added | P0 |
// | CP-16 | Happy    | /compact between turns sums everything up, the last turn too, and leaves only the summary | P0 |
// | CP-17 | Happy    | Estimates take the bytes a token takes from the provider's last count; a count out of range is not taken | P0 |
// | CP-18 | Happy    | With the index on it goes back into the history after a compaction      | P0       |
// | CP-19 | Happy    | With the index off compaction sends none of it                          | P1       |
// | CP-20 | Edge     | No memo with a summary sends no index                                   | P2       |
// | CP-21 | Happy    | An ask of the model's compacts below compact_at, with its instruction   | P0       |
// | CP-22 | Happy    | A write ask puts the model's summary in, asking no request for it       | P0       |
// | CP-23 | Happy    | An ask with endTurn ends the turn after making room                     | P0       |
// | CP-24 | Error    | An empty summary is refused and asks for nothing                        | P1       |
// | CP-25 | Edge     | The ask kept last is the one applied                                    | P1       |
// | CP-26 | Happy    | A write ask goes through the drop strategy, the model's summary stands  | P1       |
// | CP-27 | Happy    | An ask under the drop strategy asks no summary and says nothing when there is room | P1 |
// | CP-28 | Edge     | An ask left by a cleared conversation asks for nothing after            | P2       |
// | CP-90 | Happy    | Compacting says so while the summary is asked, and stops saying it after | P1    |
// | CP-91 | Happy    | The summary is watched piece by piece as the model writes it             | P1    |

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jg/mo/internal/llm"
	"github.com/jg/mo/internal/tools"
)

func longHistory() []llm.Message {
	return []llm.Message{
		{Role: llm.RoleUser, Text: "fix the build"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{toolCall("c1", "read", `{"path":"a.txt"}`)}},
		{Role: llm.RoleTool, ToolCallID: "c1", Text: strings.Repeat("old output ", 50)},
		{Role: llm.RoleAssistant, Text: "fixed"},
	}
}

func TestCompaction(t *testing.T) {
	t.Run("CP-01 past compact_at the run compacts first and keeps the current turn", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- build fixed in a.txt"},
			{Role: llm.RoleAssistant, Text: "tests pass"},
		}}
		agent := newAgent(t, provider)
		onlyRead(t, agent)
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 800}
		agent.historyAtUsage = len(agent.History)
		var before, after int
		hooks := Hooks{OnCompact: func(b, a int) { before, after = b, a }}

		if err := agent.Run(context.Background(), "now run the tests", hooks); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 2 {
			t.Fatalf("requests = %d", len(provider.requests))
		}
		continued := provider.requests[1].Messages
		if len(continued) != 1 || !strings.Contains(continued[0].Text, "- build fixed in a.txt") || !strings.HasSuffix(continued[0].Text, "now run the tests") {
			t.Errorf("history after compaction = %+v", continued)
		}
		if before < 800 || after <= 0 || after >= before {
			t.Errorf("before = %d after = %d", before, after)
		}
	})

	t.Run("CP-02 a current turn too big to keep is summarized, its request kept", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- summary"},
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := newAgent(t, provider)
		agent.Window, agent.CompactAt = 100, 0.5
		agent.LastUsage = llm.Usage{InputTokens: 90}

		if err := agent.Run(context.Background(), strings.Repeat("huge prompt ", 100), Hooks{}); err != nil {
			t.Fatal(err)
		}

		continued := provider.requests[1].Messages
		if len(continued) != 1 || !strings.HasSuffix(continued[0].Text, continueWork) {
			t.Errorf("history after compaction = %+v", continued)
		}
		if !strings.Contains(continued[0].Text, currentRequestHeader+"huge prompt") {
			t.Errorf("the current request was lost: %q", continued[0].Text[:200])
		}
	})

	t.Run("CP-03 below compact_at nothing is compacted", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "ok"}}}
		agent := newAgent(t, provider)
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 700}
		agent.historyAtUsage = len(agent.History)

		if err := agent.Run(context.Background(), "hi", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 1 || len(provider.requests[0].Messages) != 5 {
			t.Errorf("requests = %d", len(provider.requests))
		}
	})

	t.Run("CP-04 an empty summary fails the compaction and keeps the history", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "  "}}}
		agent := newAgent(t, provider)
		agent.History = longHistory()

		err := agent.Compact(context.Background(), Hooks{})

		if err == nil || len(agent.History) != 4 {
			t.Errorf("err = %v history = %d", err, len(agent.History))
		}
	})

	t.Run("CP-15 an instruction goes under the summary prompt, which stays as it is; without one nothing is added", func(t *testing.T) {
		systems := func(instruction string) string {
			provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "- s"}}}
			agent := newAgent(t, provider)
			agent.History = longHistory()
			if err := agent.CompactWith(context.Background(), Hooks{}, instruction); err != nil {
				t.Fatal(err)
			}
			return provider.requests[0].System
		}

		with := systems("  keep the parser bug above all  ")
		without := systems("   ")

		if with != DefaultCompactPrompt+"\n\nThe user added the following instruction:\nkeep the parser bug above all" {
			t.Errorf("with:\n%s", with)
		}
		if without != DefaultCompactPrompt {
			t.Errorf("without:\n%s", without)
		}
	})

	t.Run("CP-16 /compact between turns sums everything up, the last turn too, and leaves only the summary", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "- all of it"}}}
		agent := newAgent(t, provider)
		agent.Window = 100000
		agent.History = append(longHistory(), llm.Message{Role: llm.RoleUser, Text: "small last turn"}, llm.Message{Role: llm.RoleAssistant, Text: "done"})

		err := agent.CompactWith(context.Background(), Hooks{}, "")

		transcript := provider.requests[0].Messages[0].Text
		if err != nil || len(agent.History) != 1 || !strings.Contains(agent.History[0].Text, "- all of it") || strings.Contains(agent.History[0].Text, continueWork) || !strings.Contains(transcript, "small last turn") {
			t.Errorf("err %v history %+v", err, agent.History)
		}
	})

	t.Run("CP-17 estimates take the bytes a token takes from the provider's last count; a count out of range is not taken", func(t *testing.T) {
		agent := newAgent(t, &scriptedProvider{})
		agent.System = strings.Repeat("s", 400)
		agent.Tools = tools.NewRegistry(tools.Env{WorkDir: t.TempDir()}, tools.Options{Disabled: allBuiltins()})
		agent.History = []llm.Message{{Role: llm.RoleUser, Text: strings.Repeat("u", 600)}, {Role: llm.RoleAssistant, Text: "reply"}}
		guessed := agent.estimate(agent.History[:1])

		agent.measure(llm.Usage{InputTokens: 500})
		measured := agent.estimate(agent.History[:1])
		agent.measure(llm.Usage{InputTokens: 10})
		ignored := agent.estimate(agent.History[:1])

		if guessed != 150 || measured != 300 || ignored != 300 {
			t.Errorf("guessed %d measured %d ignored %d", guessed, measured, ignored)
		}
	})

	t.Run("CP-05 the summary request carries the custom prompt and ends asking for it", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "- s"}}}
		agent := newAgent(t, provider)
		agent.History = longHistory()
		agent.CompactPrompt = "Summarize in Spanish."

		if err := agent.Compact(context.Background(), Hooks{}); err != nil {
			t.Fatal(err)
		}

		request := provider.requests[0]
		last := request.Messages[len(request.Messages)-1]
		if request.System != "Summarize in Spanish." || last.Role != llm.RoleUser || !strings.HasSuffix(last.Text, writeSummaryNow) {
			t.Errorf("system = %q last = %+v", request.System, last)
		}
	})

	t.Run("CP-06 compacting an empty conversation does nothing", func(t *testing.T) {
		provider := &scriptedProvider{}
		agent := newAgent(t, provider)

		if err := agent.Compact(context.Background(), Hooks{}); err != nil || len(provider.requests) != 0 {
			t.Errorf("err = %v requests = %d", err, len(provider.requests))
		}
	})
}

func TestCompactionTriggers(t *testing.T) {
	t.Run("CP-07 messages added since the last response count toward compaction", func(t *testing.T) {
		agent := newAgent(t, &scriptedProvider{})
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()[:3]
		agent.LastUsage = llm.Usage{InputTokens: 600}
		agent.historyAtUsage = 2
		agent.History[2].Text = strings.Repeat("x", 800)

		if !agent.WillCompact() {
			t.Errorf("used = %d, should compact", agent.ContextUsed())
		}
	})

	t.Run("CP-08 the summary request is a plain transcript without tools", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "- s"}}}
		agent := newAgent(t, provider)
		agent.History = longHistory()

		if err := agent.Compact(context.Background(), Hooks{}); err != nil {
			t.Fatal(err)
		}

		request := provider.requests[0]
		if len(request.Tools) != 0 || len(request.Messages) != 1 || request.Messages[0].Role != llm.RoleUser {
			t.Fatalf("request = %+v", request)
		}
		if !strings.Contains(request.Messages[0].Text, "Assistant called read") || !strings.Contains(request.Messages[0].Text, "Result: old output") {
			t.Errorf("transcript = %q", request.Messages[0].Text)
		}
	})

	t.Run("CP-09 a compaction that cannot shrink enough is not retried every request", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- s"},
			{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{toolCall("c1", "ls", `{}`)}},
			{Role: llm.RoleAssistant, Text: "done"},
		}}
		agent := newAgent(t, provider)
		agent.System = strings.Repeat("big system prompt ", 300)
		agent.Window, agent.CompactAt = 1000, 0.5

		if err := agent.Run(context.Background(), "go", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 3 {
			t.Errorf("requests = %d, want one summary and two turns", len(provider.requests))
		}
	})

	t.Run("CP-10 a failed auto compaction lets the turn go on and says so", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: ""},
			{Role: llm.RoleAssistant, Text: "answer"},
		}}
		agent := newAgent(t, provider)
		agent.Window, agent.CompactAt = 1000, 0.5
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 900}
		agent.historyAtUsage = len(agent.History)
		var notice string

		err := agent.Run(context.Background(), "next", Hooks{OnNotice: func(text string) { notice = text }})

		if err != nil || !strings.Contains(notice, "could not compact") {
			t.Errorf("err = %v notice = %q", err, notice)
		}
		if last := agent.History[len(agent.History)-1]; last.Text != "answer" {
			t.Errorf("last = %+v", last)
		}
	})

	t.Run("CP-11 without usage from the provider the size is estimated", func(t *testing.T) {
		agent := newAgent(t, &scriptedProvider{})
		agent.History = []llm.Message{{Role: llm.RoleUser, Text: strings.Repeat("x", 4000)}}

		if used := agent.ContextUsed(); used < 1000 {
			t.Errorf("used = %d", used)
		}
	})
}

func TestRepeatedCompaction(t *testing.T) {
	t.Run("CP-12 two full compactions in one turn do not nest their summaries", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- first summary"},
			{Role: llm.RoleAssistant, Text: "- second summary"},
		}}
		agent := newAgent(t, provider)
		agent.Window = 100
		agent.History = []llm.Message{{Role: llm.RoleUser, Text: strings.Repeat("big ", 200)}}
		agent.currentRequest = "the original request"

		for range 2 {
			if err := agent.Compact(context.Background(), Hooks{}); err != nil {
				t.Fatal(err)
			}
		}

		text := agent.History[0].Text
		if strings.Count(text, summaryHeader) != 1 || strings.Count(text, currentRequestHeader) != 1 {
			t.Errorf("nested summaries: %q", text)
		}
		if !strings.Contains(text, "second summary") || !strings.Contains(text, "the original request") {
			t.Errorf("text = %q", text)
		}
	})

	t.Run("CP-13 a full window compacts again even right after a failed attempt", func(t *testing.T) {
		agent := newAgent(t, &scriptedProvider{})
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 1000}
		agent.historyAtUsage = len(agent.History)
		agent.sizeAfterCompaction = 990

		if !agent.WillCompact() {
			t.Error("a full window should always compact")
		}
	})
}

func TestBudget(t *testing.T) {
	t.Run("CP-14 Budget lists the system prompt, then each tool the model sees", func(t *testing.T) {
		agent := newAgent(t, &scriptedProvider{})
		agent.System = strings.Repeat("x", 400)

		items := agent.Budget()

		if items[0].Name != "system prompt" || items[0].Tokens != 100 || len(items) != len(agent.Tools.Specs(nil))+1 {
			t.Errorf("items = %+v", items)
		}
		if items[1].Name != "tool bash" || items[1].Tokens == 0 {
			t.Errorf("first tool = %+v", items[1])
		}
	})
}

func TestCompactActivity(t *testing.T) {
	t.Run("CP-90 compacting says so while the summary is asked, and stops saying it after", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "- summary"}}}
		agent := newAgent(t, provider)
		agent.History = longHistory()
		var said []string

		err := agent.Compact(context.Background(), Hooks{OnActivity: func(text string) { said = append(said, text) }})

		if err != nil || len(said) != 2 || said[0] != "compacting the conversation" || said[1] != "" {
			t.Errorf("said = %q err = %v", said, err)
		}
	})
}

func TestCompactText(t *testing.T) {
	t.Run("CP-91 the summary is watched piece by piece as the model writes it", func(t *testing.T) {
		provider := &streamingProvider{replies: []streamedReply{{chunks: []string{"- one", "- two"}}}}
		agent := newAgent(t, provider)
		agent.History = longHistory()
		var seen []string

		err := agent.Compact(context.Background(), Hooks{OnCompactText: func(text string) { seen = append(seen, text) }})

		if err != nil || strings.Join(seen, "") != "- one- two" {
			t.Errorf("seen = %q err = %v", seen, err)
		}
	})
}

// allBuiltins are every built-in tool, to leave a registry without tools.
func allBuiltins() []string {
	var names []string
	for _, spec := range tools.NewRegistry(tools.Env{}, tools.Options{}).Specs(nil) {
		names = append(names, spec.Name)
	}
	return names
}

// indexAgent is an agent whose memory directory holds the memos named, in
// the global scope.
func indexAgent(t *testing.T, provider llm.Provider, memos map[string]string) *Agent {
	t.Helper()
	env := tools.Env{WorkDir: t.TempDir(), MemoryDir: t.TempDir()}
	global := filepath.Join(env.MemoryDir, "global")
	if err := os.MkdirAll(global, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, memo := range memos {
		if err := os.WriteFile(filepath.Join(global, name+".md"), []byte(memo), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Agent{Provider: provider, Tools: tools.NewRegistry(env, tools.Options{MaxOutput: 1000})}
}

func TestMemoIndexCompact(t *testing.T) {
	const ships = "---\nsummary: the release ships in march\npriority: 5\n---\n\nThe release moved to march.\n"

	t.Run("CP-18 with the index on it goes back into the history after a compaction", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- build fixed in a.txt"},
			{Role: llm.RoleAssistant, Text: "tests pass"},
		}}
		agent := indexAgent(t, provider, map[string]string{"ships": ships})
		agent.IndexOnCompact = true
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 800}
		agent.historyAtUsage = len(agent.History)

		if err := agent.Run(context.Background(), "now run the tests", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(messagesText(provider.requests[1].Messages), "global/ships: the release ships in march") {
			t.Errorf("index missing after compaction: %+v", provider.requests[1].Messages)
		}
	})

	t.Run("CP-19 with the index off compaction sends none of it", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- build fixed in a.txt"},
			{Role: llm.RoleAssistant, Text: "tests pass"},
		}}
		agent := indexAgent(t, provider, map[string]string{"ships": ships})
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 800}
		agent.historyAtUsage = len(agent.History)

		if err := agent.Run(context.Background(), "now run the tests", Hooks{}); err != nil {
			t.Fatal(err)
		}

		for _, request := range provider.requests {
			if strings.Contains(messagesText(request.Messages), "Index of memo summaries") {
				t.Errorf("sent with the index off: %+v", request.Messages)
			}
		}
	})

	t.Run("CP-20 no memo with a summary sends no index", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- build fixed in a.txt"},
			{Role: llm.RoleAssistant, Text: "tests pass"},
		}}
		agent := indexAgent(t, provider, map[string]string{"plain": "no frontmatter here"})
		agent.IndexOnCompact = true
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 800}
		agent.historyAtUsage = len(agent.History)

		if err := agent.Run(context.Background(), "now run the tests", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if strings.Contains(messagesText(provider.requests[1].Messages), "Index of memo summaries") {
			t.Errorf("index sent with no summaries: %+v", provider.requests[1].Messages)
		}
	})
}

func messagesText(messages []llm.Message) string {
	var texts []string
	for _, message := range messages {
		texts = append(texts, message.Text)
	}
	return strings.Join(texts, "\n")
}

// askToolAgent is an agent whose tools hold one that queues a compaction
// ask the way the ctx tool does, for tests of an ask's way through the
// loop: queue says what a call queues, its error ending the call as any
// tool's would.
func askToolAgent(t *testing.T, provider llm.Provider, queue func(*Agent) error) *Agent {
	t.Helper()
	agent := newAgent(t, provider)
	var others []string
	for _, name := range tools.BuiltinNames() {
		if name != "read" {
			others = append(others, name)
		}
	}
	ask := tools.Tool{
		Name:        "askcompact",
		Description: "queues a compaction ask",
		Schema:      json.RawMessage(`{"type":"object"}`),
		Run: func(_ context.Context, _ tools.Env, _ json.RawMessage) (string, error) {
			if err := queue(agent); err != nil {
				return "", err
			}
			return "queued", nil
		},
	}
	agent.Tools = tools.NewRegistry(tools.Env{WorkDir: agent.Tools.WorkDir()}, tools.Options{MaxOutput: 1000, Disabled: others, Extra: []tools.Tool{ask}})
	return agent
}

// askCompactCall is the model's call of the tool that queues an ask.
func askCompactCall() llm.Message {
	return llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{toolCall("q1", "askcompact", `{}`)}}
}

func TestCompactAsks(t *testing.T) {
	t.Run("CP-21 an ask of the model's compacts below compact_at, with its instruction", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			askCompactCall(),
			{Role: llm.RoleAssistant, Text: "- the parser bug"},
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := askToolAgent(t, provider, func(a *Agent) error {
			a.RequestCompact("keep the parser bug", false)
			return nil
		})
		agent.Window, agent.CompactAt = 1000, 0.75

		if err := agent.Run(context.Background(), "next task", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 3 {
			t.Fatalf("requests = %d", len(provider.requests))
		}
		if !strings.Contains(provider.requests[1].System, "keep the parser bug") {
			t.Errorf("summary system = %q", provider.requests[1].System)
		}
		continued := provider.requests[2].Messages
		if len(continued) != 1 || !strings.Contains(continued[0].Text, "- the parser bug") || !strings.HasSuffix(continued[0].Text, continueWork) {
			t.Errorf("history after the ask = %+v", continued)
		}
	})

	t.Run("CP-22 a write ask puts the model's summary in, asking no request for it", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			askCompactCall(),
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := askToolAgent(t, provider, func(a *Agent) error {
			return a.RequestSummary("- done by me", false)
		})
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		var cut ContextCut
		var before, after int
		hooks := Hooks{
			OnContextCut: func(got ContextCut) { cut = got },
			OnCompact:    func(b, a int) { before, after = b, a },
		}

		if err := agent.Run(context.Background(), "next task", hooks); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 2 {
			t.Fatalf("requests = %d, a write ask asks no summary", len(provider.requests))
		}
		given := provider.requests[1].Messages
		if len(given) != 1 || !strings.Contains(given[0].Text, "- done by me") || !strings.Contains(given[0].Text, currentRequestHeader+"next task") {
			t.Errorf("history after the write = %+v", given)
		}
		if !cut.AllGone || cut.Removed <= 0 {
			t.Errorf("cut = %+v", cut)
		}
		if before <= 0 || after <= 0 || after >= before {
			t.Errorf("before = %d after = %d", before, after)
		}
	})

	t.Run("CP-23 an ask with endTurn ends the turn after making room", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			askCompactCall(),
			{Role: llm.RoleAssistant, Text: "- the parser bug"},
		}}
		agent := askToolAgent(t, provider, func(a *Agent) error {
			a.RequestCompact("", true)
			return nil
		})
		agent.Window, agent.CompactAt = 1000, 0.75
		ended := 0
		agent.EndTurn = func(_, _ string, err error) {
			if err != nil {
				t.Errorf("turn ended with %v", err)
			}
			ended++
		}

		if err := agent.Run(context.Background(), "task done", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 2 {
			t.Errorf("requests = %d, the model is not asked again after an endTurn ask", len(provider.requests))
		}
		if len(agent.History) != 1 || !strings.Contains(agent.History[0].Text, "- the parser bug") {
			t.Errorf("history = %+v", agent.History)
		}
		if ended != 1 {
			t.Errorf("EndTurn called %d times", ended)
		}
	})

	t.Run("CP-24 an empty summary is refused and asks for nothing", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			askCompactCall(),
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := askToolAgent(t, provider, func(a *Agent) error {
			return a.RequestSummary("   ", false)
		})
		agent.Window, agent.CompactAt = 1000, 0.75

		if err := agent.Run(context.Background(), "hi", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 2 {
			t.Fatalf("requests = %d", len(provider.requests))
		}
		if len(agent.History) != 4 || !agent.History[2].IsError {
			t.Errorf("the refusal did not reach the model: %+v", agent.History)
		}
	})

	t.Run("CP-25 the ask kept last is the one applied", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			askCompactCall(),
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := askToolAgent(t, provider, func(a *Agent) error {
			a.RequestCompact("the first one", false)
			return a.RequestSummary("- mine", false)
		})
		agent.Window, agent.CompactAt = 1000, 0.75

		if err := agent.Run(context.Background(), "go", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 2 {
			t.Fatalf("requests = %d, the last ask is a write one, asking no summary", len(provider.requests))
		}
		given := provider.requests[1].Messages
		if len(given) != 1 || !strings.Contains(given[0].Text, "- mine") {
			t.Errorf("history after the write = %+v", given)
		}
	})

	t.Run("CP-26 a write ask goes through the drop strategy, the model's summary stands", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			askCompactCall(),
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := askToolAgent(t, provider, func(a *Agent) error {
			return a.RequestSummary("- kept by me", false)
		})
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.Strategy = StrategyDrop
		agent.History = longHistory()

		if err := agent.Run(context.Background(), "go", Hooks{}); err != nil {
			t.Fatal(err)
		}

		given := provider.requests[1].Messages
		if len(given) != 1 || !strings.Contains(given[0].Text, "- kept by me") {
			t.Errorf("history after the write = %+v", given)
		}
	})

	t.Run("CP-27 an ask under the drop strategy asks no summary and says nothing when there is room", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			askCompactCall(),
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := askToolAgent(t, provider, func(a *Agent) error {
			a.RequestCompact("keep everything", false)
			return nil
		})
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.Strategy = StrategyDrop
		agent.History = longHistory()
		var notice string

		if err := agent.Run(context.Background(), "go", Hooks{OnNotice: func(text string) { notice = text }}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 2 {
			t.Fatalf("requests = %d, the drop strategy asks no summary", len(provider.requests))
		}
		if notice != "" {
			t.Errorf("notice = %q, the context was under the target", notice)
		}
	})

	t.Run("CP-28 an ask left by a cleared conversation asks for nothing after", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "ok"}}}
		agent := newAgent(t, provider)
		onlyRead(t, agent)
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.RequestCompact("keep the parser bug", true)
		agent.Clear()

		if err := agent.Run(context.Background(), "hi", Hooks{}); err != nil {
			t.Fatal(err)
		}

		if len(provider.requests) != 1 || len(agent.History) != 2 {
			t.Errorf("requests = %d history = %+v", len(provider.requests), agent.History)
		}
	})
}
