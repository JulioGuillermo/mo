package tui

// The trust a repository's credential helpers have, asked when a fetch,
// pull or push is about to run them. The git tool blocks on the asker while
// the question stands over the screen, as a script's permission ask does;
// the user lets them run this time or always, or keeps them out.

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/jg/mo/internal/gitops"
)

// trustAskMsg carries a repository's trust question to the screen, with the
// channel the answer comes back on.
type trustAskMsg struct {
	request gitops.TrustRequest
	reply   chan gitops.TrustReply
}

// trustAskRetryMsg reopens a trust question that was put off while the
// screen held something else.
type trustAskRetryMsg struct{}

// trustAskRetry is how long the screen waits to ask again while something
// else holds it.
const trustAskRetry = time.Second

// setTrustAsker makes the screen answer the repositories' trust questions.
func (b *bridge) setTrustAsker() {
	gitops.SetTrustAsker(b.askTrust)
}

// askTrust puts a repository's trust question over the screen and waits for
// the answer, as long as it takes. Once the program has exited, or with the
// question never answered, the helpers do not run.
func (b *bridge) askTrust(request gitops.TrustRequest) gitops.TrustReply {
	reply := make(chan gitops.TrustReply, 1)
	b.send(trustAskMsg{request: request, reply: reply})
	select {
	case answered := <-reply:
		return answered
	case <-b.exited:
		return gitops.TrustReply{}
	}
}

// openTrustAsk shows a repository's trust question, or keeps it for a
// moment while the screen holds something else.
func (m model) openTrustAsk(msg trustAskMsg) (tea.Model, tea.Cmd) {
	if m.trustAskBusy() {
		m.pendingTrust = append(m.pendingTrust, msg)
		return m, tea.Tick(trustAskRetry, func(time.Time) tea.Msg { return trustAskRetryMsg{} })
	}
	return m.showTrustAsk(msg)
}

// trustAskRetried takes the retry after the screen was busy, asking about
// the trust question that waits by the lowest number.
func (m model) trustAskRetried() (tea.Model, tea.Cmd) {
	if len(m.pendingTrust) == 0 {
		return m, nil
	}
	if m.trustAskBusy() {
		return m, tea.Tick(trustAskRetry, func(time.Time) tea.Msg { return trustAskRetryMsg{} })
	}
	msg := m.pendingTrust[0]
	m.pendingTrust = m.pendingTrust[1:]
	return m.showTrustAsk(msg)
}

// trustAskBusy tells whether the screen holds something the question cannot
// go over, as for a script's permission ask.
func (m model) trustAskBusy() bool {
	return m.popup != nil || m.dialog != nil || m.settings != nil || m.viewer != nil
}

// showTrustAsk puts the question over the screen: the repository, the
// helpers it names and what each would run, and the four answers. Closing
// it without choosing keeps the helpers out, as denying this time does.
func (m model) showTrustAsk(msg trustAskMsg) (tea.Model, tea.Cmd) {
	options := []huh.Option[string]{
		huh.NewOption("let them run this time", "once-allow"),
		huh.NewOption("let them run always", "always-allow"),
		huh.NewOption("keep them out this time", "once-deny"),
		huh.NewOption("keep them out always", "always-deny"),
	}
	ask := msg
	m.popup = &popup{
		title:       "Repository credential helpers",
		description: trustQuestionText(ask.request),
		options:     options,
		do: func(m model, choice string) (tea.Model, tea.Cmd) {
			ask.reply <- trustReplyFor(choice)
			return m, nil
		},
		dismiss: func(m model) (tea.Model, tea.Cmd) {
			ask.reply <- gitops.TrustReply{Allow: false}
			return m, nil
		},
	}
	return m, nil
}

// trustReplyFor is the answer a choice stands for: whether the helpers run,
// and whether the repository keeps the answer.
func trustReplyFor(choice string) gitops.TrustReply {
	switch choice {
	case "always-allow":
		return gitops.TrustReply{Allow: true, Forever: true}
	case "once-allow":
		return gitops.TrustReply{Allow: true}
	case "always-deny":
		return gitops.TrustReply{Allow: false, Forever: true}
	default:
		return gitops.TrustReply{Allow: false}
	}
}

// trustQuestionText says which repository is asking and what running each of
// its helpers would do, so the question is answered on what it really is.
func trustQuestionText(request gitops.TrustRequest) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s names these credential helpers, and they would run to sign in:\n", request.Repo)
	for _, helper := range request.Helpers {
		fmt.Fprintf(&out, "  %s\n", helper.Run)
		if helper.Source != "" {
			fmt.Fprintf(&out, "      from %s\n", helper.Source)
		}
	}
	return strings.TrimRight(out.String(), "\n")
}
