package agent

// Test Traceability Table
// | ID    | Category | Description                                                              | Priority |
// | PR-01 | Happy    | The prompt holds the working directory; an empty index adds no memories | P1       |
// | PR-02 | Happy    | The index goes into the prompt after the facts, before the instructions | P1       |

import (
	"strings"
	"testing"
)

func TestSystemPrompt(t *testing.T) {
	t.Run("PR-01 the prompt holds the working directory; an empty index adds no memories", func(t *testing.T) {
		prompt := SystemPrompt("", "/work/app", nil, "")

		if !strings.Contains(prompt, "Working directory: /work/app") || strings.Contains(strings.ToLower(prompt), "memor") {
			t.Errorf("prompt = %q", prompt)
		}
	})

	t.Run("PR-02 the index goes into the prompt after the facts, before the instructions", func(t *testing.T) {
		index := "Index of memo summaries (memory tool):\nwork/app: ships in march"
		prompt := SystemPrompt("", "/w", []Instruction{{Path: "/w/AGENTS.md", Text: "Run go test."}}, index)

		facts, idx, files := strings.Index(prompt, "Working directory: /w"), strings.Index(prompt, index), strings.Index(prompt, "<instructions")
		if facts < 0 || facts > idx || idx > files {
			t.Errorf("prompt = %q", prompt)
		}
	})
}
