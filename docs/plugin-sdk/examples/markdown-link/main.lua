-- Example: Demo, https://example.com -> [Demo](https://example.com)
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


local function escape(c) return string.format("%%%02X",string.byte(c)) end
local function link(label,url)
    label=label:gsub("[\n\r]"," "):gsub("([\\%[%]])","\\%1")
    return "["..label.."]("..url:gsub("[%s<>%(%)\\]",escape)..")"
end
function run(a)
    if ctx.selection then
        local lines={}
        for i,file in ipairs(ctx.selection) do
            local path=file.path
            if ctx.platform=="windows" then path=path:gsub("\\","/") end
            if path:sub(1,1)~="/" then path="/"..path end
            lines[i]=link(file.name,"file://"..path:gsub("[%%#?]",escape))
        end
        return show("Markdown",table.concat(lines,"\n"))
    end
    if ctx.action_id~="compose" then
        return menu.result.form{
            title="Markdown",
            fields={
                {name="text",type="text",title=t("链接文字","Link text","Teksto"),default="DeziroMenu",required=true},
                {name="url",type="text",title="URL",default="https://example.com",required=true}
            },
            actions={{id="compose",title=t("生成链接","Create link","Krei ligilon"),kind="submit"}}
        }
    end
    return show("Markdown",link(a.text,a.url))
end
