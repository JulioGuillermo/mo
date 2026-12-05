package tui

import (
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/jg/mo/internal/config"
)

// providerGlobal is the argument of /provider that saves the provider picked.
const providerGlobal = "global"

// providerPickedMsg is the session built with the provider picked for it alone.
type providerPickedMsg struct {
	session Session
	err     error
}

// switchProvider is /provider: a list of the providers mo knows or found, to
// use for this session. The one picked takes the model set for it, as at
// startup, and one with none set goes on to the models it lists. With global
// the pick is saved in the user's file, for the next sessions too; adding,
// editing and deleting providers stays in /providers.
func (m model) switchProvider(argument string) (tea.Model, tea.Cmd) {
	if argument != "" && argument != providerGlobal {
		return m.emit(m.printer.Note("usage: /provider for this session, /provider global to save it"))
	}
	kind := providerPicker
	if argument == providerGlobal {
		kind = providerPickerGlobal
	}
	m.settingsInFlight = true
	return m, tea.Batch(printText(m.printer.Note("looking for providers…")), loadSettings(m.session, kind))
}

// pickSessionProvider lists the providers to use, the one in use marked, and
// takes the one picked: for this session, or saved with global.
func (m model) pickSessionProvider(msg settingsLoadedMsg, global bool) (tea.Model, tea.Cmd) {
	cfg := config.UserSettings(msg.layer)
	chosen := m.session.Provider
	options := providerOptions(cfg, msg.findings, msg.layer.Provider)
	for i, option := range options {
		if option.Value == chosen {
			option.Key += "  ● in use"
			options[i] = option
		}
	}
	description := "the session takes the model set for the provider"
	if global {
		description = "saved for the next sessions too"
	}
	form := newForm(huh.NewGroup(
		huh.NewSelect[string]().Title("Provider").Description(description).
			Filtering(true).Options(options...).Value(&chosen),
	)).WithShowHelp(false)
	if list, ok := form.GetFocusedField().(*huh.Select[string]); ok && m.height > 0 {
		list.Height(min(len(options)+3, max(m.height-4, settingsMinHeight)))
	}
	next := func(m model) (tea.Model, tea.Cmd) {
		if global {
			return m.saveProviderChoice(msg, chosen)
		}
		if settings := providerSettingsFor(msg, cfg, chosen); settings.Model == "" && chosen != "" {
			// No model set for it: pick one of its models for the session.
			return m.chooseModel(settings, modelChoice{provider: chosen, current: "",
				back: func(m model) (tea.Model, tea.Cmd) { return m.pickSessionProvider(msg, global) },
				pick: func(m model, name string) (tea.Model, tea.Cmd) { return m.sessionProvider(chosen, name) }})
		}
		return m.sessionProvider(chosen, "")
	}
	back := func(m model) (tea.Model, tea.Cmd) {
		return m, printText(m.printer.Note("provider unchanged"))
	}
	return m.showSettings(&settingsScreen{form: form, next: next, back: back, help: modelsHelp})
}

// saveProviderChoice saves the provider picked as the one mo uses, in the
// user's file: a provider found and not set up yet comes along, and the top
// level model goes, so the model set for the provider is the one in use.
func (m model) saveProviderChoice(msg settingsLoadedMsg, chosen string) (tea.Model, tea.Cmd) {
	apply := func(layer config.Config) (config.Config, error) {
		layer.Provider, layer.Model = chosen, ""
		if found := findingFor(msg.findings, chosen); found != nil && found.Settings != nil {
			if _, known := config.Defaults().Providers[chosen]; !known {
				if _, saved := layer.Providers[chosen]; !saved {
					layer.Providers = withEntry(layer.Providers, chosen, *found.Settings)
				}
			}
		}
		return layer, nil
	}
	return m.saveOrWait(&settingsScreen{layer: msg.layer, apply: apply})
}

// sessionProvider puts the provider in use for this session, the files left
// as they are. The model set for the provider is the one in use, as at
// startup; name, when the provider has none set, is the one picked for the
// session alone.
func (m model) sessionProvider(name, model string) (tea.Model, tea.Cmd) {
	if name == m.session.Provider && (model == "" || model == m.session.Model) {
		return m, printText(m.printer.Note("provider unchanged"))
	}
	current := m.session
	if m.pendingSession != nil {
		current = *m.pendingSession
	}
	cfg := withoutPluginProviders(current.Config)
	cfg.Provider, cfg.Model = name, model
	m.settingsInFlight = true
	return m, func() tea.Msg {
		if current.Rebuild == nil {
			return providerPickedMsg{err: errors.New("this session cannot change its provider")}
		}
		session, err := current.Rebuild(cfg)
		return providerPickedMsg{session: session, err: err}
	}
}

// providerPicked puts the session with the provider picked in place, once the
// model ends its turn if it is working.
func (m model) providerPicked(msg providerPickedMsg) (tea.Model, tea.Cmd) {
	m.settingsInFlight = false
	if msg.err != nil {
		return m.emitError(fmt.Errorf("provider not changed: %w", msg.err))
	}
	note := fmt.Sprintf("provider %s · %s for this session · /provider global saves it", msg.session.Provider, shortModelName(msg.session.Model))
	if m.running {
		if m.pendingSession != nil {
			m.pendingSession.discard()
		}
		m.pendingSession = &msg.session
		return m.emit(m.printer.Note(note + " · it applies when the model ends this turn"))
	}
	takeOver(msg.session, m.session)
	updated, cmd := m.useSession(msg.session)
	return updated, tea.Batch(cmd, printText(m.printer.Note(note)))
}

// providerSettingsFor is the settings of a provider: what the config sets,
// preset or saved, or what was found of it.
func providerSettingsFor(msg settingsLoadedMsg, cfg config.Config, name string) config.ProviderConfig {
	if settings, ok := cfg.Providers[name]; ok {
		return settings
	}
	if found := findingFor(msg.findings, name); found != nil && found.Settings != nil {
		return *found.Settings
	}
	return config.ProviderConfig{}
}
