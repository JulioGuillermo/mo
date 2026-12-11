package tools

// Test Traceability Table
// | ID    | Category | Description                                                             | Priority |
// | CT-01 | Happy    | status tells the state: used, window, percent, threshold, and when it does | P0       |
// | CT-02 | Edge     | status without a window, or with the auto compaction off, says so         | P1       |
// | CT-03 | Happy    | compact asks with its instruction; continue false ends the turn          | P0       |
// | CT-04 | Happy    | write asks with the model's summary; an empty one is refused             | P0       |
// | CT-05 | Edge     | With Compact and Write nil the tool is status alone                      | P1       |
// | CT-06 | Error    | An unknown action is refused, naming the actions                         | P2       |
// | CT-07 | Happy    | help explains each action, and one topic whole                           | P2       |
// | CT-08 | Edge     | Without a ContextView there is no ctx tool                               | P1       |
// | CT-09 | Happy    | The summary of a call is its action's name                               | P2       |

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jg/mo/internal/llm"
)

// ctxRecording is what a call asked the view to do, as the tool's tests read it.
type ctxRecording struct {
	asked []string
}

// ctxTestView is a ContextView over a recording: every ask goes into it.
func ctxTestView(rec *ctxRecording) *ContextView {
	return &ContextView{
		Usage: func() ContextUsage {
			return ContextUsage{Used: 50000, Window: 200000, CompactAt: 0.75}
		},
		Compact: func(instruction string, endTurn bool) {
			rec.asked = append(rec.asked, fmt.Sprintf("compact %q %v", instruction, endTurn))
		},
		Write: func(summary string, endTurn bool) error {
			if strings.TrimSpace(summary) == "" {
				return fmt.Errorf("write: the summary is empty")
			}
			rec.asked = append(rec.asked, fmt.Sprintf("write %q %v", summary, endTurn))
			return nil
		},
	}
}

func ctxTestRegistry(t *testing.T, view *ContextView) *Registry {
	t.Helper()
	return NewRegistry(Env{WorkDir: t.TempDir(), Context: view}, Options{MaxOutput: 1000})
}

func ctxTestRun(t *testing.T, registry *Registry, args string) (string, bool) {
	t.Helper()
	return registry.Run(context.Background(), llm.ToolCall{Name: "ctx", Args: json.RawMessage(args)})
}

