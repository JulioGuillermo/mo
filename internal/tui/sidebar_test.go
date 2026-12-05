package tui

// Test Traceability Table
// | ID    | Category | Description                                                          | Priority |
// | SB-01 | Happy    | A wide terminal shows tasks and jobs beside the conversation, narrower | P0     |
// | SB-02 | Happy    | A narrow terminal, /sidebar or the setting off keep the tasks above the input | P1 |
// | SB-03 | Happy    | A job ending while idle starts a turn; while working it is only noted | P0       |
// | SB-04 | Happy    | After a stop, /jobs tell lets the model hear the jobs that ended      | P1       |
// | SB-06 | Happy    | on shows the panel in a narrow terminal while the conversation keeps its minimum; /sidebar alone turns it on and off | P0 |
// | SB-07 | Edge     | /sidebar takes auto, on, off or width and suggests them; anything else only gets a note | P1 |
// | SB-05 | Happy    | A job that ended in a turn stopped with esc still starts a turn, with a note | P0 |
// | SB-08 | Happy    | /sidebar width sets the panel's columns for the session; alone it says them and where they come from | P0 |
// | SB-09 | Happy    | /sidebar width N global or project keeps it in that file, the default left out | P0 |
// | SB-10 | Edge     | A width out of range, or another place, gets a note and changes nothing  | P1       |
// | SB-11 | Happy    | /sidebar suggests width, then widths, then where to keep it              | P2       |
// | SB-12 | Happy    | Settings › Side panel width saves the columns, the default left out; out of range is refused | P1 |
// | SB-13 | Edge     | A long state line is cut to the conversation's width, esc to stop kept, the panel where it was | P0 |

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/config"
	"github.com/jg/mo/internal/tools"
)

func sidebarModel(t *testing.T, width int) model {
	t.Helper()
	m := conversationModel()
	jobs := tools.NewJobs(t.TempDir())
	jobs.SetConversation("c1")
	t.Cleanup(jobs.Close)
	todos := tools.NewTodos()
	m.session.Agent = &agent.Agent{Tools: tools.NewRegistry(tools.Env{WorkDir: t.TempDir(), Jobs: jobs, Todos: todos}, tools.Options{})}
	m.width, m.height = width, 30
	m.printer.setWidth(m.mainWidth())
	setTodos(t, todos,
		tools.TodoItem{Text: "read the code", Status: "completed"},
		tools.TodoItem{Text: "write the sidebar with a long task name that wraps", Status: "in_progress"})
	_, _ = jobs.Start(tools.Env{WorkDir: t.TempDir()}, "sleep 30")
	return m
}

