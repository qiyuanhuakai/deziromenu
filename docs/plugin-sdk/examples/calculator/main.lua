local menu = require("deziromenu")
local evaluate = require("modules.expression")
local convert = require("modules.units")

local labels = {
    ["zh-CN"] = {
        title="离线科学计算器", copy="复制结果", syntax="请检查表达式和括号",
        zero="不能除以零", unit="两侧需要同类单位", range="超出实数或单位范围", limit="表达式过长或嵌套过深",
        hint="角度函数默认使用弧度。支持百分比、阶乘、科学记数和单位换算。"
    },
    en = {
        title="Offline scientific calculator", copy="Copy result", syntax="Check the expression and parentheses",
        zero="Division by zero", unit="Use compatible units", range="Out of range", limit="Expression is too long or too deep",
        hint="Angles use radians. Try percentages, factorials, scientific notation or conversions."
    },
    eo = {
        title="Senreta scienca kalkulilo", copy="Kopii rezulton", syntax="Kontrolu la esprimon kaj krampojn",
        zero="Divido per nulo", unit="Uzu kongruajn unuojn", range="Ekster la intervalo", limit="Tro longa aŭ profunda esprimo",
        hint="Anguloj uzas radianojn. Provu procentojn, faktorialojn, sciencan notacion aŭ konvertadon."
    }
}

local function format(n)
    if n ~= n or math.abs(n) == math.huge then error("range",0) end
    if n == 0 then return "0" end
    return string.format("%.12g",n)
end

function calculate(args)
    local tr = labels[menu.context().language] or labels.en
    local text = (args.query or ""):match("^%s*(.-)%s*$")
    local samples = "sqrt(81) + 2^3    ·    240 * 15%\nsin(rad(30))    ·    avg(3, 4, 8)\n12 km to mi    ·    32 °F → °C\n(2+3) GiB -> MiB"
    if #text == 0 then return menu.result.detail{title=tr.title,text=tr.hint.."\n\n"..samples} end
    if #text > 512 then return menu.result.detail{title=tr.limit,text=samples} end
    local ok,result = pcall(function()
        local cleaned = text:gsub("×","*"):gsub("÷","/"):gsub("−","-"):gsub("π","pi")
        return convert(cleaned,evaluate,format)
    end)
    if not ok then return menu.result.detail{title=tr[result] or tr.syntax,text=samples} end
    return menu.result.detail{
        title=result, answer=result, text=text.." = "..result,
        actions={{id="copy",title=tr.copy,kind="clipboard.write_text",text=result}}
    }
end
