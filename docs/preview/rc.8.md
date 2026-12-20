# DeziroMenu v0.2.0-rc.8

第八个候选版。稳定通道仍为 v0.1.10。

[Windows x64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.8/deziromenu-0.2.0-rc.8-windows-amd64-setup.exe) · [Windows ARM64 安装包](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0-rc.8/deziromenu-0.2.0-rc.8-windows-arm64-setup.exe) · [Linux 安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.8/packaging/README.md#linux)

## 主题与设置

升级到 [DeziroUI Native v0.8.1](https://github.com/qiyuanhuakai/deziro-ui/releases/tag/v0.8.1)。打开「设置 → 外观与语言」，可以在平白和液态玻璃之间切换。两者都支持浅色、深色和跟随系统。

| 原材质 | 升级后 |
| --- | --- |
| 平白、云母、跟随系统 | 平白 |
| 液态玻璃、亚克力 | 液态玻璃 |

新安装默认使用平白。切换到液态玻璃时，窗口只使用配方的颜色，去掉了额外的蓝灰底色和 Windows 模糊层的着色。新配置采用配方默认的 65% 不透明度。升级或切换主题时会保留你的设置。调到 0% 会清除窗口底色并关闭系统模糊，控件仍保留各自的样式。

在支持模糊的 X11 桌面上，应用会请求合成器模糊窗口背后的内容。Wayland 保留窗口透明度。系统开启高对比度或减少透明效果时，使用相应的不透明配色。

设置、收藏的侧栏和设置页的分段按钮、滑块、开关等直接使用主题配方。修复了界面刷新时旧的不透明度可能写回设置的问题，同时调整字号和不透明度也能分别保存。NTFS 授权、打开文件和移除应用的确认框也跟随当前主题。

## 搜索与启动台

- 新增、改名或移除应用后，启动台会自动刷新。窗口隐藏时只记录变化，下次唤回时刷新。
- 在 Windows 上手动打开要求管理员权限的程序时，启动台会调用系统授权窗口。取消后不会反复弹窗。
- 搜索底栏根据宽度和字号显示快捷键和索引状态，悬停可查看详情。错误提示避开底栏和分页控件。
- 优化 Windows SeekFS 与 Linux 本地索引的查询、筛选和排序，减少临时内存分配。[测试范围与结果](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.8/docs/preview/verification.md#rc8-候选版)

## 许可与更新

本版 DeziroMenu 采用 [MITNC-1.0（MIT + NO CLAUDE）](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.8/LICENSE)。DeziroUI Native v0.8.1 选用 MITNC-1.0。平白和液态玻璃使用 v0.8.0 的原始 MIT 配方。SeekFS 保留 MIT 许可。[第三方声明](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.8/THIRD_PARTY_NOTICES.md)

预览版用户可在「设置 → 软件更新」确认已启用「接收预览版」后检查更新。稳定版用户首次试用请先备份数据。Linux 提供 DEB、RPM 和 Arch 构建配方。ARM64 已交叉构建，未在 ARM64 实机运行。

手动下载安装包时，请一并获取 `SHA256SUMS.txt` 与 `deziromenu-0.2.0-rc.8.sigstore.json`，按[安装指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-rc.8/packaging/README.md)核对 GitHub Actions 签署的构建证明和文件摘要。Windows 安装包未加 Authenticode 或自签名，系统可能显示「未知发布者」。