func TestSidebar(t *testing.T) {
	t.Run("SB-13 a long state line is cut to the conversation's width, esc to stop kept, the panel where it was", func(t *testing.T) {
		m := sidebarModel(t, 140)
		panelColumn := func(m model) int {
			for _, row := range strings.Split(ansi.Strip(m.View().Content), "\n") {
				if at := strings.Index(row, "Tasks  1/2"); at >= 0 {
					return ansi.StringWidth(row[:at])
				}
			}
			return -1
		}
		before := panelColumn(m)
		m.running, m.runStarted = true, time.Now()
		m.waitingFor = strings.Repeat("a very long thing to wait for ", 10)

		after := panelColumn(m)
		line := ansi.Strip(m.stateLine(m.currentState(), " · esc to stop"))

		if before < 0 || after != before {
			t.Errorf("the panel moved from column %d to %d", before, after)
		}
		if ansi.StringWidth(line) > m.mainWidth() || !strings.HasSuffix(line, "… · esc to stop") {
			t.Errorf("state line %q, %d wide of %d", line, ansi.StringWidth(line), m.mainWidth())
		}
	})

	t.Run("SB-01 a wide terminal shows tasks and jobs beside the conversation, narrower", func(t *testing.T) {
		m := sidebarModel(t, 140)

		view := steady(ansi.Strip(m.View().Content))

		for _, want := range []string{"Tasks  1/2", "✓ read the code", "◐ write the sidebar", "that wraps", "Jobs", "◜ 1 sleep 30", "running"} {
			if !strings.Contains(view, want) {
				t.Errorf("missing %q", want)
			}
		}
		if m.mainWidth() != 140-config.DefaultSidebarWidth-1 || strings.Contains(ansi.Strip(m.bottom()), "todo 1/2") {
			t.Errorf("main width = %d", m.mainWidth())
		}
	})

	t.Run("SB-02 a narrow terminal, /sidebar or the setting off keep the tasks above the input", func(t *testing.T) {
		narrow := sidebarModel(t, 90)
		toggled, _ := sidebarModel(t, 140).runCommand("/sidebar")
		off := sidebarModel(t, 140)
		off.session.Config.Render.Sidebar = sidebarOff

		for name, m := range map[string]model{"narrow": narrow, "toggled": toggled.(model), "off": off} {
			if m.sidebarShown() || !strings.Contains(ansi.Strip(m.bottom()), "todo 1/2") || m.mainWidth() != m.width {
				t.Errorf("%s: sidebar shown = %v", name, m.sidebarShown())
			}
		}
	})

	t.Run("SB-06 on shows the panel in a narrow terminal while the conversation keeps its minimum; /sidebar alone turns it on and off", func(t *testing.T) {
		vertical := sidebarModel(t, 80)
		vertical.session.Config.Render.Sidebar = sidebarOn
		tooNarrow := sidebarModel(t, config.DefaultSidebarWidth+mainMinWidth)
		tooNarrow.session.Config.Render.Sidebar = sidebarOn
		turnedOn, _ := sidebarModel(t, 90).runCommand("/sidebar")
		turnedOff, _ := turnedOn.(model).runCommand("/sidebar")

		if !vertical.sidebarShown() || vertical.mainWidth() != 80-config.DefaultSidebarWidth-1 || !strings.Contains(steady(ansi.Strip(vertical.View().Content)), "Tasks  1/2") {
			t.Errorf("on in 80 columns: shown = %v main = %d", vertical.sidebarShown(), vertical.mainWidth())
		}
		if tooNarrow.sidebarShown() {
			t.Error("on left the conversation narrower than its minimum")
		}
		if !turnedOn.(model).sidebarShown() || turnedOff.(model).sidebarShown() || turnedOff.(model).sidebarSession != sidebarOff {
			t.Errorf("/sidebar: on = %v off = %v", turnedOn.(model).sidebarShown(), turnedOff.(model).sidebarShown())
		}
	})

	t.Run("SB-07 /sidebar takes auto, on, off or width and suggests them; anything else only gets a note", func(t *testing.T) {
		m := sidebarModel(t, 140)
		auto, _ := m.runCommand("/sidebar auto")
		wrong, _ := m.runCommand("/sidebar maybe")
		m.input.SetValue("/sidebar ")

		var names []string
		for _, suggestion := range m.suggestions() {
			names = append(names, suggestion.name)
		}

		if auto.(model).sidebarSession != sidebarAuto || !auto.(model).sidebarShown() || wrong.(model).sidebarSession != "" {
			t.Errorf("auto = %q wrong = %q", auto.(model).sidebarSession, wrong.(model).sidebarSession)
		}
		if strings.Join(names, ",") != "sidebar width ,sidebar auto,sidebar on,sidebar off" {
			t.Errorf("suggestions = %v", names)
		}
	})

	t.Run("SB-03 a job ending while idle starts a turn; while working it is only noted", func(t *testing.T) {
		idle := sidebarModel(t, 140)
		jobs := idle.jobs()
		ended := make(chan tools.JobStatus, 1)
		jobs.OnEnd(func(status tools.JobStatus) { ended <- status })
		_, _ = jobs.Start(tools.Env{WorkDir: t.TempDir()}, "exit 2")
		var status tools.JobStatus
		select {
		case status = <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("the job did not end")
		}
		working := idle
		working.running = true

		reacting, _ := idle.Update(jobEndedMsg(status))
		noted, cmd := working.Update(jobEndedMsg(status))

		if !reacting.(model).running || !strings.Contains(shown(reacting.(model)), "failed with exit 2") {
			t.Errorf("idle: running = %v", reacting.(model).running)
		}
		if cmd != nil || !strings.Contains(shown(noted.(model)), "failed with exit 2") {
			t.Error("a job ending mid-turn started something")
		}
	})
}

