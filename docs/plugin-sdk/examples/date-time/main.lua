-- Example: 0 s -> 1970-01-01 08:00:00.000 +08:00 in Asia/Shanghai.
local menu = require("deziromenu")
local ctx = menu.context()
local function t(zh,en,eo)
    if ctx.language=="zh-CN" then return zh end
    if ctx.language=="eo" then return eo end
    return en
end
local now=t("当前时间","Now","Nun")
local sec=t("时间戳 · 秒 (s)","Timestamp · seconds (s)","Tempindiko · sekundoj (s)")
local ms=t("时间戳 · 毫秒 (ms)","Timestamp · milliseconds (ms)","Tempindiko · milisekundoj (ms)")
local date=t("日期和时区","Date and time zones","Dato kaj horzonoj")
local gap=t("日期差","Days between dates","Tagoj inter datoj")
local function form()
    return menu.result.form{
        title=t("日期与时间","Date and time","Dato kaj tempo"),
        text=t("时区可填 Local、UTC、Asia/Shanghai、America/New_York 等。","Use Local, UTC or an IANA zone such as Asia/Shanghai.","Uzu Local, UTC aŭ IANA-horzonon kiel Asia/Shanghai."),
        fields={
            {name="mode",title=t("换算","Convert","Konverti"),type="choice",options={now,sec,ms,date,gap},default=now},
            {name="stamp",title=t("Unix 时间戳","Unix timestamp","Uniksa tempindiko"),type="text",when="mode",show_for={sec,ms},default="0",required=true},
            {name="date",title=t("日期时间","Date and time","Dato kaj tempo"),type="text",when="mode",show_for={date},default=ctx.local_date.." 12:00:00",required=true},
            {name="source",title=t("原时区","From zone","De horzono"),type="text",when="mode",show_for={date},default="UTC",required=true},
            {name="target",title=t("目标时区","To zone","Al horzono"),type="text",when="mode",show_for={now,sec,ms,date},default="Local",required=true},
            {name="start",title=t("起始日","Start","Unua dato"),type="text",default=ctx.local_date,when="mode",show_for={gap},required=true},
            {name="finish",title=t("结束日","End","Lasta dato"),type="text",default=ctx.local_date,when="mode",show_for={gap},required=true}
        },
        actions={{id="convert",kind="submit",title=t("计算","Calculate","Kalkuli")}}
    }
end
local function problem(why)
    local msg={
        zone=t("时区无法识别。试试 UTC 或 Asia/Shanghai。","Unknown time zone. Try UTC or Asia/Shanghai.","Nekonata horzono. Provu UTC aŭ Asia/Shanghai."),
        stamp=t("请确认整数时间戳的单位和范围。","Check the integer timestamp and units.","Kontrolu la entjeran tempindikon kaj unuojn."),
        gap=t("夏令时跳过了此时刻，请另选时间。","Clock change skipped that time. Choose another.","Horŝanĝo preterlasis tiun horon. Elektu alian."),
        overlap=t("夏令时结束时存在两个相同的本地时刻。请带上偏移量，例如 2024-11-03T01:30:00-04:00。","Ambiguous hour. Include an offset, e.g. 2024-11-03T01:30:00-04:00.","Necerta horo. Aldonu diferencon, ekz. 2024-11-03T01:30:00-04:00.")
    }
    return menu.result.detail{title=t("请返回检查","Go back to check","Reiru por kontroli"),text=msg[why] or "YYYY-MM-DD  /  YYYY-MM-DD HH:MM:SS"}
end
function run(a)
    if ctx.action_id~="convert" then return form() end
    local text
    if a.mode==gap then
        local r=menu.time.days(a.start,a.finish)
        if r.error then return problem(r.error) end
        text=a.finish.." − "..a.start.." = "..r.days..t(" 天"," days"," tagoj")
    else
        local unit=a.mode==now and "now" or a.mode==sec and "s" or a.mode==ms and "ms" or "date"
        local r=menu.time.convert(a.stamp or a.date or "", unit, a.source or "UTC", a.target)
        if r.error then return problem(r.error) end
        text=r.zone.."   "..r.display.."\nUTC   "..r.utc.."\nUnix   "..r.seconds.." s\nUnix   "..r.milliseconds.." ms"
    end
    return menu.result.detail{title=a.mode,text=text,actions={{id="copy",kind="clipboard.write_text",title=t("复制","Copy","Kopii"),text=text}}}
end
