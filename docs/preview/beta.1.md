# DeziroMenu v0.2.0-beta.1

这是 v0.2.0 首个功能冻结版。它延续 Alpha.11 的使用方式、数据格式和默认权限。后续集中检查升级、兼容性、资源回收和已有交互。[53 项验收记录](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.1/docs/preview/verification.md)列出实现、测试与平台限制。

## 试用建议

- 输入 `>` 查看命令，Ctrl+K 查看当前结果的操作，Alt+P 预览文件。可以在「外观与语言」启用紧凑搜索。多选文件后可复制系统文件引用，拖放仅请求复制。
- 在「收藏」新建快捷链接、文本片段和保存搜索。浏览器书签通过手动选择 HTML 导入，确认前不保存。未纳入索引的目录可临时查看当前层。
- [脚本与插件](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.1/docs/plugin-sdk/README.md)使用独立工作进程。启用插件后仍需单独授权。`deziromenuctl select` 只返回本次选择，[MCP](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.1/docs/mcp.md)通过本地标准流工作，默认只公开版本和能力。
- Windows 首次需要 NTFS 加速时先在应用内确认，再请求 UAC。日常退出是否保留特权服务仍由设置控制。Linux 使用本地 DZN2 索引。

## 本轮核对

- **AC2-CMD-02、PLG-06、RES-01** 在四个插件全部启用后重新打开菜单。枚举和筛选期间启动次数为零，执行单项命令只启动一个工作进程，结束后退出。
- **AC2-MCP-02 至 04** 在 Windows 普通模式 SeekFS 与 Linux DZN2 中使用实际索引检查目录隔离、服务中途退出、禁止自动重启、权限收窄和旧会话失效。
- **AC2-LUA-01/02** 桌面测试从临时文件导入 Lua，不自动执行。取消测试后再运行导入的源代码，核对实际显示的中文结果。Windows 高权限进程拒绝脚本，成功路径在普通权限桌面运行。
- **AC2-REL、VER、LNX** Windows 和 Ubuntu 24.04 容器运行 Go 竞态检测、i18n 和历史回归。Xvfb 与 Weston 分开启动并记录交互。分发检查使用实际安装包，覆盖 v0.1.10 和上个公开预览版到当前版本的升级、旧数据和卸载。复测说明见[安装验证](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.1/tests/release/README.md)。

## 安装与限制

v0.1.10 用户需要先[验证来源并手动安装](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.1/packaging/README.md)。预览通道不会改变稳定版的更新目标，关闭后不会自动降级。建议先备份。每个版本的安装包、`SHA256SUMS.txt` 和 Sigstore 构建证明需配套使用。采用 GitHub Actions 构建证明，Windows 未添加自签名或 Authenticode 发布者签名。

- 文件对话框定位提供复制路径和打开目录。Wayland 插入片段时退回复制。未实测各桌面的托盘、输入法、系统授权及第三方文件管理器，跨应用拖放实测使用 X11 合作窗口。
- ARM64 仅交叉构建和包检查。Windows 使用短时隔离数据，未测真实 NTFS 整盘负载或多屏实体设备。Linux 实包安装与卸载在 Docker 内用 DEB 进行，RPM 和 Arch 另用分发工具核对。
