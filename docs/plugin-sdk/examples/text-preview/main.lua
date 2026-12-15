local menu = require("deziromenu")

-- Native previews never call Lua. Only this separate name action does.
function filename(args)
    return menu.result.detail(menu.context().selected.name)
end
