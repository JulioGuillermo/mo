package tui

// Test Traceability Table
// | ID    | Category | Description                                                                        | Priority |
// | VJ-01 | Happy    | The job viewer's header says how the job stands, the command its own coloured line, blank lines around it | P0 |
// | VJ-02 | Happy    | The command scrolls with the output, the header stays, and picking counts output lines only | P0       |

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/tools"
)

func jobViewer(t *testing.T, command string) model {
	t.Helper()
	m := conversationModel()
	m.session.WorkDir = t.TempDir()
	jobs := tools.NewJobs(t.TempDir())
	jobs.SetConversation("c1")
	t.Cleanup(jobs.Close)
	m.session.Agent = &agent.Agent{Tools: tools.NewRegistry(tools.Env{WorkDir: m.session.WorkDir, Jobs: jobs}, tools.Options{})}
	m.width, m.height = 100, 30

	status, _, err := jobs.Run(context.Background(), tools.Env{WorkDir: m.session.WorkDir, Jobs: jobs}, command, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	opened, _ := m.openViewer(status.ID)
	return opened.(model)
}

func TestViewJob(t *testing.T) {
	t.Run("VJ-01 the job viewer's header says how the job stands, the command its own coloured line, blank lines around it", func(t *testing.T) {
		m := jobViewer(t, "echo hello")
		raw := strings.Split(m.View().Content, "\n")
		rows := strings.Split(ansi.Strip(m.View().Content), "\n")

		if !strings.HasPrefix(rows[0], "Job 1 ") || !strings.Contains(rows[0], "done after") || strings.Contains(rows[0], "echo hello") {
			t.Errorf("header = %q", rows[0])
		}
		if rows[1] != "" || !strings.Contains(rows[2], "echo hello") || rows[3] != "" || !strings.Contains(rows[4], "hello") {
			t.Errorf("under the header: %q", rows[1:6])
		}
		if !strings.Contains(raw[2], "\x1b[") {
			t.Errorf("the command is not coloured: %q", raw[2])
		}
	})

	t.Run("VJ-02 the command scrolls with the output, the header stays, and picking counts output lines only", func(t *testing.T) {
		m := jobViewer(t, `for i in $(seq 1 60); do echo line$i; done`)
		rows := m.viewerRows()

		if m.viewer.top != max(3+60-rows, 0) || strings.Contains(ansi.Strip(m.View().Content), "echo line") {
			t.Errorf("following the end shows no command: top = %d", m.viewer.top)
		}
		if header := strings.Split(ansi.Strip(m.View().Content), "\n")[0]; !strings.HasPrefix(header, "Job 1 ") {
			t.Errorf("the header did not stay: %q", header)
		}

		atTop, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
		m = atTop.(model)
		if m.viewer.top != 0 {
			t.Errorf("home did not reach the top: %d", m.viewer.top)
		}
		drawn := strings.Split(ansi.Strip(m.View().Content), "\n")
		if !strings.Contains(drawn[2], "seq 1 60") || !strings.Contains(drawn[4], "line1") || !strings.Contains(drawn[len(drawn)-1], " 1-25/60") {
			t.Errorf("at the top: %q … %q", drawn[2], drawn[len(drawn)-1])
		}

		onCommand, _ := m.Update(tea.MouseClickMsg{X: 10, Y: 2, Button: tea.MouseLeft})
		if onCommand.(model).viewer.picking {
			t.Error("a click on the command picked no line")
		}
		clicked, _ := m.Update(tea.MouseClickMsg{X: 10, Y: 6, Button: tea.MouseLeft})
		if viewer := clicked.(model).viewer; !viewer.picking || viewer.pickFrom != 2 || viewer.pickTo != 2 {
			t.Errorf("a click on the second output line picked %+v", viewer)
		}
	})
}
