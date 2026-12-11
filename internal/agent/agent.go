// Package agent runs the conversation loop: send the history to the model,
// run the tools it asks for, send the results back, until it answers in text.
package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jg/mo/internal/llm"
	"github.com/jg/mo/internal/permissions"
	"github.com/jg/mo/internal/tools"
)

const (
	deniedResult    = "The user denied this call. Ask them how to proceed."
	cancelledResult = "Cancelled by the user before it ran."
	// LimitRetries is how many times a request a short limit refused is sent again.
	LimitRetries = 3
)

type Decision int

const (
	Deny Decision = iota
	Allow
	AllowAlways
)

// ApprovalRequest is asked for every call to a tool in ConfirmTools and for
// every call with a Warning, such as a change outside the working directory.
// For the latter, AllowAlways counts as Allow, so they are asked every time.
type ApprovalRequest struct {
	Call    llm.ToolCall
	Summary string
	Warning string
	// Reason says why a call that rules check was not let through.
	Reason string
	// Commands are the parts of a shell command or fetch no rule allows,
	// to offer as new rules; Ruled is set for every call rules check.
	Commands []string
	Ruled    bool
}

type Agent struct {
	Provider llm.Provider
	// ProviderName names Provider in the settings, to show.
	ProviderName string
	Model        string
	System       string
	MaxTokens    int
	// Effort is how hard a model that reasons thinks in the turns; empty
	// is its default. Compaction and the auto-mode judge keep the default.
	Effort string
	// Voice asks a model that talks to say its replies, in the mode of
	// llm.Request's Voice; SpeakCalls keeps the speech of a reply that only
	// calls tools, which is dropped otherwise.
	Voice        string
	SpeakCalls   bool
	Tools        *tools.Registry
	ConfirmTools []string

	Window        int
	CompactAt     float64
	CompactPrompt string
	Strategy      string

	// KeepReasoning is how much of its own reasoning the model gets back
	// with the conversation; none, which is also the zero value, only shows
	// it and saves tokens.
	KeepReasoning Reasoning
	// TodoInject is when the task list of the todo tool goes back to the
	// model with the conversation, as the history alone may lose it; none,
	// which is also the zero value, never does.
	TodoInject TodoInject
	// MemoryIndexOpts are the caps and the order of the memo index; when
	// IndexOnCompact is set, the index goes back into the history after a
	// compaction, where memos written mid-session first show up.
	MemoryIndexOpts tools.IndexOpts
	IndexOnCompact  bool

	Loop LoopGuard
	// inReply is the reply being written with the calls it ran so far and
	// their results, for the loop guard to see while it is not in the
	// history yet; only the early calls' goroutine touches it.
	inReply []llm.Message
	// EarlyCalls runs each call of a reply as soon as it is written, asking
	// what it needs while the reply goes on, instead of once it ends.
	EarlyCalls bool
	// measuredBytesPerToken is what the provider's last count said a token
	// takes, for the estimates; 0 before any.
	measuredBytesPerToken float64
	// MaxSteps is how many replies a run may ask the model for; 0 for no
	// limit. Subagents have one.
	MaxSteps int

	// Permissions is the mode and rules in force; without it the calls in
	// ConfirmTools and those with a warning ask.
	Permissions *permissions.Policy

	RewritePrompt func(ctx context.Context, prompt string) string
	BlockToolCall func(ctx context.Context, call llm.ToolCall) string
	// ReadOnly blocks every call that would change something.
	ReadOnly bool
	// AfterToolCall may change what a call gave before the model reads it.
	AfterToolCall func(ctx context.Context, call llm.ToolCall, output string, isError bool) string
	// EndTurn hears how a turn ended: the prompt, the model's last answer,
	// and the error it ended with, nil when it ended well.
	EndTurn func(prompt, answer string, err error)
	// StreamPiece hears each piece of the reply as it comes, text or
	// reasoning; it must not block.
	StreamPiece func(kind llm.EventKind, text string)

	History   []llm.Message
	LastUsage llm.Usage

	historyAtUsage      int
	sizeAfterCompaction int
	currentRequest      string

	// ctxAsk is a compaction the model asked for with the ctx tool, kept
	// until the next step applies it; ctxAskMu guards it against the tool's
	// goroutine, an early call running while the reply is written.
	ctxAsk   compactAsk
	ctxAskMu sync.Mutex

	loops int
	// Refresh asks the server what it serves now, given the model and window
	// in use, and answers the ones to go on with; nil when the server cannot
	// change under the agent. modelMu guards Model and Window against the
	// readers outside the agent's own goroutine.
	Refresh func(ctx context.Context, reason CheckReason, model string, window int) ModelCheck
	modelMu sync.RWMutex
	// visuals says what the user's screen draws of an answer; modelMu
	// guards it too.
	visuals string

	alwaysAllowed map[string]bool
	queued        queue
	told          notes
	pluginInbox   notes
	// partial is the answer being streamed, kept when the user stops it,
	// with its reasoning; shown is what of them was shown before a call
	// run while the reply was written. The stream writes them while a
	// call runs, hence the lock.
	partialMu        sync.Mutex
	partial          strings.Builder
	partialReasoning strings.Builder
	shownText        string
	shownReasoning   string
	// streamTiming is the timing of the reply being streamed, for a reply
	// the user stops to keep.
	streamTiming *llm.Timing
	judgedSafe   map[string]bool
	stop         stopRequest
}

