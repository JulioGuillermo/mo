package tools

// The fs the interfaces' scripts reach: reading the file system without
// asking, writing it with the user's permission. Relative paths are
// taken from the working directory, as mo.fs takes them for the plugins.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	lua "github.com/yuin/gopher-lua"
)

// uiFSReadMax is the most fs.read gives in one call, whole or a chunk: a
// model's script should not pull more than that into its memory at once.
const uiFSReadMax = 50 << 20

type uiFS struct {
	workDir string
	// watchFn starts the watching of a path for the interface the fs
	// belongs to; a fs without one cannot watch.
	watchFn func(path, handler string) error
	// permFn tells whether a script may kind (fsPermEdit or
	// fsPermRemove) path, asking the user when no decision is kept; a
	// fs without one cannot write. Its error says why the operation may
	// not go.
	permFn func(kind, path string) error
}

// table is the fs a script sees, each function taking paths and answering
// nil and the reason when it did not work.
func (f uiFS) table(state *lua.LState) *lua.LTable {
	functions := map[string]lua.LGFunction{
		"list":   f.list,
		"stat":   f.stat,
		"glob":   f.glob,
		"read":   f.read,
		"watch":  f.watch,
		"write":  f.write,
		"mkdir":  f.mkdir,
		"copy":   f.copy,
		"move":   f.move,
		"remove": f.remove,
	}
	table := state.NewTable()
	for name, function := range functions {
		table.RawSetString(name, state.NewFunction(function))
	}
	return table
}

func (f uiFS) resolve(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(f.workDir, path)
}

func fsFailed(state *lua.LState, err error) int {
	state.Push(lua.LNil)
	state.Push(lua.LString(err.Error()))
	return 2
}

// askPermission tells whether the script may kind (fsPermRead, fsPermEdit
// or fsPermRemove) path, asking the user when no decision is kept; a fs
// with no one to ask cannot write, nor read outside the working
// directory. Its error says why the operation may not go.
func (f uiFS) askPermission(kind, path string) error {
	if f.permFn == nil {
		return fmt.Errorf("%s: permissions are not available here", path)
	}
	return f.permFn(kind, path)
}

// askRead tells whether the script may read or look at path: inside the
// working directory it is free, outside the user is asked, as for a
// write. Symlinks count where they point, and the ask names the path
// they resolve to, so a link inside the working directory to a file
// outside asks of the file itself.
func (f uiFS) askRead(path string) error {
	physical := physicalPath(path)
	if isInside(physical, physicalPath(f.workDir)) {
		return nil
	}
	return f.askPermission(fsPermRead, physical)
}

// list gives the entries of a folder, sorted, each {name, is_dir, size}.
func (f uiFS) list(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	if err := f.askRead(path); err != nil {
		return fsFailed(state, err)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return fsFailed(state, err)
	}
	list := state.NewTable()
	for _, entry := range entries {
		item := state.NewTable()
		item.RawSetString("name", lua.LString(entry.Name()))
		item.RawSetString("is_dir", lua.LBool(entry.IsDir()))
		if info, err := entry.Info(); err == nil {
			item.RawSetString("size", lua.LNumber(info.Size()))
		}
		list.Append(item)
	}
	state.Push(list)
	return 1
}

