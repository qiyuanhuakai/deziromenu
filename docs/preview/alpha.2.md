# DeziroMenu v0.2.0-alpha.2

这是 0.2 系列首次公开预览。稳定通道继续提供 v0.1.10。请先备份用户数据，预览版通过本页附件和 GitHub Actions 构建证明分发，Windows 安装包没有附加自签名。alpha.1 仅用于构建验证，已修复其中“添加文件夹”弹窗未显示的问题。

### 可以体验的功能

- 搜索框输入 `>` 查看命令。Ctrl+K 打开操作菜单，Alt+P 预览文件，均可改绑。紧凑搜索在外观设置中开启。
- 用 Ctrl、Shift 或触屏多选已加载的文件。支持复制文件、复制路径及原生拖放，批量打开需要确认。
- 通过 `deziromenu --search --in "目录"` 或结果操作限定位置。未纳入索引的目录不会自动添加。Windows 安装时可选资源管理器右键入口。Linux 的 Nautilus、Dolphin 集成按需单独安装。
- 从操作菜单收藏文件、文件夹和命令，点“收藏”保存当前搜索。支持固定到启动台、重新定位失效文件和重新计算相对日期。旧应用顺序、索引和历史保持原状。新数据在用户状态目录延迟创建。
- [文件操作与预览说明](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-alpha.2/docs/file-integrations.md)和[命令使用说明](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-alpha.2/docs/commands.md)。

### 核验与边界

AC2-FILE-01–03、DIR-01–02、FAV-01 和 PRV-01–03 涉及 AppCore、MyGo、平台端口、query、library、worker 和 preview。Windows amd64 和 Ubuntu 24.04 Docker（GTK 4.14.5）执行了竞态测试。复测同名替换、范围和日期恢复、连续切换九个预览目标、关闭回收、异常文档与损坏数据保护。PDF、Office 和 HTML 只提取文字。文件夹仅在主动请求后读取最多 50 个子项。预览使用普通权限的短期进程。

Linux 容器使用 Xvfb 和 Weston 软件渲染，X11 独立接收程序验证文件列表粘贴和拖放，带输入设备的嵌套 Weston 验证剪贴板。未穷尽真实文件管理器、Wayland 拖放、系统输入法或 ARM64 真机。Windows CI 检查安装升级和进程间剪贴板。未进行大规模性能测试。

Quicklinks、文本片段、用户脚本与插件安装、完整 MCP、独立选择器、书签导入和对话框联动将在后续预览中交付。当前无新增常驻服务和默认授权。
