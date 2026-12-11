package main

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"sync"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/config"
	"github.com/jg/mo/internal/mcphub"
	"github.com/jg/mo/internal/peers"
	"github.com/jg/mo/internal/permissions"
	"github.com/jg/mo/internal/plugins"
	"github.com/jg/mo/internal/skills"
	"github.com/jg/mo/internal/team"
	"github.com/jg/mo/internal/tools"
	"github.com/jg/mo/internal/tui"
	"github.com/jg/mo/internal/web"
)

type sessionChoice struct {
	provider string
	model    string
	yes      bool
}

// extensions are what a run loads once and keeps across settings changes.
// The MCP servers and the plugins are the exception: they load again when
// their settings change.
type extensions struct {
	mcp *mcphub.Hub
	// connecting is the first connection to the MCP servers, made while the
	// provider is chosen; mcp is unset until it is taken.
	connecting *pendingHub
	plugins    *plugins.Set
	pluginSets *openPlugins
	hubs       *openHubs
	// jobs are the background jobs of the whole run, kept across settings
	// changes; nil when mo answers once.
	jobs *tools.Jobs
	// titles renames the conversation from the title tool; nil when mo
	// answers once.
	titles *tools.Titles
	// todos is the task list of the conversation, kept across settings
	// changes; one of its own when mo answers once.
	todos *tools.Todos
	// asides are the side questions /btw asks, for btw_log; nil when mo
	// answers once.
	asides *tools.Asides
	// recall searches memories and saved conversations.
	recall *tools.Recall
	// uis are the interfaces the model draws; nil when mo answers once.
	uis *tools.UIs
	// team runs the subagents; nil when mo answers once.
	team *team.Team
	// peers are the other mo instances; nil when mo answers once.
	peers *peers.Node
}

// pendingHub is a connection to the MCP servers being made in the
// background; get waits for it.
type pendingHub struct {
	once  sync.Once
	ready chan *mcphub.Hub
	hub   *mcphub.Hub
	hubs  *openHubs
}

// connectInBackground starts connecting so the provider is chosen
// meanwhile.
func connectInBackground(connect func() *mcphub.Hub, hubs *openHubs) *pendingHub {
	pending := &pendingHub{ready: make(chan *mcphub.Hub, 1), hubs: hubs}
	go func() { pending.ready <- connect() }()
	return pending
}

func (p *pendingHub) get() *mcphub.Hub {
	p.once.Do(func() {
		p.hub = <-p.ready
		p.hubs.mu.Lock()
		if p.hubs.current == nil && !p.hubs.closed {
			p.hubs.current = p.hub
		}
		p.hubs.mu.Unlock()
	})
	return p.hub
}

// openHubs holds the MCP connection in use. A new one replaces it, and once
// the run has closed it, any later one is closed as it arrives.
type openHubs struct {
	mu      sync.Mutex
	current *mcphub.Hub
	closed  bool
}

func (h *openHubs) replace(next *mcphub.Hub) {
	h.mu.Lock()
	previous, closed := h.current, h.closed
	if !closed {
		h.current = next
	}
	h.mu.Unlock()
	switch {
	case closed:
		next.Close()
	case previous != nil && previous != next:
		// What next shares with previous stays open for next.
		previous.CloseExcept(next)
	}
}

func (h *openHubs) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.current != nil {
		h.current.Close()
	}
}