// stat gives {size, is_dir, mode, mtime} of a path, mtime in Unix seconds.
func (f uiFS) stat(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	if err := f.askRead(path); err != nil {
		return fsFailed(state, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fsFailed(state, err)
	}
	table := state.NewTable()
	table.RawSetString("size", lua.LNumber(info.Size()))
	table.RawSetString("is_dir", lua.LBool(info.IsDir()))
	table.RawSetString("mode", lua.LNumber(info.Mode().Perm()))
	table.RawSetString("mtime", lua.LNumber(info.ModTime().Unix()))
	state.Push(table)
	return 1
}

// glob lists the paths a pattern matches, sorted.
func (f uiFS) glob(state *lua.LState) int {
	pattern := f.resolve(state.CheckString(1))
	if err := f.askRead(pattern); err != nil {
		return fsFailed(state, err)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return fsFailed(state, err)
	}
	sort.Strings(matches)
	list := state.NewTable()
	for _, match := range matches {
		list.Append(lua.LString(match))
	}
	state.Push(list)
	return 1
}

// watch starts watching a path, a file or a folder's entries, its changes
// going to a function of the script: fs.watch(path, "onchange").
func (f uiFS) watch(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	handler := state.CheckString(2)
	if handler == "" {
		return fsFailed(state, fmt.Errorf("fs.watch: name the function to call, as fs.watch(%q, \"onchange\")", path))
	}
	if f.watchFn == nil {
		return fsFailed(state, fmt.Errorf("%s: watching is not available here", path))
	}
	if err := f.askRead(path); err != nil {
		return fsFailed(state, err)
	}
	if err := f.watchFn(path, handler); err != nil {
		return fsFailed(state, err)
	}
	state.Push(lua.LBool(true))
	return 1
}

// read gives a file's content, whole up to uiFSReadMax, or a chunk of it:
// fs.read(path, offset, length) gives up to length bytes from offset, and
// at the end of the file whatever is left.
func (f uiFS) read(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	offset := state.OptInt64(2, 0)
	whole := state.GetTop() < 3
	length := state.OptInt64(3, uiFSReadMax)
	if offset < 0 {
		return fsFailed(state, fmt.Errorf("%s: offset cannot be negative", path))
	}
	if length <= 0 || length > uiFSReadMax {
		return fsFailed(state, fmt.Errorf("%s: length is between 1 and %d bytes", path, uiFSReadMax))
	}
	if err := f.askRead(path); err != nil {
		return fsFailed(state, err)
	}
	file, err := os.Open(path)
	if err != nil {
		return fsFailed(state, err)
	}
	defer file.Close()
	if offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return fsFailed(state, err)
		}
	}
	// A whole read asks for one more byte, to tell a full file from one
	// that goes on; a chunk may end short at the file's end.
	limit := length
	if whole {
		limit++
	}
	data, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return fsFailed(state, err)
	}
	if whole && int64(len(data)) > uiFSReadMax {
		return fsFailed(state, fmt.Errorf("%s: over %d MB, read it in chunks with fs.read(path, offset, length)", path, uiFSReadMax>>20))
	}
	state.Push(lua.LString(data))
	return 1
}

// write saves data to a file, making it when it does not exist and
// overwriting it when it does; it asks edit permission for the path.
func (f uiFS) write(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	data := state.CheckString(2)
	if err := f.askPermission(fsPermEdit, path); err != nil {
		return fsFailed(state, err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		return fsFailed(state, err)
	}
	state.Push(lua.LBool(true))
	return 1
}

// mkdir makes a folder whose parent is there; it asks edit permission for
// the path.
func (f uiFS) mkdir(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	if err := f.askPermission(fsPermEdit, path); err != nil {
		return fsFailed(state, err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		return fsFailed(state, err)
	}
	state.Push(lua.LBool(true))
	return 1
}

// copy puts a file's content at another path, making it or overwriting
// it; it asks edit permission for the destination and read of the source
// when that is outside the working directory, whose content would
// otherwise land inside, free to read.
func (f uiFS) copy(state *lua.LState) int {
	from := f.resolve(state.CheckString(1))
	to := f.resolve(state.CheckString(2))
	if err := f.askRead(from); err != nil {
		return fsFailed(state, err)
	}
	if err := f.askPermission(fsPermEdit, to); err != nil {
		return fsFailed(state, err)
	}
	if err := uiCopyFile(from, to); err != nil {
		return fsFailed(state, err)
	}
	state.Push(lua.LBool(true))
	return 1
}

// move puts a file at another path, the old one gone; it asks edit of the
// destination and remove of the source.
func (f uiFS) move(state *lua.LState) int {
	from := f.resolve(state.CheckString(1))
	to := f.resolve(state.CheckString(2))
	if err := f.askPermission(fsPermEdit, to); err != nil {
		return fsFailed(state, err)
	}
	if err := f.askPermission(fsPermRemove, from); err != nil {
		return fsFailed(state, err)
	}
	if err := os.Rename(from, to); err != nil {
		return fsFailed(state, err)
	}
	state.Push(lua.LBool(true))
	return 1
}

// remove deletes a file or an empty folder; it asks remove permission for
// the path.
func (f uiFS) remove(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	if err := f.askPermission(fsPermRemove, path); err != nil {
		return fsFailed(state, err)
	}
	if err := os.Remove(path); err != nil {
		return fsFailed(state, err)
	}
	state.Push(lua.LBool(true))
	return 1
}

// uiCopyFile puts a file's content at another path, making it or
// overwriting it, streaming so a large file costs no memory.
func uiCopyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(to)
	if err != nil {
		return err
	}
	defer dst.Close()
	if _, err := io.Copy(dst, src); err != nil {
		return err
	}
	return nil
}
