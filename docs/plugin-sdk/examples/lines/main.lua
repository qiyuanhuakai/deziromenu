-- Example: "pear\napple\npear" -> "apple\npear" (unique, ascending).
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


local keep=t("保持原序","Original order","Origina ordo")
local asc=t("升序","Ascending","Kreska")
local desc=t("降序","Descending","Malkreska")
function run(a)
    local title=t("行去重与排序","Unique and sort lines","Unikaj kaj ordigitaj linioj")
    if ctx.action_id~="process" then
        return menu.result.form{
            title=title,
            fields={
                {name="text",type="text",title=t("每行一项","One item per line","Unu ero en ĉiu linio"),multiline=true,default="pear\napple\npear"},
                {name="unique",type="boolean",title=t("去重","Remove duplicates","Forigi duplikatojn"),default=true},
                {name="trim",type="boolean",title=t("去掉首尾空白","Trim each line","Forigi spacojn ĉe randoj"),default=false},
                {name="blanks",type="boolean",title=t("跳过空行","Skip empty lines","Preterlasi malplenajn liniojn"),default=true},
                {name="order",type="choice",title=t("排序","Sort","Ordigi"),options={keep,asc,desc},default=keep}
            },
            actions={{id="process",kind="submit",title=t("整理","Apply","Apliki")}}
        }
    end
    local rows,seen={},{}
    local input=(a.text or ""):gsub("\r\n","\n"):gsub("\r","\n")
    for raw in (input.."\n"):gmatch("(.-)\n") do
        local line=raw
        if a.trim then line=line:match("^%s*(.-)%s*$") end
        if (not a.blanks or line~="") and (not a.unique or not seen[line]) then
            rows[#rows+1]=line
            seen[line]=true
        end
    end
    if a.order==asc then table.sort(rows)
    elseif a.order==desc then table.sort(rows,function(x,y) return x>y end) end
    return show(title.."  ·  "..#rows, table.concat(rows,"\n"))
end
