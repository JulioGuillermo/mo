package tools

// The commands the interfaces' scripts run: a command runs at once when
// every part of it is covered by the interface's rules, fails at once
// when the user denied it, and waits for the user's answer otherwise,
// as the fs asks do. The rules are written in the language of the
// agent's command rules, where * stands for anything.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jg/mo/internal/permissions"
)

// ExecPerm is the kind of a permission ask about a command, for the
// screens that answer them.
const ExecPerm = "exec"

// execPermission tells whether a script may run cmd, asking the user
// when the interface keeps no rule covering every part of it. The lock
// is held, as it is for every script that runs; while the answer is
// awaited it is let go, and it waits as long as it takes, as the fs
// asks do. A part that runs code mo cannot read asks every time, as a rule
// alone never lets it through, and a pipe or a write asks unless a rule of
// its own covers it.
func (u *UIs) execPermission(ui *UI, cmd string) error {
	text := strings.Join(strings.Fields(cmd), " ")
	if text == "" {
		return errors.New("there is no command to run")
	}
	if execDenied(ui.ExecDeny, text) {
		return fmt.Errorf("the user denied %s", text)
	}
	policy, err := permissions.New(permissions.ModeAsk, ui.ExecRules, nil)
	if err != nil {
		return err
	}
	var unknown []permissions.Command
	parts, splitErr := permissions.CommandsIn(cmd, CurrentShell().PowerShell())
	if splitErr != nil {
		// A command that does not parse cannot be checked part by part:
		// the whole of it is asked, and a rule may cover it as it is.
		if verdict, _ := policy.CheckCommand(permissions.Command{Text: text}); verdict != permissions.Allowed {
			unknown = append(unknown, permissions.Command{Text: text})
		}
	}
	for _, part := range parts {
		if execDenied(ui.ExecDeny, part.Text) {
			return fmt.Errorf("the user denied %s", part.Text)
		}
		verdict, rule := policy.CheckCommand(part)
		if verdict == permissions.Blocked {
			return fmt.Errorf("blocked by the rule %q", rule)
		}
		if verdict != permissions.Allowed || part.HeldBack() {
			unknown = append(unknown, part)
			continue
		}
		for _, junction := range part.Junctions() {
			if verdict, _ := policy.CheckJunction(junction); verdict != permissions.Allowed {
				unknown = append(unknown, permissions.Command{Text: junction.Text})
				break
			}
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	texts := make([]string, 0, len(unknown))
	for _, part := range unknown {
		texts = append(texts, part.Text)
	}
	reply := u.askUser(FsAsk{UI: ui.ID, Conv: ui.Conversation, Kind: ExecPerm, Command: text, Parts: texts})
	if reply.err != nil {
		return reply.err
	}
	if !reply.allow {
		ui.ExecDeny = appendNew(ui.ExecDeny, text)
		u.save()
		return fmt.Errorf("the user denied %s", text)
	}
	for line := range strings.Lines(reply.rule) {
		if rule := strings.TrimSpace(line); rule != "" {
			ui.ExecRules = appendNew(ui.ExecRules, rule)
		}
	}
	u.save()
	return nil
}

// execDenied tells whether the user denied a command, compared as the
// rules read commands: its words joined with single spaces.
func execDenied(deny []string, text string) bool {
	return slices.Contains(deny, strings.Join(strings.Fields(text), " "))
}

// appendNew adds an item the list does not have already.
func appendNew(list []string, item string) []string {
	if slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}
