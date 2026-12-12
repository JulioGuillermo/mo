package tui

import (
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/jg/mo/internal/agent"
	"github.com/jg/mo/internal/config"
	"github.com/jg/mo/internal/detect"
	"github.com/jg/mo/internal/permissions"
	"github.com/jg/mo/internal/render"
	"github.com/jg/mo/internal/tools"
)

// settingsDraft holds what the settings form edits, as plain strings and
// lists, starting from the defaults plus the user file.
type settingsDraft struct {
	provider      string
	model         string
	mode          string
	load          string
	alwaysLoaded  []string
	confirm       []string
	disabled      []string
	btw           []string
	btwBang       []string
	mcpDisabled   []string
	maxOutput     string
	readMaxSize   string
	outputs       string
	calls         string
	outputTurns   string
	window        string
	compactAt     string
	strategy      string
	keepReasoning string
	todoInject    string
	ctxTool       string
	systemPrompt  string
	compactPrompt string
	maxTokens     string
	effort        string
	descriptions  map[string]*string

	defaultDescriptions map[string]string
	savedDescriptions   map[string]string

	// modes holds the mode of single tools, MCP servers and skills, by
	// kind and name, "" for the default; saved are those of the file.
	modes      map[modeKind]map[string]*string
	savedModes map[modeKind]map[string]tools.Mode

	search       string
	searchURL    string
	searchKeyEnv string
	searchKey    string
	savedKey     bool
	forgetKey    bool
	images       string
	cellSize     string
	blame        bool
	treeStatus   bool
	tellModel    bool
	syntax       string
	uiTheme      string
	uiMode       string
	background   string
	sidebar      string
	sidebarWidth string
	treeWidth    string
	statusStyle  string
	bar          string
	pillLeft     string
	pillRight    string
	pillDetails  string
	// replyRefresh is how often what the model writes is drawn, with
	// its milliseconds or tokens.
	replyRefresh string
	// The milliseconds between each animation's frames.
	spinnerMS, runningMS, writingMS, reasoningMS, askingMS string
	// uiFPS is the most frames a second of a plugin's canvas.
	uiFPS            string
	replyEveryMS     string
	replyEveryTokens string
	icons            string
	keys             string
	memoryDir        string

	memoryIndex        bool
	memoryIndexCompact bool
	memoryIndexItems   string
	memoryIndexChars   string
	memoryIndexSort    string

	instructionsOn    bool
	instructionsFiles string

	skillMode      string
	skillsDisabled []string
	skillDirs      string

	loopEnabled    bool
	agentsEnabled  bool
	agentsDepth    string
	agentsParallel string
	agentsMax      string
	agentsSteps    string
	agentsModel    providerModel
	agentsListed   bool
	peersEnabled   bool
	peersName      string
	peersIncoming  string
	peersOutgoing  string
	peersWake      bool
	peersNetwork   string
	peersPort      string
	peersAddresses string
	peersSecret    string
	peersSecretEnv string
	// projectSecret and projectSecretEnv are the peers' secret of the
	// working directory, kept in the user file.
	projectSecret     string
	projectSecretEnv  string
	loopReplies       string
	loopRepeats       string
	loopStreamRepeats string
	loopWarnings      string
	loopSteps         string

	initialProvider string
	initialModel    string

	permMode string
	allow    string
	deny     string
	project  string
	// projectMode, projectAllow and projectDeny are the rules of the
	// working directory, kept in the user file under project.
	projectMode  string
	projectAllow string
	projectDeny  string
	tryCommand   string

	notifyFinish   bool
	notifyApproval bool
	notifyMethod   string
	notifyFocused  bool
	notifySound    string
	soundFile      string

	voiceMode       string
	voiceAutoplay   bool
	voiceLive       bool
	voiceSpeakCalls bool
	voiceSave       bool

	// plugins are the settings of each plugin, by its name.
	plugins map[string]map[string]any
}

func newSettingsDraft(layer config.Config) *settingsDraft {
	cfg := config.UserSettings(layer)
	model := layer.Model
	if model == "" {
		model = cfg.Providers[layer.Provider].Model
	}
	return draftFrom(cfg, layer.Provider, model)
}

