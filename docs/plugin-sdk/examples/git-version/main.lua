local menu = require("deziromenu")

function version()
    local info = menu.process.run {tool = "git", args = {"--version"}}
    return menu.result.detail {title = "Git", text = info.stdout}
end
