# 文件和目录

### 搜索指定位置

```sh
deziromenu --search --in "/home/user/文档" --query "ext:pdf report"
deziromenu --search --in "file:///home/user/My%20Projects"
deziromenuctl search --scope files --in "." --query "readme"
```

在 PowerShell 也可运行 `deziromenu.exe --search --in 'D:\Work'`。相对路径以调用方的工作目录为准。位置与查询分别传递，查询中的范围条件只会进一步缩小位置。点位置条的关闭按钮解除限制。未覆盖、不可用或路径冲突时不会自动新建索引。添加位置需要用户确认名称索引或同时启用正文。Wayland 下不尝试读取其他应用窗口的位置。

Windows 安装时可选 Explorer - Search in this folder，在当前用户的文件夹和文件夹背景菜单中提供入口。Windows 11 上可能要打开“显示更多选项”。重新安装时取消选择或卸载即可移除。菜单直接启动程序，不运行命令解释器。

下面的 Linux 集成相互独立，均需要 `deziromenu` 在 PATH 中。在本仓库根目录执行所用文件管理器对应的命令，随后重新打开文件管理器。可删除对应目标文件卸载。

```sh
# Nautilus 的“脚本”菜单，选中一个本地目录
command -v nautilus >/dev/null && install -Dm755 packaging/linux/integrations/nautilus-search "${XDG_DATA_HOME:-$HOME/.local/share}/nautilus/scripts/DeziroMenu"
# Dolphin 的服务菜单
command -v dolphin >/dev/null && install -Dm755 packaging/linux/integrations/deziromenu-search.desktop "${XDG_DATA_HOME:-$HOME/.local/share}/kio/servicemenus/deziromenu-search.desktop"
```

### 传输和预览

文件、目录与正文结果支持 Ctrl 单选增减、Shift 连选和触屏多选。一次最多 200 项，范围仅含已加载的结果。Ctrl+K 或右键打开操作菜单。复制文件将系统文件引用交给剪贴板。复制路径写入文字。拖放只向目标请求复制。批量打开需要再次确认。传输前会再次检查路径和可用性，失败项会被跳过。Linux 上如果缺少剪贴板管理器，退出应用后剪贴板可能失效。

在搜索、启动台或收藏中用方向键选中项目，按空格打开全预览。预览中可用方向键切换，按空格或 Esc 关闭。正在输入查询时，先按 ↑ 或 ↓ 进入结果区，方便在关键词之间输入空格。搜索页保留 Alt+P 和操作菜单中的预览入口，Alt+P 可在设置中调整。

- 应用显示名称、图标和可用的位置。启动台文件夹显示成员。预览不会运行应用、命令或链接，也不会展开模板或读取剪贴板。私密收藏隐藏内容。
- 文本、Markdown、常用代码和无扩展名的 README 等读取前 1 MiB，最多显示 256 KiB，长文本分页。PDF、DOCX、XLSX、PPTX 和 HTML 最多读取 32 MiB，仅显示提取的文字。加密、扫描件或损坏的文件会给出提示。
- PNG、JPEG、GIF 首帧、WebP、BMP 和 TIFF 限 16 MiB、1600 万像素。可缩放和拖动最长边 384 像素的预览图。
- ZIP 限 16 MiB，最多展示 100 个条目名。只读取目录信息，不解压文件。直接对目录按空格可列出至多 50 个直接子项。用方向键切到目录时，点「查看直接子项」再加载列表。

文件预览工作进程按需启动，以普通权限运行。关闭面板、切换目标时会取消上一次读取。全预览随应用提供，无需安装插件或启用 NTFS 特权。

### 临时浏览未索引目录

当搜索位置未纳入索引或服务不可用时，点位置栏的「浏览当前层」。它按系统返回顺序检查前 50 个条目，只展示本层可读取的本地文件和目录，并单独提示是否超限。列表中的文件夹排在文件之前，搜索框中的关键词与筛选条件不参与这次浏览。符号链接、无法确认身份的项目和应用私有数据会跳过。关闭面板后即丢弃这次列表。只有明确选择添加搜索位置并确认后才会更改索引范围。

### 在打开或保存时定位文件夹

对单个文件、目录或正文结果按 Ctrl+K，选择「跳转到目录」。文件和正文会显示所属目录，文件夹会显示自身。确认路径后可点「复制目录路径」粘贴到原对话框的地址栏，也可点「打开目录」交给文件管理器。

目前 Windows 和 Linux 都提供这两种手动操作。无法可靠判断第三方对话框能否保留现有文件名、类型筛选和打开或保存模式，所以菜单明确说明限制，不发送按键、不改写输入框，也不会替用户确认操作。Wayland 下不尝试读取其他窗口。路径失效或者对象被替换时请重新搜索。
