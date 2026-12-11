package tui

// Test Traceability Table
// | ID    | Category | Description                                                          | Priority |
// | EW-01 | Happy    | A long error line goes on under its JSON value, never past the width | P1       |
// | RS-01 | Happy    | A reasoning shows as one line, then whole after ctrl+o, and folds again | P0    |
// | RS-02 | Happy    | A click on the line of a reasoning opens only that one               | P1       |
// | RS-03 | Edge     | A run stopped while thinking keeps what was thought, folded           | P2       |
// | RS-04 | Happy    | Sending reasoning back is saved only when turned on                  | P1       |
// | RS-05 | Happy    | A click on the thinking being written opens it, and folds it again   | P1       |
// | RZ-01 | Happy    | After a resize what was printed is drawn again at the new width, once | P0      |
// | RZ-02 | Edge     | Output that uploads kitty images is not drawn again                  | P1       |

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/config"
	"github.com/jg/mo/internal/llm"
)

func conversationModel() model {
	m, _ := menuModel()
	m.settings = nil
	return m
}

func shown(m model) string {
	text, _ := m.transcript()
	return ansi.Strip(text)
}

func TestReasoningBlocks(t *testing.T) {
	t.Run("RS-01 a reasoning shows as one line, then whole after ctrl+o, and folds again", func(t *testing.T) {
		m := conversationModel()
		updated, _ := m.Update(reasoningMsg("first idea\nsecond idea"))
		m = updated.(model)
		folded := shown(m)

		opened, _ := m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
		refolded, _ := opened.(model).Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})

		if !strings.Contains(folded, "▸ reasoning · 2 lines") || strings.Contains(folded, "second idea") {
			t.Errorf("folded:\n%s", folded)
		}
		if !strings.Contains(shown(opened.(model)), "second idea") || strings.Contains(shown(refolded.(model)), "second idea") {
			t.Errorf("opened:\n%s\nrefolded:\n%s", shown(opened.(model)), shown(refolded.(model)))
		}
	})

	t.Run("RS-02 a click on the line of a reasoning opens only that one", func(t *testing.T) {
		m := conversationModel()
		for _, msg := range []tea.Msg{printMsg("hello"), reasoningMsg("alpha"), printMsg("answer"), reasoningMsg("beta")} {
			updated, _ := m.Update(msg)
			m = updated.(model)
		}
		row := -1
		lines := strings.Split(shown(m), "\n")
		for i, line := range lines {
			if strings.Contains(line, "▸") {
				row = i
				break
			}
		}
		conversation := m.conversation(m.height - 1)
		row -= conversation.YOffset()

		updated := mouseClick(m, 3, row)

		after := shown(updated.(model))
		if !strings.Contains(after, "alpha") || strings.Contains(after, "beta\n") || updated.(model).blocks[3].open {
			t.Errorf("after the click:\n%s", after)
		}
	})

	t.Run("RS-03 a run stopped while thinking keeps what was thought, folded", func(t *testing.T) {
		m := conversationModel()
		m.running, m.cancel = true, func() {}
		m.reasoning = "half a thought"

		updated, _ := m.finishRun(errors.New("boom"))

		after := updated.(model)
		if len(after.blocks) != 1 || after.blocks[0].reasoning != "half a thought" || after.blocks[0].open {
			t.Errorf("blocks = %+v", after.blocks)
		}
	})

	t.Run("RS-05 a click on the thinking being written opens it, and folds it again", func(t *testing.T) {
		m := conversationModel()
		m.width, m.height = 100, 40
		m.running = true
		m = streaming(m, llm.Event{Kind: llm.EventReasoning, Text: "alpha\nbeta\ngamma\ndelta\necho\nfox"})

		// The thinking shows at the head of the reply being written: folded,
		// its last lines only; a click on its line opens it whole, and a
		// click on the same line folds it again.
		thoughtLine := func(m model) int {
			t.Helper()
			for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
				if strings.Contains(line, "thinking…") {
					return y
				}
			}
			t.Fatalf("no thinking line on screen:\n%s", ansi.Strip(m.View().Content))
			return -1
		}

		if strings.Contains(ansi.Strip(m.View().Content), "alpha") {
			t.Errorf("the thinking is not folded:\n%s", ansi.Strip(m.View().Content))
		}

		opened := mouseClick(m, 3, thoughtLine(m)).(model)
		if !strings.Contains(ansi.Strip(opened.View().Content), "alpha") {
			t.Errorf("the click did not open it:\n%s", ansi.Strip(opened.View().Content))
		}

		refolded := mouseClick(opened, 3, thoughtLine(opened)).(model)
		if strings.Contains(ansi.Strip(refolded.View().Content), "alpha") {
			t.Errorf("the click did not fold it again:\n%s", ansi.Strip(refolded.View().Content))
		}
	})

	t.Run("RS-04 sending reasoning back is saved only when it is not this turn's, the default", func(t *testing.T) {
		file := config.Config{Provider: "llama-server"}
		untouched, _ := newSettingsDraft(file).applyTo(file, nil)
		all := newSettingsDraft(file)
		all.keepReasoning = string(config.ReasoningAll)
		on, _ := all.applyTo(file, nil)
		back := newSettingsDraft(file)
		back.keepReasoning = string(config.ReasoningTurn)
		same, _ := back.applyTo(file, nil)

		if untouched.Context.KeepReasoning != "" || on.Context.KeepReasoning != config.ReasoningAll || same.Context.KeepReasoning != "" {
			t.Errorf("untouched = %q on = %q same = %q", untouched.Context.KeepReasoning, on.Context.KeepReasoning, same.Context.KeepReasoning)
		}
	})
}