func TestCtx(t *testing.T) {
	t.Run("CT-01 status tells the state: used, window, percent, threshold, and when it does", func(t *testing.T) {
		rec := &ctxRecording{}
		registry := ctxTestRegistry(t, ctxTestView(rec))
		output, isError := ctxTestRun(t, registry, `{"action":"status"}`)

		if isError || output != "50k of 200k tokens used (25%); the auto compaction does at 75% (150k)" {
			t.Errorf("output = %q, isError = %v", output, isError)
		}

		view := ctxTestView(rec)
		view.Usage = func() ContextUsage {
			return ContextUsage{Used: 190000, Window: 200000, CompactAt: 0.75, WillCompact: true}
		}
		output, isError = ctxTestRun(t, ctxTestRegistry(t, view), `{"action":"status"}`)
		if isError || !strings.Contains(output, "does at the next step") {
			t.Errorf("output = %q, isError = %v", output, isError)
		}
	})

	t.Run("CT-02 status without a window, or with the auto compaction off, says so", func(t *testing.T) {
		view := &ContextView{Usage: func() ContextUsage { return ContextUsage{Used: 800} }}
		output, _ := ctxTestRun(t, ctxTestRegistry(t, view), `{"action":"status"}`)
		if output != "800 tokens in use; the window is unknown, no auto compaction triggers" {
			t.Errorf("output = %q", output)
		}

		view.Usage = func() ContextUsage { return ContextUsage{Used: 800, Window: 200000} }
		output, _ = ctxTestRun(t, ctxTestRegistry(t, view), `{"action":"status"}`)
		if output != "800 of 200k tokens used (0%); the auto compaction is off" {
			t.Errorf("output = %q", output)
		}
	})

	t.Run("CT-03 compact asks with its instruction; continue false ends the turn", func(t *testing.T) {
		rec := &ctxRecording{}
		registry := ctxTestRegistry(t, ctxTestView(rec))

		output, isError := ctxTestRun(t, registry, `{"action":"compact","instruction":"keep the parser bug"}`)
		if isError || output != "compaction asked, it applies before the next request" {
			t.Errorf("output = %q, isError = %v", output, isError)
		}

		output, isError = ctxTestRun(t, registry, `{"action":"compact","continue":false}`)
		if isError || output != "compaction asked, it applies before the next request; the turn ends after it" {
			t.Errorf("output = %q, isError = %v", output, isError)
		}

		output, _ = ctxTestRun(t, registry, `{"action":"compact","continue":true}`)
		if strings.Contains(output, "turn ends") {
			t.Errorf("output = %q", output)
		}
		if len(rec.asked) != 3 || rec.asked[0] != `compact "keep the parser bug" false` || rec.asked[1] != `compact "" true` || rec.asked[2] != `compact "" false` {
			t.Errorf("asked = %q", rec.asked)
		}
	})

	t.Run("CT-04 write asks with the model's summary; an empty one is refused", func(t *testing.T) {
		rec := &ctxRecording{}
		registry := ctxTestRegistry(t, ctxTestView(rec))

		output, isError := ctxTestRun(t, registry, `{"action":"write","summary":"- the parser bug","continue":false}`)
		if isError || output != "summary asked, it takes the place of the history before the next request; the turn ends after it" {
			t.Errorf("output = %q, isError = %v", output, isError)
		}
		if len(rec.asked) != 1 || rec.asked[0] != `write "- the parser bug" true` {
			t.Errorf("asked = %q", rec.asked)
		}

		refused, isError := ctxTestRun(t, registry, `{"action":"write","summary":"  "}`)
		if !isError || !strings.Contains(refused, "the summary is empty") {
			t.Errorf("refused = %q, isError = %v", refused, isError)
		}
		if len(rec.asked) != 1 {
			t.Errorf("an empty summary was asked: %q", rec.asked)
		}
	})

	t.Run("CT-05 With Compact and Write nil the tool is status alone", func(t *testing.T) {
		view := &ContextView{Usage: func() ContextUsage { return ContextUsage{Used: 50000, Window: 200000, CompactAt: 0.75} }}
		registry := ctxTestRegistry(t, view)

		if _, isError := ctxTestRun(t, registry, `{"action":"status"}`); isError {
			t.Errorf("status was refused: %v", isError)
		}
		compact, isError := ctxTestRun(t, registry, `{"action":"compact"}`)
		if !isError || !strings.Contains(compact, "compacting is off in the settings") {
			t.Errorf("compact = %q, isError = %v", compact, isError)
		}
		write, isError := ctxTestRun(t, registry, `{"action":"write","summary":"- s"}`)
		if !isError || !strings.Contains(write, "compacting is off in the settings") {
			t.Errorf("write = %q, isError = %v", write, isError)
		}
	})

	t.Run("CT-06 An unknown action is refused, naming the actions", func(t *testing.T) {
		rec := &ctxRecording{}
		registry := ctxTestRegistry(t, ctxTestView(rec))
		output, isError := ctxTestRun(t, registry, `{"action":"nope"}`)

		if !isError || !strings.Contains(output, "status, compact, write or help") {
			t.Errorf("output = %q, isError = %v", output, isError)
		}
	})

	t.Run("CT-07 help explains each action, and one topic whole", func(t *testing.T) {
		rec := &ctxRecording{}
		registry := ctxTestRegistry(t, ctxTestView(rec))

		output, isError := ctxTestRun(t, registry, `{"action":"help"}`)
		if isError {
			t.Fatal(isError)
		}
		for _, each := range []string{"status:", "compact:", "write:", "continue:"} {
			if !strings.Contains(output, each) {
				t.Errorf("help lacks %q:\n%s", each, output)
			}
		}

		output, isError = ctxTestRun(t, registry, `{"action":"help","topic":"write"}`)
		if isError || !strings.HasPrefix(output, "make room with a summary") {
			t.Errorf("output = %q, isError = %v", output, isError)
		}
	})

	t.Run("CT-08 Without a ContextView there is no ctx tool", func(t *testing.T) {
		registry := NewRegistry(Env{WorkDir: t.TempDir()}, Options{})
		for _, spec := range registry.Specs(nil) {
			if spec.Name == ctxToolName {
				t.Error("ctx is declared without a ContextView")
			}
		}
	})

	t.Run("CT-09 The summary of a call is its action's name", func(t *testing.T) {
		rec := &ctxRecording{}
		registry := ctxTestRegistry(t, ctxTestView(rec))
		call := llm.ToolCall{Name: "ctx", Args: json.RawMessage(`{"action":"compact"}`)}

		if summary := registry.Summary(call); summary != "compact" {
			t.Errorf("summary = %q", summary)
		}
	})
}
