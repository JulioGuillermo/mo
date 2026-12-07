package tools

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// IndexOpts are the limits and the order of the injected memo index.
type IndexOpts struct {
	// MaxItems is how many memos the index shows; 0 or less is all of them.
	MaxItems int
	// MaxChars is the most chars one summary takes; 0 or less is all of it.
	MaxChars int
	// Sort orders the index: priority, updated, created or name.
	Sort string
}

// MemoryIndex is what mo injects at the start of a conversation and after
// a compaction: one line per memo that has a summary, in the order opts
// asks for, under the caps opts sets. Empty when no memo has a summary.
func MemoryIndex(env Env, opts IndexOpts) string {
	memos := indexMemos(env)
	if len(memos) == 0 {
		return ""
	}
	sortIndexMemos(memos, opts.Sort)
	if opts.MaxChars > 0 {
		for i := range memos {
			memos[i].summary = cutSummary(memos[i].summary, opts.MaxChars)
		}
	}
	shown := memos
	if opts.MaxItems > 0 && len(memos) > opts.MaxItems {
		shown = memos[:opts.MaxItems]
	}
	lines := []string{"Index of memo summaries (memory tool):"}
	for _, memo := range shown {
		lines = append(lines, fmt.Sprintf("%s/%s: %s", memo.scope, memo.name, memo.summary))
	}
	if hidden := len(memos) - len(shown); hidden > 0 {
		lines = append(lines, fmt.Sprintf("…%d more memos not shown; merge memos or raise priority to fit", hidden))
	}
	return strings.Join(lines, "\n")
}

// indexWriteWarnings are the cautions a just-saved memo owes the model:
// a summary the index will cut, and a memo the index will not show. Nil
// when the index is off, a cap is unlimited, or the memo fits.
func indexWriteWarnings(env Env, scope, name, summary string) []string {
	if !env.MemoryIndexOn || summary == "" {
		return nil
	}
	var warns []string
	opts := env.MemoryIndex
	if opts.MaxChars > 0 {
		if chars := utf8.RuneCountInString(summary); chars > opts.MaxChars {
			warns = append(warns, fmt.Sprintf("summary is %d chars, over the %d-char index limit; it will be cut, shorten it if the meaning matters", chars, opts.MaxChars))
		}
	}
	if opts.MaxItems > 0 && missesTopIndex(env, scope, name) {
		warns = append(warns, fmt.Sprintf("outside the top %d of the index; merge memos or raise its priority to get it in", opts.MaxItems))
	}
	return warns
}

// missesTopIndex says whether the memo sits outside the top items of the
// index the builder would make from what is on disk now.
func missesTopIndex(env Env, scope, name string) bool {
	memos := indexMemos(env)
	if len(memos) <= env.MemoryIndex.MaxItems {
		return false
	}
	sortIndexMemos(memos, env.MemoryIndex.Sort)
	for _, memo := range memos[:env.MemoryIndex.MaxItems] {
		if memo.scope == scope && memo.name == name {
			return false
		}
	}
	return true
}

// indexMemo is one memo the index can show.
type indexMemo struct {
	scope    string
	name     string
	summary  string
	priority int
	created  time.Time
	updated  time.Time
}

// indexMemos are the memos of both scopes that carry a summary.
func indexMemos(env Env) []indexMemo {
	var memos []indexMemo
	for _, file := range memoFiles(env) {
		data, err := os.ReadFile(file.path)
		if err != nil {
			continue
		}
		front, _ := parseMemoFront(string(data))
		if front.Summary == "" {
			continue
		}
		memo := indexMemo{scope: file.scope, name: file.name, summary: front.Summary, priority: front.Priority, updated: file.info.ModTime()}
		memo.created = memo.updated
		if day, err := time.Parse("2006-01-02", front.Created); err == nil {
			memo.created = day
		}
		memos = append(memos, memo)
	}
	return memos
}

// sortIndexMemos orders the index by the chosen key; ties go by most
// recently updated then by name, so the order never flickers.
func sortIndexMemos(memos []indexMemo, by string) {
	slices.SortStableFunc(memos, func(a, b indexMemo) int {
		switch by {
		case "name":
			return strings.Compare(a.name, b.name)
		case "created":
			if c := newestFirst(a.created, b.created); c != 0 {
				return c
			}
		case "updated":
			if c := newestFirst(a.updated, b.updated); c != 0 {
				return c
			}
		default: // priority: higher first
			if c := cmp.Compare(b.priority, a.priority); c != 0 {
				return c
			}
			if c := newestFirst(a.updated, b.updated); c != 0 {
				return c
			}
		}
		return strings.Compare(a.name, b.name)
	})
}

func newestFirst(a, b time.Time) int {
	switch {
	case a.After(b):
		return -1
	case b.After(a):
		return 1
	}
	return 0
}

// cutSummary keeps a summary to maxChars runes, marked with an ellipsis
// when it had to be cut.
func cutSummary(summary string, maxChars int) string {
	runes := []rune(summary)
	if len(runes) <= maxChars {
		return summary
	}
	return string(runes[:maxChars]) + "…"
}
