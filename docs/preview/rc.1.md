# DeziroMenu v0.2.0-rc.1

这是 v0.2.0 的首个候选版。本版沿用 Beta.4 的功能、权限和数据格式，增加 Windows 和 Wayland 的跨进程拖放验证。稳定通道继续提供 v0.1.10。

## 安装和更新

- **正在使用 v0.1.10**　先备份设置、收藏和历史。首次加入预览请在本页下载对应架构的安装包、`SHA256SUMS.txt` 和 `deziromenu-0.2.0-rc.1.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/packaging/README.md)核对来源和摘要，再安装。Windows 11 的常见 Intel 和 AMD 电脑使用 `windows-amd64-setup.exe` 结尾的文件。
- **已安装预览版**　在「软件更新」中启用预览通道，点击「检查更新」。关闭预览通道不会自动降级。恢复备份前请退出应用。若 GitHub 暂时限流，按界面显示的本地时间重试。
- 发布文件使用 GitHub Actions 签署的构建证明。Windows 安装包未添加 Authenticode 或自签名，系统可能显示未知发布者。应用内更新会在停止服务前核对官方工作流、完整标签、架构、文件名和 SHA-256。
- Linux 提供 amd64 和 arm64 的 DEB、RPM，以及 Arch 构建配方。发行包中的版本写法与标签略有差异，升级顺序已用各自的包管理工具核对。

## 从 v0.1.10 升级后可以试试

- 在「外观与语言」启用紧凑搜索。输入 `>` 查找[命令](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/commands.md)，Ctrl+K 查看当前结果的操作，Tab 在搜索和启动台间切换。
- [在目录内搜索](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/file-integrations.md)，多选复制文件或拖出，按 Alt+P 预览文本、图片和文档。PDF 与 Office 预览显示提取的文字。未索引的目录可临时浏览当前层。
- 在「收藏」保存搜索、创建[快捷链接](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/quicklinks.md)和[文本片段](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/snippets.md)。浏览器书签从手动选择的 HTML 导入，确认后保存。
- [Lua 命令和插件](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/plugin-sdk/README.md)按需启动工作进程，启用与授权分开。外部程序可调用命令行、[独立选择器](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/selector.md)与[本地 MCP](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/mcp.md)。默认只开放版本和能力，查询目录、读取正文与调用命令分别授权。
- Windows 需要 NTFS 加速时先在应用内确认，再请求 UAC。面板隐藏后专用 SeekFS 会暂停后台处理，缓存回收与进程卸载由性能设置控制。Linux 使用 DZN2。X11 支持双击修饰键和面板按钮位置设置。

## 发布检查与平台限制

[53 项验收记录](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/docs/preview/verification.md)列出实现、可复测步骤和边界。[分发测试](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.1/tests/release/README.md)覆盖 v0.1.10 和上个公开预览 Beta.4 到本版的升级，核对用户数据、索引、安装内容和卸载。Windows amd64 在临时测试机实装，Linux amd64 在 Ubuntu 24.04 容器实装 DEB，另检查 RPM 和构建 Arch 包。

- Windows 与 Linux 的文件对话框提供复制目录路径和打开目录，需手动切换位置。Wayland 插入片段时使用复制。快捷键和任务栏定位取决于桌面支持。
- Windows、X11 和嵌套 Weston 都由独立进程接收两个文件，并验证取消拖放后源文件和选择仍在。Linux 图形验证使用 Xvfb 和 Weston。未覆盖第三方文件管理器、实体 Linux 桌面、各输入法和实体多屏。ARM64 仅交叉构建和包检查，未在真机运行。未做整盘 NTFS 负载或长期压力测试。

如遇问题，请附上版本、操作系统、性能档位和复现步骤。请先删去诊断材料中的个人路径、片段正文、令牌和私密链接。
