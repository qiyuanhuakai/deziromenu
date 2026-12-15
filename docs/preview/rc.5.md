# DeziroMenu v0.2.0-rc.5

这是第五个候选版。稳定通道仍为 v0.1.10。包含 [RC.4](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.2.0-rc.4) 的 NTFS 恢复、空格预览、方向键导航、收藏和主题改进。可以直接从更早的预览版升级。

## 启动台与搜索窗口

修复首次打开窗口或低内存模式下重建窗口时，恰好遇到多次状态更新可能卡住的问题。连续更新只保留一条待处理通知，界面收到通知时读取最新状态。窗口和应用同时退出时，订阅只关闭一次。

## Windows 搜索待机

- 文件和正文搜索进程各自确认待机。若其中一个未响应，只重试该进程，逐步延长间隔。另一个不再每 30 秒重复清理。
- 平衡模式保留搜索进程。清理后，已待机的进程在内存有压力时回收，减少静置约两分钟后工作集回涨。搜索和索引任务会恢复原来的内存设置。
- 命令行或 MCP 临时唤醒已待机的引擎时，最后一次查询结束约 15 秒后会按原策略重新待机。从界面开始搜索会取消这次自动待机。
- 在「设置 → 性能 → 高级」关闭「清理后端搜索引擎内存」后，隐藏面板只暂停后台同步。低性能模式仍会卸载空闲工作进程，保留已授权的特权会话。卸载前会重新确认进程身份。

## 便携版与安装版

两者分别管理 NTFS 授权、卷选择和特权索引。使用旧版便携实例时，请先退出再升级。便携版首次在某个数据目录启用 NTFS 时，可能需要重新确认授权并建立独立索引。安装版沿用原来的索引目录。现有用户无需为这次升级手动重建索引。

## 安装与验证

- **已使用 RC.4 或更早预览版**　在「设置 → 软件更新」启用「接收预览版」，点击「检查更新」。若 GitHub 暂时限制请求，可在提示的时间后重试，或手动下载。关闭预览通道不会自动降级。
- **首次试用**　退出应用并备份数据，按系统和架构选择安装包。常见 Intel 或 AMD 电脑可用 [Windows x64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.5/deziromenu-0.2.0-rc.5-windows-amd64-setup.exe)。Linux 提供 DEB、RPM 和 Arch 构建配方。
- **核对来源**　手动下载请同时获取 `SHA256SUMS.txt` 和 `deziromenu-0.2.0-rc.5.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.5/packaging/README.md)核对 GitHub Actions 签署的构建证明、标签和文件摘要。Windows 安装包未加 Authenticode 发布者签名或自签名，系统可能显示「未知发布者」。
- [验收记录](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.5/docs/preview/verification.md)列出了测试范围。待机故障使用临时文件和模拟的第二个进程复现。实际内存随索引、系统和设置而变。ARM64 仅交叉构建并核对包内容。
