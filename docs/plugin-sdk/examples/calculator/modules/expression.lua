-- A bounded expression parser. No generated Lua, dynamic lookups or I/O.
local function finite(n)
    if type(n) ~= "number" or n ~= n or math.abs(n) == math.huge then error("range", 0) end
    return n
end

local calls = {
    sqrt = math.sqrt, abs = math.abs, floor = math.floor, ceil = math.ceil,
    ln = math.log, exp = math.exp,
    log = function(x) return math.log(x) / math.log(10) end,
    sin = math.sin, cos = math.cos, tan = math.tan,
    asin = math.asin, acos = math.acos, atan = math.atan,
    rad = function(x) return x * math.pi / 180 end,
    deg = function(x) return x * 180 / math.pi end,
    round = function(x) return x < 0 and math.ceil(x - .5) or math.floor(x + .5) end,
}

local function call(name, args)
    if name == "min" or name == "max" or name == "avg" or name == "sum" then
        local value = args[1]
        for i = 2, #args do
            if name == "min" then value = math.min(value, args[i])
            elseif name == "max" then value = math.max(value, args[i])
            else value = value + args[i] end
        end
        if name == "avg" then value = value / #args end
        return value
    end
    if #args ~= 1 or not calls[name] then error("syntax", 0) end
    return calls[name](args[1])
end

local prec = {["+"]=1, ["-"]=1, ["*"]=2, ["/"]=2, ["^"]=4}
local function binary(a, op, b)
    if op == "+" then return a+b end
    if op == "-" then return a-b end
    if op == "*" then return a*b end
    if op == "^" then return a^b end
    if b == 0 then error("zero", 0) end
    return a/b
end

return function(text)
    local pos, count, token = 1, 0, ""
    local function advance()
        count = count+1
        if count > 160 then error("limit", 0) end
        local tail = text:sub(pos)
        local space = tail:match("^%s*")
        pos = pos + #space
        tail = text:sub(pos)
        local n = tail:match("^%d+%.?%d*") or tail:match("^%.%d+")
        if n then
            local exponent = tail:sub(#n+1):match("^[eE][+-]?%d+")
            if exponent then n = n .. exponent end
        end
        token = n or tail:match("^%a+") or tail:sub(1,1)
        pos = pos + #token
    end
    local function take(expected)
        if token ~= expected then error("syntax", 0) end
        advance()
    end
    local function parse(minimum, depth)
        if depth > 24 then error("limit", 0) end
        local t = token:lower()
        advance()
        local value
        if t == "(" then
            value = parse(1, depth+1)
            take(")")
        elseif t == "-" or t == "+" then
            value = parse(3, depth+1)
            if t == "-" then value = -value end
        elseif t == "pi" then value = math.pi
        elseif t == "e" then value = math.exp(1)
        elseif tonumber(t) then
            -- Force floating arithmetic so integer overflow cannot silently wrap.
            value = tonumber(t) * 1.0
        elseif t:match("^%a+$") then
            take("(")
            local args = {parse(1, depth+1)}
            while token == "," do
                advance()
                args[#args+1] = parse(1, depth+1)
            end
            take(")")
            value = call(t, args)
        else error("syntax", 0) end
        value = finite(value)
        while true do
            local op = token
            if op == "%" then
                value = value / 100
                advance()
            elseif op == "!" then
                if value < 0 or value > 170 or math.floor(value) ~= value then error("range", 0) end
                local result = 1.0
                for i=2,value do result = result * i end
                value = result
                advance()
            elseif prec[op] and prec[op] >= minimum then
                advance()
                local nextLevel = prec[op] + 1
                if op == "^" then nextLevel = prec[op] end
                local right = parse(nextLevel, depth+1)
                value = finite(binary(value, op, right))
            else break end
        end
        return finite(value)
    end
    advance()
    local result = parse(1, 0)
    if token ~= "" then error("syntax", 0) end
    return result
end
