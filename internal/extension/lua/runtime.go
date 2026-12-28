// Package lua is linked only into deziromenu-worker. The only authority the
// interpreter has is an invocation-bound callback over its private pipes.
package lua

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	lua "github.com/yuchanns/moelua"
)

const bootstrap = `
local host,modules,ctx,pure=__call,__modules,__context,__offline
__call,__modules,__context,__offline=nil,nil,nil,nil
local menu={api_version=1,context=function()return ctx end}
local function bind(cap) return function(...) return host(cap,...) end end
local function offline(op) return function(...) return pure(op,...) end end
menu.json={pretty=offline("json.pretty"),compact=offline("json.compact")}
menu.url={encode=offline("url.encode"),decode=offline("url.decode")}
menu.regex={find=offline("regex.find")}
menu.text={diff=offline("text.diff")}
menu.time={convert=offline("time.convert"),days=offline("time.days")}
menu.notify=bind("notify")
menu.open={url=bind("open.url"),file=bind("open.file"),app=bind("open.app")}
menu.clipboard={read_text=bind("clipboard.read"),write_text=bind("clipboard.write")}
menu.search={files=bind("search.files"),content=bind("search.content"),apps=bind("search.apps")}
menu.fs={read=bind("fs.read"),list=bind("fs.list"),write=bind("fs.write")}
menu.storage={get=bind("storage.get"),set=bind("storage.set")}
menu.config={get=bind("config.get")}
menu.http={request=bind("network.http")}
menu.process={run=bind("process.run")}
menu.result={}
for _,kind in ipairs({"list","detail","form","actions","text","rename","buttons","grid","table","image_copy","project"}) do
 menu.result[kind]=function(data)
 if type(data)=="string" then data={text=data} end
 data.type=kind
 return data end
end
local loading,loaded={}, {deziromenu=menu}
function require(name)
 assert(type(name)=="string","invalid module")
 if loaded[name]~=nil then return loaded[name] end
 local loader=modules[name]
 assert(loader and not loading[name],"module unavailable")
 loading[name]=true
 local data=loader(name)
 if data==nil then data=true end
 loaded[name]=data
 loading[name]=nil
 return data
end
`

