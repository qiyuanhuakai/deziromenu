# DeziroMenu v0.2.0-rc.6

第六个候选版。稳定通道仍为 v0.1.10。[Windows x64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.6/deziromenu-0.2.0-rc.6-windows-amd64-setup.exe) · [Windows ARM64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.6/deziromenu-0.2.0-rc.6-windows-arm64-setup.exe)

## 搜索和筛选

- 修复 Windows 文件名搜索把字母顺序当作相关度的问题。搜索 `documents` 时，完整同名优先，其次为去除扩展名后同名、前缀和中段命中。修正连续滚动时的排序、去重及日期、大小、目录筛选。减少常见 SeekFS 查询的内存分配。
- 点击搜索框旁的「指定目录」即可在该目录内搜索文件名或正文。未索引目录可浏览当前层，或确认添加索引。
- 在「设置 → 搜索筛选栏」显示、隐藏或恢复筛选项。插件和 [Lua 脚本](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.6/docs/plugin-sdk/lua.md#添加和隐藏筛选按钮)也能添加或隐藏按钮。用户的设置优先，已应用的条件仍能清除。

## 悬浮搜索和预览

- 开启任务栏常驻后，按 **Ctrl+Alt+空格** 唤出临时搜索框，输入时展开，再按一次收起。普通搜索保留原来的关键词、目录和筛选。可在「设置 → 启动与快捷键」改键或关闭。Wayland 可将 `deziromenu --floating-search --toggle` 绑定为桌面快捷键。
- 修复 X11 上任务栏同步或快捷键短暂失焦导致窗口收起的问题。便携版使用独立窗口位置和尺寸。
- 按空格预览。长文本使用虚拟列表连续滚动，支持滚轮、PgUp、PgDn、Home 和 End。Markdown、SVG、Typst 和 JSON 可切换源码与渲染视图。文本预览最多显示 256 KiB，超出会提示。SVG 仅渲染静态图形，Typst 支持静态语法子集，不执行宏或导入外部包。

## 收藏与插件

- 首次打开会添加 `wiki` 快捷链接、`hi` 文本片段和 `> diag` 诊断命令示例。在「收藏」删除后不会重新添加，已有的关键词不会被覆盖。
- 插件管理移至「设置 → 脚本与插件」。内置目录保留全预览，新增离线科学计算器。安装并启用后，在综合搜索试试 `calc 12 km to mi` 或 `calc sqrt(81)+2^3`。四个教学插件移至 SDK 示例，已安装的副本保留。修复预览中显示插件标识符的问题。

## 升级和验证

- 正在使用 RC.5 或更早预览版时，在「设置 → 软件更新」确认已启用「接收预览版」，再检查更新。稳定版用户首次试用请备份数据并手动下载安装。Linux 提供 DEB、RPM 和 Arch 构建配方。
- 手动下载请一并获取 `SHA256SUMS.txt` 和 `deziromenu-0.2.0-rc.6.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.6/packaging/README.md)核对 GitHub Actions 签署的构建证明、标签和文件摘要。Windows 安装包没有 Authenticode 发布者签名或自签名，系统可能显示「未知发布者」。
- [功能核对表](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.6/docs/preview/feature-audit.md) · [搜索与性能验证](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.6/docs/backend-verification.md#文件名搜索回归)。大卷测试使用合成记录，实际 NTFS 负载因设备和文件而异。ARM64 仅交叉构建和检查包内容。
