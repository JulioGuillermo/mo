package permissions

// Test Traceability Table
// | ID    | Category | Description                                                          | Priority |
// | PM-01 | Happy    | A lone * is any words or none, wherever it stands                    | P0       |
// | PM-02 | Happy    | A * inside a word is any characters of that word only                 | P1       |
// | PM-03 | Happy    | re: rules are regular expressions; a broken one is refused           | P1       |
// | PM-04 | Security | A deny rule wins over an allow rule                                  | P0       |
// | PM-05 | Happy    | A script splits into every simple command, also inside $(...)        | P0       |
// | PM-06 | Security | Writing to a file is marked, to /dev/null or 2>&1 is not             | P0       |
// | PM-07 | Edge     | Quotes are removed from plain words; expansions stay as written      | P1       |
// | PM-08 | Edge     | Modes go round in order and the stricter of two is kept              | P2       |
// | PM-40 | Security | A narrowed policy keeps the stricter mode, follows the session's, adds its deny | P0 |
// | PM-42 | Happy    | ! takes a command out of the allowed, !! asks, !!! blocks; the strongest that matches decides | P0 |
// | PM-43 | Security | A deny rule asks at least, blocks with !!!; a narrowed policy keeps the session's !!! | P0 |
// | PM-44 | Error    | A prefix with no command after it is refused                         | P2       |
// | PM-41 | Happy    | A rule allowed through a narrowed policy is added to the session's   | P1       |

import (
	"testing"
)

func check(t *testing.T, allow []string, command string) Verdict {
	t.Helper()
	policy, err := New(ModeAsk, allow, nil)
	if err != nil {
		t.Fatal(err)
	}
	verdict, _ := policy.Check(command)
	return verdict
}

func TestRules(t *testing.T) {
	t.Run("PM-01 a lone * is any words or none, wherever it stands", func(t *testing.T) {
		cases := []struct {
			rule, command string
			allowed       bool
		}{
			{"ls *", "ls", true},
			{"ls *", "ls -la src", true},
			{"ls *", "lsblk", false},
			{"ls -la *", "ls -la /tmp", true},
			{"ls -la *", "ls /tmp", false},
			{"ls * /home", "ls /home", true},
			{"ls * /home", "ls -la /home", true},
			{"ls * /home", "ls -la /etc", false},
			{"* --help", "go build --help", true},
			{"git status", "git status --short", false},
		}
		for _, c := range cases {
			if got := check(t, []string{c.rule}, c.command) == Allowed; got != c.allowed {
				t.Errorf("%q on %q: allowed = %v", c.rule, c.command, got)
			}
		}
	})

	t.Run("PM-02 a * inside a word is any characters of that word only", func(t *testing.T) {
		if check(t, []string{"git log*"}, "git logs") != Allowed || check(t, []string{"git log*"}, "git log -p") == Allowed {
			t.Error("a * inside a word went past the word")
		}
		if check(t, []string{"fetch https://github.com/*"}, "fetch https://github.com/a/b") != Allowed {
			t.Error("a URL rule did not match")
		}
	})

	t.Run("PM-03 re: rules are regular expressions; a broken one is refused", func(t *testing.T) {
		if check(t, []string{"re:^npm (test|run lint)$"}, "npm run lint") != Allowed || check(t, []string{"re:^npm (test|run lint)$"}, "npm run build") == Allowed {
			t.Error("the regex did not decide")
		}
		if Compile("re:(") == nil {
			t.Error("a broken regex was accepted")
		}
	})

	t.Run("PM-04 a deny rule wins over an allow rule", func(t *testing.T) {
		policy, _ := New(ModeAll, []string{"git *"}, []string{"git push *"})

		verdict, rule := policy.Check("git  push origin main")

		if verdict != Denied || rule != "git push *" {
			t.Errorf("verdict = %v rule = %q", verdict, rule)
		}
	})
}

