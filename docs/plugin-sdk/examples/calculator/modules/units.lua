-- Values map into one base unit per dimension: base = value * scale + offset.
local units = {}
local function add(group, names, factor, offset)
    local unit = {group=group, scale=factor, offset=offset or 0, title=names:match("^%S+")}
    for name in names:gmatch("%S+") do units[name:lower()] = unit end
end

add("length","m meter meters 米",1)
add("length","mm 毫米",.001)
add("length","cm 厘米",.01)
add("length","km 公里 千米",1000)
add("length","mi mile miles 英里",1609.344)
add("length","in inch inches 英寸",.0254)
add("length","ft feet foot 英尺",.3048)
add("length","yd yard yards 码",.9144)
add("area","m² m2 平方米",1)
add("area","km² km2 平方公里",1e6)
add("area","ft² ft2 平方英尺",.09290304)
add("area","ha 公顷",10000)
add("area","亩",10000/15)
add("volume","L liter liters 升",1)
add("volume","mL 毫升",.001)
add("volume","m³ m3 立方米",1000)
add("volume","gal 美制加仑",3.785411784)
add("speed","m/s 米/秒",1)
add("speed","km/h kph 公里/小时",1/3.6)
add("speed","mph 英里/小时",.44704)
add("speed","kn knot 节",1852/3600)
add("mass","g 克",1)
add("mass","kg 公斤 千克",1000)
add("mass","lb lbs 磅",453.59237)
add("mass","斤",500)
add("mass","oz 盎司",28.349523125)
add("time","ms 毫秒",.001)
add("time","s sec 秒",1)
add("time","min 分 分钟",60)
add("time","h hr 小时",3600)
add("time","d day days 天",86400)
add("temp","°C ℃ C 摄氏度",1,273.15)
add("temp","°F ℉ F 华氏度",5/9,273.15-32*5/9)
add("temp","K 开尔文",1)
add("storage","bit 比特",1/8)
add("storage","B byte bytes 字节",1)
for i,name in ipairs({"K","M","G","T","P"}) do
    add("storage",name.."B",1000.0^i)
    add("storage",name.."iB",1024.0^i)
end
add("angle","rad 弧度",1)
add("angle","deg ° 度",math.pi/180)

return function(input, evaluate, format)
    local a,b = input:find("%s+[tT][oO]%s+")
    if not a then a,b = input:find("->",1,true) end
    if not a then a,b = input:find("→",1,true) end
    if not a then a,b = input:find("转",1,true) end
    if not a then a,b = input:find("%s+[iI][nN]%s+") end
    if not a then return format(evaluate(input)) end
    local left = input:sub(1,a-1):match("^(.-)%s*$"):lower()
    local right = input:sub(b+1):match("^%s*(.-)%s*$"):lower()
    local target = units[right]
    local source, length
    length = 0
    for name, unit in pairs(units) do
        if #name > length and left:sub(-#name) == name then
            length,source = #name,unit
        end
    end
    if not source or not target or source.group ~= target.group then error("unit",0) end
    local n = evaluate(left:sub(1,#left-length))
    local base = n * source.scale + source.offset
    if source.group == "temp" and base < -1e-10 then error("range",0) end
    local value = (base-target.offset)/target.scale
    if source.group == "temp" and math.abs(value)<1e-12 then value=0 end
    return format(value) .. " " .. target.title
end
