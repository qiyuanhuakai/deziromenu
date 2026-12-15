local menu = require("deziromenu")

function head(args)
    local selected = menu.context().selected
    local result = menu.fs.read(selected.path, 4096)
    return menu.result.detail {text = result.text, truncated = result.truncated}
end

function filename(args)
    return menu.result.detail(menu.context().selected.name)
end
