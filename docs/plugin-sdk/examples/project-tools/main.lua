-- Example: select a project folder -> choose Editor -> confirm its path.
local menu = require("deziromenu")
local ctx = menu.context()
local function t(zh,en,eo)
    if ctx.language=="zh-CN" then return zh end
    if ctx.language=="eo" then return eo end
    return en
end
function run()
    if ctx.action_id=="editor" or ctx.action_id=="terminal" then
        return menu.result.project{project_tool=ctx.action_id}
    end
    local group=t("打开方式","Open with","Malfermi per")
    return menu.result.buttons{
        title=t("打开项目目录","Open project","Malfermi projekton"),
        text=ctx.selected.path,
        actions={{id="editor",group=group,title=t("编辑器","Editor","Redaktilo")},
                 {id="terminal",group=group,title=t("终端","Terminal","Terminalo")}}
    }
end
