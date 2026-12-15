# DeziroMenu v0.2.0-beta.4

这是 v0.2.0 功能冻结后的公开测试版。上个公开预览版为 Alpha.11。Beta.1 的追加测试发现通道切换可能覆盖已被替换的配置，Beta.2、Beta.3 在 Windows 托管机上分别遇到收藏和目录扫描测试超时。前三个 Beta 仅保留标签和构建记录。

## 更新修复

- 切换更新通道时检查磁盘上的配置，保存成功才启用。配置版本过新、内容损坏或文件不可写时保留原通道并提示备份。没有更改配置、索引和插件数据格式。
- 切换通道会取消上一次检查。快速切回也会忽略旧结果。重新检查时清除上次的安装入口，下载中迟到的「跳过」不会重置安装状态。
- GitHub 限流时显示本地可重试时间。到期前重复点击不会反复请求发布接口。稳定通道仍可通过发布页检查更新。修改了中、英和世界语提示。
- AC2-VER-01/02 增加限流、取消、通道切换、配置保护和跨标签证明检查。使用已核对构建证明的 v0.1.10 安装包模拟从同系列候选版升到正式版，核对两个通道的版本选择和验签。

## 功能与验证

- Beta.4 沿用 Beta.2 的程序逻辑。收藏测试会等待保存完成、从磁盘重新读取并核对目标。另测了保存失败后的重试。Linux 实包升级检查加入置顶链接、普通与私密片段、插件和只读授权。
- 增加普通扫描回退和索引写入验证。可在隔离环境复测 X11 启动台两档性能设置下的空闲内存和磁盘读写。
- 输入 `>` 查找命令，Ctrl+K 打开操作，Alt+P 预览文件。支持紧凑搜索、在目录内查找、多选复制和拖放。收藏可保存搜索、管理快捷链接、文本片段和书签。
- [Lua 和插件](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.4/docs/plugin-sdk/README.md)按需运行，权限可撤销。启用四个插件后重开菜单，测试确认枚举和筛选期间启动零个工作进程，执行一项仅启动一个。独立选择器只返回本次选择。[MCP](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.4/docs/mcp.md)默认只公开版本与能力。
- [53 项验收记录](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.4/docs/preview/verification.md)列出 Windows 和 Linux 的实现、测试与限制。验证使用实际普通权限 SeekFS、Linux DZN2、独立脚本与预览进程。桌面流程覆盖导入后不执行、主动取消及再次执行、权限收窄和索引断开。
- [升级验证](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.4/tests/release/README.md)覆盖 v0.1.10 和 Alpha.11。Windows 使用临时托管测试机，Linux 在独立容器中安装、升级、启动并卸载 DEB，另检查 RPM 及从标签源码构建的 Arch 包。

## 安装与限制

稳定版用户首次加入预览须[核对证明并手动安装](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-beta.4/packaging/README.md)。安装前请备份，恢复备份前先退出应用。已有预览用户可在设置中选择预览通道，关闭不会自动降级。每个版本的安装包、摘要和 GitHub Actions 构建证明配套使用。Windows 没有添加自签名或 Authenticode 发布者签名。

打开或保存对话框可复制路径或打开目录。Wayland 片段插入退回到复制。Linux 的 X11 和 Wayland 在 Ubuntu 24.04 容器中验证，拖放使用 X11 合作窗口。未在真实 Linux 桌面、第三方文件管理器、实体多屏或 ARM64 真机上验证，未做大规模 NTFS 测试。下一阶段仅修复影响候选发布的问题。
