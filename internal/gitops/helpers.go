package gitops

// The credential helpers a repository's own config names, and what running
// one would do. Real git reads include.path and includeIf files that go-git
// parses but never follows, so the repository's helpers are collected here by
// walking the config files by hand: what the trust gate guards and the dialog
// shows is everything the git command would run, not only what go-git sees.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	format "github.com/go-git/go-git/v5/plumbing/format/config"
)

// Helper is one credential helper a repository's own config names: the value
// as written, the config file it came from, and what running it would do, for
// the trust dialog to show.
type Helper struct {
	Value  string
	Source string
	Run    string
}

// LocalCredentialHelpers lists the credential helpers the repository's own
// config names — the general ones and the credential.<url> ones — resolving
// include.path and includeIf files however their conditions read, since the
// git command runs helpers from those too. A helper written empty resets the
// list, as in git, so only the helpers that would run are listed. Each is
// tagged with the file it came from. The result is empty for a repository
// whose config names none; the user's global and system helpers are theirs
// and are not listed here.
func (r *Repo) LocalCredentialHelpers() []Helper {
	return activeHelpers(collectHelpers(filepath.Join(r.gitDir, "config"), map[string]bool{}))
}

// collectHelpers reads one config file and the files it includes, returning
// the credential helpers they name in the order git reads them. The seen set
// of absolute paths ends include loops. A file that cannot be read is
// skipped: a missing include names no helper.
func collectHelpers(path string, seen map[string]bool) []Helper {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = path
	}
	if seen[absolute] {
		return nil
	}
	seen[absolute] = true
	data, err := os.ReadFile(absolute)
	if err != nil {
		return nil
	}
	config := format.New()
	if err := format.NewDecoder(bytes.NewReader(data)).Decode(config); err != nil {
		return nil
	}
	dir := filepath.Dir(absolute)
	var helpers []Helper
	for _, section := range config.Sections {
		switch {
		case section.IsName("credential"):
			helpers = append(helpers, credentialHelpers(section, absolute)...)
		case section.IsName("include"):
			helpers = append(helpers, includedHelpers(section.OptionAll("path"), dir, seen)...)
		case section.IsName("includeif"):
			// Every condition is followed whatever it says: showing a
			// helper a condition would have skipped is safe, hiding one is
			// not.
			var paths []string
			for _, sub := range section.Subsections {
				paths = append(paths, sub.OptionAll("path")...)
			}
			helpers = append(helpers, includedHelpers(paths, dir, seen)...)
		}
	}
	return helpers
}

// credentialHelpers names the helpers a credential section gives: the
// general ones and those of its credential.<url> subsections, each tagged
// with the file it came from.
func credentialHelpers(section *format.Section, file string) []Helper {
	var helpers []Helper
	add := func(values []string) {
		for _, value := range values {
			helpers = append(helpers, Helper{Value: value, Source: file, Run: describeHelper(value)})
		}
	}
	add(section.OptionAll("helper"))
	for _, sub := range section.Subsections {
		add(sub.OptionAll("helper"))
	}
	return helpers
}

// includedHelpers walks the files include paths name, each resolved against
// the directory of the file that includes it.
func includedHelpers(paths []string, dir string, seen map[string]bool) []Helper {
	var helpers []Helper
	for _, included := range paths {
		helpers = append(helpers, collectHelpers(includePath(dir, included), seen)...)
	}
	return helpers
}

// includePath resolves an include's path the way git does: ~ for the home,
// else relative to the directory of the file that includes it.
func includePath(dir, path string) string {
	if path == "" {
		return ""
	}
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	} else {
		path = expandHome(path)
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(dir, path))
}

// activeHelpers applies git's reset: a helper written empty clears the list
// up to that point, so only the helpers that would run remain.
func activeHelpers(helpers []Helper) []Helper {
	var active []Helper
	for _, helper := range helpers {
		if strings.TrimSpace(helper.Value) == "" {
			active = nil
			continue
		}
		active = append(active, helper)
	}
	return active
}

// describeHelper says what running a helper would do, as askHelper runs it:
// a !… helper is the shell command, an absolute path is the program, and a
// bare name is git's git-credential-<name>.
func describeHelper(value string) string {
	value = strings.TrimSpace(value)
	if script, found := strings.CutPrefix(value, "!"); found {
		return strings.TrimSpace(script)
	}
	name, _ := helperName(value)
	if filepath.IsAbs(name) {
		return name
	}
	return "git-credential-" + name
}