var moduleName = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*/)*[A-Za-z_][A-Za-z0-9_-]*\.lua$`)

func source(b []byte) bool {
	return len(b) > 0 && len(b) <= 256<<10 && utf8.Valid(b) && !bytes.ContainsAny(b, "\x00\x1b")
}
func Run(ctx context.Context, method string, j worker.Job, host worker.Broker) (out worker.Result, err error) {
	defer func() {
		if recover() != nil {
			out = worker.Result{}
			err = errors.New("LUA_RUNTIME")
		}
	}()
	if !source(j.Code) || len(j.Modules) > 64 {
		return out, command.ErrInvalid
	}
	switch method {
	case "validate", "execute", "query", "invoke_action", "preview_plugin":
	default:
		return out, command.ErrUnsupported
	}
	vm := lua.New(lua.WithLibs(lua.LibBase|lua.LibString|lua.LibUTF8|lua.LibTable|lua.LibMath), lua.WithNoEnv(), lua.WithContext(ctx), lua.WithMemoryLimit(worker.LuaBudgetBytes), lua.WithInstructionLimit(worker.LuaInstructions), lua.WithOutput(io.Discard), lua.WithErrorOutput(io.Discard))
	defer vm.Close()
	for _, k := range []string{"load", "loadfile", "dofile", "print", "warn", "collectgarbage", "getmetatable", "setmetatable"} {
		vm.SetGlobal(k, lua.Nil())
	}
	if t := vm.TableOf(vm.GetGlobal("string")); t != nil {
		if err = t.SetString("dump", lua.Nil()); err != nil {
			return out, err
		}
	}
	modules := vm.NewTable(0, len(j.Modules))
	vm.SetGlobal("__modules", modules.Value())
	total := len(j.Code)
	for path, code := range j.Modules {
		total += len(code)
		if total > 2<<20 || !source(code) || !moduleName.MatchString(path) {
			return out, command.ErrInvalid
		}
		name := strings.ReplaceAll(strings.TrimSuffix(path, ".lua"), "/", ".")
		if name == "deziromenu" {
			return out, command.ErrInvalid
		}
		chunk, e := vm.Compile("@"+path, string(code))
		if e != nil {
			return out, fmt.Errorf("LUA_SYNTAX: %.512s", e.Error())
		}
		fn, e := vm.Load(chunk)
		if e != nil {
			return out, e
		}
		if e = modules.SetString(name, fn); e != nil {
			return out, e
		}
	}
	entry, e := vm.Compile("@main.lua", string(j.Code))
	if e != nil {
		return out, fmt.Errorf("LUA_SYNTAX: %.512s", e.Error())
	}
	if method == "validate" {
		out.Outcome.Type = "executed"
		return out, nil
	}
	contextData := maps.Clone(j.Context)
	if contextData == nil {
		contextData = map[string]any{}
	}
	contextData["local_date"] = time.Now().Format(time.DateOnly)
	meta, e := toLua(vm, contextData, 0)
	if e != nil {
		return out, e
	}
	vm.SetGlobal("__context", meta)
	vm.RegisterFunc1("__call", func(s *lua.State, args []lua.Value) (lua.Value, error) {
		if len(args) < 1 || len(args) > 5 || host == nil {
			return lua.Nil(), command.ErrInvalid
		}
		cap, ok := s.ToString(args[0])
		if !ok || len(cap) > 64 {
			return lua.Nil(), command.ErrInvalid
		}
		call := worker.Call{Capability: cap}
		budget := 64 << 10
		for _, v := range args[1:] {
			value, e := fromLua(s, v, &budget, 0)
			if e != nil {
				return lua.Nil(), e
			}
			call.Args = append(call.Args, value)
		}
		value, e := host(ctx, call)
		if e != nil {
			return lua.Nil(), e
		}
		return toLua(s, value, 0)
	})
	registerOffline(ctx, vm)
	if _, e = vm.DoString(bootstrap); e != nil {
		return out, e
	}
	fn, e := vm.Load(entry)
	if e != nil {
		return out, e
	}
	value, e := vm.Call1(fn)
	if e != nil {
		return out, runtimeError(e)
	}
	handler := j.Handler
	if handler == "" {
		handler = "run"
	}
	target := vm.GetGlobal(handler)
	if value.IsTable() {
		if f := vm.TableOf(value).GetString(handler); f.IsFunction() {
			target = f
		}
	}
	if value.IsFunction() {
		target = value
	}
	if target.IsFunction() {
		pin := vm.Pin(target)
		defer pin.Release()
		args, e := toLua(vm, j.Args, 0)
		if e != nil {
			return out, e
		}
		value, e = vm.Call1(target, args)
		if e != nil {
			return out, runtimeError(e)
		}
	} else if value.IsNil() {
		return out, errors.New("LUA_HANDLER_MISSING")
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if value.IsNil() {
		out.Outcome.Type = "executed"
		return out, nil
	}
	budget := 64 << 10
	data, e := fromLua(vm, value, &budget, 0)
	if e != nil {
		return out, e
	}
	if s, ok := data.(string); ok {
		out.Outcome = command.Outcome{Type: "text", Text: s}
	} else {
		b, e := json.Marshal(data)
		if e != nil {
			return out, command.ErrInvalid
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if e = dec.Decode(&out.Outcome); e != nil {
			return out, command.ErrInvalid
		}
	}
	return out, out.Outcome.Validate()
}

func runtimeError(e error) error {
	if strings.Contains(e.Error(), "TOOL_UNAVAILABLE") {
		return errors.New("TOOL_UNAVAILABLE")
	}
	if errors.Is(e, lua.ErrInstructionLimit) || strings.Contains(e.Error(), "memory") || strings.Contains(e.Error(), "instruction limit") {
		return command.ErrLimit
	}
	for _, err := range []error{command.ErrDenied, command.ErrLimit, command.ErrUnsupported, command.ErrInvalid} {
		if strings.Contains(e.Error(), err.Error()) {
			return err
		}
	}
	return fmt.Errorf("LUA_ERROR: %.512s", e.Error())
}
