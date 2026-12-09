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

// uiFSReadMax is the largest file fs.read takes whole; a model's script
// should not pull a whole disk file into its memory.
const uiFSReadMax = 1 << 20

type uiFS struct{ workDir string }

// table is the fs a script sees, each function taking paths and answering
// nil and the reason when it did not work.
func (f uiFS) table(state *lua.LState) *lua.LTable {
	functions := map[string]lua.LGFunction{
		"list": f.list,
		"stat": f.stat,
		"glob": f.glob,
		"read": f.read,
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

// read gives a file's whole content, over uiFSReadMax refused.
func (f uiFS) read(state *lua.LState) int {
	path := f.resolve(state.CheckString(1))
	file, err := os.Open(path)
	if err != nil {
		return fsFailed(state, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, uiFSReadMax+1))
	if err != nil {
		return fsFailed(state, err)
	}
	if len(data) > uiFSReadMax {
		return fsFailed(state, fmt.Errorf("%s: over %d KB", path, uiFSReadMax>>10))
	}
	state.Push(lua.LString(data))
	return 1
}
