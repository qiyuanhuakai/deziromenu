package extension

import "github.com/qiyuanhuakai/deziromenu/internal/command"

// A template opens an unsaved script. It is not registered or run until the
// user explicitly tests or installs it, and needs no saved grants.
func ScriptTemplate(key string) (Manifest, string, error) {
	m := NewScript()
	cmd := &m.Commands[0]
	var body string
	switch key {
	case "":
		return m, ExampleCode, nil
	case "table":
		cmd.Args = []command.Arg{{Name: "text", Type: "text", Multiline: true, Default: "One\n你好\nThree"}}
		body = `local menu = require("deziromenu")

function run(args)
    local rows = {}
    for line in (args.text or ""):gmatch("[^\r\n]+") do
        if #rows == 50 then break end
        rows[#rows+1] = {
            id=tostring(#rows+1),
            cells={line:sub(1,utf8.offset(line, 201) and utf8.offset(line,201)-1 or -1), tostring(utf8.len(line)), tostring(#line)}
        }
    end
    return menu.result.table{columns={"Text","Characters","Bytes"},items=rows}
end`
	case "query":
		cmd.Kind = command.Query
		cmd.Args = []command.Arg{{Name: "query", Type: "text", Default: "DeziroMenu"}}
		body = `local menu = require("deziromenu")

function run(args)
    local text = (args.query or ""):gsub("%c"," ")
    return menu.result.grid{grid_columns=2, items={
        {id="upper",title="ABC",subtitle=string.upper(text)},
        {id="lower",title="abc",subtitle=string.lower(text)}
    }}
end`
	case "form":
		cmd.Args = nil
		body = `local menu = require("deziromenu")

function run(args)
    if menu.context().action_id == "join" then
        return menu.result.detail{text=args.name..(args.add and (" · "..args.note) or "")}
    end
    return menu.result.form{
        fields={
            {name="name",title="Name",type="text",default="DeziroMenu",required=true},
            {name="add",title="Add a note",type="boolean",default=true},
            {name="note",title="Note",type="text",when="add",show_for={"true"},default="Hello"}
        },
        actions={{id="join",kind="submit",title="OK"}}
    }
end`
	default:
		return Manifest{}, "", command.ErrInvalid
	}
	return m, body, nil
}
