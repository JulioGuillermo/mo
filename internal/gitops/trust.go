package gitops

// The trust a repository's own credential helpers have. A repository that
// arrives with its .git/config in place would have its helpers run on the
// first fetch or push, a !… helper through the shell, with no prompt. Each
// repository is trusted or not by the user, the decision kept here, and the
// helpers run only when trusted.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	trustAllow = "allow"
	trustDeny  = "deny"
)

// Helper is one credential helper a repository's config names and what
// running it would do; it is defined in helpers.go.

// TrustRequest asks the user about a repository's credential helpers: which
// repository, and the helpers it names, each with what running it would do.
type TrustRequest struct {
	Repo    string
	Helpers []Helper
}

// TrustReply is the user's answer: whether the helpers may run, and whether
// to keep the answer for this repository.
type TrustReply struct {
	Allow   bool
	Forever bool
}

// TrustAsker answers a repository's trust request, as long as it takes. It
// is set by the interface that shows the question; with none set, an
// undecided repository's helpers do not run.
type TrustAsker func(TrustRequest) TrustReply

var trustAsker TrustAsker

// SetTrustAsker sets who answers the trust requests, the interface that
// shows the question. It is set once, at start.
func SetTrustAsker(ask TrustAsker) { trustAsker = ask }

// repoTrust is what is kept for one repository: the decision and the helper
// list it was made for, so a repository that changes its helpers asks again.
type repoTrust struct {
	Decision string   `json:"decision"`
	Helpers  []string `json:"helpers"`
}

// TrustFile is where the decisions are kept.
func TrustFile() string {
	return filepath.Join(dataHome(), "mo", "trusted-repos.json")
}

// dataHome is where mo keeps its data, matching the config package:
// XDG_DATA_HOME, else ~/.local/share. gitops cannot import config, so the
// few lines are kept here.
func dataHome() string {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share")
}

// credentialTrust says whether this repository's own credential helpers may
// run. A repository that names none has nothing to trust, so they may. With a
// stored decision for the helpers as they are, that decision stands; with the
// helpers changed or none stored, the user is asked and the answer kept when
// they say always. The answer is kept for the repository, so an operation
// asks once. With no asker set, an undecided repository's helpers do not run.
func (r *Repo) credentialTrust() bool {
	if r.trustChecked {
		return r.trustAllow
	}
	allow := r.evaluateTrust()
	r.trustChecked, r.trustAllow = true, allow
	return allow
}

func (r *Repo) evaluateTrust() bool {
	helpers := r.LocalCredentialHelpers()
	if len(helpers) == 0 {
		return true
	}
	values := helperValues(helpers)
	if decision, ok := r.loadTrust(); ok && slices.Equal(decision.Helpers, values) {
		return decision.Decision == trustAllow
	}
	allow := false
	if trustAsker != nil {
		reply := trustAsker(TrustRequest{Repo: r.root, Helpers: helpers})
		allow = reply.Allow
		if reply.Forever {
			r.saveTrust(decisionFor(allow), values)
		}
	}
	return allow
}

// helperValues names the helpers, as a decision keeps them.
func helperValues(helpers []Helper) []string {
	values := make([]string, 0, len(helpers))
	for _, helper := range helpers {
		values = append(values, helper.Value)
	}
	return values
}

func decisionFor(allow bool) string {
	if allow {
		return trustAllow
	}
	return trustDeny
}

func (r *Repo) trustKey() string {
	if absolute, err := filepath.Abs(r.root); err == nil {
		return absolute
	}
	return r.root
}

func (r *Repo) loadTrust() (repoTrust, bool) {
	decisions := map[string]repoTrust{}
	readTrustJSON(TrustFile(), &decisions)
	decision, ok := decisions[r.trustKey()]
	return decision, ok
}

func (r *Repo) saveTrust(decision string, helpers []string) {
	decisions := map[string]repoTrust{}
	path := TrustFile()
	readTrustJSON(path, &decisions)
	decisions[r.trustKey()] = repoTrust{Decision: decision, Helpers: helpers}
	encoded, err := json.MarshalIndent(decisions, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, encoded, 0o600)
}

// TrustReview says, for the git tool's config action, the credential helpers
// the repository's own config names, what running each would do and where it
// came from, and the trust kept for them. It asks nothing and changes
// nothing: the question is shown where it is asked, here only the state.
func (r *Repo) TrustReview() string {
	helpers := r.LocalCredentialHelpers()
	decision, kept := r.loadTrust()
	if len(helpers) == 0 && !kept {
		return "the repository's own config names no credential helper; the user's global ones are theirs.\n"
	}
	var out strings.Builder
	if len(helpers) == 0 {
		out.WriteString("the repository's own config names no credential helper now.\n")
	} else {
		out.WriteString("the credential helpers the repository's own config names:\n")
		for _, helper := range helpers {
			fmt.Fprintf(&out, "  %s\n    runs %s\n    from %s\n", helper.Value, helper.Run, helper.Source)
		}
	}
	switch {
	case !kept:
		out.WriteString("trust: undecided, so the helpers are asked about before they would first run.\n")
	case !slices.Equal(decision.Helpers, helperValues(helpers)):
		out.WriteString("trust: kept for other helpers than the config names now, so it asks again.\n")
	case decision.Decision == trustAllow:
		out.WriteString("trust: allowed, as kept.\n")
	default:
		out.WriteString("trust: denied, as kept.\n")
	}
	fmt.Fprintf(&out, "decisions kept in %s.\n", TrustFile())
	return out.String()
}

func readTrustJSON(path string, into any) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = json.Unmarshal(data, into)
}
