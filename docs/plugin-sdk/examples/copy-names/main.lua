-- Example: /work/docs/a.md relative to /work -> docs/a.md.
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

local names=t("文件名","Names","Nomoj")
local relative=t("相对路径","Relative paths","Relativaj vojoj")
local full=t("完整路径","Full paths","Plenaj vojoj")
local win=ctx.platform=="windows"
local function normalize(p)
    if win then p=p:gsub("\\","/") end
    return p
end
local function lower(p)
    if win then return p:lower() end
    return p
end
local function native(p)
    if win then p=p:gsub("/","\\") end
    return p
end
local markdown=t("Markdown 链接","Markdown links","Markdown-ligiloj")
local relLink=t("Markdown 相对链接","Relative Markdown links","Relativaj Markdown-ligiloj")
local stem=t("文件名（不含扩展名）","Names without extensions","Nomoj sen finaĵoj")
local parents=t("所在目录（去重）","Unique parent folders","Unikaj gepatraj dosierujoj")
local csv=t("CSV 清单","CSV list","CSV-listo")
local convert=t("Windows ↔ WSL 路径","Windows ↔ WSL paths","Vojoj Windows ↔ WSL")
-- A pasted folder may end with a separator. Its parent is one level
-- above the folder, except at a drive, share or POSIX root.
local function parentOf(p,windowsPath)
    local item=p:match("^.*[^/]") or ""
    if item=="" then return "/" end
    if windowsPath and (item:match("^[a-zA-Z]:$") or item:match("^//[^/]+/[^/]+$")) then
        return item.."/"
    end
    return item:match("^(.*/)") or ""
end
local function common(items)
    local root=parentOf(normalize(items[1].path),win)
    for _,item in ipairs(items) do
        local path=lower(parentOf(normalize(item.path),win))
        while #root>0 and path:sub(1,#root)~=lower(root) do
            root=root:sub(1,-2):match("^(.*/)") or ""
        end
    end
    if win and root:sub(1,2)=="//" and not root:match("^//[^/]+/[^/]+/") then return "" end
    return native(root)
end
local function escape(c) return string.format("%%%02X",string.byte(c)) end
local function link(name,p,absolute,windowsPath)
    local label=name:gsub("[\n\r]"," "):gsub("([\\%[%]])","\\%1")
    p=p:gsub("[%%#?%s<>%(%)\\]",escape)
    if not absolute then p=p:gsub(":",escape)
    elseif windowsPath and p:sub(1,2)=="//" then p="file:"..p
    elseif p:sub(1,1)=="/" then p="file://"..p
    else p="file:///"..p end
    return "["..label.."]("..p..")"
end
local function cell(s)
    -- A name starting with a formula marker must remain data in spreadsheets.
    if s:match("^%s*[=+@%-]") or s:match("^[\t\r\n]") then s="'"..s end
    return '"'..s:gsub('"','""')..'"'
end
local function convertPath(path)
    local p=path:gsub("\\","/")
    local disk,tail=p:match("^([a-zA-Z]):/(.*)$")
    if disk then return "/mnt/"..disk:lower().."/"..tail end
    if path:find("\\",1,true) then return end
    disk,tail=p:match("^/mnt/([a-zA-Z])/(.*)$")
    if not disk then disk=p:match("^/mnt/([a-zA-Z])$");tail="" end
    if disk then return disk:upper()..":\\"..tail:gsub("/","\\") end
end
local function badPath(i)
    return menu.result.detail{title=convert,text=t("第 %d 项无法转换。仅支持盘符绝对路径和 /mnt/盘符 路径。","Cannot convert item %d. Use a drive path or /mnt/drive.","Ne eblas konverti eron %d. Uzu diskon aŭ /mnt/disko."):format(i)}