// buildSession puts together the agent the config describes. Its Reload
// builds a session from a new user layer, as the settings screen edits it,
// after checking that the layer works on its own, outside any project; the
// provider and model given on the command line no longer apply then.
func buildSession(ctx context.Context, workDir string, cfg config.Config, choice sessionChoice, loaded extensions) (tui.Session, error) {
	cfg = withPluginProviders(cfg, loaded.plugins)
	chosen, err := chooseProvider(ctx, cfg, choice.provider, choice.model, loaded.plugins)
	if err != nil {
		return tui.Session{}, providerError{err}
	}
	hub := loaded.mcp
	if hub == nil && loaded.connecting != nil {
		hub = loaded.connecting.get()
		loaded.mcp = hub
	}
	confirm := append(slices.Clone(cfg.Tools.Confirm), hub.NeedConfirmation()...)
	confirm = append(confirm, loaded.plugins.NeedConfirmation()...)
	if choice.yes {
		confirm = nil
	}
	searcher, err := web.NewSearcher(web.SearchSettings{Backend: cfg.Web.Search, URL: cfg.Web.SearchURL, Key: cfg.Web.Key()}, web.SearchClient)
	if err != nil {
		return tui.Session{}, err
	}
	// Checked when the config was read.
	readMaxSize, _ := config.ParseSize(cfg.Tools.ReadMaxSize)
	env := toolEnv(workDir, cfg.Memory.Dir)
	env.MemoryIndexOn = *cfg.Memory.Index
	env.MemoryIndex = cfg.Memory.IndexOpts()
	env.Jobs = loaded.jobs
	env.Titles = loaded.titles
	env.Asides = loaded.asides
	env.Recall = loaded.recall
	env.UIs = loaded.uis
	if loaded.todos == nil {
		// A run that answers once has no conversation to keep the list for.
		loaded.todos = tools.NewTodos()
	}
	env.Todos = loaded.todos
	env.Context = contextView(cfg.Context.Tool)
	if *cfg.Peers.Enabled {
		env.Peers = loaded.peers
	}
	found := skills.Find(cfg.SkillDirs(workDir))
	instructions := agent.FindInstructions(cfg.InstructionFiles(), filepath.Join(config.ConfigHome(), "mo"), workDir)
	extra := extraTools(hub, loaded.plugins)
	modes, groups := toolModes(cfg.Tools, extra, hub.ToolServers())
	options := tools.Options{
		Modes:              modes,
		Groups:             groups,
		ServerDescriptions: notFullServers(hub.Descriptions(), cfg.Tools),
		SkillModes:         cfg.Skills.Modes,
		Skills:             skills.Without(found, cfg.Skills.Disabled),
		SkillMode:          cfg.Skills.Mode,
		Searcher:           searcher,
		Extra:              extra,
		Mode:               cfg.Tools.Mode,
		Load:               cfg.Tools.Load,
		AlwaysLoaded:       cfg.Tools.AlwaysLoaded,
		Disabled:           cfg.Tools.Disabled,
		MaxOutput:          cfg.Tools.MaxOutput,
		ReadMaxSize:        readMaxSize,
		Descriptions:       cfg.Tools.Descriptions,
		AgentKinds:         agentKinds(cfg.Agents.Types),
		ListAgentKinds:     *cfg.Agents.ListTypes,
	}
	policy, err := permissions.New(permissions.Mode(cfg.Permissions.Mode), cfg.Permissions.Rules(), cfg.Permissions.Deny)
	if err != nil {
		return tui.Session{}, err
	}
	system := agent.SystemPrompt(cfg.SystemPrompt, workDir, instructions, memoryIndex(cfg, env))
	var subagentSystem *team.System
	if loaded.team != nil && *cfg.Agents.Enabled {
		subagentSystem = team.NewSystem(system)
		subagents, err := subagentBuilder(ctx, cfg, chosen, env, options, policy, confirm, subagentSystem, loaded.plugins)
		if err != nil {
			return tui.Session{}, err
		}
		loaded.team.Configure(team.Settings{Depth: cfg.Agents.Depth, MaxParallel: cfg.Agents.MaxParallel, MaxAgents: cfg.Agents.MaxAgents}, subagents)
		env.Agents = loaded.team.Main()
	}
	registry := tools.NewRegistry(env, options)
	assistant := newAgent(cfg, chosen, registry, system, confirm, policy)
	fillContext(env.Context, cfg.Context.Tool, assistant)
	assistant.RewritePrompt = loaded.plugins.RewritePrompt
	assistant.BlockToolCall = loaded.plugins.BlockToolCall
	assistant.AfterToolCall = loaded.plugins.AfterToolCall
	assistant.EndTurn = loaded.plugins.EndTurn
	assistant.StreamPiece = loaded.plugins.StreamPiece
	rebuild := func(fresh config.Config) (tui.Session, error) {
		next := loaded
		samePlugins := reflect.DeepEqual(fresh.Plugins, cfg.Plugins)
		if !samePlugins {
			next.plugins = plugins.Load(config.PluginDir(), workDir, config.LogDir(), fresh.Plugins)
		}
		servers := activeServers(fresh, next.plugins)
		sameMCP := samePlugins && reflect.DeepEqual(servers, activeServers(cfg, loaded.plugins))
		if !sameMCP {
			// Only the servers that changed connect again; the others keep
			// their connection, shared until one of the two hubs goes. The
			// plugins' all connect again when the plugins load again, their
			// headers coming from the new ones.
			previous := hub
			if !samePlugins {
				previous = hub.WithoutPluginServers()
			}
			next.mcp = mcphub.Reconnect(context.Background(), previous, servers, config.LogDir(), next.plugins.MCPHeaders)
		}
		discard := func() {
			if !sameMCP {
				next.mcp.CloseExcept(hub)
			}
			if !samePlugins {
				next.plugins.Close()
			}
		}
		session, err := buildSession(context.Background(), workDir, fresh, sessionChoice{yes: choice.yes}, next)
		if err != nil {
			discard()
			return tui.Session{}, err
		}
		session.Activate = func() {
			if !sameMCP {
				loaded.hubs.replace(next.mcp)
			}
			if !samePlugins {
				loaded.pluginSets.replace(next.plugins)
			}
		}
		session.Discard = discard
		return session, nil
	}
	reload := func(userLayer config.Config, projectLayer *config.Config) (tui.Session, error) {
		if _, err := chooseProvider(context.Background(), withPluginProviders(config.UserSettings(userLayer), loaded.plugins), "", "", loaded.plugins); err != nil {
			return tui.Session{}, fmt.Errorf("outside this project: %w", err)
		}
		fresh, err := config.LoadWithUserLayer(workDir, userLayer)
		if projectLayer != nil {
			fresh, err = config.LoadLayers(workDir, userLayer, *projectLayer)
		}
		if err != nil {
			return tui.Session{}, err
		}
		return rebuild(fresh)
	}
	return tui.Session{
		Agent:        assistant,
		Provider:     chosen.name,
		TokenSink:    chosen.tokenSource,
		WindowFrom:   chosen.windowFrom,
		Model:        chosen.model,
		Config:       cfg,
		WorkDir:      workDir,
		Reload:       reload,
		Rebuild:      rebuild,
		MCP:          hub.Status(),
		Plugins:      loaded.plugins,
		ToolNames:    allToolNames(hub, loaded.plugins, env.Peers != nil),
		Skills:       skills.Names(found),
		Found:        found,
		Instructions: instructionPaths(instructions),

		ToolDescriptions: toolDescriptions(hub, loaded.plugins),
		Team:             loaded.team,
		SubagentSystem:   subagentSystem,
		Peers:            loaded.peers,
		BtwTools:         btwTools(env, options, cfg.Tools),
	}, nil
}