func TestTellJobs(t *testing.T) {
	t.Run("SB-04 after a stop, /jobs tell lets the model hear the jobs that ended; nothing new, no turn", func(t *testing.T) {
		m := sidebarModel(t, 140)
		jobs := m.jobs()
		ended := make(chan tools.JobStatus, 1)
		jobs.OnEnd(func(status tools.JobStatus) { ended <- status })
		_, _ = jobs.Start(tools.Env{WorkDir: t.TempDir()}, "exit 1")
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("the job did not end")
		}
		listed, _ := m.runCommand("/jobs")
		panel := ansi.Strip(m.sidebar(30))

		told, _ := m.runCommand("/jobs tell")
		_ = jobs.TakeEnded()
		nothing, _ := m.runCommand("/jobs tell")

		if !strings.Contains(shown(listed.(model)), "the model was not told yet") || !strings.Contains(panel, "/jobs tell") {
			t.Errorf("listed:\n%s", shown(listed.(model)))
		}
		if !told.(model).running || nothing.(model).running || !strings.Contains(shown(nothing.(model)), "no job ended") {
			t.Errorf("told running = %v nothing running = %v", told.(model).running, nothing.(model).running)
		}
	})
}

func TestJobsAfterStop(t *testing.T) {
	t.Run("SB-05 a job that ended in a turn stopped with esc still starts a turn, with a note", func(t *testing.T) {
		m := sidebarModel(t, 140)
		jobs := m.jobs()
		ended := make(chan tools.JobStatus, 1)
		jobs.OnEnd(func(status tools.JobStatus) { ended <- status })
		_, _ = jobs.Start(tools.Env{WorkDir: t.TempDir()}, "exit 0")
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("the job did not end")
		}
		m.running, m.cancel = true, func() {}

		stopped, cmd := m.finishRun(context.Canceled)

		if !stopped.(model).running || cmd == nil {
			t.Fatal("no turn started after esc")
		}
		var noted bool
		for _, each := range cmd().(tea.BatchMsg) {
			if each == nil {
				continue
			}
			if text, ok := each().(printMsg); ok && strings.Contains(string(text), "the model goes on to hear of it") {
				noted = true
			}
		}
		if !noted {
			t.Error("no note said why the model goes on")
		}
	})
}

