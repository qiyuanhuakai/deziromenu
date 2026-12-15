# DeziroMenu v0.2.0-rc.4

这是第四个候选版，供升级和试用。稳定通道仍为 v0.1.10。

## 试试键盘预览

1. 在启动台、搜索或收藏中用方向键选中项目，按空格预览。预览时用方向键切换，按空格或 Esc 关闭。启动台按实际网格移动，支持跨页、大小文件夹和文件夹内的应用。
2. 输入多个关键词时可照常打空格、左右移动光标和用输入法选词。按 ↑ 或 ↓ 开始浏览结果。搜索页仍可按 Alt+P 预览。
3. 收藏左侧按分类筛选，右侧沿用搜索框和结果行。按 Ctrl+L 聚焦筛选框，点击名称使用。设置子页、编辑器和文件夹采用所选 DeziroUI 主题。连续拖动设置滑杆时，应用会即时更新数值，停下后再保存。
4. 全预览可显示应用信息、目录、文本、代码、文档提取文字、图片缩略图和 ZIP 条目。仅预览时不会执行命令、打开链接、展开模板或读取剪贴板。私密收藏不显示内容。详见[支持格式和限制](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.4/docs/file-integrations.md#传输和预览)。

空格预览随应用提供。「命令 → 内置插件」里的「文本预览」已升级为「全预览」2.0。若已安装旧版，可审查并确认同一插件的更新，再重新启用。新版在 Ctrl+K 菜单里调用同一个预览窗口，无需授予插件目录读取权限。

## Windows 索引和静置

- NTFS 变更日志缺少旧记录时，应用会显示恢复进度。若上次索引可用，恢复期间仍能搜索它，最近变更可能暂时查不到。通常无需手动重建。磁盘写入失败、索引被其他程序占用等问题仍会提示。
- 修复 SeekFS 检索文件名时与日志同步、索引写入同时读写状态的问题。隐藏窗口时释放文本输入焦点，避免光标继续唤醒窗口。沿用 RC.3 的内存策略和现有搜索进程设置。

## 安装与验证

- **已使用 RC.3 或更早预览版**　在「设置 → 软件更新」启用「接收预览版」，点击「检查更新」。若 GitHub 暂时限制请求，可在提示的时间后重试，或手动下载。关闭预览通道不会自动降级。
- **首次试用**　退出应用并备份数据，按系统和架构选择安装包。常见 Intel 或 AMD 电脑可用 [Windows x64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.4/deziromenu-0.2.0-rc.4-windows-amd64-setup.exe)。Linux 提供 DEB、RPM 和 Arch 构建配方。
- **核对来源**　手动下载请同时获取 `SHA256SUMS.txt` 和 `deziromenu-0.2.0-rc.4.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.4/packaging/README.md)核对 GitHub Actions 签署的构建证明、标签和文件摘要。Windows 安装包未加 Authenticode 发布者签名或自签名，系统可能显示「未知发布者」。
- [验收记录](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.4/docs/preview/verification.md)列出了测试范围。日志缺口和替换失败通过测试卷复现。未对用户的系统盘强制制造缺口。ARM64 仅交叉构建并核对包内容。
