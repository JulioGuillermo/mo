package permissions

import (
	"bytes"
	"path"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Command is one simple command of a shell script, its words as the shell
// reads them, quotes removed.
type Command struct {
	Text string
	// Source is the command as written in the script, quotes and
	// redirections kept, to show.
	Source string
	// Writes is set when the command sends its output to a file and no
	// rule may let it through: a PowerShell command or a killed job. A bash
	// command carries its writing redirections in Redir, where redirection
	// rules decide them.
	Writes bool
	// Hidden is set when it runs code mo cannot read, as a string given to
	// Invoke-Expression or a .NET method: no rule lets it through either.
	Hidden bool
	// PowerShell matches the rules as PowerShell reads commands: in any
	// case, an alias as its cmdlet.
	PowerShell bool
	// PipeLeft is the text of every pipeline stage before this command,
	// joined with " | "; empty when the command is first or alone.
	PipeLeft string
	// Redir is the command's file-writing redirections, normalized to
	// "> file" with >> counting as >; empty when none. Several join with a
	// space.
	Redir string
}

// Junction is a context of a command that rules decide separately from its
// own text: a pipe feeding it, or a redirection writing a file.
type Junction struct {
	// Text is the junction as rules see it, everything before the | or the
	// > included: "curl x | sh", or "ls > out.txt".
	Text string
	// Pipe tells a pipe junction from a redirection one, so each kind of
	// rule matches only its own.
	Pipe bool
}

// Junctions lists the contexts a command adds beyond its own text: the pipe
// feeding it, unless it only reads and shows, and its writing redirections.
// PowerShell commands and killed jobs have none.
func (c Command) Junctions() []Junction {
	var junctions []Junction
	if c.PipeLeft != "" && !IsSafeReader(c) {
		junctions = append(junctions, Junction{Text: c.PipeLeft + " | " + c.Text, Pipe: true})
	}
	if c.Redir != "" {
		text := c.Text
		if c.PipeLeft != "" {
			text = c.PipeLeft + " | " + text
		}
		junctions = append(junctions, Junction{Text: text + " " + c.Redir})
	}
	return junctions
}

// safeReaders only read and show, so a pipe into one of them needs no rule
// of its own. Not awk or sed: they write files.
var safeReaders = map[string]bool{"cut": true, "diff": true, "grep": true, "head": true, "sort": true, "tail": true, "uniq": true, "wc": true}

// IsSafeReader tells whether a command only reads and shows: its first word
// is a safe reader, an assignment before it not counting.
func IsSafeReader(command Command) bool {
	for _, word := range strings.Fields(command.Text) {
		if strings.Contains(word, "=") {
			continue
		}
		return safeReaders[path.Base(word)]
	}
	return false
}

// CommandsIn splits a script of PowerShell, or else of bash.
func CommandsIn(script string, powershell bool) ([]Command, error) {
	if powershell {
		return PowerShellCommands(script)
	}
	return Commands(script)
}

// HeldBack tells whether a rule alone never lets the command through.
func (c Command) HeldBack() bool {
	return c.Writes || c.Hidden
}

// Commands splits a script into its simple commands: those joined with
// pipes, && and ;, inside loops and conditions, and inside $(...) and
// backquotes. A script that does not parse gives an error, and asks.
func Commands(script string) ([]Command, error) {
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		return nil, err
	}
	left := pipeContext(file)
	var commands []Command
	syntax.Walk(file, func(node syntax.Node) bool {
		statement, ok := node.(*syntax.Stmt)
		if !ok {
			return true
		}
		if command, ok := statement.Cmd.(*syntax.CallExpr); ok {
			// bash -c 'script' runs that script: its commands are the
			// parts, when it is written out, so nothing changes it.
			if inner, ok := shellScript(command); ok && len(command.Assigns) == 0 && !writesFile(statement.Redirs) {
				parts, err := Commands(inner)
				if err == nil {
					commands = append(commands, parts...)
					return true
				}
			}
		}
		words := stageWords(statement)
		if len(words) > 0 {
			written := strings.Join(words, " ")
			// As written, unless it is long and holds commands of its own:
			// those are parts of their own, and it shows $(…) in their place.
			if start, end := int(statement.Pos().Offset()), int(statement.End().Offset()); start >= 0 && end <= len(script) && start < end {
				if as := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(script[start:end]), ";")); !holdsCommands(statement) || (len(as) <= shortSource && !strings.Contains(as, "\n")) {
					written = as
				}
			}
			commands = append(commands, Command{
				Text:     strings.Join(words, " "),
				Source:   written,
				PipeLeft: left[statement],
				Redir:    writeRedirs(statement.Redirs),
			})
		}
		return true
	})
	return commands, nil
}

