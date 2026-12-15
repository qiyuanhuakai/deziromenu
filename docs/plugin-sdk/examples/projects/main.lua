local menu = require("deziromenu")

function find(args)
    local ctx = menu.context()
    local root = ctx.scopes["fs.read"]
    if not root then return menu.result.detail("请先授予项目目录的读取权限。") end
    local result = menu.fs.list(root, 50)
    local matches = {}
    local needle = string.lower(args.query or "")
    for index, folder in ipairs(result.items) do
        if folder.directory and string.find(string.lower(folder.name), needle, 1, true) then
            table.insert(matches, {id = "project-" .. tostring(index), title = folder.name, subtitle = root})
        end
    end
    if #matches == 0 then return menu.result.detail("未找到匹配的项目。") end
    return menu.result.list {title = "项目", items = matches, truncated = result.truncated}
end
