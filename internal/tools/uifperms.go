package tools

// The permission asks of the interfaces' scripts: the paths they write
// and the commands they run. The user allows or denies, and the script
// waits for the answer as long as it takes. Asks wait here until
// answered, the interface removed or its script replaced; the decisions
// themselves are kept with the interface, so a conversation remembers
// them.

import (
	"errors"
	"fmt"
	"slices"
)

// The kinds of permission a script can ask for: read lets a path outside
// the working directory be read or looked at, edit lets a file or folder
// be created and changed, remove lets it be deleted or moved away.
const (
	fsPermRead   = "read"
	fsPermEdit   = "edit"
	fsPermRemove = "remove"
)

// FsAsk is a permission ask waiting for the user's answer: the path of
// an fs kind, the command of an exec one.
type FsAsk struct {
	ID   int
	UI   int
	Conv string
	Kind string
	Path string
	// Command and Parts are those of an exec ask: the command the script
	// wants to run, and its parts no rule lets through, which the rules
	// the user answers with are made from.
	Command string
	Parts   []string
}

// fsAsk is one waiting ask: what is asked, and the channel its answer
// comes on.
type fsAsk struct {
	ask FsAsk
	ch  chan fsPermReply
}

// fsPermReply is an ask's answer, or the reason the ask was cancelled.
type fsPermReply struct {
	allow bool
	// rule is the rules the user answered with for an exec ask, one per
	// line; the fs kinds answer with none.
	rule string
	err  error
}

// fsPermKey is how a decision is kept: the kind and the absolute path.
func fsPermKey(kind, path string) string {
	return kind + ":" + path
}

// fsPermission tells whether a script may kind (fsPermRead, fsPermEdit
// or fsPermRemove) path, asking the user when the interface keeps no
// decision. The lock is held, as it is for every script that runs; while
// the answer is awaited the lock is let go, so the user can answer and
// the rest of the program goes on, and it waits as long as it takes.
//
// It answers true when the operation may go on. Otherwise the error says
// why it may not: the user denied it, or the ask was cancelled.
func (u *UIs) fsPermission(ui *UI, kind, path string) (bool, error) {
	key := fsPermKey(kind, path)
	if allowed, decided := ui.Perms[key]; decided {
		if allowed {
			return true, nil
		}
		return false, fmt.Errorf("the user denied %s of %s", kind, path)
	}
	reply := u.askUser(FsAsk{UI: ui.ID, Conv: ui.Conversation, Kind: kind, Path: path})
	if reply.err != nil {
		return false, reply.err
	}
	if ui.Perms == nil {
		ui.Perms = map[string]bool{}
	}
	ui.Perms[key] = reply.allow
	u.save()
	if reply.allow {
		return true, nil
	}
	return false, fmt.Errorf("the user denied %s of %s", kind, path)
}

// askUser puts an ask on the queue and waits for the user's answer, as
// long as it takes. The lock is held on the way in and on the way out;
// while it waits it is let go, so the user can answer and the rest of
// the program goes on.
func (u *UIs) askUser(ask FsAsk) fsPermReply {
	u.askID++
	ask.ID = u.askID
	waiting := &fsAsk{ask: ask, ch: make(chan fsPermReply, 1)}
	if u.fsAsks == nil {
		u.fsAsks = map[int]*fsAsk{}
	}
	u.fsAsks[ask.ID] = waiting
	notify := u.onChange
	u.mu.Unlock()
	if notify != nil {
		notify()
	}
	reply := <-waiting.ch
	u.mu.Lock()
	return reply
}

// FsPending lists the permission asks waiting for an answer, the oldest
// first.
func (u *UIs) FsPending() []FsAsk {
	u.mu.Lock()
	defer u.mu.Unlock()
	asks := make([]FsAsk, 0, len(u.fsAsks))
	for _, ask := range u.fsAsks {
		asks = append(asks, ask.ask)
	}
	slices.SortFunc(asks, func(a, b FsAsk) int { return a.ID - b.ID })
	return asks
}

// FsAnswer gives the user's answer to the ask waiting by that number;
// rule is the rules the user answered with for an exec ask, one per
// line, kept for it alone. It answers false when no ask waits by it.
func (u *UIs) FsAnswer(id int, allow bool, rule string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	ask := u.fsAsks[id]
	if ask == nil {
		return false
	}
	delete(u.fsAsks, id)
	ask.ch <- fsPermReply{allow: allow, rule: rule}
	return true
}

// cancelFSAsks ends the permission asks of an interface with an error, as
// when it is removed or its script is replaced; the lock is held.
func (u *UIs) cancelFSAsks(conv string, id int, why string) {
	for number, ask := range u.fsAsks {
		if ask.ask.UI == id && ask.ask.Conv == conv {
			delete(u.fsAsks, number)
			ask.ch <- fsPermReply{err: errors.New(why)}
		}
	}
}
