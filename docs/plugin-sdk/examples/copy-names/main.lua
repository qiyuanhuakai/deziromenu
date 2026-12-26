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
local function common()
    local root=normalize(ctx.selection[1].path):match("^(.*/)") or ""
    for _,item in ipairs(ctx.selection) do
        local path=lower(normalize(item.path))
        while #root>0 and path:sub(1,#root)~=lower(root) do
            root=root:sub(1,-2):match("^(.*/)") or ""
        end
    end
    return native(root)
end
function run(a)
    local title=t("复制名称与路径","Copy names and paths","Kopii nomojn kaj vojojn")
    if ctx.action_id~="review" then
        local root=common()
        local field={name="base",type="directory",title=t("相对于此上级目录","Relative to parent","Rilate al gepatra dosierujo"),when="mode",show_for={relative},required=true}
        if #root>0 then field.default=root end
        return menu.result.form{
            title=title,
            fields={{name="mode",title=t("格式","Format","Formato"),type="choice",options={names,relative,full},default=names},field},
            actions={{id="review",title=t("预览","Preview","Antaŭrigardi"),kind="submit"}}
        }
    end
    local list={}
    for i,item in ipairs(ctx.selection) do
        if a.mode==names then list[i]=item.name
        elseif a.mode==full then list[i]=item.path
        else
            local base=normalize(a.base):gsub("/+$","").."/"
            local path=normalize(item.path)
            if lower(path:sub(1,#base))~=lower(base) then
                return menu.result.detail{title=title,text=t("请选所有项目共同的上级目录。","Select a parent shared by all items.","Elektu komunan gepatran dosierujon.")}
            end
            list[i]=native(path:sub(#base+1))
        end
    end
    return show(title,table.concat(list,"\n"))
end
