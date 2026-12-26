-- Example: {"name":"示例"} -> indented JSON. "a+b c" -> "a%2Bb%20c".
local menu = require("deziromenu")
local ctx = menu.context()
local function t(zh,en,eo)
    if ctx.language=="zh-CN" then return zh end
    if ctx.language=="eo" then return eo end
    return en
end
local json = t("JSON 格式化","Format JSON","Formatigi JSON")
local encode = t("URL 编码","Encode URL component","Kodi URL-parton")
local decode = t("URL 解码","Decode URL component","Malkodi URL-parton")
local regex = t("正则匹配","Regex matches","Regulaj esprimoj")
local diff = t("逐行对比","Compare lines","Kompari liniojn")
local function form()
    return menu.result.form{
        title=t("文本工具箱","Text toolbox","Tekstilaro"),
        fields={
            {name="mode",title=t("工具","Tool","Ilo"),type="choice",options={json,encode,decode,regex,diff},default=json},
            {name="pattern",title=t("正则表达式 · RE2 语法","Pattern · RE2 syntax","Esprimo · RE2"),type="text",when="mode",show_for={regex},required=true,default="[0-9]+"},
            {name="text",title=t("输入文本","Input","Enigo"),type="text",multiline=true,default='{"name":"DeziroMenu","count":3}'},
            {name="other",title=t("对比文本","Compare with","Komparu kun"),type="text",multiline=true,when="mode",show_for={diff}}
        },
        actions={{id="process",kind="submit",title=t("处理","Process","Prilabori")}}
    }
end
local function output(title,text)
    local page={title=title,text=text}
    if #text>0 and #text<=30000 then
        page.actions={{id="copy",kind="clipboard.write_text",title=t("复制","Copy","Kopii"),text=text}}
    end
    return menu.result.detail(page)
end
function run(a)
    if ctx.action_id~="process" then return form() end
    local value=a.text or ""
    local r
    if a.mode==json then r=menu.json.pretty(value)
    elseif a.mode==encode then r=menu.url.encode(value)
    elseif a.mode==decode then r=menu.url.decode(value)
    elseif a.mode==regex then r=menu.regex.find(a.pattern,value)
    else r=menu.text.diff(value,a.other or "") end
    if r.error then
        local msg=t("请缩短输入或减少行数、嵌套层数。","Shorten the input, nesting or line count.","Mallongigu la enigon, nestadon aŭ linikvanton.")
        if r.error=="json" then
            msg=t("第 %d 行，第 %d 列","Line %d, column %d","Linio %d, kolumno %d"):format(r.line,r.column).."\n"..r.reason
        elseif r.error=="url" then
            msg=t("请检查百分号转义及 UTF-8 编码。","Check percent escapes and UTF-8.","Kontrolu elcentan kodadon kaj UTF-8.")
        elseif r.error=="regex" then msg=r.reason end
        return menu.result.detail{title=t("请返回修改输入","Go back to edit","Reiru por redakti"),text=msg}
    end
    if r.value then return output(a.mode,r.value) end
    if #r.items==0 then
        return menu.result.detail{title=a.mode,text=a.mode==diff and t("内容相同","Identical","Identaj") or t("没有匹配项","No matches","Neniu kongruo")}
    end
    local rows,columns={},{}
    if a.mode==regex then
        columns={t("位置","Start","Loko"),t("字符数","Length","Longo"),t("匹配","Match","Kongruo")}
        for i,item in ipairs(r.items) do
            rows[i]={id="m"..i,cells={tostring(item.start),tostring(item.length),item.text}}
        end
    else
        columns={t("原文","Before","Antaŭ"),t("新文本","After","Post")}
        for i,item in ipairs(r.items) do
            local left=item.left and (item.left.."   "..item.before) or "—"
            local right=item.right and (item.right.."   "..item.after) or "—"
            rows[i]={id="d"..i,cells={left,right}}
        end
    end
    return menu.result.table{title=a.mode,columns=columns,items=rows,truncated=r.truncated}
end
