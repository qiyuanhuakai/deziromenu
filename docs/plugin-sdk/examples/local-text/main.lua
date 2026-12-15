local menu = require("deziromenu")
local clean = require("modules.clean")

function trim(args)
    return menu.result.text(clean(args.text))
end