func TestSidebarSections(t *testing.T) {
	t.Run("a section shows once it has something; with nothing, one line says so", func(t *testing.T) {
		m := sidebarModel(t, 140)
		withJob := ansi.Strip(m.sidebar(30))
		m.todoStore().Restore(nil)
		onlyJob := ansi.Strip(m.sidebar(30))
		m.session.Agent = &agent.Agent{}
		empty := ansi.Strip(m.sidebar(30))

		if !strings.Contains(withJob, "Tasks") || !strings.Contains(withJob, "Jobs") {
			t.Errorf("with tasks and a job:\n%s", withJob)
		}
		if strings.Contains(onlyJob, "Tasks") || strings.Contains(onlyJob, "none yet") || !strings.Contains(onlyJob, "Jobs") {
			t.Errorf("only a job:\n%s", onlyJob)
		}
		if strings.Contains(empty, "Jobs") || strings.Contains(empty, "UIs") || !strings.Contains(empty, "no tasks, jobs or interfaces yet") {
			t.Errorf("empty:\n%s", empty)
		}
	})

	t.Run("SB-08 /sidebar width sets the panel's columns for the session; alone it says them and where they come from", func(t *testing.T) {
		m := sidebarModel(t, 140)
		before := m.widthNote(sidebarSize)

		updated, _ := m.runCommand("/sidebar width 50")
		m = updated.(model)

		if !strings.Contains(before, "36 columns, from the default") || m.sidebarWidth() != 50 || m.mainWidth() != 140-50-1 || !strings.Contains(m.widthNote(sidebarSize), "from this session") {
			t.Errorf("before %q now %d main %d note %q", before, m.sidebarWidth(), m.mainWidth(), m.widthNote(sidebarSize))
		}
		if line := strings.Split(ansi.Strip(m.View().Content), "\n")[0]; ansi.StringWidth(line) > 140 {
			t.Errorf("a row is %d wide", ansi.StringWidth(line))
		}
	})

	t.Run("SB-09 /sidebar width N global or project keeps it in that file, the default left out", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", home)
		t.Setenv("HOME", home)
		m := sidebarModel(t, 140)
		m.session.WorkDir = t.TempDir()

		updated, _ := m.runCommand("/sidebar width 44 global")
		globalErr := saveWidth(sidebarSize, m.session.WorkDir, scopeGlobal, 44)
		global, _ := config.ReadUserLayer()
		projectErr := saveWidth(sidebarSize, m.session.WorkDir, scopeProject, 30)
		inProject, _ := config.ReadProject(m.session.WorkDir)
		saveWidth(sidebarSize, m.session.WorkDir, scopeGlobal, config.DefaultSidebarWidth)
		reset, _ := config.ReadUserLayer()

		if updated.(model).sidebarWidth() != 44 || globalErr != nil || projectErr != nil {
			t.Fatalf("width %d errors %v %v", updated.(model).sidebarWidth(), globalErr, projectErr)
		}
		if global.Render.SidebarWidth != 44 || inProject.Layer.Render.SidebarWidth != 30 || reset.Render.SidebarWidth != 0 {
			t.Errorf("global %d project %d reset %d", global.Render.SidebarWidth, inProject.Layer.Render.SidebarWidth, reset.Render.SidebarWidth)
		}
	})

	t.Run("SB-10 a width out of range, or another place, gets a note and changes nothing", func(t *testing.T) {
		m := sidebarModel(t, 140)

		for _, typed := range []string{"/sidebar width 5", "/sidebar width wide", "/sidebar width 40 everywhere"} {
			updated, _ := m.runCommand(typed)
			if updated.(model).sidebarWidth() != config.DefaultSidebarWidth {
				t.Errorf("%s set %d", typed, updated.(model).sidebarWidth())
			}
		}
	})

	t.Run("SB-11 /sidebar suggests width, then widths, then where to keep it", func(t *testing.T) {
		m := sidebarModel(t, 140)
		names := func(typed string) []string {
			m.input.SetValue(typed)
			var found []string
			for _, each := range m.suggestions() {
				found = append(found, each.name)
			}
			return found
		}

		first, widths, scopes := names("/sidebar w"), names("/sidebar width "), names("/sidebar width 44 ")

		if len(first) != 1 || first[0] != "sidebar width " || len(widths) == 0 || widths[0] != "sidebar width 36 " {
			t.Errorf("first %q widths %q", first, widths)
		}
		if strings.Join(scopes, ",") != "sidebar width 44 session,sidebar width 44 global,sidebar width 44 project" {
			t.Errorf("scopes %q", scopes)
		}
	})

	t.Run("SB-12 settings › side panel width saves the columns, the default left out; out of range is refused", func(t *testing.T) {
		base := config.Config{Provider: "llama-server"}
		untouched, _ := newSettingsDraft(base).applyTo(base, nil)
		draft := newSettingsDraft(base)
		draft.sidebarWidth = "48"
		wider, err := draft.applyTo(base, nil)
		draft.sidebarWidth = "500"
		_, refused := draft.applyTo(base, nil)

		if untouched.Render.SidebarWidth != 0 || err != nil || wider.Render.SidebarWidth != 48 || refused == nil {
			t.Errorf("untouched %d wider %d err %v refused %v", untouched.Render.SidebarWidth, wider.Render.SidebarWidth, err, refused)
		}
	})
}