// stageWords is a statement's words as the rules read them: its assignments
// and arguments, and its input redirections as < file, since what feeds a
// command is part of what it runs with.
func stageWords(statement *syntax.Stmt) []string {
	var words []string
	switch command := statement.Cmd.(type) {
	case *syntax.CallExpr:
		for _, assign := range command.Assigns {
			words = append(words, assignText(assign))
		}
		for _, word := range command.Args {
			words = append(words, wordText(word))
		}
	case *syntax.DeclClause:
		words = append(words, command.Variant.Value)
		for _, assign := range command.Args {
			words = append(words, assignText(assign))
		}
	}
	for _, redirect := range statement.Redirs {
		if redirect.Op == syntax.RdrIn {
			words = append(words, "< "+wordText(redirect.Word))
		}
	}
	return words
}

// pipeContext maps every stage of a pipeline to the text of all the stages
// before it, joined with " | ": the left pipeline as one junction text.
func pipeContext(file *syntax.File) map[*syntax.Stmt]string {
	left := map[*syntax.Stmt]string{}
	var text func(s *syntax.Stmt) string
	text = func(s *syntax.Stmt) string {
		if binary, ok := s.Cmd.(*syntax.BinaryCmd); ok && isPipe(binary.Op) {
			return text(binary.X) + " | " + text(binary.Y)
		}
		return strings.Join(stageWords(s), " ")
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		if binary, ok := node.(*syntax.BinaryCmd); ok && isPipe(binary.Op) {
			left[binary.Y] = text(binary.X)
		}
		return true
	})
	return left
}

func isPipe(op syntax.BinCmdOperator) bool {
	return op == syntax.Pipe || op == syntax.PipeAll
}

// writeRedirs is the statement's file-writing redirections, normalized to
// "> file" with >> counting as >, and none for /dev/null; several join with
// a space.
func writeRedirs(redirects []*syntax.Redirect) string {
	var written []string
	for _, redirect := range redirects {
		switch redirect.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll, syntax.RdrInOut, syntax.ClbOut:
			if target := wordText(redirect.Word); target != "/dev/null" {
				written = append(written, "> "+target)
			}
		}
	}
	return strings.Join(written, " ")
}

// writesFile tells whether a redirection sends output to a file other than
// /dev/null; copying one descriptor onto another, as 2>&1, writes nothing.
func writesFile(redirects []*syntax.Redirect) bool {
	for _, redirect := range redirects {
		switch redirect.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll, syntax.RdrInOut, syntax.ClbOut:
			if wordText(redirect.Word) != "/dev/null" {
				return true
			}
		}
	}
	return false
}

// shortSource is how long a part holding commands of its own may be and
// still show as written.
const shortSource = 60

// shells are the shells whose -c runs the script after it.
var shells = map[string]bool{"bash": true, "sh": true, "zsh": true, "dash": true, "ksh": true}