// toolModes are the modes of single tools, an MCP server's mode given to
// its tools that have none of their own, and the groups: the tools of the
// servers in group mode, under the server's name.
func toolModes(settings config.Tools, extra []tools.Tool, servers map[string]string) (map[string]tools.Mode, map[string]string) {
	modes := maps.Clone(settings.Modes)
	if modes == nil {
		modes = map[string]tools.Mode{}
	}
	groups := map[string]string{}
	for _, tool := range extra {
		server, ok := servers[tool.Name]
		if !ok {
			continue
		}
		switch mode := settings.MCPModes[server]; {
		case mode == tools.ModeGroup:
			groups[tool.Name] = server
		case mode != "" && modes[tool.Name] == "":
			modes[tool.Name] = mode
		}
	}
	return modes, groups
}

// notFullServers keeps the descriptions of the servers whose tools are not
// in full mode, which the model reads them with.
func notFullServers(descriptions map[string]string, settings config.Tools) map[string]string {
	kept := map[string]string{}
	for server, description := range descriptions {
		mode := settings.MCPModes[server]
		if mode == "" {
			mode = settings.Mode
		}
		if mode != "" && mode != tools.ModeFull {
			kept[server] = description
		}
	}
	return kept
}

func instructionPaths(found []agent.Instruction) []string {
	var paths []string
	for _, instruction := range found {
		paths = append(paths, instruction.Path)
	}
	return paths
}

// extraTools puts the MCP tools first and then the plugin tools whose names
// are still free.
func extraTools(hub *mcphub.Hub, loaded *plugins.Set) []tools.Tool {
	mcpTools := hub.Tools()
	taken := tools.ReservedNames()
	for _, tool := range mcpTools {
		taken = append(taken, tool.Name)
	}
	return append(mcpTools, loaded.Tools(taken)...)
}

