# DeziroMenu v0.2.0-alpha.7

这次预览包含 E5 和 E6 的改动。可从上一公开版 alpha.5 升级。alpha.6 的安装后测试向错误的窗口发送了按键，流程在签名前停止，没有发布安装包。现已修正测试接收窗口，保留原来的退出码、原文和序号断言。

## 试用方式

- 「收藏 → 导入书签」读取本地 HTML，分页核对标题和来源，默认跳过重复网址。现有链接可选择只更新名称。没有浏览器监控，取消时不保存。详见[快捷链接](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-alpha.7/docs/quicklinks.md)。
- 搜索未索引的目录时可点「浏览当前层」，显式读取至多 50 项。对单个文件或目录按 Ctrl+K 可选择「跳转到目录」。本版提供复制目录路径和打开目录两种手动方式，无法可靠保留第三方对话框状态时不会操作对话框。
- 新增 [Git 版本示例](https://github.com/qiyuanhuakai/deziromenu/tree/v0.2.0-alpha.7/docs/plugin-sdk/examples/git-version)。仅在安装、启用并选择 Git 程序授权后，运行 `gitver` 才会执行固定的 `git --version`。程序变更后需要重新授权。
- 「设置 → 历史与数据」新增任务诊断入口。手动刷新可查看工作进程、MCP 活动、超时、取消与预算。仅记录数字和错误类别。
- `deziromenuctl select --json` 接受 UTF-8 行，返回所选原文和从零开始的行号。Esc 取消。`deziromenuctl mcp` 使用本地标准输入输出。默认只提供版本和能力，其他数据按目录和用途单独授权。见 [MCP](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-alpha.7/docs/mcp.md) 和[选择器](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-alpha.7/docs/selector.md)。

## 索引与后台

Windows 的私有 NTFS 进程在窗口隐藏后暂停日志回放。若一次性查询没有窗口隐藏通知，最后一次查询或显式唤醒后 15 秒也会暂停后续批次。已开始的首次建库及启动追赶仍会完成。下一次查询恢复回放，刚发生的变更可能稍后才可见。缓存清理和卸载仍由性能设置控制。

批量删除和文件编号复用时，SeekFS 在单次日志批处理中复用父子关系，完成后丢弃临时表。隔离测试中，删除 128 个文件夹、每个 24 项，单次用时约 22 毫秒降至 1.5 毫秒，累计分配约 19.4 MB 降至 2.0 MB。另用 6,144 条混合记录逐条对照原算法。测试使用小型合成数据，未测真实整盘特权负载。Linux 修正了 DZN2 设备号及时间精度校验，保留旧索引读取方式。

## 验证与兼容

覆盖 AC2-WEB-01、DLG-01、EXT-01、DIR-02、RES-01、API-01/02、MCP-01 至 04 和 SEL-01/02。Windows 和 Ubuntu 24.04 容器均通过 go vet、竞态检测、i18n 与集成回归。Windows 原生选择器已在隔离桌面验证重名、空行、取消。使用本机 Git 2.53 和 Ubuntu 24.04 容器的 Git 2.43 完成一次性授权和进程退出测试。Ubuntu 容器以非 root 用户运行 X11 和 Weston，涵盖第二用户隔离、选择器、目录浏览、书签与文件传输。真实 ARM64 设备、各桌面的托盘、输入法与第三方文件管理器仍需单独验证。

保留原有设置、索引、历史和应用布局。升级前请备份用户目录。关闭预览通道不会自动降级。安装包使用 GitHub Actions 构建证明与 SHA-256 清单，Windows 未添加自签名或 Authenticode。稳定版用户首次加入预览须手动安装。下一步将核对验收矩阵和各平台升级路径。
