package agent

// Test Traceability Table
// | ID    | Category | Description                                                                             | Priority |
// | TI-01 | Happy    | After compacting the list goes back to the model as a note, and stays out of the summary | P0       |
// | TI-02 | Happy    | Every turn sends the list at the end, and the history keeps none of it                   | P0       |
// | TI-03 | Happy    | Off sends the list nowhere                                                               | P1       |
// | TI-04 | Edge     | A list with nothing left to do is not sent                                               | P1       |

import (
	"context"
	"strings"
	"testing"

	"github.com/jg/mo/internal/llm"
	"github.com/jg/mo/internal/tools"
)

// todoAgent is an agent with a task list holding what is given, as the todo
// tool would have left it.
func todoAgent(t *testing.T, provider llm.Provider, items ...tools.TodoItem) *Agent {
	t.Helper()
	agent := newAgent(t, provider)
	list := tools.NewTodos()
	if _, err := list.Set(items); err != nil {
		t.Fatal(err)
	}
	agent.Tools = tools.NewRegistry(tools.Env{WorkDir: agent.Tools.WorkDir(), Todos: list}, tools.Options{MaxOutput: 1000})
	return agent
}

func TestTodoInject(t *testing.T) {
	items := []tools.TodoItem{{Text: "read the code", Status: tools.TodoCompleted}, {Text: "write the tool", Status: tools.TodoInProgress}}

	t.Run("TI-01 after compacting the list goes back to the model as a note, and stays out of the summary", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- build fixed in a.txt"},
			{Role: llm.RoleAssistant, Text: "tests pass"},
		}}
		agent := todoAgent(t, provider, items...)
		agent.TodoInject = TodoInjectCompact
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 800}
		agent.historyAtUsage = len(agent.History)

		if err := agent.Run(context.Background(), "now run the tests", Hooks{}); err != nil {
			t.Fatal(err)
		}

		continued := provider.requests[1].Messages
		if len(continued) != 1 {
			t.Fatalf("history after compaction = %+v", continued)
		}
		if !strings.Contains(continued[0].Text, "Your task list is:") || !strings.Contains(continued[0].Text, "#2 [>] write the tool") {
			t.Errorf("note after compaction = %q", continued[0].Text)
		}
		if !strings.Contains(continued[0].Text, "- build fixed in a.txt") {
			t.Errorf("the summary was lost: %q", continued[0].Text)
		}
	})

	t.Run("TI-02 every turn sends the list at the end, and the history keeps none of it", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "ok"}, {Role: llm.RoleAssistant, Text: "ok"}}}
		agent := todoAgent(t, provider, items...)
		agent.TodoInject = TodoInjectTurn

		_ = agent.Run(context.Background(), "go on", Hooks{})
		_ = agent.Run(context.Background(), "and now", Hooks{})

		first, second := provider.requests[0].Messages, provider.requests[1].Messages
		if len(first) != 2 || first[1].Role != llm.RoleUser || !strings.Contains(first[1].Text, "#2 [>] write the tool") {
			t.Errorf("first request = %+v", first)
		}
		if len(second) != 4 || second[3].Role != llm.RoleUser || !strings.Contains(second[3].Text, "#2 [>] write the tool") {
			t.Errorf("second request = %+v", second)
		}
		// Sent at the end, never kept: nothing of it is in the history.
		for _, message := range agent.History {
			if strings.Contains(message.Text, "task list") {
				t.Errorf("history kept the list: %+v", agent.History)
			}
		}
	})

	t.Run("TI-03 off sends the list nowhere", func(t *testing.T) {
		provider := &scriptedProvider{replies: []llm.Message{
			{Role: llm.RoleAssistant, Text: "- build fixed in a.txt"},
			{Role: llm.RoleAssistant, Text: "ok"},
		}}
		agent := todoAgent(t, provider, items...)
		agent.Window, agent.CompactAt = 1000, 0.75
		agent.History = longHistory()
		agent.LastUsage = llm.Usage{InputTokens: 800}
		agent.historyAtUsage = len(agent.History)

		if err := agent.Run(context.Background(), "now run the tests", Hooks{}); err != nil {
			t.Fatal(err)
		}

		for _, request := range provider.requests {
			if strings.Contains(request.Messages[len(request.Messages)-1].Text, "task list") {
				t.Errorf("sent with the list off: %q", request.Messages[len(request.Messages)-1].Text)
			}
		}
	})

	t.Run("TI-04 a list with nothing left to do is not sent", func(t *testing.T) {
		done := []tools.TodoItem{{Text: "read the code", Status: tools.TodoCompleted}}
		provider := &scriptedProvider{replies: []llm.Message{{Role: llm.RoleAssistant, Text: "ok"}, {Role: llm.RoleAssistant, Text: "ok"}}}
		finished := todoAgent(t, provider, done...)
		finished.TodoInject = TodoInjectTurn
		empty := todoAgent(t, provider)
		empty.TodoInject = TodoInjectTurn

		if err := finished.Run(context.Background(), "go on", Hooks{}); err != nil {
			t.Fatal(err)
		}
		if err := empty.Run(context.Background(), "go on", Hooks{}); err != nil {
			t.Fatal(err)
		}

		sent := map[string][]llm.Message{"all done": provider.requests[0].Messages, "empty": provider.requests[1].Messages}
		for name, messages := range sent {
			if strings.Contains(messages[len(messages)-1].Text, "task list") {
				t.Errorf("%s sent the list: %q", name, messages[len(messages)-1].Text)
			}
		}
	})
}
