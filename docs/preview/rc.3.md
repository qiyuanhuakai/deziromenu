# DeziroMenu v0.2.0-rc.3

这是供测试的第三个候选版。它包含 [RC.2 的启动台布局、收藏、命令和设置改进](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.2.0-rc.2)，主要修复 Windows 隐藏主窗口几分钟后内存突然回升的问题。稳定通道仍为 v0.1.10。

## 静置时有什么变化

旧版隐藏后已释放的页面，可能在约两分钟后被 Go 定时内存回收重新读入工作集。即使关闭搜索服务也能复现。RC.3 在隐藏后清理一次，之后根据实际内存用量回收，重新唤出窗口时恢复原策略。没有新增定时裁剪，也没有为此重启搜索进程。

- 平衡和低性能档自动使用这项处理。高级档沿用「隐藏后主动裁剪工作集」开关，关闭时保持原有回收行为。搜索引擎的清理延迟和工作进程设置独立生效。
- 如要复测，打开启动台后隐藏，等待至少 6 分钟。在任务管理器「详细信息」中查看同一个 `deziromenu.exe` 的私有工作集，记录变化后用快捷键唤起，输入关键词，检查能否继续搜索。Windows 仍可能载入系统库，使用中的内存也会随操作变化。
- [验收记录](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.3/docs/preview/verification.md)和[只读采样步骤](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.3/tests/release/README.md#windows-启动台静置复测)说明了测试条件。对照测试使用独立的 Windows amd64 桌面和临时目录，未覆盖整盘 NTFS 长时间负载或实体多屏。Linux 的内存策略没有变化。ARM64 仅交叉构建并核对包内容。

## 安装与验证

- **已使用 RC.1、RC.2 或更早预览版**　在「设置 → 软件更新」打开「接收预览版」，再点「检查更新」。可直接升级。关闭此选项不会自动降级。
- **首次试用**　退出应用并备份数据，按系统与架构选择安装包。常见 Intel 或 AMD 电脑可用 [Windows x64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.3/deziromenu-0.2.0-rc.3-windows-amd64-setup.exe)。Linux 提供 DEB、RPM 和 Arch 构建配方。
- **核对来源**　手动下载时请一并获取 `SHA256SUMS.txt` 和 `deziromenu-0.2.0-rc.3.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.3/packaging/README.md)核对 GitHub Actions 签署的构建证明、标签和文件摘要。Windows 安装包没有 Authenticode 发布者签名或自签名，系统可能显示「未知发布者」。
