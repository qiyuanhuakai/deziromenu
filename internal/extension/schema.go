package extension

// Schema describes the decoded TOML, independent of a particular OS. Install
// and validate additionally check paths, sizes in bytes, platform, duplicate
// IDs, reserved aliases, argument defaults, permission scopes and source code.
func Schema() map[string]any {
	type obj = map[string]any
	text := obj{"type": "string"}
	one := func(s ...string) obj { return obj{"type": "string", "enum": s} }
	constant := func(s string) obj { return obj{"const": s} }
	array := func(items obj, n int, required bool) obj {
		result := obj{"type": "array", "items": items, "maxItems": n}
		if required {
			result["minItems"] = 1
		}
		return result
	}
	record := func(props obj, required ...string) obj {
		return obj{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	}
	ref := func(name string) obj { return obj{"$ref": "#/$defs/" + name} }
	ident := obj{"type": "string", "pattern": localName.String()}
	defs := obj{}
	defs["keypad"] = record(obj{
		"rows": array(array(text, 8, true), 8, true), "bindings": obj{"type": "object", "additionalProperties": text},
		"samples": array(text, 8, false), "placeholder": text, "hint": text,
	}, "rows")
	defs["argument"] = record(obj{
		"name": ident, "type": one("text", "string", "number", "boolean", "file", "directory", "choice", "select"), "title": text,
		"multiline": obj{"type": "boolean"}, "when": ident, "show_for": array(text, 64, true),
		"required": obj{"type": "boolean"}, "sensitive": obj{"type": "boolean"},
		"options": array(text, 64, false), "default": obj{"type": []string{"string", "boolean", "number"}},
	}, "name", "type")
	defs["filter"] = record(obj{
		"id": ident, "title": obj{"type": "string", "minLength": 1, "maxLength": 24},
		"query": obj{"type": "string", "maxLength": 384},
		"scope": one("", "files", "content"),
		"sort":  one("", "relevance", "name_asc", "name_desc", "size_asc", "size_desc", "modified_asc", "modified_desc"),
	}, "id", "title")
	defs["permission"] = record(obj{
		"capability": one("ui.render", "storage.private", "clipboard.read", "clipboard.write", "open.app", "open.url", "open.file", "search.apps", "search.files", "search.content", "fs.read", "fs.image_copy", "project.open", "fs.rename", "process.run", "mcp.expose"),
		"scope":      one("", "invocation", "selected_file", "selected_directory", "selection", "configured_tool"),
		"reason":     obj{"type": "string", "minLength": 1, "maxLength": 512},
	}, "capability", "reason")
	for _, name := range []string{"commands", "providers", "previewers", "result_actions"} {
		required := []string{"id", "title", "kind", "handler"}
		kind := one("view", "action", "query")
		n := 24
		switch name {
		case "providers":
			kind = constant("query")
		case "previewers":
			kind = constant("view")
			required = []string{"id", "title", "kind"}
			n = 0
		case "result_actions":
			kind = constant("action")
			required = append(required, "kinds")
		}
		var renderer any = false
		if name == "previewers" {
			renderer = constant("native")
		}
		def := record(obj{
			"keypad": ref("keypad"), "renderer": renderer,
			"id": ident, "title": obj{"type": "string", "minLength": 1, "maxLength": 384}, "handler": ident, "kind": kind,
			"subtitle": text, "icon_ref": text, "args": array(ref("argument"), n, false), "keywords": array(text, 32, false), "aliases": array(text, 12, false),
			"kinds":      array(one("app", "file", "folder", "content_hit"), 6, name == "result_actions"),
			"extensions": array(obj{"type": "string", "pattern": fileExt.String()}, 32, name == "previewers"),
			"expose":     array(one("ui", "cli", "mcp"), 3, false),
		}, required...)
		def["properties"].(obj)["selection"] = false
		if name == "result_actions" {
			def["properties"].(obj)["selection"] = one("single", "multiple", "any")
		}
		if name == "previewers" {
			def["oneOf"] = []obj{
				{"required": []string{"handler", "extensions"}, "not": obj{"required": []string{"renderer"}}},
				{"required": []string{"renderer", "kinds"}, "not": obj{"required": []string{"handler"}}, "properties": obj{"kinds": obj{"minItems": 1}, "expose": obj{"maxItems": 0}}},
			}
		}
		defs[name] = def
	}
	props := obj{
		"id":   obj{"type": "string", "pattern": "^[a-z0-9_-]+([.][a-z0-9_-]+)+$", "maxLength": 104, "not": obj{"pattern": "^(core|user|script|plugin)[.]"}},
		"name": obj{"type": "string", "minLength": 1, "maxLength": 256}, "license": text, "icon": text,
		"version": text, "api_version": obj{"const": APIVersion}, "runtime": constant("moelua"),
		"entry":     obj{"type": "string", "pattern": "^[A-Za-z_][A-Za-z0-9_-]*[.]lua$", "not": constant("deziromenu.lua")},
		"platforms": obj{"type": "array", "items": one("windows", "linux")},
		"settings":  array(ref("argument"), 24, false), "permissions": array(ref("permission"), 20, false),
	}
	props["filters"] = array(ref("filter"), 8, false)
	props["hide_filters"] = array(one(FilterKeys()...), len(FilterKeys()), false)
	var some []obj
	for _, name := range []string{"filters", "hide_filters"} {
		some = append(some, obj{"required": []string{name}, "properties": obj{name: obj{"minItems": 1}}})
	}
	for _, name := range []string{"commands", "providers", "previewers", "result_actions"} {
		props[name] = array(ref(name), 48, false)
		some = append(some, obj{"required": []string{name}, "properties": obj{name: obj{"minItems": 1}}})
	}
	schema := record(props, "id", "name", "version", "api_version", "runtime", "entry")
	schema["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	schema["title"] = "DeziroMenu plugin.toml v1"
	schema["$defs"] = defs
	schema["anyOf"] = some
	return schema
}
