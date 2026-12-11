package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

const ctxToolName = "ctx"

// ContextUsage is the state of the agent's context, as the ctx tool reads
// it: how many tokens the next request will take, the window it goes on
// with, the fraction at which the auto compaction triggers, and whether the
// auto compaction does at the next step.
type ContextUsage struct {
	Used        int
	Window      int
	CompactAt   float64
	WillCompact bool
}

// ContextView is what the ctx tool reads and acts on, backed by the agent.
// Compact and Write nil leave the tool for status alone, as the settings
// can ask for.
type ContextView struct {
	Usage func() ContextUsage
	// Compact asks for a compaction before the next request, with an
	// instruction for the summary; endTurn ends the turn once applied.
	Compact func(instruction string, endTurn bool)
	// Write asks for a compaction with a summary the model wrote itself;
	// an empty summary is refused.
	Write func(summary string, endTurn bool) error
}

func ctxTool() Tool {
	return Tool{
		Name:        ctxToolName,
		Description: "Your context window and compaction. status tells how much is used and when the auto compaction triggers; compact and write make room before the next request, compact with an instruction for the summary, write with one you wrote. " + `{"action":"help"} explains each action.`,
		Schema: json.RawMessage(`{"type":"object","properties":{
"action":{"type":"string","enum":["status","compact","write","help"]},
"instruction":{"type":"string"},"summary":{"type":"string"},"continue":{"type":"boolean"},"topic":{"type":"string"}},"required":["action"]}`),
		Keywords: []string{"context", "compaction", "tokens", "window", "summarize", "summary", "room"},
		Run:      runCtx,
		Summary:  ctxSummary,
	}
}

var ctxHelp = []helpTopic{
	{name: "status", text: "how much of the window is used and when the auto compaction triggers"},
	{name: "compact", text: "make room before the next request: the conversation is summarized; instruction says what the summary must keep"},
	{name: "write", text: "make room with a summary you wrote yourself, no request asked for it; summary carries the text"},
	{name: "continue", text: "left out, the turn goes on after making room; false ends the turn there, for when the next task comes from the user"},
}

func runCtx(_ context.Context, env Env, raw json.RawMessage) (string, error) {
	if env.Context == nil {
		return "", errors.New("ctx is not available here")
	}
	var args struct {
		Action      string `json:"action"`
		Instruction string `json:"instruction"`
		Summary     string `json:"summary"`
		Continue    *bool  `json:"continue"`
		Topic       string `json:"topic"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return "", err
	}
	endTurn := args.Continue != nil && !*args.Continue
	switch args.Action {
	case "help":
		return help(ctxHelp, args.Topic)
	case "status":
		return renderUsage(env.Context.Usage()), nil
	case "compact":
		if env.Context.Compact == nil {
			return "", errors.New("compacting is off in the settings")
		}
		env.Context.Compact(args.Instruction, endTurn)
		return roomNote("compaction asked, it applies before the next request", endTurn), nil
	case "write":
		if env.Context.Write == nil {
			return "", errors.New("compacting is off in the settings")
		}
		if err := env.Context.Write(args.Summary, endTurn); err != nil {
			return "", err
		}
		return roomNote("summary asked, it takes the place of the history before the next request", endTurn), nil
	default:
		return "", fmt.Errorf("action %q: use status, compact, write or help", args.Action)
	}
}

// roomNote is what a compaction ask answers with, saying that the turn ends
// after it when it does.
func roomNote(asked string, endTurn bool) string {
	if !endTurn {
		return asked
	}
	return asked + "; the turn ends after it"
}

// renderUsage is the context state as the model reads it.
func renderUsage(usage ContextUsage) string {
	if usage.Window <= 0 {
		return fmt.Sprintf("%s tokens in use; the window is unknown, no auto compaction triggers", ctxTokens(usage.Used))
	}
	used := fmt.Sprintf("%s of %s tokens used (%.0f%%)", ctxTokens(usage.Used), ctxTokens(usage.Window), 100*float64(usage.Used)/float64(usage.Window))
	if usage.CompactAt <= 0 {
		return used + "; the auto compaction is off"
	}
	at := fmt.Sprintf("%.0f%% (%s)", 100*usage.CompactAt, ctxTokens(int(float64(usage.Window)*usage.CompactAt)))
	if usage.WillCompact {
		return used + "; the auto compaction at " + at + " does at the next step"
	}
	return used + "; the auto compaction does at " + at
}

// ctxTokens is a count as the model reads it: 1.2k past a thousand.
func ctxTokens(count int) string {
	if count < 1000 {
		return strconv.Itoa(count)
	}
	return fmt.Sprintf("%gk", float64(count)/1000)
}

// ctxSummary is the line a ctx call shows in the user's view.
func ctxSummary(raw json.RawMessage) string {
	var args struct {
		Action string `json:"action"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return err.Error()
	}
	return args.Action
}
