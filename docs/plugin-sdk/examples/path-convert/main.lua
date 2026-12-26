-- Example: C:\Work\笔记.md <-> /mnt/c/Work/笔记.md
local menu = require("deziromenu")
local ctx = menu.context()
local function t(zh,en,eo)
    if ctx.language=="zh-CN" then return zh end
    if ctx.language=="eo" then return eo end
    return en
end
local function show(title,text)
    if #text > 30000 then
        return menu.result.detail{title=title,text=t("结果过长，请减少输入。","Result too long. Use less input.","Tro longa rezulto. Mallongigu la enigon.")}
    end
    local page={title=title,text=text}
    if #text>0 then
        page.actions={{id="copy",title=t("复制","Copy","Kopii"),kind="clipboard.write_text",text=text}}
    end
    return menu.result.detail(page)
end


local function convert(path)
    local p=path:gsub("\\","/")
    local disk,tail=p:match("^([a-zA-Z]):/(.*)$")
    if disk then return "/mnt/"..disk:lower().."/"..tail end
    disk,tail=p:match("^/mnt/([a-zA-Z])/(.*)$")
    if not disk then disk=p:match("^/mnt/([a-zA-Z])$");tail="" end
    if disk then return disk:upper()..":\\"..tail:gsub("/","\\") end
    return t("仅支持盘符路径和 /mnt/盘符 路径","Expected a drive or /mnt/drive path","Uzu diskon aŭ /mnt/disko").."  ·  "..path
end
function run(a)
    local title=t("转换路径","Convert paths","Konverti vojojn")
    if not ctx.selection and ctx.action_id~="process" then
        return menu.result.form{
            title=title,
            fields={{name="paths",type="text",title=t("每行一条路径","One path per line","Unu vojo en ĉiu linio"),required=true,multiline=true,default="C:\\Work\\Notes.md"}},
            actions={{id="process",kind="submit",title=title}}
        }
    end
    local lines={}
    if ctx.selection then
        for i,f in ipairs(ctx.selection) do lines[i]=convert(f.path) end
    else
        for line in a.paths:gmatch("[^\r\n]+") do lines[#lines+1]=convert(line) end
    end
    return show(title,table.concat(lines,"\n"))
end