// ContextCut is a cut of the history down to make room, by a summary or by
// dropping the oldest turns: Before is the history as it was, whole; Removed
// is how many messages went from its start; AllGone says none was kept and
// the summary took its whole place.
type ContextCut struct {
	Before  []llm.Message
	Removed int
	AllGone bool
}

// Hooks lets the caller follow a run. Every field is optional. Without
// Approve, every call that needs confirmation is denied.
type Hooks struct {
	OnEvent     func(llm.Event)
	OnAssistant func(llm.Message)
	OnToolStart func(call llm.ToolCall, summary string)
	OnToolDone  func(call llm.ToolCall, output string, isError bool)
	OnUsage     func(llm.Usage)
	OnCompact   func(before, after int)
	// OnCompactText carries each piece of the summary as the model writes
	// it while compacting, so the caller can watch the summary being made.
	OnCompactText func(text string)
	// OnActivity says what the agent waits on besides the reply, to show
	// in place of a plain "working": compacting, judging a command. An
	// empty text says it is back to the reply.
	OnActivity func(text string)
	OnNotice   func(text string)
	// OnQueued says the model now reads that many of the messages queued
	// while it worked, the oldest first.
	OnQueued func(count int)
	// OnStep gives a copy of the history after each reply and each round
	// of results, to save as the turn goes.
	OnStep    func(history []llm.Message)
	OnLoopCut func(repeated string)
	// OnContextCut gives the cut of the history when it is cut down to make
	// room, by a summary or by dropping the oldest turns, so the caller can
	// keep what was there and reposition what the cut moved: it is gone from
	// the agent's own.
	OnContextCut func(cut ContextCut)
	// OnWarning is a notice that must stand out, as a model the provider no
	// longer offers; without it OnNotice says it.
	OnWarning func(text string)
	// OnModel says the server now serves another model or has another
	// context window than the agent went on with, as found when a turn
	// starts or CheckModel is called.
	OnModel func(model string, window int)
	Approve func(ctx context.Context, request ApprovalRequest) Decision
	// Interact asks the user everything the calls of a reply need at once;
	// it takes the place of Approve.
	Interact func(ctx context.Context, interaction Interaction) Reply
	// SaveSpeech keeps a reply's speech, and names the file it went to;
	// an empty name is a speech not kept.
	SaveSpeech func(speech llm.Speech) string
	// OnReplyEnd hears each reply once whole, with what it said in the
	// model's voice, if anything was kept.
	OnReplyEnd func(reply llm.Message)
}

func (a *Agent) Run(ctx context.Context, prompt string, hooks Hooks) error {
	return a.RunTyped(ctx, prompt, prompt, hooks)
}

// RunTyped is Run with what the user typed, kept with the message when
// what reaches the model differs from it.
func (a *Agent) RunTyped(ctx context.Context, prompt, typed string, hooks Hooks) error {
	a.settleUnanswered()
	// An ask a stopped or failed turn left is dropped: a new prompt goes on
	// with its own room, not with what the turn before asked for.
	a.clearCompactAsk()
	if a.RewritePrompt != nil {
		prompt = a.RewritePrompt(ctx, prompt)
	}
	message := a.promptMessage(prompt, hooks)
	message.Timing = llm.StartedNow()
	a.History = append(a.History, withInput(message, typed))
	a.step(hooks)
	a.currentRequest = prompt
	a.loops = 0
	return a.turn(ctx, hooks)
}

