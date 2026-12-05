package tui

// Test Traceability Table
// | ID    | Category | Description                                                                                     | Priority |
// | PS-01 | Happy    | /provider lists the providers, the one in use marked; one with no model goes on to its models; the pick is for this session, no file changes | P0 |
// | PS-02 | Happy    | /provider global saves the provider in the user's file, the top level model left out             | P0       |
// | PS-03 | Happy    | A provider with a model set switches straight away, with no list of models                        | P1       |
// | PS-04 | Error    | /provider with another argument says how it is used                                               | P2       |

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/config"
)

// providerSwitchModel is mo on local providers: "local", set up with a model,
// "other", with none, and "ready", with one; the servers list their models.
// The session is on local, and the session rebuilt keeps the provider it is
// built with, and the model set for it, or the one given for the session.
func providerSwitchModel(t *testing.T) (model, *[]*config.Config) {
	t.Helper()
	first := modelServer(t, "qwen3-8b", "gemma-3-12b")
	second := modelServer(t, "llama-3-8b", "mistral-7b")
	user := fmt.Sprintf("provider = \"local\"\nmodel = \"gemma-3-12b\"\n[providers.local]\ntype = \"openai\"\nbase_url = %q\nmodel = \"qwen3-8b\"\n\n[providers.other]\ntype = \"openai\"\nbase_url = %q\n\n[providers.ready]\ntype = \"openai\"\nbase_url = %q\nmodel = \"llama-3-8b\"\n", first, second, second)
	m, _, reloaded := projectMenuModel(t, user, "")
	m.settings = nil
	m.session.Provider, m.session.Model = "local", "qwen3-8b"
	m.session.Config.Provider = "local"
	m.session.Config.Providers = map[string]config.ProviderConfig{
		"local": {Protocol: "openai", BaseURL: first},
		"other": {Protocol: "openai", BaseURL: second},
		"ready": {Protocol: "openai", BaseURL: second, Model: "llama-3-8b"},
	}
	m.session.Rebuild = func(cfg config.Config) (Session, error) {
		model := cfg.Model
		if model == "" {
			model = cfg.Providers[cfg.Provider].Model
		}
		return Session{Agent: &agent.Agent{}, Provider: cfg.Provider, Model: model, Config: cfg, WorkDir: m.session.WorkDir}, nil
	}
	return m, reloaded
}

func TestProviderSwitch(t *testing.T) {
	t.Run("PS-01 /provider lists the providers, the one in use marked; one with no model goes on to its models; the pick is for this session, no file changes", func(t *testing.T) {
		m, _ := providerSwitchModel(t)

		updated, cmd := m.runCommand("/provider")
		m = deliver(updated.(model), cmd, 3)
		list := ansi.Strip(m.settings.form.View())
		m = pick(t, m, "other")
		models := ansi.Strip(m.settings.form.View())
		m = pick(t, m, "mistral-7b")

		if !strings.Contains(list, "local") || !strings.Contains(list, "other") || !strings.Contains(list, "● in use") {
			t.Errorf("list:\n%s", list)
		}
		if !strings.Contains(models, "llama-3-8b") || !strings.Contains(models, "mistral-7b") {
			t.Errorf("models:\n%s", models)
		}
		if m.session.Provider != "other" || m.session.Model != "mistral-7b" {
			t.Errorf("session %s/%s", m.session.Provider, m.session.Model)
		}
		layer, _ := config.ReadUserLayer()
		if layer.Provider != "local" || layer.Model != "gemma-3-12b" || layer.Providers["local"].Model != "qwen3-8b" {
			t.Errorf("files changed: %+v", layer)
		}
	})

	t.Run("PS-02 /provider global saves the provider in the user's file, the top level model left out", func(t *testing.T) {
		m, _ := providerSwitchModel(t)

		updated, cmd := m.runCommand("/provider global")
		m = deliver(updated.(model), cmd, 3)
		m = pick(t, m, "other")

		layer, _ := config.ReadUserLayer()
		if layer.Provider != "other" || layer.Model != "" || layer.Providers["local"].Model != "qwen3-8b" {
			t.Errorf("saved %+v", layer)
		}
	})

	t.Run("PS-03 a provider with a model set switches straight away, with no list of models", func(t *testing.T) {
		m, _ := providerSwitchModel(t)

		updated, cmd := m.runCommand("/provider")
		m = deliver(updated.(model), cmd, 3)
		m = pick(t, m, "ready")

		if m.session.Provider != "ready" || m.session.Model != "llama-3-8b" || m.settings != nil {
			t.Errorf("session %s/%s, screen open %v", m.session.Provider, m.session.Model, m.settings != nil)
		}
	})

	t.Run("PS-04 /provider with another argument says how it is used", func(t *testing.T) {
		m, _ := providerSwitchModel(t)

		updated, _ := m.runCommand("/provider everywhere")

		after := updated.(model)
		if after.settings != nil || len(after.blocks) == 0 || !strings.Contains(after.blocks[len(after.blocks)-1].text, "/provider global to save it") {
			t.Errorf("blocks %+v", after.blocks)
		}
	})
}
