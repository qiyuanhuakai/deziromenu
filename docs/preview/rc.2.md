# DeziroMenu v0.2.0-rc.2

这是 v0.2.0 的第二个候选版，稳定通道仍为 v0.1.10。本次主要调整启动台布局、收藏、命令和设置。

## 建议先试这几处

- **启动台**　每一页按工具栏与翻页器之间的实际高度排列图标。试着调大图标、改变窗口高度或固定一个快捷入口。满页的剩余空间会分到各行，末页仍从左上角接着排。打开只有两项的文件夹时，图标会居中，背景也更容易与内容区分。
- **收藏**　顶栏可以直接打开收藏。点文件、目录或命令旁的星标，设置名称并保存后会回到原来的结果。用「保存搜索」保留搜索范围和筛选条件。收藏页可以按类型、名称和关键词筛选。点图钉后，前四个已启用的固定项会出现在启动台顶部，点「快捷入口」可查看全部固定项。
- **命令**　在顶栏打开「命令」，直接输入名称或关键词。点「搜索」或按 Esc 可返回之前的查询。仍可在综合搜索框输入 `>` 调用命令。执行「紧凑搜索」会立即收起窗口，输入文字、按 ↓ 或点击右侧箭头即可展开。执行「完整搜索面板」可恢复原布局。
- **设置**　「历史与数据」里的操作按钮统一了高度和对齐方式。MCP 授权、收藏编辑、脚本和插件等窗口会跟随材质、明暗和字号。授权说明不再以重复的浮层遮住标题。

## 从示例开始

1. 到「收藏 → 创建指南」，选择[快捷链接](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.2/docs/quicklinks.md)或[文本片段](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.2/docs/snippets.md)。新建并点「填入示例」，保存后在命令页试试 `wiki Go` 或 `hi Ada`，展开预览再决定是否打开或复制。
2. 到「命令 → 创建指南」试运行 [Lua 示例](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.2/docs/plugin-sdk/lua.md)，或在选定目录下创建含 `plugin.toml` 和 `main.lua` 的[插件项目](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.2/docs/plugin-sdk/README.md)。新项目不要求额外权限。
3. 「命令 → 内置插件」提供清理文本、问候语、项目目录、文本预览和 Git 版本。可离线查看和逐个安装。每个插件安装后都需手动启用，访问目录、剪贴板或外部程序等能力须另行授权。

## 安装与验证

- **已用 RC.1 或其他预览版**　在「设置 → 软件更新」打开「接收预览版」，再点「检查更新」。关闭这个开关不会自动降级。
- **正在使用 v0.1.10**　首次试用请先退出并备份数据，再从本页下载对应架构的发行包。普通 Intel 或 AMD 的 Windows 电脑可选 [Windows x64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.2/deziromenu-0.2.0-rc.2-windows-amd64-setup.exe)。Linux 提供 DEB、RPM 和 Arch 构建配方。
- **手动安装**　请一并下载 `SHA256SUMS.txt` 和 `deziromenu-0.2.0-rc.2.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.2/packaging/README.md)核对 GitHub Actions 的签名构建证明、完整标签和文件摘要。Windows 安装包没有 Authenticode 发布者签名或自签名，系统可能显示「未知发布者」。

[验收记录](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.2/docs/preview/verification.md)与[升级测试](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.2/tests/release/README.md)覆盖 Windows amd64 和 Ubuntu 24.04 amd64 容器。Linux 图形验证使用 Xvfb 和嵌套 Weston，Wayland 插入片段时使用复制。ARM64 仅交叉构建和检查包内容。本轮未覆盖实体多屏、所有输入法或整盘 NTFS 长时间负载。

如遇显示问题，请附上系统缩放比例、应用字号、界面密度和图标大小。分享截图或诊断材料前请遮盖个人路径、链接和片段正文。