// CheckReason says why the model is checked: a server that changes often is
// asked at every turn, one that is stable only when something may have gone
// wrong or the conversation starts over.
type CheckReason int

const (
	// CheckTurn is a turn starting: a message, /continue, queued messages or
	// jobs that ended.
	CheckTurn CheckReason = iota
	// CheckCompact is before a compaction, which depends on the window.
	CheckCompact
	// CheckNew is a new conversation.
	CheckNew
	// CheckFailure is a request that failed, whose cause may be the model.
	CheckFailure
	// CheckModels is the list of models being opened: what is in use is
	// marked in it.
	CheckModels
)

// ModelCheck is what Refresh found: the model and context window to go on
// with, and a note for the user when the model is no longer offered.
type ModelCheck struct {
	Model  string
	Window int
	Notice string
}

// CheckModel asks the server what it serves now, and goes on with its model
// and context window when they changed, telling OnModel; a model the server
// no longer offers is told by OnWarning. It reports whether the model or the
// window changed. Refresh says for which reasons it asks: llama-server at all
// of them, so a server restarted with another model between messages is
// followed before anything is sent and the window compaction depends on is
// the server's; the others at a new conversation and after a failed request,
// not while the model writes, which shows it is there.
func (a *Agent) CheckModel(ctx context.Context, hooks Hooks, reason CheckReason) bool {
	if a.Refresh == nil {
		return false
	}
	a.modelMu.RLock()
	model, window := a.Model, a.Window
	a.modelMu.RUnlock()
	check := a.Refresh(ctx, reason, model, window)
	if check.Notice != "" {
		switch {
		case hooks.OnWarning != nil:
			hooks.OnWarning(check.Notice)
		case hooks.OnNotice != nil:
			hooks.OnNotice(check.Notice)
		}
	}
	newModel, newWindow := check.Model, check.Window
	if newModel == "" {
		newModel = model
	}
	if newWindow <= 0 {
		newWindow = window
	}
	if newModel == model && newWindow == window {
		return false
	}
	a.modelMu.Lock()
	a.Model, a.Window = newModel, newWindow
	a.modelMu.Unlock()
	if hooks.OnModel != nil {
		hooks.OnModel(newModel, newWindow)
	}
	return true
}

// ContextWindow is the context window the agent goes on with, safe to read
// while a turn runs.
func (a *Agent) ContextWindow() int {
	a.modelMu.RLock()
	defer a.modelMu.RUnlock()
	return a.Window
}

// modelName is the model requests go to, safe to read while a turn runs.
func (a *Agent) modelName() string {
	a.modelMu.RLock()
	defer a.modelMu.RUnlock()
	return a.Model
}

// turn asks the model and answers its tool calls until it ends.
func (a *Agent) turn(ctx context.Context, hooks Hooks) error {
	err := a.steps(ctx, hooks)
	if a.EndTurn != nil {
		a.EndTurn(a.currentRequest, a.lastAnswer(), err)
	}
	return err
}

// lastAnswer is the text the model last wrote in this turn.
func (a *Agent) lastAnswer() string {
	for i := len(a.History) - 1; i >= 0; i-- {
		message := a.History[i]
		if message.Role == llm.RoleUser {
			return ""
		}
		if message.Role == llm.RoleAssistant && strings.TrimSpace(message.Text) != "" {
			return message.Text
		}
	}
	return ""
}

// runTool runs a call and lets AfterToolCall change what it gave; cutShort
// tells that a stop cut its work short, though it ended.
func (a *Agent) runTool(ctx context.Context, call llm.ToolCall) (output string, isError, cutShort bool) {
	ctx, mark := tools.WithCutShortMark(ctx)
	output, isError = a.Tools.Run(ctx, call)
	if a.AfterToolCall != nil {
		output = a.AfterToolCall(ctx, call, output, isError)
	}
	return output, isError, mark.Load()
}

