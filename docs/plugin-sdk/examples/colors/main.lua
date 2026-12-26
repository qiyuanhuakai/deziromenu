-- Example: #000 + #fff -> rgb(0, 0, 0), hsl(0, 0%, 0%), 21.00:1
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


local function round(n) return math.floor(n+0.5) end
local function fromHSL(h,s,l)
    h,s,l=h%360/30,s/100,l/100
    local a=s*math.min(l,1-l)
    local function channel(n)
        local k=(n+h)%12
        return round((l-a*math.max(-1,math.min(k-3,9-k,1)))*255)
    end
    return channel(0),channel(8),channel(4)
end
local function parse(value)
    local v=value:lower():gsub("%s","")
    local hex=v:match("^#?(%x+)$")
    if hex then
        if #hex==3 then hex=hex:gsub("(.)","%1%1") end
        if #hex~=6 then return end
        return tonumber(hex:sub(1,2),16),tonumber(hex:sub(3,4),16),tonumber(hex:sub(5,6),16)
    end
    local h,s,l=v:match("^hsl%((%d+),(%d+)%%,(%d+)%%%)$")
    if h and #h<=3 and tonumber(s)<=100 and tonumber(l)<=100 then
        return fromHSL(tonumber(h),tonumber(s),tonumber(l))
    end
    local r,g,b=v:match("^rgb%((%d+),(%d+),(%d+)%)$")
    if r and tonumber(r)<=255 and tonumber(g)<=255 and tonumber(b)<=255 then
        return tonumber(r),tonumber(g),tonumber(b)
    end
end
local function toHSL(r,g,b)
    r,g,b=r/255,g/255,b/255
    local hi,lo=math.max(r,g,b),math.min(r,g,b)
    local diff,h,s,l=hi-lo,0,0,(hi+lo)/2
    if diff>0 then
        s=diff/(1-math.abs(2*l-1))
        if hi==r then h=((g-b)/diff)%6
        elseif hi==g then h=(b-r)/diff+2
        else h=(r-g)/diff+4 end
    end
    return string.format("hsl(%d, %d%%, %d%%)",round(h*60)%360,round(s*100),round(l*100))
end
local function linear(c)
    local x=c/255
    if x<=0.04045 then return x/12.92 end
    return ((x+0.055)/1.055)^2.4
end
local fg,bg=t("前景","Foreground","Malfono"),t("背景","Background","Fono")
local function row(id,label,value)
    local r,g,b=parse(value)
    if not r then return end
    local lum=0.2126*linear(r)+0.7152*linear(g)+0.0722*linear(b)
    local hex=string.format("#%02X%02X%02X",r,g,b)
    local rgb=string.format("rgb(%d, %d, %d)",r,g,b)
    local hsl=toHSL(r,g,b)
    local actions={}
    for i,format in ipairs({hex,rgb,hsl}) do
        actions[i]={id="copy"..i,kind="clipboard.write_text",title=format,text=format}
    end
    return {id=id,title=label.."   "..hex,subtitle=rgb.." · "..hsl,color=hex,actions=actions},lum
end
function run(a)
    local title=t("颜色转换与对比度","Color and contrast","Koloroj kaj kontrasto")
    if ctx.action_id~="compare" then
        return menu.result.form{title=title,text="#03F  ·  rgb(0, 51, 255)  ·  hsl(228, 100%, 50%)",
            fields={{name="fg",type="text",title=fg,default="#0033FF",required=true},
                    {name="bg",type="text",title=bg,default="#FFF",required=true}},
            actions={{id="compare",title=t("比较","Compare","Kompari"),kind="submit"}}}
    end
    local front,f=row("front",fg,a.fg)
    local back,b=row("back",bg,a.bg)
    if not front or not back then return menu.result.detail{title=t("请检查颜色格式","Check color syntax","Kontrolu kolorojn"),text="#03F  ·  rgb(0, 51, 255)  ·  hsl(228, 100%, 50%)"} end
    local ratio=(math.max(f,b)+0.05)/(math.min(f,b)+0.05)
    return menu.result.grid{title=string.format("%s  ·  %.2f:1",title,ratio),grid_columns=2,items={front,back}}
end