// allToolNames lists every tool a session can have, also the disabled ones,
// for the settings screen.
func allToolNames(hub *mcphub.Hub, loaded *plugins.Set, peersOn bool) []string {
	names := tools.BuiltinNames()
	if !peersOn {
		names = slices.DeleteFunc(names, func(name string) bool { return name == tools.PeersName })
	}
	for _, tool := range hub.Tools() {
		names = append(names, tool.Name)
	}
	return append(names, loaded.ToolNames()...)
}

// toolDescriptions maps every tool the session can have to its own
// description, before the settings change it.
func toolDescriptions(hub *mcphub.Hub, loaded *plugins.Set) map[string]string {
	descriptions := tools.BuiltinDescriptions()
	for _, tool := range extraTools(hub, loaded) {
		descriptions[tool.Name] = tool.Description
	}
	return descriptions
}

// toolEnv is the environment the tools of a session run in.
func toolEnv(workDir, memoryDir string) tools.Env {
	return tools.Env{
		WorkDir:        workDir,
		ProtectedPaths: []string{filepath.Dir(config.UserFile()), config.ProjectDir(workDir), config.LegacyProjectFile(workDir), memoryDir},
		MemoryDir:      memoryDir,
	}
}

// contextView is the ctx tool's view of an agent, empty until fillContext
// gives it one; nil when context.tool is off, and the registry then does not
// declare the tool.
func contextView(tool config.ContextTool) *tools.ContextView {
	if tool == config.ContextToolOff {
		return nil
	}
	return &tools.ContextView{}
}

// fillContext gives the ctx tool's view its agent: status reads the agent's
// state; compact and write ask it to make room before the next request, all
// but status when the tool is at status. At off there is no view to fill.
func fillContext(view *tools.ContextView, tool config.ContextTool, a *agent.Agent) {
	if view == nil {
		return
	}
	view.Usage = func() tools.ContextUsage {
		return tools.ContextUsage{
			Used:        a.ContextUsed(),
			Window:      a.ContextWindow(),
			CompactAt:   a.CompactAt,
			WillCompact: a.WillCompact(),
		}
	}
	if tool == config.ContextToolFull {
		view.Compact = a.RequestCompact
		view.Write = a.RequestSummary
	}
}

// memoryIndex is the index of memo summaries for the system prompt, empty
// when the settings keep the index off.
func memoryIndex(cfg config.Config, env tools.Env) string {
	if !*cfg.Memory.Index {
		return ""
	}
	return tools.MemoryIndex(env, cfg.Memory.IndexOpts())
}

// newAgent is an agent as the config says, on the provider chosen.
func newAgent(cfg config.Config, chosen chosenProvider, registry *tools.Registry, system string, confirm []string, policy *permissions.Policy) *agent.Agent {
	return &agent.Agent{
		Refresh:         modelRefresher(chosen, cfg.Context.Window),
		Provider:        chosen.provider,
		ProviderName:    chosen.name,
		Model:           chosen.model,
		System:          system,
		MaxTokens:       cfg.MaxTokens,
		Effort:          cfg.Effort,
		Tools:           registry,
		ConfirmTools:    confirm,
		Window:          chosen.window,
		CompactAt:       *cfg.Context.CompactAt,
		CompactPrompt:   cfg.Context.CompactPrompt,
		Strategy:        cfg.Context.Strategy,
		KeepReasoning:   agent.Reasoning(cfg.Context.KeepReasoning),
		TodoInject:      agent.TodoInject(cfg.Context.Todo),
		MemoryIndexOpts: cfg.Memory.IndexOpts(),
		IndexOnCompact:  *cfg.Memory.IndexOnCompact,
		Permissions:     policy,
		EarlyCalls:      cfg.Tools.Calls != "reply",
		Loop: agent.LoopGuard{
			Enabled:       *cfg.Loop.Enabled,
			Replies:       cfg.Loop.Replies,
			Repeats:       cfg.Loop.Repeats,
			StreamRepeats: cfg.Loop.StreamRepeats,
			Warnings:      *cfg.Loop.Warnings,
			Steps:         *cfg.Loop.Steps,
		},
	}
}