// shellScript is the script a shell's -c runs, as bash -c 'script' or
// sh -ec "script", when it is written out, nothing in it expanded.
func shellScript(command *syntax.CallExpr) (string, bool) {
	if len(command.Args) < 3 {
		return "", false
	}
	name, ok := literalWord(command.Args[0])
	if !ok || !shells[path.Base(name)] {
		return "", false
	}
	for i := 1; i < len(command.Args)-1; i++ {
		flag, ok := literalWord(command.Args[i])
		if !ok || !strings.HasPrefix(flag, "-") || strings.HasPrefix(flag, "--") {
			return "", false
		}
		if strings.HasSuffix(flag, "c") {
			return literalWord(command.Args[i+1])
		}
	}
	return "", false
}

// literalWord is a word's text when nothing in it is expanded.
func literalWord(word *syntax.Word) (string, bool) {
	var text strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			text.WriteString(unescape(part.Value))
		case *syntax.SglQuoted:
			if part.Dollar {
				return "", false
			}
			text.WriteString(part.Value)
		case *syntax.DblQuoted:
			for _, inner := range part.Parts {
				literal, ok := inner.(*syntax.Lit)
				if !ok {
					return "", false
				}
				text.WriteString(unquote(literal.Value))
			}
		default:
			return "", false
		}
	}
	return text.String(), true
}

// assignText is an assignment as written, the commands in it as $(…).
func assignText(assign *syntax.Assign) string {
	switch {
	case assign.Name == nil:
		return wordText(assign.Value)
	case assign.Value == nil && assign.Array == nil:
		return assign.Name.Value
	case assign.Value == nil:
		return assign.Name.Value + "=" + source(assign.Array)
	}
	return assign.Name.Value + "=" + wordText(assign.Value)
}

// holdsCommands tells whether a statement runs commands inside it, in
// $(...), backquotes or <(...).
func holdsCommands(statement *syntax.Stmt) bool {
	found := false
	syntax.Walk(statement.Cmd, func(node syntax.Node) bool {
		switch node.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst:
			found = true
		}
		return !found
	})
	return found
}

// shortWord is a word as written, each command in it as $(…), since it is
// a part of its own.
func shortWord(word *syntax.Word) string {
	var text strings.Builder
	var write func(parts []syntax.WordPart)
	write = func(parts []syntax.WordPart) {
		for _, part := range parts {
			switch part := part.(type) {
			case *syntax.CmdSubst:
				text.WriteString("$(…)")
			case *syntax.ProcSubst:
				text.WriteString("<(…)")
			case *syntax.DblQuoted:
				text.WriteString(`"`)
				write(part.Parts)
				text.WriteString(`"`)
			case *syntax.Lit:
				text.WriteString(part.Value)
			default:
				text.WriteString(source(part))
			}
		}
	}
	write(word.Parts)
	return text.String()
}

// wordText is a word without its quotes when it is plain text, else as
// written, so "$HOME/x" stays "$HOME/x" and no rule mistakes it for a path;
// the commands in it show as $(…).
func wordText(word *syntax.Word) string {
	var text strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			text.WriteString(unescape(part.Value))
		case *syntax.SglQuoted:
			text.WriteString(part.Value)
		case *syntax.DblQuoted:
			for _, inner := range part.Parts {
				literal, ok := inner.(*syntax.Lit)
				if !ok {
					return shortWord(word)
				}
				text.WriteString(unquote(literal.Value))
			}
		default:
			return shortWord(word)
		}
	}
	return text.String()
}

// unquote is text inside double quotes as the shell reads it: a backslash
// only escapes $, `, ", \ and a new line there.
func unquote(literal string) string {
	return strings.NewReplacer(`\$`, `$`, "\\`", "`", `\"`, `"`, `\\`, `\`, "\\\n", "").Replace(literal)
}

func unescape(literal string) string {
	var text strings.Builder
	escaped := false
	for _, character := range literal {
		if character == '\\' && !escaped {
			escaped = true
			continue
		}
		escaped = false
		text.WriteRune(character)
	}
	return text.String()
}

func source(node syntax.Node) string {
	var text bytes.Buffer
	_ = syntax.NewPrinter(syntax.Minify(true)).Print(&text, node)
	return strings.TrimSpace(text.String())
}
