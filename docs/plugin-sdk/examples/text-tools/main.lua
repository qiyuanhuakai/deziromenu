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
local compact=t("JSON 压缩","Compact JSON","Kompaktigi JSON")
local clean=t("清单整理","Clean up a list","Ordigi liston")
local compare=t("两份清单求差或交集","Compare two lists","Kompari du listojn")
local link=t("Markdown 链接","Markdown link","Markdown-ligilo")
local keep=t("保持原序","Original order","Origina ordo")
local asc=t("升序","Ascending","Kreska")
local desc=t("降序","Descending","Malkreska")
local minus=t("仅第一份有","Only in first","Nur en la unua")
local common=t("两份共有","In both","En ambaŭ")
local plus=t("仅第二份有","Only in second","Nur en la dua")
local function form()
    return menu.result.form{
        title=t("文本工具箱","Text toolbox","Tekstilaro"),
        fields={
            {name="mode",title=t("工具","Tool","Ilo"),type="choice",options={json,encode,decode,regex,diff,clean,compare,compact,link},default=json},
            {name="pattern",title=t("正则表达式 · RE2 语法","Pattern · RE2 syntax","Esprimo · RE2"),type="text",when="mode",show_for={regex},required=true,default="[0-9]+"},
            {name="text",title=t("输入文本","Input","Enigo"),type="text",multiline=true,when="mode",show_for={json,encode,decode,regex,diff,clean,compare,compact}},
            {name="other",title=t("对比文本","Compare with","Komparu kun"),type="text",multiline=true,when="mode",show_for={diff,compare}},
            {name="operation",title=t("保留哪些行","Keep lines","Konservi liniojn"),type="choice",options={minus,common,plus},default=minus,when="mode",show_for={compare}},
            {name="order",title=t("排序","Sort","Ordigi"),type="choice",options={keep,asc,desc},default=keep,when="mode",show_for={clean,compare}},
            {name="trim",title=t("去掉每行首尾空白","Trim each line","Forigi randajn spacojn"),type="boolean",default=true,when="mode",show_for={clean,compare}},
            {name="blanks",title=t("跳过空行","Skip empty lines","Preterlasi malplenajn liniojn"),type="boolean",default=true,when="mode",show_for={clean,compare}},
            {name="unique",title=t("去重","Remove duplicates","Forigi duplikatojn"),type="boolean",default=true,when="mode",show_for={clean}},
            {name="label",title=t("链接文字","Link text","Teksto"),type="text",when="mode",show_for={link},required=true},
            {name="url",title="URL",type="text",when="mode",show_for={link},required=true}
        },
        actions={{id="process",kind="submit",title=t("处理","Process","Prilabori")}}
    }
end
local function output(title,text)
    if #text>30000 then
        return menu.result.detail{title=title,text=t("结果过长，请分批处理。","Result too long. Split your input.","Tro longa rezulto. Dividu la enigon.")}
    end
    local page={title=title,text=text}
    if #text>0 then
        page.actions={{id="copy",kind="clipboard.write_text",title=t("复制","Copy","Kopii"),text=text}}
    end
    return menu.result.detail(page)
end
-- Preserve order even when the lists contain duplicate or mixed newlines.
local function list(a)
    local left,right=a.text or "",a.other or ""
    local compareLists=a.mode==compare
    if compareLists and a.operation==plus then left,right=right,left end
    local ref,seen,rows={},{},{}
    local function visit(text,fn)
        if text=="" then return end
        local normalized=text:gsub("\r\n","\n"):gsub("\r","\n")
        for line in (normalized.."\n"):gmatch("(.-)\n") do
            local key=line
            if a.trim then
                -- Anchor the trailing scan so long runs of spaces cost one pass.
                local start=line:find("%S")
                key=start and line:sub(start):match("^.*%S") or ""
            end
            if not a.blanks or key~="" then fn(key) end
        end
    end
    if compareLists then visit(right,function(s) ref[s]=true end) end
    visit(left,function(s)
        if compareLists and (ref[s]==true)~=(a.operation==common) then return end
        if compareLists or a.unique then
            if seen[s] then return end
            seen[s]=true
        end
        rows[#rows+1]=s
    end)
    if a.order==asc then table.sort(rows)
    elseif a.order==desc then table.sort(rows,function(x,y) return x>y end) end
    if #rows==0 then
        return menu.result.detail{title=a.mode,text=t("没有符合条件的行","No matching lines","Neniu kongrua linio")}
    end
    return output(a.mode.." · "..#rows,table.concat(rows,"\n"))
end
local function escape(c) return string.format("%%%02X",string.byte(c)) end
function run(a)
    if ctx.action_id~="process" then return form() end
    local value=a.text or ""
    local r
    if a.mode==clean or a.mode==compare then return list(a) end
    if a.mode==link then
        local label=a.label:gsub("[\n\r]"," "):gsub("([\\%[%]])","\\%1")
        return output(link,"["..label.."]("..a.url:gsub("[%s<>%(%)\\]",escape)..")")
    end
    if a.mode==json then r=menu.json.pretty(value)
    elseif a.mode==compact then r=menu.json.compact(value)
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
    local rows,columns,actions={},{},{}
    if a.mode==regex then
        columns={t("位置","Start","Loko"),t("字符数","Length","Longo"),t("匹配","Match","Kongruo")}
        local matches={}
        for i,item in ipairs(r.items) do
            rows[i]={id="m"..i,cells={tostring(item.start),tostring(item.length),item.text}}
            matches[i]=item.text
        end
        -- Never copy abbreviated values or silently drop matches past the preview limit.
        if not r.truncated and #table.concat(matches)>0 then
            actions[1]={id="copy",kind="clipboard.write_text",title=t("复制全部匹配项","Copy all matches","Kopii ĉiujn kongruojn"),text=table.concat(matches,"\n")}
        end
    else
        columns={t("原文","Before","Antaŭ"),t("新文本","After","Post")}
        for i,item in ipairs(r.items) do
            local left=item.left and (item.left.."   "..item.before) or "—"
            local right=item.right and (item.right.."   "..item.after) or "—"
            rows[i]={id="d"..i,cells={left,right}}
        end
    end
    return menu.result.table{title=a.mode,columns=columns,items=rows,actions=actions,truncated=r.truncated}
end