// draftFrom is the draft of the settings cfg holds, with the provider and
// model it names.
func draftFrom(cfg config.Config, provider, model string) *settingsDraft {
	indexOpts := cfg.Memory.IndexOpts()
	draft := &settingsDraft{
		provider:      provider,
		model:         model,
		mode:          string(cfg.Tools.Mode),
		load:          string(cfg.Tools.Load),
		alwaysLoaded:  slices.Clone(cfg.Tools.AlwaysLoaded),
		confirm:       slices.Clone(cfg.Tools.Confirm),
		disabled:      slices.Clone(cfg.Tools.Disabled),
		btw:           slices.Clone(cfg.Tools.Btw),
		btwBang:       slices.Clone(cfg.Tools.BtwBang),
		mcpDisabled:   slices.Clone(cfg.Tools.MCPDisabled),
		maxOutput:     strconv.Itoa(cfg.Tools.MaxOutput),
		readMaxSize:   cfg.Tools.ReadMaxSize,
		outputs:       cfg.Tools.Outputs,
		calls:         cfg.Tools.Calls,
		outputTurns:   strconv.Itoa(cfg.Tools.OutputTurns),
		window:        strconv.Itoa(cfg.Context.Window),
		compactAt:     strconv.FormatFloat(*cfg.Context.CompactAt, 'f', -1, 64),
		strategy:      cfg.Context.Strategy,
		keepReasoning: string(cfg.Context.KeepReasoning),
		todoInject:    string(cfg.Context.Todo),
		ctxTool:       string(cfg.Context.Tool),
		systemPrompt:  cfg.SystemPrompt,
		descriptions:  map[string]*string{},
		memoryDir:     cfg.Memory.Dir,

		memoryIndex:        cfg.Memory.Index == nil || *cfg.Memory.Index,
		memoryIndexCompact: cfg.Memory.IndexOnCompact == nil || *cfg.Memory.IndexOnCompact,
		memoryIndexItems:   strconv.Itoa(indexOpts.MaxItems),
		memoryIndexChars:   strconv.Itoa(indexOpts.MaxChars),
		memoryIndexSort:    cfg.Memory.IndexSort,

		compactPrompt:    cfg.Context.CompactPrompt,
		maxTokens:        strconv.Itoa(cfg.MaxTokens),
		effort:           cfg.Effort,
		search:           cfg.Web.Search,
		searchURL:        cfg.Web.SearchURL,
		searchKeyEnv:     cfg.Web.SearchKeyEnv,
		savedKey:         cfg.Web.SearchKey != "",
		images:           string(cfg.Render.Images),
		cellSize:         cfg.Render.CellSize,
		blame:            cfg.Render.Blame != nil && *cfg.Render.Blame,
		treeStatus:       cfg.Render.TreeStatus == nil || *cfg.Render.TreeStatus,
		tellModel:        cfg.Render.TellModel == nil || *cfg.Render.TellModel,
		syntax:           cfg.Render.Syntax,
		uiTheme:          cfg.Render.Theme,
		uiMode:           cfg.Render.Mode,
		background:       cfg.Render.Background,
		sidebar:          cfg.Render.Sidebar,
		sidebarWidth:     strconv.Itoa(cfg.Render.SidebarWidth),
		treeWidth:        strconv.Itoa(cfg.Render.TreeWidth),
		statusStyle:      cfg.Render.Status,
		bar:              cfg.Render.Bar,
		pillLeft:         cfg.Render.PillLeft,
		pillRight:        cfg.Render.PillRight,
		pillDetails:      cfg.Render.PillDetails,
		replyRefresh:     cfg.Render.ReplyRefresh,
		spinnerMS:        strconv.Itoa(cfg.Render.SpinnerMS),
		runningMS:        strconv.Itoa(cfg.Render.RunningMS),
		writingMS:        strconv.Itoa(cfg.Render.WritingMS),
		reasoningMS:      strconv.Itoa(cfg.Render.ReasoningMS),
		askingMS:         strconv.Itoa(cfg.Render.AskingMS),
		uiFPS:            strconv.Itoa(cfg.Render.UIFPS),
		replyEveryMS:     strconv.Itoa(cfg.Render.ReplyEveryMS),
		replyEveryTokens: strconv.Itoa(cfg.Render.ReplyEveryTokens),
		icons:            cfg.Render.Icons,
		keys:             cfg.Render.Keys,

		instructionsOn:    cfg.Instructions.Enabled == nil || *cfg.Instructions.Enabled,
		instructionsFiles: strings.Join(cfg.Instructions.Files, "\n"),

		skillMode:      string(cfg.Skills.Mode),
		skillsDisabled: slices.Clone(cfg.Skills.Disabled),
		skillDirs:      strings.Join(cfg.Skills.Dirs, "\n"),

		loopEnabled:       *cfg.Loop.Enabled,
		agentsEnabled:     *cfg.Agents.Enabled,
		agentsListed:      cfg.Agents.ListTypes != nil && *cfg.Agents.ListTypes,
		agentsDepth:       strconv.Itoa(cfg.Agents.Depth),
		agentsParallel:    strconv.Itoa(cfg.Agents.MaxParallel),
		agentsMax:         strconv.Itoa(cfg.Agents.MaxAgents),
		agentsSteps:       strconv.Itoa(cfg.Agents.MaxSteps),
		agentsModel:       splitProviderModel(cfg.Agents.Model),
		peersEnabled:      *cfg.Peers.Enabled,
		peersName:         cfg.Peers.Name,
		peersIncoming:     cfg.Peers.Incoming,
		peersOutgoing:     cfg.Peers.Outgoing,
		peersWake:         *cfg.Peers.Wake,
		peersNetwork:      cfg.Peers.Network,
		peersPort:         strconv.Itoa(cfg.Peers.Port),
		peersAddresses:    strings.Join(cfg.Peers.Addresses, "\n"),
		peersSecret:       cfg.Peers.Secret,
		peersSecretEnv:    cfg.Peers.SecretEnv,
		loopReplies:       strconv.Itoa(cfg.Loop.Replies),
		loopRepeats:       strconv.Itoa(cfg.Loop.Repeats),
		loopStreamRepeats: strconv.Itoa(cfg.Loop.StreamRepeats),
		loopWarnings:      strconv.Itoa(*cfg.Loop.Warnings),
		loopSteps:         strconv.Itoa(*cfg.Loop.Steps),

		initialProvider: provider,
		initialModel:    model,

		notifyFinish:   *cfg.Notify.Finish,
		notifyApproval: *cfg.Notify.Approval,
		notifyMethod:   cfg.Notify.Method,
		notifyFocused:  *cfg.Notify.Focused,
		notifySound:    cfg.Notify.Sound,
		soundFile:      cfg.Notify.SoundFile,

		voiceMode:       cfg.Voice.Mode,
		voiceAutoplay:   *cfg.Voice.Autoplay,
		voiceLive:       *cfg.Voice.Live,
		voiceSpeakCalls: *cfg.Voice.SpeakCalls,
		voiceSave:       *cfg.Voice.Save,

		permMode: cfg.Permissions.Mode,
		allow:    strings.Join(cfg.Permissions.Allow, "\n"),
		deny:     strings.Join(cfg.Permissions.Deny, "\n"),

		plugins: clonePluginSettings(cfg.Plugins),
	}
	if draft.systemPrompt == "" {
		draft.systemPrompt = agent.DefaultSystemPrompt
	}
	if draft.compactPrompt == "" {
		draft.compactPrompt = agent.DefaultCompactPrompt
	}
	draft.savedDescriptions = cfg.Tools.Descriptions
	draft.modes = map[modeKind]map[string]*string{toolModes: {}, mcpModes: {}, skillModes: {}}
	draft.savedModes = map[modeKind]map[string]tools.Mode{toolModes: cfg.Tools.Modes, mcpModes: cfg.Tools.MCPModes, skillModes: cfg.Skills.Modes}
	draft.describeTools(tools.BuiltinDescriptions())
	return draft
}

