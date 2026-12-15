local menu = require("deziromenu")

function greet(args)
    local ctx = menu.context()
    if ctx.action_id == "enter" then
        local form = {
            title = "问候谁？",
            fields = {{name = "name", title = "名字", type = "text", required = true}},
            actions = {{id = ctx.item_id, title = "生成", kind = "submit"}}
        }
        return menu.result.form(form)
    end
    if ctx.action_id == "zh" or ctx.action_id == "en" then
        local start = ctx.action_id == "zh" and "你好，" or "Hello, "
        local text = start .. args.name .. menu.config.get("mark")
        return menu.result.detail {
            title = "问候语",
            text = text,
            actions = {{id = "copy", title = "复制", kind = "clipboard.write_text", text = text}}
        }
    end
    return menu.result.list {
        title = "选择语言",
        items = {
            {id = "zh", title = "中文", group = "问候语", actions = {{id = "enter", title = "下一步"}}},
            {id = "en", title = "English", group = "问候语", actions = {{id = "enter", title = "Next"}}}
        }
    }
end