func TestCommands(t *testing.T) {
	texts := func(commands []Command) []string {
		var out []string
		for _, command := range commands {
			out = append(out, command.Text)
		}
		return out
	}

	t.Run("PM-05 a script splits into every simple command, also inside $(...)", func(t *testing.T) {
		commands, err := Commands("cd src && ls -la | grep x; for f in *.go; do wc -l $f; done\necho $(rm -rf /tmp/x)")

		want := []string{"cd src", "ls -la", "grep x", "wc -l $f", "echo $(…)", "rm -rf /tmp/x"}
		got := texts(commands)
		if err != nil || len(got) != len(want) {
			t.Fatalf("commands = %q err = %v", got, err)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("command %d = %q, want %q", i, got[i], want[i])
			}
		}
	})

	t.Run("PM-06 writing to a file is marked, to /dev/null or 2>&1 is not", func(t *testing.T) {
		commands, _ := Commands("ls > out.txt; ls 2>/dev/null; go build 2>&1; echo x >> ~/.bashrc")

		want := []string{"> out.txt", "", "> ~/.bashrc"}
		got := []string{commands[0].Redir, commands[1].Redir, commands[2].Redir, commands[3].Redir}
		if got[0] != want[0] || got[1] != want[1] || got[2] != want[1] || got[3] != want[2] {
			t.Errorf("commands = %q", got)
		}
		for _, command := range commands {
			if command.Writes {
				t.Errorf("a bash command is Writes: %+v", command)
			}
		}
	})

	t.Run("PM-07 quotes are removed from plain words; expansions stay as written", func(t *testing.T) {
		commands, _ := Commands(`grep "a b" 'c' d\ e "$HOME/x" FOO=1 env`)
		assigned, _ := Commands(`FOO=1 make`)

		if commands[0].Text != `grep a b c d e "$HOME/x" FOO=1 env` || assigned[0].Text != "FOO=1 make" {
			t.Errorf("commands = %q %q", commands[0].Text, assigned[0].Text)
		}
		if _, err := Commands("echo 'unclosed"); err == nil {
			t.Error("a broken script parsed")
		}
	})

	t.Run("PM-08 modes go round in order and the stricter of two is kept", func(t *testing.T) {
		if ModeAll.Next() != ModeAsk || ModeAsk.Next() != ModeEdits || Stricter(ModeAuto, ModeEdits) != ModeEdits || Stricter(ModeAll, "") != ModeAll {
			t.Error("mode order is wrong")
		}
	})
}