// describeTools sets the tools the form shows descriptions for, with their
// own descriptions, and the saved ones in their place.
func (d *settingsDraft) describeTools(defaults map[string]string) {
	d.defaultDescriptions = defaults
	d.descriptions = map[string]*string{}
	for name, description := range defaults {
		if custom, ok := d.savedDescriptions[name]; ok {
			description = custom
		}
		d.descriptions[name] = &description
	}
}

// applyTo writes the draft into the user layer. Provider and model are only
// written when they were changed, and every other value only when it differs
// from the built-in default.
func (d *settingsDraft) applyTo(layer config.Config, findings []detect.Finding) (config.Config, error) {
	maxOutput, err := parseCount(d.maxOutput)
	if err != nil {
		return layer, fmt.Errorf("max tool output: %w", err)
	}
	window, err := parseCount(d.window)
	if err != nil {
		return layer, fmt.Errorf("context window: %w", err)
	}
	compactAt, err := parseFraction(d.compactAt)
	if err != nil {
		return layer, fmt.Errorf("compact at: %w", err)
	}
	indexItems, err := parseIndexCap(d.memoryIndexItems)
	if err != nil {
		return layer, fmt.Errorf("index items: %w", err)
	}
	indexChars, err := parseIndexCap(d.memoryIndexChars)
	if err != nil {
		return layer, fmt.Errorf("index chars: %w", err)
	}
	maxTokens, err := parseCount(d.maxTokens)
	if err != nil {
		return layer, fmt.Errorf("max output tokens: %w", err)
	}
	agents, err := d.agents()
	if err != nil {
		return layer, err
	}
	agents.Types = layer.Agents.Types
	layer.Agents = agents
	peers, err := d.peers(layer.Peers.Projects)
	if err != nil {
		return layer, err
	}
	layer.Peers = peers
	loop, err := d.loop()
	if err != nil {
		return layer, err
	}

	layer = d.applyProvider(layer, findings)
	defaults := config.Defaults()
	layer.Tools.Mode = unlessDefault(tools.Mode(d.mode), defaults.Tools.Mode)
	layer.Tools.Load = unlessDefault(tools.Load(d.load), defaults.Tools.Load)
	layer.Tools.AlwaysLoaded = unlessDefaultList(d.alwaysLoaded, defaults.Tools.AlwaysLoaded)
	layer.Tools.Confirm = unlessDefaultList(d.confirm, defaults.Tools.Confirm)
	layer.Tools.Disabled = unlessDefaultList(d.disabled, defaults.Tools.Disabled)
	layer.Tools.Btw = unlessDefaultList(d.btw, defaults.Tools.Btw)
	layer.Tools.BtwBang = unlessDefaultList(d.btwBang, defaults.Tools.BtwBang)
	layer.Tools.MCPDisabled = unlessDefaultList(d.mcpDisabled, defaults.Tools.MCPDisabled)
	layer.Plugins = d.pluginSettingsToSave()
	layer.Tools.Modes = d.modesOf(toolModes)
	layer.Tools.MCPModes = d.modesOf(mcpModes)
	layer.Instructions = config.Instructions{
		Enabled: unlessDefaultFlag(d.instructionsOn, *defaults.Instructions.Enabled),
		Files:   unlessDefaultList(ruleLines(d.instructionsFiles), defaults.Instructions.Files),
	}
	layer.Skills = config.Skills{
		Mode:     unlessDefault(tools.Mode(d.skillMode), defaults.Skills.Mode),
		Disabled: unlessDefaultList(d.skillsDisabled, defaults.Skills.Disabled),
		Dirs:     ruleLines(d.skillDirs),
		Modes:    d.modesOf(skillModes),
	}
	layer.Tools.MaxOutput = unlessDefault(maxOutput, defaults.Tools.MaxOutput)
	if _, err := config.ParseSize(d.readMaxSize); err != nil {
		return layer, fmt.Errorf("max read size: %w", err)
	}
	layer.Tools.ReadMaxSize = unlessDefault(strings.TrimSpace(d.readMaxSize), defaults.Tools.ReadMaxSize)
	outputTurns, err := strconv.Atoi(strings.TrimSpace(orDefault(d.outputTurns, "0")))
	if err != nil || outputTurns < 0 {
		return layer, fmt.Errorf("command output turns: use 0 or a number of turns")
	}
	layer.Tools.Outputs = unlessDefault(d.outputs, defaults.Tools.Outputs)
	layer.Tools.Calls = unlessDefault(d.calls, defaults.Tools.Calls)
	layer.Tools.OutputTurns = unlessDefault(outputTurns, defaults.Tools.OutputTurns)
	layer.Tools.Descriptions = d.changedDescriptions()
	layer.Context.Window = window
	layer.Context.CompactAt = &compactAt
	if compactAt == *defaults.Context.CompactAt {
		layer.Context.CompactAt = nil
	}
	layer.Context.Strategy = unlessDefault(d.strategy, defaults.Context.Strategy)
	layer.Context.KeepReasoning = ""
	if d.keepReasoning != string(defaults.Context.KeepReasoning) {
		layer.Context.KeepReasoning = config.Reasoning(d.keepReasoning)
	}
	layer.Context.Todo = ""
	if d.todoInject != string(defaults.Context.Todo) {
		layer.Context.Todo = config.TodoInject(d.todoInject)
	}
	layer.Context.Tool = ""
	if d.ctxTool != string(defaults.Context.Tool) {
		layer.Context.Tool = config.ContextTool(d.ctxTool)
	}
	layer.SystemPrompt = unlessDefault(strings.TrimSpace(d.systemPrompt), agent.DefaultSystemPrompt)
	layer.Memory.Dir = unlessDefault(strings.TrimSpace(d.memoryDir), defaults.Memory.Dir)
	layer.Memory.Index = unlessDefaultFlag(d.memoryIndex, *defaults.Memory.Index)
	layer.Memory.IndexOnCompact = unlessDefaultFlag(d.memoryIndexCompact, *defaults.Memory.IndexOnCompact)
	if indexItems != config.DefaultMemoryIndexItems {
		layer.Memory.IndexMaxItems = &indexItems
	}
	if indexChars != config.DefaultMemoryIndexChars {
		layer.Memory.IndexMaxChars = &indexChars
	}
	layer.Memory.IndexSort = unlessDefault(d.memoryIndexSort, defaults.Memory.IndexSort)
	layer.Loop = loop
	layer.MaxTokens = maxTokens
	layer.Effort = d.effort
	layer.Context.CompactPrompt = unlessDefault(strings.TrimSpace(d.compactPrompt), strings.TrimSpace(agent.DefaultCompactPrompt))
	layer.Web.Search = unlessDefault(d.search, defaults.Web.Search)
	layer.Web.SearchURL = strings.TrimSpace(d.searchURL)
	layer.Web.SearchKeyEnv = strings.TrimSpace(d.searchKeyEnv)
	if d.forgetKey {
		layer.Web.SearchKey = ""
	}
	if key := strings.TrimSpace(d.searchKey); key != "" {
		layer.Web.SearchKey = key
	}
	layer.Render.Images = unlessDefault(render.Mode(d.images), defaults.Render.Images)
	if !config.ValidBackground(d.background) {
		return layer, fmt.Errorf("background %q: use theme, #rrggbb or terminal", d.background)
	}
	layer.Render.Background = unlessDefault(strings.TrimSpace(d.background), defaults.Render.Background)
	layer.Render.Sidebar = unlessDefault(d.sidebar, defaults.Render.Sidebar)
	sidebarWidth, err := sidebarSize.parseWidth(d.sidebarWidth)
	if err != nil {
		return layer, fmt.Errorf("side panel width: %w", err)
	}
	layer.Render.SidebarWidth = unlessDefault(sidebarWidth, defaults.Render.SidebarWidth)
	treeWidth, err := treeSize.parseWidth(d.treeWidth)
	if err != nil {
		return layer, fmt.Errorf("file tree width: %w", err)
	}
	layer.Render.TreeWidth = unlessDefault(treeWidth, defaults.Render.TreeWidth)
	layer.Render.Status = unlessDefault(d.statusStyle, defaults.Render.Status)
	layer.Render.Bar = unlessDefault(d.bar, defaults.Render.Bar)
	layer.Render.PillLeft = unlessDefault(d.pillLeft, defaults.Render.PillLeft)
	layer.Render.PillRight = unlessDefault(d.pillRight, defaults.Render.PillRight)
	layer.Render.PillDetails = unlessDefault(d.pillDetails, defaults.Render.PillDetails)
	everyMS, err := parseAtLeast(d.replyEveryMS, 10)
	if err != nil {
		return layer, fmt.Errorf("reply refresh milliseconds: %w", err)
	}
	everyTokens, err := parseAtLeast(d.replyEveryTokens, 1)
	if err != nil {
		return layer, fmt.Errorf("reply refresh tokens: %w", err)
	}
	layer.Render.ReplyRefresh = unlessDefault(d.replyRefresh, defaults.Render.ReplyRefresh)
	for _, frame := range []struct {
		name    string
		text    string
		into    *int
		initial int
	}{
		{"status spinner", d.spinnerMS, &layer.Render.SpinnerMS, defaults.Render.SpinnerMS},
		{"running animation", d.runningMS, &layer.Render.RunningMS, defaults.Render.RunningMS},
		{"writing animation", d.writingMS, &layer.Render.WritingMS, defaults.Render.WritingMS},
		{"reasoning animation", d.reasoningMS, &layer.Render.ReasoningMS, defaults.Render.ReasoningMS},
		{"asking animation", d.askingMS, &layer.Render.AskingMS, defaults.Render.AskingMS},
	} {
		value, err := parseAtLeast(frame.text, config.MinFrameMS)
		if err != nil {
			return layer, fmt.Errorf("%s milliseconds: %w", frame.name, err)
		}
		*frame.into = unlessDefault(value, frame.initial)
	}
	uiFPS, err := parseUIFPS(d.uiFPS)
	if err != nil {
		return layer, fmt.Errorf("plugin UIs frames a second: %w", err)
	}
	layer.Render.UIFPS = unlessDefault(uiFPS, defaults.Render.UIFPS)
	cellSize, err := cellSizeSetting(d.cellSize)
	if err != nil {
		return layer, err
	}
	layer.Render.CellSize = unlessDefault(cellSize, defaults.Render.CellSize)
	layer.Render.Blame = unlessDefaultFlag(d.blame, false)
	layer.Render.TreeStatus = unlessDefaultFlag(d.treeStatus, true)
	layer.Render.TellModel = unlessDefaultFlag(d.tellModel, true)
	layer.Render.Syntax = unlessDefault(d.syntax, defaults.Render.Syntax)
	layer.Render.Theme = unlessDefault(d.uiTheme, defaults.Render.Theme)
	layer.Render.Mode = unlessDefault(d.uiMode, defaults.Render.Mode)
	layer.Render.ReplyEveryMS = unlessDefault(everyMS, defaults.Render.ReplyEveryMS)
	layer.Render.ReplyEveryTokens = unlessDefault(everyTokens, defaults.Render.ReplyEveryTokens)
	layer.Render.Icons = unlessDefault(d.icons, defaults.Render.Icons)
	layer.Render.Keys = unlessDefault(d.keys, defaults.Render.Keys)
	layer.Notify = config.Notify{
		Finish:    unlessDefaultFlag(d.notifyFinish, *defaults.Notify.Finish),
		Approval:  unlessDefaultFlag(d.notifyApproval, *defaults.Notify.Approval),
		Method:    unlessDefault(d.notifyMethod, defaults.Notify.Method),
		Focused:   unlessDefaultFlag(d.notifyFocused, *defaults.Notify.Focused),
		Sound:     unlessDefault(d.notifySound, defaults.Notify.Sound),
		SoundFile: strings.TrimSpace(d.soundFile),
	}
	layer.Voice = config.Voice{
		Mode:       unlessDefault(d.voiceMode, defaults.Voice.Mode),
		Autoplay:   unlessDefaultFlag(d.voiceAutoplay, *defaults.Voice.Autoplay),
		Live:       unlessDefaultFlag(d.voiceLive, *defaults.Voice.Live),
		SpeakCalls: unlessDefaultFlag(d.voiceSpeakCalls, *defaults.Voice.SpeakCalls),
		Save:       unlessDefaultFlag(d.voiceSave, *defaults.Voice.Save),
	}
	return d.applyPermissions(layer)
}

