package tools

// The fs the interfaces' scripts reach: reading the file system without
// asking, the writing one day gated by permissions. Relative paths are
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
}

// table is the fs a script sees, each function taking paths and answering
// nil and the reason when it did not work.
func (f uiFS) table(state *lua.LState) *lua.LTable {
	functions := map[string]lua.LGFunction{
		"list":  f.list,
		"stat":  f.stat,
		"glob":  f.glob,
		"read":  f.read,
		"watch": f.watch,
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

// list gives the entries of a folder, sorted, each {name, is_dir, size}.
func (f uiFS) list(state *lua.LState) int {
	entries, err := os.ReadDir(f.resolve(state.CheckString(1)))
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
	info, err := os.Stat(f.resolve(state.CheckString(1)))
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
	matches, err := filepath.Glob(f.resolve(state.CheckString(1)))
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
