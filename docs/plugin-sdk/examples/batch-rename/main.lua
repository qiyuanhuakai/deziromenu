-- Example: a.png, b.png + "{n}-{name}{ext}" -> 001-a.png, 002-b.png
local menu = require("deziromenu")
local ctx = menu.context()
local function t(zh, en, eo)
    if (ctx.language or ""):sub(1,2) == "zh" then return zh end
    if ctx.language == "eo" then return eo end
    return en
end
local replace = t("替换","Replace","Anstataŭigi")
local number = t("编号","Number","Numeri")
local date = t("日期","Date","Dato")
local template = t("模板","Template","Ŝablono")

local function settings()
    return menu.result.form{
        title = t("批量重命名","Batch rename","Grupa alinomado"),
        text = t("按结果顺序编号。替换仅作用于文件名，不更改扩展名。",
                 "Number in result order. Replace only changes the stem.",
                 "Numeru laŭ la rezultoj. Anstataŭigo konservas la finaĵon."),
        fields = {
            {name="mode", type="choice", title=t("方式","Mode","Reĝimo"), options={replace,number,date,template}, default=number},
            {name="old", type="text", title=t("查找文字","Find literal text","Trovi tekston"), when="mode", show_for={replace}, required=true},
            {name="new", type="text", title=t("替换为，留空则删除","Replace with (blank removes)","Anstataŭigi per (malplena forigas)"), when="mode", show_for={replace}},
            {name="pattern", type="text", title=t("模板 · {name} 名称  {ext} 含点扩展名  {n} 编号  {date} 日期","Template · {name} {ext} (with dot) {n} {date}","Ŝablono · {name} {ext} {n} {date}"), default="{n}-{name}{ext}", required=true, when="mode", show_for={template}},
            {name="start", type="number", title=t("起始序号","Start at","Unua numero"), default=1, required=true, when="mode", show_for={number,template}},
            {name="width", type="choice", title=t("最少位数","Minimum digits","Minimumaj ciferoj"), options={"1","2","3","4","5","6"}, default="3", when="mode", show_for={number,template}},
            {name="date", type="text", title=t("日期 · 默认为本地今天","Date · defaults to local today","Dato · defaŭlte hodiaŭ"), default=ctx.local_date, required=true, when="mode", show_for={date,template}}
        },
        actions = {{id="preview",kind="submit",title=t("预览新名称","Preview names","Antaŭrigardi nomojn")}}
    }
end

-- Plain string search. Neither user input nor file names are Lua patterns.
local function change(text, old, new)
    local i, out = 1, {}
    while true do
        local l,r = text:find(old, i, true)
        if not l then break end
        out[#out+1] = text:sub(i, l-1)
        out[#out+1] = new
        i = r+1
    end
    out[#out+1] = text:sub(i)
    return table.concat(out)
end

function rename(a)
    if ctx.action_id ~= "preview" then return settings() end
    local base = a.start or 1
    assert(base >= 0 and base <= 999999999 and base%1 == 0, t("起始序号应为 0 至 999999999 的整数","Start must be an integer from 0 to 999999999","Entjero 0 ĝis 999999999 bezonata"))
    local names = {}
    for i,file in ipairs(ctx.selection) do
        local name = file.name
        local stem, ext = name:match("^(.+)(%.[^%.]+)$")
        stem,ext = stem or name,ext or ""
        local n = tostring(math.floor(base+i-1))
        n = string.rep("0", math.max(0,tonumber(a.width or "1")-#n))..n
        if a.mode == replace then
            name = change(stem, a.old, a.new or "")..ext
        elseif a.mode == number then
            name = n.."-"..name
        elseif a.mode == date then
            name = a.date.."-"..name
        else
            local parts = {name=stem,ext=ext,n=n,date=a.date}
            name = a.pattern:gsub("{(%a+)}",function(k)
                assert(parts[k], t("未知模板变量","Unknown template field","Nekonata ŝablona kampo").." {"..k.."}")
                return parts[k]
            end)
        end
        names[i] = name
    end
    return menu.result.rename{names=names}
end