// unlessDefaultFlag is nil for a flag left at its default, so the file
// keeps only what was changed.
func unlessDefaultFlag(value, builtin bool) *bool {
	if value == builtin {
		return nil
	}
	return &value
}

// forProject adds the rules the user file keeps for workDir to the draft.
func (d *settingsDraft) forProject(workDir string, layer config.Config) {
	d.project = config.ProjectKey(workDir)
	rules := layer.Permissions.Projects[d.project]
	d.projectMode = rules.Mode
	d.projectAllow = strings.Join(rules.Allow, "\n")
	d.projectDeny = strings.Join(rules.Deny, "\n")
	own := layer.Peers.Projects[d.project]
	d.projectSecret, d.projectSecretEnv = own.Secret, own.SecretEnv
}

// applyPermissions writes the mode and rules, refusing a rule that does not
// compile, and the working directory's rules when there are any.
func (d *settingsDraft) applyPermissions(layer config.Config) (config.Config, error) {
	for _, field := range []struct{ name, text string }{
		{"allowed commands", d.allow}, {"never without asking", d.deny},
		{"allowed in this project", d.projectAllow}, {"never without asking in this project", d.projectDeny},
	} {
		if err := validRules(field.text); err != nil {
			return layer, fmt.Errorf("%s: %w", field.name, err)
		}
	}
	defaults := config.Defaults().Permissions
	layer.Permissions.Mode = unlessDefault(d.permMode, defaults.Mode)
	layer.Permissions.Allow = ruleLines(d.allow)
	layer.Permissions.Deny = ruleLines(d.deny)
	if d.project == "" {
		return layer, nil
	}
	rules := config.ProjectRules{Mode: d.projectMode, Allow: ruleLines(d.projectAllow), Deny: ruleLines(d.projectDeny)}
	if rules.Mode == "" && rules.Allow == nil && rules.Deny == nil {
		layer.Permissions.Projects = withoutEntry(layer.Permissions.Projects, d.project)
	} else {
		layer.Permissions.Projects = withEntry(layer.Permissions.Projects, d.project, rules)
	}
	if len(layer.Permissions.Projects) == 0 {
		layer.Permissions.Projects = nil
	}
	return layer, nil
}

