package gitops

import (
	"bufio"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/config"
	format "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
)

const helperTimeout = 20 * time.Second

// helpers are the credential helpers git's config names for a URL, the
// user's config then the repository's: those of a credential.<url> section
// that matches it, then the general ones. An empty helper resets the list,
// as in git. The repository's own helpers are left out when allowLocal is
// false, for a repository the user does not trust: the user's global and
// system helpers are theirs and still run.
func (r *Repo) helpers(remote *url.URL, allowLocal bool) []string {
	var names []string
	for _, section := range r.credentialSections(allowLocal) {
		names = append(names, sectionHelpers(section, remote)...)
	}
	return activeNames(names)
}

// credentialSections are the credential sections to read for a repository:
// the user's, and the repository's own when it is trusted. A config that
// cannot be read names no helper.
func (r *Repo) credentialSections(allowLocal bool) []*format.Section {
	var sections []*format.Section
	if global, err := config.LoadConfig(config.GlobalScope); err == nil && global.Raw != nil {
		sections = append(sections, global.Raw.Section("credential"))
	}
	if allowLocal {
		if local, err := r.repo.Config(); err == nil && local.Raw != nil {
			sections = append(sections, local.Raw.Section("credential"))
		}
	}
	return sections
}

// sectionHelpers names the helpers a credential section gives for a remote:
// those of a credential.<url> subsection matching it, then the general ones,
// in the order git reads them.
func sectionHelpers(section *format.Section, remote *url.URL) []string {
	var names []string
	for _, sub := range section.Subsections {
		if matchesURL(sub.Name, remote) {
			names = append(names, sub.OptionAll("helper")...)
		}
	}
	return append(names, section.OptionAll("helper")...)
}

// matchesURL tells whether a credential.<url> subsection's name covers a
// remote: its host is the remote's, and the remote's path begins with the
// subsection's.
func matchesURL(name string, remote *url.URL) bool {
	prefix, err := url.Parse(name)
	return err == nil && prefix.Host == remote.Host && strings.HasPrefix(remote.Path, prefix.Path)
}

// activeNames applies git's reset: a helper written empty clears the list up
// to that point, so only the helpers that would run remain.
func activeNames(names []string) []string {
	var active []string
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			active = nil
			continue
		}
		active = append(active, name)
	}
	return active
}

// helperAuth asks git's credential helpers for a URL, the way git does, so
// a login kept by Git Credential Manager, libsecret, the macOS keychain or
// git's store file works without the git command. The cache helper needs
// git's own daemon and is left to it.
func (r *Repo) helperAuth(raw string) *http.BasicAuth {
	remote, err := url.Parse(raw)
	if err != nil || (remote.Scheme != "https" && remote.Scheme != "http") {
		return nil
	}
	for _, helper := range r.helpers(remote, r.credentialTrust()) {
		user, password := askHelper(helper, remote)
		if password != "" {
			return &http.BasicAuth{Username: orDefault(user, "x-access-token"), Password: password}
		}
	}
	return nil
}

func askHelper(helper string, remote *url.URL) (string, string) {
	name, options := helperName(helper)
	switch {
	case name == "cache":
		return "", ""
	case name == "store":
		return fromStore(options, remote)
	}
	var command *exec.Cmd
	ctx, cancel := context.WithTimeout(context.Background(), helperTimeout)
	defer cancel()
	switch {
	case strings.HasPrefix(helper, "!"):
		command = shellCommand(ctx, strings.TrimPrefix(strings.TrimSpace(helper), "!")+" get")
		if command == nil {
			return "", ""
		}
	case filepath.IsAbs(name):
		command = exec.CommandContext(ctx, name, append(strings.Fields(options), "get")...)
	default:
		program, err := exec.LookPath("git-credential-" + name)
		if err != nil {
			return "", ""
		}
		command = exec.CommandContext(ctx, program, append(strings.Fields(options), "get")...)
	}
	request := "protocol=" + remote.Scheme + "\nhost=" + remote.Host + "\n"
	if user := remote.User.Username(); user != "" {
		request += "username=" + user + "\n"
	}
	command.Stdin = strings.NewReader(request + "\n")
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	output, err := command.Output()
	if err != nil {
		return "", ""
	}
	return readCredential(string(output))
}

// helperName splits a credential helper into its program and options: a
// program in quotes, as Windows paths with spaces are written, is taken
// whole.
func helperName(helper string) (name, options string) {
	helper = strings.TrimSpace(helper)
	if quoted, found := strings.CutPrefix(helper, `"`); found {
		if name, rest, closed := strings.Cut(quoted, `"`); closed {
			return name, strings.TrimSpace(rest)
		}
	}
	name, options, _ = strings.Cut(helper, " ")
	return name, options
}

func readCredential(output string) (user, password string) {
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		key, value, _ := strings.Cut(scanner.Text(), "=")
		switch key {
		case "username":
			user = value
		case "password":
			password = value
		}
	}
	return user, password
}

// fromStore reads git's store helper file, ~/.git-credentials or the one
// --file names, for a login to the URL's host.
func fromStore(options string, remote *url.URL) (string, string) {
	home, _ := os.UserHomeDir()
	paths := []string{filepath.Join(home, ".git-credentials")}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		paths = append(paths, filepath.Join(xdg, "git", "credentials"))
	}
	if file, found := strings.CutPrefix(strings.TrimSpace(options), "--file="); found {
		paths = []string{strings.Trim(file, `"'`)}
	} else if file, found := strings.CutPrefix(strings.TrimSpace(options), "--file "); found {
		paths = []string{strings.Trim(strings.TrimSpace(file), `"'`)}
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			saved, err := url.Parse(strings.TrimSpace(line))
			if err != nil || saved.Host != remote.Host || saved.Scheme != remote.Scheme || saved.User == nil {
				continue
			}
			if want := remote.User.Username(); want != "" && want != saved.User.Username() {
				continue
			}
			password, _ := saved.User.Password()
			return saved.User.Username(), password
		}
	}
	return "", ""
}