// steps runs the model and its calls until it answers in text.
func (a *Agent) steps(ctx context.Context, hooks Hooks) error {
	a.CheckModel(ctx, hooks, CheckTurn)
	limit := a.MaxSteps
	if limit == 0 && a.Loop.Enabled {
		limit = a.Loop.Steps
	}
	for steps := 0; ; steps++ {
		if a.Stopping() {
			return context.Canceled
		}
		if limit > 0 && steps >= limit {
			return ErrStepLimit
		}
		a.tellEndedJobs()
		a.tellNotes()
		a.deliverQueued(hooks)
		// An ask of the model's is applied where the auto compaction would
		// be, before the request, with the turn's calls all answered.
		ask, hasAsk := a.takeCompactAsk()
		if hasAsk || a.WillCompact() {
			a.CheckModel(ctx, hooks, CheckCompact)
		}
		switch {
		case hasAsk:
			// The request being worked on goes on with the summary while
			// the turn goes on; an endTurn ask leaves the summary alone,
			// as /compact does, the next prompt going on with.
			request := ""
			if !ask.endTurn {
				request = a.currentRequest
			}
			if ask.summary != "" {
				a.applySummary(hooks, ask.summary, request)
			} else {
				a.makeRoomWith(ctx, hooks, ask.instruction, request)
			}
		case a.WillCompact():
			a.makeRoom(ctx, hooks)
		}
		if hasAsk && ask.endTurn {
			return nil
		}
		early := a.startEarlyCalls(ctx, hooks)
		replyCtx, replyEnded := a.writingReply(ctx)
		response, repeated, err := a.streamRetrying(replyCtx, hooks, early)
		_, limited := llm.LimitOf(err)
		if err != nil && !limited && replyCtx.Err() == nil && (early == nil || !early.any()) && a.withoutMedia() {
			if hooks.OnNotice != nil {
				hooks.OnNotice(fmt.Sprintf("the model did not take the images, audio or video (%v); sending without them", err))
			}
			if early != nil {
				early.abort()
				early = a.startEarlyCalls(ctx, hooks)
			}
			response, repeated, err = a.stream(replyCtx, hooks, early)
		}
		replyEnded()
		if err != nil {
			stopped := ctx.Err() != nil || a.heldBack()
			waits := stopped && ctx.Err() == nil
			if a.keepEarly(early, stopped, waits) {
				a.noteToolMedia()
			} else if stopped {
				a.keepPartial()
			}
			if stopped {
				return context.Canceled
			}
			a.CheckModel(ctx, hooks, CheckFailure)
			return err
		}
		if repeated != "" {
			a.keepEarly(early, false, false)
			if err := a.cutLoopingReply(repeated, hooks); err != nil {
				return err
			}
			continue
		}
		a.keepSpeech(&response.Message, hooks)
		markSilent(&response.Message)
		// The early calls' goroutine reads the history: it is done before
		// the history changes.
		var ran []*earlyCall
		if early != nil {
			// What was written shows once, before any call runs, whether
			// the first call or the end of the reply comes first; the end
			// shows only the rest, before the calls left are waited for.
			if len(response.Message.ToolCalls) > 0 {
				early.showWritten()
			}
			if hooks.OnAssistant != nil {
				hooks.OnAssistant(a.unshown(response.Message))
			}
			ran = early.finish(response.Message.ToolCalls)
		}
		a.History = append(a.History, response.Message)
		a.LastUsage = response.Usage
		a.historyAtUsage = len(a.History)
		a.measure(response.Usage)
		if hooks.OnUsage != nil {
			hooks.OnUsage(response.Usage)
		}
		a.step(hooks)
		if early == nil && hooks.OnAssistant != nil {
			hooks.OnAssistant(response.Message)
		}
		if hooks.OnReplyEnd != nil {
			hooks.OnReplyEnd(response.Message)
		}
		if len(response.Message.ToolCalls) == 0 {
			return nil
		}
		asked := len(a.History) - 1
		var unfinished map[string]bool
		if early != nil {
			unfinished = a.answerEarly(ctx, ran, response.Message.ToolCalls)
		} else {
			unfinished = a.answerToolCalls(ctx, response.Message.ToolCalls, hooks)
		}
		// Calls left unfinished with the context alive were held back or
		// cut short by a stop that let the others end.
		if ctx.Err() != nil || len(unfinished) > 0 {
			a.dropUnfinished(asked, unfinished)
			a.noteToolMedia()
			a.step(hooks)
			return context.Canceled
		}
		a.noteToolMedia()
		a.step(hooks)
		if a.looping() {
			return ErrLooping
		}
	}
}