// tryRules says what the draft's rules do with a command typed to try them.
func (d *settingsDraft) tryRules() string {
	if strings.TrimSpace(d.tryCommand) == "" {
		return "type a command to see which rule decides it"
	}
	mode := permissions.Mode(orDefault(d.projectMode, d.permMode))
	allow := config.Permissions{Allow: slices.Concat(ruleLines(d.allow), ruleLines(d.projectAllow))}.Rules()
	policy, err := permissions.New(mode, allow, append(ruleLines(d.deny), ruleLines(d.projectDeny)...))
	if err != nil {
		return err.Error()
	}
	commands, err := permissions.CommandsIn(d.tryCommand, tools.CurrentShell().PowerShell())
	if err != nil {
		return "does not parse, so it asks: " + err.Error()
	}
	var lines []string
	for _, command := range commands {
		verdict, rule := policy.CheckCommand(command)
		line := command.Text + " → "
		switch {
		case verdict == permissions.Blocked:
			line += "never runs (" + rule + ")"
		case verdict == permissions.Denied:
			line += "asks always (" + rule + ")"
		case verdict == permissions.Excepted && mode == permissions.ModeAll:
			line += "runs: mode all (exception " + rule + ")"
		case verdict == permissions.Excepted && mode == permissions.ModeAuto:
			line += "the model judges it (exception " + rule + ")"
		case verdict == permissions.Excepted:
			line += "asks (exception " + rule + ")"
		case command.Hidden:
			line += "the mode decides: it runs code mo cannot read"
		case verdict == permissions.Allowed && command.Writes:
			line += "asks: it writes to a file (allow: " + rule + ")"
		case verdict == permissions.Allowed:
			line += "runs (allow: " + rule + ")"
		case mode == permissions.ModeAll:
			line += "runs: mode all"
		case mode == permissions.ModeAuto:
			line += "the model judges it"
		default:
			line += "asks"
		}
		for _, junction := range command.Junctions() {
			kind := "write"
			if junction.Pipe {
				kind = "pipe"
			}
			jverdict, jrule := policy.CheckJunction(junction)
			switch jverdict {
			case permissions.Blocked:
				line += "; " + kind + " never runs (" + jrule + ")"
			case permissions.Allowed:
				line += "; " + kind + " allowed (" + jrule + ")"
			case permissions.Denied:
				line += "; " + kind + " asks always (" + jrule + ")"
			default:
				line += "; " + kind + " asks"
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// agents reads the subagents' fields, keeping only what differs from the
// built-in defaults.
func (d *settingsDraft) agents() (config.Agents, error) {
	defaults := config.Defaults().Agents
	var counts [4]int
	for i, field := range []struct{ name, text string }{
		{"subagent levels", d.agentsDepth}, {"subagents at once", d.agentsParallel}, {"subagents per turn", d.agentsMax}, {"subagent steps", d.agentsSteps},
	} {
		value, err := parseAtLeast(field.text, 1)
		if err != nil {
			return config.Agents{}, fmt.Errorf("%s: %w", field.name, err)
		}
		counts[i] = value
	}
	model, err := d.agentsModel.joined("subagents' model")
	if err != nil {
		return config.Agents{}, err
	}
	agents := config.Agents{
		Depth:       unlessDefault(counts[0], defaults.Depth),
		MaxParallel: unlessDefault(counts[1], defaults.MaxParallel),
		MaxAgents:   unlessDefault(counts[2], defaults.MaxAgents),
		MaxSteps:    unlessDefault(counts[3], defaults.MaxSteps),
		Model:       model,
	}
	if d.agentsEnabled != *defaults.Enabled {
		agents.Enabled = &d.agentsEnabled
	}
	if d.agentsListed != *defaults.ListTypes {
		agents.ListTypes = &d.agentsListed
	}
	return agents, nil
}

// peers reads the peers' fields, keeping only what differs from the
// built-in defaults, and the folders' secrets with this one's as edited.
func (d *settingsDraft) peers(projects map[string]config.PeerProject) (config.Peers, error) {
	defaults := config.Defaults().Peers
	port, err := parseCount(d.peersPort)
	if err != nil || port > 65535 {
		return config.Peers{}, fmt.Errorf("peers port: use 0 for any, or 1 to 65535")
	}
	addresses := ruleLines(d.peersAddresses)
	if err := validAddresses(d.peersAddresses); err != nil {
		return config.Peers{}, err
	}
	for _, secret := range []string{d.peersSecret, d.projectSecret} {
		if err := validSecret(secret); err != nil {
			return config.Peers{}, err
		}
	}
	peers := config.Peers{
		Enabled:   unlessDefaultFlag(d.peersEnabled, *defaults.Enabled),
		Name:      strings.TrimSpace(d.peersName),
		Incoming:  unlessDefault(d.peersIncoming, defaults.Incoming),
		Outgoing:  unlessDefault(d.peersOutgoing, defaults.Outgoing),
		Wake:      unlessDefaultFlag(d.peersWake, *defaults.Wake),
		Network:   unlessDefault(d.peersNetwork, defaults.Network),
		Port:      port,
		Addresses: addresses,
		Secret:    strings.TrimSpace(d.peersSecret),
		SecretEnv: strings.TrimSpace(d.peersSecretEnv),
		Projects:  projects,
	}
	if d.project == "" {
		return peers, nil
	}
	own := config.PeerProject{Secret: strings.TrimSpace(d.projectSecret), SecretEnv: strings.TrimSpace(d.projectSecretEnv)}
	if own == (config.PeerProject{}) {
		peers.Projects = withoutEntry(peers.Projects, d.project)
	} else {
		peers.Projects = withEntry(peers.Projects, d.project, own)
	}
	if len(peers.Projects) == 0 {
		peers.Projects = nil
	}
	return peers, nil
}

// validAddresses takes one host:port a line.
func validAddresses(text string) error {
	for _, address := range ruleLines(text) {
		if _, _, err := net.SplitHostPort(address); err != nil {
			return fmt.Errorf("peer address %q: use host:port", address)
		}
	}
	return nil
}

// validSecret takes none, or one long enough not to be guessed.
func validSecret(secret string) error {
	if secret := strings.TrimSpace(secret); secret != "" && len([]rune(secret)) < config.PeerSecretMin {
		return fmt.Errorf("peers secret: use %d characters or more; /peers secret new makes one", config.PeerSecretMin)
	}
	return nil
}

// loop reads the loop guard fields, keeping only what differs from the
// built-in defaults.
func (d *settingsDraft) loop() (config.Loop, error) {
	defaults := config.Defaults().Loop
	replies, err := parseAtLeast(d.loopReplies, 1)
	if err != nil {
		return config.Loop{}, fmt.Errorf("loop replies: %w", err)
	}
	repeats, err := parseAtLeast(d.loopRepeats, 2)
	if err != nil {
		return config.Loop{}, fmt.Errorf("loop repeats: %w", err)
	}
	streamRepeats, err := parseAtLeast(d.loopStreamRepeats, 2)
	if err != nil {
		return config.Loop{}, fmt.Errorf("loop stream repeats: %w", err)
	}
	warnings, err := parseAtLeast(d.loopWarnings, 0)
	if err != nil {
		return config.Loop{}, fmt.Errorf("loop warnings: %w", err)
	}
	steps, err := parseAtLeast(d.loopSteps, 0)
	if err != nil {
		return config.Loop{}, fmt.Errorf("loop steps: %w", err)
	}
	loop := config.Loop{
		Replies:       unlessDefault(replies, defaults.Replies),
		Repeats:       unlessDefault(repeats, defaults.Repeats),
		StreamRepeats: unlessDefault(streamRepeats, defaults.StreamRepeats),
	}
	if d.loopEnabled != *defaults.Enabled {
		loop.Enabled = &d.loopEnabled
	}
	if warnings != *defaults.Warnings {
		loop.Warnings = &warnings
	}
	if steps != *defaults.Steps {
		loop.Steps = &steps
	}
	return loop, nil
}

// applyProvider records a changed provider, adding a detected one to the
// providers, and a changed model where the user file already keeps it, or
// as the top-level model when the provider is picked automatically.
func (d *settingsDraft) applyProvider(layer config.Config, findings []detect.Finding) config.Config {
	model := strings.TrimSpace(d.model)
	providerChanged := d.provider != d.initialProvider
	modelChanged := model != d.initialModel
	if !providerChanged && !modelChanged {
		return layer
	}
	layer.Providers = maps.Clone(layer.Providers)
	if layer.Providers == nil {
		layer.Providers = map[string]config.ProviderConfig{}
	}
	if providerChanged {
		layer.Provider = d.provider
		_, known := config.Defaults().Providers[d.provider]
		_, saved := layer.Providers[d.provider]
		if found := findingFor(findings, d.provider); found != nil && found.Settings != nil && !known && !saved {
			layer.Providers[d.provider] = *found.Settings
		}
	}
	if modelChanged {
		if layer.Model != "" || d.provider == autoProvider {
			layer.Model = model
		} else {
			entry := layer.Providers[d.provider]
			entry.Model = model
			layer.Providers[d.provider] = entry
		}
	}
	return layer
}

// changedDescriptions keeps the edited descriptions that differ from the
// tool's own, and the saved ones of tools not loaded now.
func (d *settingsDraft) changedDescriptions() map[string]string {
	changed := map[string]string{}
	for name, description := range d.savedDescriptions {
		if _, shown := d.descriptions[name]; !shown {
			changed[name] = description
		}
	}
	for name, description := range d.descriptions {
		trimmed := strings.TrimSpace(*description)
		if trimmed != strings.TrimSpace(d.defaultDescriptions[name]) {
			changed[name] = trimmed
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return changed
}

func parseCount(text string) (int, error) {
	value, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || value < 0 {
		return 0, fmt.Errorf("use a whole number, 0 for the default")
	}
	return value, nil
}

// parseIndexCap parses one of the memo index caps; 0 or less is no limit.
func parseIndexCap(text string) (int, error) {
	value, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		return 0, fmt.Errorf("use a whole number, 0 or less for no limit")
	}
	return value, nil
}

func parseAtLeast(text string, least int) (int, error) {
	value, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || value < least {
		return 0, fmt.Errorf("use a whole number, %d or more", least)
	}
	return value, nil
}

func parseFraction(text string) (float64, error) {
	value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || value < 0 || value >= 1 {
		return 0, fmt.Errorf("use a fraction from 0 (never) to below 1")
	}
	return value, nil
}

func unlessDefault[T comparable](value, builtin T) T {
	var zero T
	if value == builtin {
		return zero
	}
	return value
}

// unlessDefaultList returns an empty list, not nil, for "none ticked":
// "confirm = []" asks for nothing, while leaving the key out keeps the default.
func unlessDefaultList(value, builtin []string) []string {
	if slices.Equal(value, builtin) {
		return nil
	}
	if value == nil {
		return []string{}
	}
	return value
}

func findingFor(findings []detect.Finding, provider string) *detect.Finding {
	for i := range findings {
		if findings[i].Provider == provider && findings[i].Usable {
			return &findings[i]
		}
	}
	return nil
}

// followProvider takes the provider and model of layer, chosen in the
// provider form, as the ones the draft starts from.
func (d *settingsDraft) followProvider(layer config.Config) {
	fresh := newSettingsDraft(layer)
	d.provider, d.initialProvider = fresh.provider, fresh.initialProvider
	d.model, d.initialModel = fresh.model, fresh.initialModel
}

// snapshot returns what puts the draft back as it is now.
func (d *settingsDraft) snapshot() func() {
	saved := *d
	saved.alwaysLoaded = slices.Clone(d.alwaysLoaded)
	saved.confirm = slices.Clone(d.confirm)
	saved.disabled = slices.Clone(d.disabled)
	saved.btw = slices.Clone(d.btw)
	saved.btwBang = slices.Clone(d.btwBang)
	saved.mcpDisabled = slices.Clone(d.mcpDisabled)
	saved.skillsDisabled = slices.Clone(d.skillsDisabled)
	saved.plugins = clonePluginSettings(d.plugins)
	texts := map[string]string{}
	for name, text := range d.descriptions {
		texts[name] = *text
	}
	modes := map[modeKind]map[string]string{}
	for kind, entries := range d.modes {
		modes[kind] = map[string]string{}
		for name, mode := range entries {
			modes[kind][name] = *mode
		}
	}
	return func() {
		descriptions, modePointers := d.descriptions, d.modes
		*d = saved
		d.descriptions, d.modes = descriptions, modePointers
		for name, text := range texts {
			*descriptions[name] = text
		}
		for kind, entries := range modes {
			for name, mode := range entries {
				*modePointers[kind][name] = mode
			}
		}
	}
}

// modeKind says what a mode is for.
type modeKind int

const (
	toolModes modeKind = iota
	mcpModes
	skillModes
)

// modeOf is the mode of one tool, server or skill, as edited: the file's
// until it is changed.
func (d *settingsDraft) modeOf(kind modeKind, name string) *string {
	if mode, ok := d.modes[kind][name]; ok {
		return mode
	}
	mode := string(d.savedModes[kind][name])
	d.modes[kind][name] = &mode
	return &mode
}

// modesOf is the map of modes to save: those set in the form, and the
// saved ones of names the form did not show.
func (d *settingsDraft) modesOf(kind modeKind) map[string]tools.Mode {
	modes := map[string]tools.Mode{}
	for name, mode := range d.savedModes[kind] {
		modes[name] = mode
	}
	for name, mode := range d.modes[kind] {
		if *mode == "" {
			delete(modes, name)
		} else {
			modes[name] = tools.Mode(*mode)
		}
	}
	if len(modes) == 0 {
		return nil
	}
	return modes
}
