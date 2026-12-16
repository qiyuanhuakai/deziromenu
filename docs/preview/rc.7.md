# DeziroMenu v0.2.0-rc.7

第七个候选版。稳定通道仍为 v0.1.10。[Windows x64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.7/deziromenu-0.2.0-rc.7-windows-amd64-setup.exe) · [Windows ARM64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.7/deziromenu-0.2.0-rc.7-windows-arm64-setup.exe)

## Windows 后台开销

任务栏最小化也会进入待机。主进程减少隐藏后的界面刷新、键盘和任务栏处理。搜索服务接手清理倒计时，面板提前打开会取消尚未到期的清理。若服务异常断开，隐藏时暂停重试，重新打开时再连接。主进程、索引服务和特权控制进程在空闲时按内存压力回收，减少定时扫描造成的缺页。

在同一台 Windows x64 机器上，用普通目录和高级档 5 秒清理设置对比 RC.6 与本次开发构建。隐藏 6 分钟内，`deziromenud.exe` 新增缺页从 2,147 次降到 530 次，`deziromenu.exe` 从 3,643 次降到 3,144 次。缺页包括软缺页，实际占用随设备与任务变化。[测试条件和复测步骤](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.7/docs/preview/verification.md#rc7-候选版)

## 搜索与启动台

- **Ctrl+Alt+空格** 唤出悬浮搜索，按 Tab 切到启动台时窗口仍留在原处。「命令」和「收藏」保留 Tab 焦点导航。修复浅色主题下常用快捷项的底色。
- 点搜索框的 × 清空输入。点「搜索语法」查看条件，输入 `ext:p` 后点选建议或按 **Ctrl+→** 补全。详见[搜索语法](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.7/docs/commands.md#搜索语法和补全)。
- 改进 WSL 应用识别。右键应用可在「应用来源」选择 Windows、WSL 或自动识别。修复手动添加的 Windows 控制台程序缺少交互输入输出的问题。

## 计算器和代码片段

- 在「设置 → 脚本与插件」安装并启用内置科学计算器。在综合搜索输入 `calc` 并按 Enter 使用科学计算键盘。连续输入时焦点留在算式内。
- 在「收藏 → 新建片段」点击「代码示例」体验编号输入、下拉选项和重复引用。支持变量、转换、预览和另存副本。[片段指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.7/docs/snippets.md)

## 升级和验证

- 从 RC.7 起，每次手动「检查更新」都会重新联网。预览通道访问 GitHub 接口受限时会尝试官方发布订阅。旧版若因限流无法更新，请使用本页顶部的安装包。
- 正在使用 RC.6 或更早预览版时，在「设置 → 软件更新」确认已启用「接收预览版」，再检查更新。稳定版用户首次试用请备份数据并手动下载安装。Linux 提供 DEB、RPM 和 Arch 构建配方。
- 手动下载请一并获取 `SHA256SUMS.txt` 和 `deziromenu-0.2.0-rc.7.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.7/packaging/README.md)核对 GitHub Actions 签署的构建证明、标签和文件摘要。Windows 安装包没有 Authenticode 发布者签名或自签名，系统可能显示「未知发布者」。
- ARM64 仅交叉构建和检查包内容，未实机运行。