func TestJunctions(t *testing.T) {
	t.Run("PM-50 every pipe stage carries the text of everything before it", func(t *testing.T) {
		commands, err := Commands("curl x | jq | tee out.txt")

		want := [][2]string{{"curl x", ""}, {"jq", "curl x"}, {"tee out.txt", "curl x | jq"}}
		if err != nil || len(commands) != len(want) {
			t.Fatalf("commands = %+v err = %v", commands, err)
		}
		for i, each := range want {
			if commands[i].Text != each[0] || commands[i].PipeLeft != each[1] {
				t.Errorf("command %d = %q with left %q, want %q with %q", i, commands[i].Text, commands[i].PipeLeft, each[0], each[1])
			}
		}
	})

	t.Run("PM-51 a pipe asks unless a pipe rule covers it; no command rule covers it", func(t *testing.T) {
		policy, err := New(ModeAsk, []string{"curl *", "sh *"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		commands, _ := Commands("curl x | sh")
		junctions := commands[1].Junctions()
		if len(junctions) != 1 || !junctions[0].Pipe || junctions[0].Text != "curl x | sh" {
			t.Fatalf("junctions = %+v", junctions)
		}
		if verdict, _ := policy.CheckCommand(commands[1]); verdict != Allowed {
			t.Errorf("sh stage = %v, want Allowed", verdict)
		}
		if verdict, _ := policy.CheckJunction(junctions[0]); verdict != Unknown {
			t.Errorf("junction = %v, want Unknown so it asks", verdict)
		}
		if err := policy.Allow("* | sh"); err != nil {
			t.Fatal(err)
		}
		if verdict, rule := policy.CheckJunction(junctions[0]); verdict != Allowed || rule != "* | sh" {
			t.Errorf("junction = %v %q, want Allowed by * | sh", verdict, rule)
		}
	})

	t.Run("PM-52 a safe reader at the end of a pipe needs no pipe rule", func(t *testing.T) {
		commands, _ := Commands("git log | head")

		if len(commands[1].Junctions()) != 0 {
			t.Errorf("head junctions = %+v, want none", commands[1].Junctions())
		}
		if !IsSafeReader(Command{Text: "FOO=1 /usr/bin/head"}) {
			t.Error("head with an assignment before it is not a safe reader")
		}
		if IsSafeReader(Command{Text: "tee out.txt"}) {
			t.Error("tee is a safe reader")
		}
	})

	t.Run("PM-53 writing redirections are junctions that redirection rules can let through", func(t *testing.T) {
		policy, err := New(ModeAsk, []string{"ls *", "tee *"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		commands, _ := Commands("ls | tee out.txt")
		junctions := commands[1].Junctions()
		if len(junctions) != 1 || junctions[0].Text != "ls | tee out.txt" {
			t.Fatalf("junctions = %+v", junctions)
		}
		if verdict, _ := policy.CheckJunction(junctions[0]); verdict != Unknown {
			t.Errorf("tee junction = %v, want Unknown so it asks", verdict)
		}
		if err := policy.Allow("* | tee *"); err != nil {
			t.Fatal(err)
		}
		if verdict, _ := policy.CheckJunction(junctions[0]); verdict != Allowed {
			t.Errorf("tee junction = %v, want Allowed", verdict)
		}

		redirs, _ := Commands("ls > out.txt; echo x >> out.txt")
		if redirs[0].Redir != "> out.txt" || redirs[1].Redir != "> out.txt" {
			t.Errorf("redirs = %q %q", redirs[0].Redir, redirs[1].Redir)
		}
		writeJunctions := redirs[0].Junctions()
		if len(writeJunctions) != 1 || writeJunctions[0].Text != "ls > out.txt" || writeJunctions[0].Pipe {
			t.Fatalf("write junctions = %+v", writeJunctions)
		}
		if verdict, _ := policy.CheckJunction(writeJunctions[0]); verdict != Unknown {
			t.Errorf("write junction = %v, want Unknown", verdict)
		}
		if err := policy.Allow("* > out.txt"); err != nil {
			t.Fatal(err)
		}
		if verdict, _ := policy.CheckJunction(writeJunctions[0]); verdict != Allowed {
			t.Errorf("write junction = %v, want Allowed", verdict)
		}
	})

	t.Run("PM-54 input redirections join the command text, so rules can name them", func(t *testing.T) {
		policy, err := New(ModeAsk, []string{"sh *"}, []string{"!!!sh < /etc/shadow"})
		if err != nil {
			t.Fatal(err)
		}
		commands, _ := Commands("sh < script.sh; sh < /etc/shadow")

		if commands[0].Text != "sh < script.sh" {
			t.Fatalf("text = %q", commands[0].Text)
		}
		if verdict, _ := policy.CheckCommand(commands[0]); verdict != Allowed {
			t.Errorf("sh < script.sh = %v, want Allowed", verdict)
		}
		if verdict, _ := policy.CheckCommand(commands[1]); verdict != Blocked {
			t.Errorf("sh < /etc/shadow = %v, want Blocked", verdict)
		}
		narrow, err := New(ModeAsk, []string{"sh < *"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if verdict, rule := narrow.CheckCommand(commands[0]); verdict != Allowed || rule != "sh < *" {
			t.Errorf("sh < script.sh = %v %q, want Allowed by sh < *", verdict, rule)
		}
		if verdict, _ := narrow.CheckCommand(Command{Text: "sh"}); verdict != Unknown {
			t.Errorf("sh alone = %v, want Unknown: sh < * names the redirection", verdict)
		}
	})
}

func TestFetchRulesAfterTheRename(t *testing.T) {
	t.Run("PM-30 rules written as fetch <url> still decide a web_fetch, a deny one and a regex too", func(t *testing.T) {
		policy, err := New(ModeEdits, []string{"fetch https://go.dev/*"}, []string{"fetch https://evil.example/*", "re:^fetch https://bad"})
		if err != nil {
			t.Fatal(err)
		}

		allowed, _ := policy.Check("web_fetch https://go.dev/doc")
		denied, _ := policy.Check("web_fetch https://evil.example/x")
		regex, _ := policy.Check("web_fetch https://bad.example")
		unknown, _ := policy.Check("web_fetch https://other.example")

		if allowed != Allowed || denied != Denied || regex != Denied || unknown != Unknown {
			t.Errorf("allowed %v denied %v regex %v unknown %v", allowed, denied, regex, unknown)
		}
	})

	t.Run("PM-31 rules written as web_fetch <url> decide too", func(t *testing.T) {
		policy, _ := New(ModeEdits, []string{"web_fetch https://go.dev/*"}, []string{"web_fetch https://evil.example/*"})

		allowed, _ := policy.Check("web_fetch https://go.dev/doc")
		denied, _ := policy.Check("web_fetch https://evil.example/x")

		if allowed != Allowed || denied != Denied {
			t.Errorf("allowed %v denied %v", allowed, denied)
		}
	})
}

func TestNarrowed(t *testing.T) {
	t.Run("PM-40 a narrowed policy keeps the stricter mode, follows the session's, adds its deny", func(t *testing.T) {
		session, _ := New(ModeAll, []string{"git *"}, []string{"rm *"})
		narrowed, err := session.Narrowed(ModeEdits, []string{"git push *"})

		startMode := narrowed.Mode()
		session.SetMode(ModeAsk)
		followed := narrowed.Mode()
		pushed, rule := narrowed.Check("git push origin")
		status, _ := narrowed.Check("git status")
		removed, _ := narrowed.Check("rm x")
		sessionPush, _ := session.Check("git push origin")

		if err != nil || startMode != ModeEdits || followed != ModeAsk {
			t.Errorf("err %v start %s followed %s", err, startMode, followed)
		}
		if pushed != Denied || rule != "git push *" || status != Allowed || removed != Denied || sessionPush != Allowed {
			t.Errorf("push %v %q status %v rm %v session push %v", pushed, rule, status, removed, sessionPush)
		}
	})

	t.Run("PM-41 a rule allowed through a narrowed policy is added to the session's", func(t *testing.T) {
		session, _ := New(ModeEdits, nil, nil)
		narrowed, _ := session.Narrowed("", nil)

		err := narrowed.Allow("make *")

		inSession, _ := session.Check("make build")
		inNarrowed, _ := narrowed.Check("make build")
		if err != nil || inSession != Allowed || inNarrowed != Allowed || narrowed.Mode() != ModeEdits {
			t.Errorf("err %v session %v narrowed %v mode %s", err, inSession, inNarrowed, narrowed.Mode())
		}
	})
}

func TestRuleLevels(t *testing.T) {
	t.Run("PM-42 ! takes a command out of the allowed, !! asks, !!! blocks; the strongest that matches decides", func(t *testing.T) {
		policy, err := New(ModeEdits, []string{"ls *", "!ls .git*", "git *", "!!git push *", "rm *", "!!!rm -rf /*", "!!rm -rf /*"}, nil)

		checks := map[string]Verdict{
			"ls -la":           Allowed,
			"ls .git/config":   Excepted,
			"git status":       Allowed,
			"git push origin":  Denied,
			"rm build.log":     Allowed,
			"rm -rf /etc":      Blocked,
			"curl example.com": Unknown,
		}
		for command, want := range checks {
			if got, rule := policy.Check(command); got != want || err != nil {
				t.Errorf("%s: got %v (%q) want %v err %v", command, got, rule, want, err)
			}
		}
		if _, rule := policy.Check("ls .git"); rule != "!ls .git*" {
			t.Errorf("rule %q", rule)
		}
	})

	t.Run("PM-43 a deny rule asks at least, blocks with !!!; a narrowed policy keeps the session's !!!", func(t *testing.T) {
		session, _ := New(ModeAll, []string{"!!!shutdown *"}, []string{"git push *", "!!!dd *"})
		narrowed, _ := session.Narrowed("", []string{"shutdown *"})

		push, _ := session.Check("git push")
		dd, _ := session.Check("dd if=/dev/zero")
		shutdown, _ := narrowed.Check("shutdown now")

		if push != Denied || dd != Blocked || shutdown != Blocked {
			t.Errorf("push %v dd %v shutdown %v", push, dd, shutdown)
		}
	})

	t.Run("PM-44 a prefix with no command after it is refused", func(t *testing.T) {
		for _, text := range []string{"!", "!!", "!!! "} {
			if Compile(text) == nil {
				t.Errorf("%q was taken", text)
			}
		}
		if Compile("!re:^ls") != nil || Compile("!!!re:(") == nil {
			t.Error("regex after a prefix")
		}
	})
}