end
local title=t("文件清单与路径","File lists and paths","Dosierlistoj kaj vojoj")
local function form(selected)
    local formats={names,relative,full,stem,parents,markdown,relLink,csv,convert}
    local base={name="base",when="mode",show_for={relative,relLink}}
    local fields={{name="mode",title=t("格式","Format","Formato"),type="choice",options=formats,default=selected and names or convert}}
    if selected then
        local root=common(ctx.selection)
        base.type,base.required="directory",true
        base.title=t("相对于此上级目录","Relative to parent","Rilate al gepatra dosierujo")
        if #root>0 then base.default=root end
    else
        fields[2]={name="paths",type="text",title=t("每行一个绝对路径，可带双引号","One absolute path per line, optionally quoted","Unu absoluta vojo en ĉiu linio, citiloj nedevigaj"),required=true,multiline=true}
        base.type="text"
        base.title=t("上级目录（留空取共同上级）","Base folder (blank for shared parent)","Baza dosierujo (malplena por komuna gepatro)")
    end
    fields[#fields+1]=base
    return menu.result.form{title=title,fields=fields,
        actions={{id="review",title=t("预览","Preview","Antaŭrigardi"),kind="submit"}}}
end

-- Work from pasted paths only. Never stat the paths or follow a link.
local function pasted(text)
    local items={}
    local input=text:gsub("\r\n","\n"):gsub("\r","\n")
    local lineNo=0
    for line in (input.."\n"):gmatch("(.-)\n") do
        lineNo=lineNo+1
        if line~="" then
            local path=line:match('^"(.*)"$') or line
            local windowsPath=path:match("^[a-zA-Z]:[\\/]")~=nil or path:sub(1,2)=="\\\\"
            if not windowsPath and path:sub(1,1)~="/" then
                return nil,t("第 %d 行需要绝对路径。","Use an absolute path on line %d.","Uzu absolutan vojon en linio %d."):format(lineNo)
            end
            if #items>=256 then
                return nil,t("一次最多处理 256 个路径。","Use at most 256 paths at a time.","Uzu maksimume 256 vojojn samtempe.")
            end
            local p=windowsPath and path:gsub("\\","/") or path
            local name=p:gsub("/$",""):match("^.*/(.*)$") or path
            items[#items+1]={name=name,path=path,windows=windowsPath,line=lineNo,kind=p:sub(-1)=="/" and "folder" or "file"}
        end
    end
    if #items==0 then return nil,t("请输入路径。","Enter a path.","Enigu vojon.") end
    return items
end
function run(a)
    local selected=ctx.selection and #ctx.selection>0
    if ctx.action_id~="review" then return form(selected) end
    local items=ctx.selection
    if not selected then
        local err
        items,err=pasted(a.paths)
        if err then return menu.result.detail{title=title,text=err} end
        win=items[1].windows
    end
    local base
    if a.mode==relative or a.mode==relLink then
        local root=a.base or ""
        if root=="" then root=common(items) end
        if root~="" then base=normalize(root):gsub("/+$","").."/" end
    end
    local list,seen={},{}
    if a.mode==csv then
        list[1]=t('"名称","路径"','"Name","Path"','"Nomo","Vojo"')
    end
    for i,item in ipairs(items) do
        local windowsPath=selected and win or item.windows
        local path=windowsPath and item.path:gsub("\\","/") or item.path
        local value
        if a.mode==names then value=item.name
        elseif a.mode==full then value=item.path
        elseif a.mode==stem then
            value=item.name
            if item.kind~="folder" then value=value:match("^(.+)%.[^.]+$") or value end
        elseif a.mode==parents then
            local parent=parentOf(path,windowsPath)
            local key=windowsPath and parent:lower() or parent
            if not seen[key] then
                value=windowsPath and parent:gsub("/","\\") or parent
                seen[key]=true
            end
        elseif a.mode==csv then value=cell(item.name)..","..cell(item.path)
        elseif a.mode==markdown then value=link(item.name,path,true,windowsPath)
        elseif a.mode==convert then
            value=convertPath(item.path)
            if not value then return badPath(item.line or i) end
        else
            if not base or (not selected and item.windows~=win) or lower(path:sub(1,#base))~=lower(base) or #path<=#base then
                return menu.result.detail{title=title,text=t("请选所有项目共同的上级目录。","Select a parent shared by all items.","Elektu komunan gepatran dosierujon.")}
            end
            local relativePath=path:sub(#base+1)
            if a.mode==relLink then value=link(item.name,relativePath,false)
            else value=native(relativePath) end
        end
        if value then list[#list+1]=value end
    end
    return show(a.mode,table.concat(list,a.mode==csv and "\r\n" or "\n"))
end