func TestResize(t *testing.T) {
	t.Run("RZ-01 after a resize what was printed is drawn again at the new width, once", func(t *testing.T) {
		m := conversationModel()
		m.width = 80
		m.printer.setWidth(80)
		updated, _ := m.Update(drawMsg(func() string { return m.printer.User("hi") }))
		m = updated.(model)
		before := ansi.StringWidth(m.blocks[0].text)

		first, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		second, _ := first.(model).Update(tea.WindowSizeMsg{Width: 140, Height: 40})
		stale, _ := second.(model).Update(redrawMsg(1))
		staleWidth := ansi.StringWidth(stale.(model).blocks[0].text)
		redrawn, _ := stale.(model).Update(redrawMsg(second.(model).redraws))

		if before != 80 || staleWidth != 80 || ansi.StringWidth(strings.Split(redrawn.(model).blocks[0].text, "\n")[1]) != redrawn.(model).mainWidth() {
			t.Errorf("before = %d stale = %d after = %q", before, staleWidth, redrawn.(model).blocks[0].text)
		}
	})

	t.Run("RZ-02 output that uploads kitty images is not drawn again", func(t *testing.T) {
		m := conversationModel()

		updated, cmd := m.Update(drawMsg(func() string { return "\x1b_Ga=t;AAAA\x1b\\picture" }))

		if updated.(model).blocks[0].draw != nil || cmd == nil || updated.(model).blocks[0].text != "picture" {
			t.Errorf("block = %+v", updated.(model).blocks[0])
		}
	})
}

func TestErrorWrap(t *testing.T) {
	t.Run("EW-01 a long error line goes on under its JSON value, never past the width", func(t *testing.T) {
		text := "✗ 400 Bad Request: [{\n  \"error\": {\n    \"message\": \"Function call is missing a thought_signature in functionCall parts. This is required for tools to work correctly\",\n  }\n}]"

		wrapped := hangingWrap(text, 60)

		lines := strings.Split(wrapped, "\n")
		for _, line := range lines {
			if len([]rune(line)) > 60 {
				t.Errorf("too long: %q", line)
			}
		}
		if !strings.HasPrefix(lines[3], strings.Repeat(" ", 15)+"thought_signature") && !strings.HasPrefix(lines[3], strings.Repeat(" ", 15)) {
			t.Errorf("not aligned:\n%s", wrapped)
		}
		if strings.Join(strings.Fields(wrapped), " ") != strings.Join(strings.Fields(text), " ") {
			t.Errorf("text changed:\n%s", wrapped)
		}
	})
}
