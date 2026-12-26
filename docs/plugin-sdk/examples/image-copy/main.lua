-- Example: photo.png, JPEG, 1280 -> photo-1280px.jpg in the same folder.
local menu = require("deziromenu")
local ctx = menu.context()
local function t(zh,en,eo)
    if ctx.language=="zh-CN" then return zh end
    if ctx.language=="eo" then return eo end
    return en
end
function run(a)
    if ctx.action_id~="export" then
        return menu.result.form{
            title=t("图片副本","Image copy","Bildokopio"),
            text=t("最长边填 0 保留原始像素尺寸。输入最多 16 MiB、1600 万像素。","Use 0 for original pixel size. Input limit 16 MiB and 16 megapixels.","Uzu 0 por konservi la grandecon. Limo de 16 MiB kaj 16 milionoj da rastrumeroj."),
            fields={
                {name="format",type="choice",title=t("输出格式","Format","Formato"),options={"PNG","JPEG"},default="PNG"},
                {name="edge",type="number",title=t("最长边 · 像素 (0–4096)","Long edge · px (0–4096)","Plej longa flanko · px (0–4096)"),default=0,required=true},
                {name="quality",type="number",title=t("JPEG 质量 (1–100)","JPEG quality (1–100)","Kvalito de JPEG (1–100)"),default=90,required=true,when="format",show_for={"JPEG"}}
            },
            actions={{id="export",kind="submit",title=t("检查副本","Review copy","Kontroli kopion")}}
        }
    end
    local quality=a.quality or 0
    if a.edge%1~=0 or a.edge<0 or a.edge>4096 or quality%1~=0 or (a.format=="JPEG" and (quality<1 or quality>100)) then
        return menu.result.detail{text=t("请返回，按标注范围输入整数。","Use integers in the indicated range.","Uzu entjerojn en la indikita intervalo.")}
    end
    return menu.result.image_copy{image_copy={format=a.format:lower(),edge=a.edge,quality=quality}}
end