// stamped is a message mo adds, timed as made now unless it has a timing.
func stamped(message llm.Message) llm.Message {
	if message.Timing == nil {
		message.Timing = llm.StartedNow().Ended()
	}
	return message
}

// markSilent makes an answer with no text and no call say so, as the
// provider stopped it without telling why: shown, and kept for the model.
func markSilent(message *llm.Message) {
	if strings.TrimSpace(message.Text) != "" || len(message.ToolCalls) > 0 {
		return
	}
	message.Text = llm.SilentNote
	if message.Speech != nil {
		message.Text = spokenNote
	}
}

const spokenNote = "[answered aloud only, without text]"

// keepSpeech drops the speech of a reply that only calls tools, unless
// SpeakCalls keeps it, and has SaveSpeech save the rest.
func (a *Agent) keepSpeech(reply *llm.Message, hooks Hooks) {
	if reply.Speech != nil && strings.TrimSpace(reply.Text) == "" && len(reply.ToolCalls) > 0 && !a.SpeakCalls {
		reply.Speech = nil
	}
	if reply.Speech != nil && hooks.SaveSpeech != nil {
		reply.SpeechFile = hooks.SaveSpeech(*reply.Speech)
	}
}

// step gives the history as it is now to OnStep.
func (a *Agent) step(hooks Hooks) {
	if hooks.OnStep != nil {
		hooks.OnStep(slices.Clone(a.History))
	}
}

// stream sends the request and, with the loop guard on, cuts the reply as
// soon as it repeats itself, returning the repeated piece instead of it.
func (a *Agent) stream(ctx context.Context, hooks Hooks, early *earlyRunner) (llm.Response, string, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var watch *repeatWatch
	if a.Loop.Enabled {
		watch = newRepeatWatch(a.Loop.StreamRepeats)
	}
	repeated := ""
	a.resetPartial()
	timing := llm.StartedNow()
	a.streamTiming = timing
	response, err := a.Provider.Stream(streamCtx, a.request(), func(event llm.Event) {
		if repeated != "" {
			return
		}
		timing.Saw(event.Kind, time.Now())
		switch event.Kind {
		case llm.EventText, llm.EventReasoning:
			if a.StreamPiece != nil {
				a.StreamPiece(event.Kind, event.Text)
			}
			a.partialMu.Lock()
			if event.Kind == llm.EventText {
				a.partial.WriteString(event.Text)
			} else {
				a.partialReasoning.WriteString(event.Text)
			}
			a.partialMu.Unlock()
		case llm.EventToolCall:
			if early != nil {
				early.piece(event)
			}
		}
		if hooks.OnEvent != nil {
			hooks.OnEvent(event)
		}
		if watch != nil {
			repeated = watch.add(event)
		}
		if repeated != "" {
			cancel()
		}
	})
	if repeated == "" {
		if err == nil {
			usage := response.Usage
			timing.Usage = &usage
			response.Message.Timing = timing.Ended()
		}
		return response, "", err
	}
	if early == nil || !early.any() {
		a.resetPartial()
	}
	if ctx.Err() != nil {
		return llm.Response{}, "", ctx.Err()
	}
	return llm.Response{}, repeated, nil
}

// streamRetrying is stream, sent again when a short limit or an overloaded
// server refuses it before anything came: after the wait the provider asks
// for, else 2, 4 and 8 seconds, LimitRetries times at most.
func (a *Agent) streamRetrying(ctx context.Context, hooks Hooks, early *earlyRunner) (llm.Response, string, error) {
	for attempt := 1; ; attempt++ {
		response, repeated, err := a.stream(ctx, hooks, early)
		if timing := response.Message.Timing; timing != nil {
			timing.Retries = attempt - 1
		}
		limit, limited := llm.LimitOf(err)
		if !limited || limit.Plan || attempt > LimitRetries || ctx.Err() != nil || a.streamedAnything(early) {
			return response, repeated, err
		}
		wait := limit.RetryAfter
		if wait <= 0 {
			wait = time.Duration(1<<attempt) * time.Second
		}
		hooks.activity(fmt.Sprintf("%s · retrying in %s (%d of %d)", limit.Reason, llm.Span(wait), attempt, LimitRetries))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			hooks.activity("")
			return response, repeated, ctx.Err()
		}
		hooks.activity("")
	}
}

func (a *Agent) streamedAnything(early *earlyRunner) bool {
	a.partialMu.Lock()
	defer a.partialMu.Unlock()
	return a.partial.Len() > 0 || a.partialReasoning.Len() > 0 || (early != nil && early.any())
}

// answerToolCalls gives every call a result, also the ones skipped after a
// cancel.
func (a *Agent) announceBlocked(call llm.ToolCall, reason string, hooks Hooks) {
	if hooks.OnToolStart != nil {
		hooks.OnToolStart(call, a.Tools.Summary(call))
	}
	if hooks.OnToolDone != nil {
		hooks.OnToolDone(call, reason, true)
	}
}

func (a *Agent) request() llm.Request {
	return llm.Request{
		Model:     a.Model,
		System:    a.system(),
		Messages:  a.sentHistory(),
		Tools:     a.Tools.Specs(a.History),
		MaxTokens: a.MaxTokens,
		Effort:    a.Effort,
		Voice:     a.Voice,
	}
}

// Reasoning says how much of its own reasoning the model gets back.
type Reasoning string

const (
	// ReasoningOff sends none: it is only shown.
	ReasoningOff Reasoning = "off"
	// ReasoningTurn sends that of the turn in progress, from the user's last
	// prompt on, which the model needs between its calls, and none of the
	// turns before, as the Gemma and Qwen templates ask.
	ReasoningTurn Reasoning = "turn"
	// ReasoningAll sends all of it.
	ReasoningAll Reasoning = "all"
)

// sentHistory is the history as the model gets it: with the reasoning it is
// kept, none, that of the turn in progress, or all, and no timing.
func (a *Agent) sentHistory() []llm.Message {
	// Reasoning goes from this message on.
	from := 0
	switch a.KeepReasoning {
	case ReasoningAll:
	case ReasoningTurn:
		from = a.lastUserMessage()
	default:
		from = len(a.History)
	}
	sent := slices.Clone(a.History)
	for i := range sent {
		sent[i].Timing = nil
		sent[i].Stopped = false
		if i < from {
			sent[i].Reasoning = ""
			sent[i].Thinking = nil
		}
	}
	return append(sent, a.sentTodos()...)
}

// TakeConversation moves the conversation of another agent into this one,
// to keep it when the session is rebuilt with new settings. Approvals given
// with "always" are not taken: the new settings decide what asks.
func (a *Agent) TakeConversation(from *Agent) {
	a.History = from.History
	a.LastUsage = from.LastUsage
	a.historyAtUsage = from.historyAtUsage
	a.sizeAfterCompaction = from.sizeAfterCompaction
	a.currentRequest = from.currentRequest
}

// makeRoom shrinks the context before a request, by dropping the oldest
// turns or by compacting, keeping the turn in progress and the request
// being worked on.
func (a *Agent) makeRoom(ctx context.Context, hooks Hooks) {
	a.shrink(ctx, hooks, "", true, a.currentRequest)
}

// makeRoomWith is makeRoom with an instruction for the summary and a
// request to keep with it, as an ask of the model's carries them: everything
// is summed up, no turn of the conversation being kept.
func (a *Agent) makeRoomWith(ctx context.Context, hooks Hooks, instruction, request string) {
	a.shrink(ctx, hooks, instruction, false, request)
}

// shrink is makeRoom's body, by the strategy in force. When compacting
// fails the turn goes on as it is, and no new attempt is made until the
// conversation grows.
func (a *Agent) shrink(ctx context.Context, hooks Hooks, instruction string, keepTurn bool, request string) {
	if a.Strategy == StrategyDrop {
		a.dropOldest(hooks)
		return
	}
	err := a.compact(ctx, hooks, instruction, keepTurn, request)
	if err == nil || ctx.Err() != nil {
		return
	}
	a.sizeAfterCompaction = a.ContextUsed()
	if hooks.OnNotice != nil {
		hooks.OnNotice(fmt.Sprintf("could not compact the context (%v); going on without it", err))
	}
}

func (a *Agent) Clear() {
	a.History = nil
	a.LastUsage = llm.Usage{}
	a.historyAtUsage = 0
	a.sizeAfterCompaction = 0
	a.currentRequest = ""
}

// activity tells the caller what the agent waits on, when it listens.
func (h Hooks) activity(text string) {
	if h.OnActivity != nil {
		h.OnActivity(text)
	}
}
