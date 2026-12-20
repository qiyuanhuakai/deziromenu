# v0.2.0 功能核对表

按开发文档 r1 第 19 节的七批任务核对。表格对应 [v0.2.0 正式版](../releases/v0.2.0.md)。搜索框旁可打开[语法补全](../commands.md#搜索语法和补全)，在「收藏」新建[代码片段](../snippets.md#代码片段)，启用[科学计算器](../plugin-sdk/README.md#离线科学计算器)后输入 `calc` 并按 Enter 可打开计算键盘。原有 AC2 用例、版本和平台的运行记录见[验收记录](verification.md)。

## 如何只搜一个目录

在搜索框旁点「指定目录」，选择目录后输入文件名。可先输入关键词再选目录。在正文页选择目录仍然查正文。路径旁的 × 用于解除范围。对文件或目录按 Ctrl+K，也能从结果开始一次目录搜索。命令行示例见[指定位置](../file-integrations.md#搜索指定位置)。

指定位置会缩小已有的索引范围。未索引时可以主动浏览当前层的前 50 项，或确认添加索引。浏览当前层不递归、不应用查询条件。Windows 安装程序的资源管理器入口和 Linux 文件管理器的安装步骤见同一指南。

文件名查找会优先显示同名结果，再考虑去掉最后一个扩展名后的匹配、前缀和中段命中。也可以按名称、修改时间或大小升降序。具体限制见[文件名搜索回归](../backend-verification.md#文件名搜索回归)。

## 逐项核对

| 计划 | 已有入口 | 还需留意 | 验证依据 |
| --- | --- | --- | --- |
| alpha.1 | [命令与动作](../commands.md)、紧凑搜索、候选版构建和证明。Ctrl+Alt+Space 单独唤出悬浮搜索 | 可在「启动与快捷键」改键或关闭。Wayland 下可将 `deziromenu --floating-search --toggle` 绑定为桌面快捷键 | `TestCommandScopeAndNavigation`、`TestFloatingSearchSession`、[X11 测试](../../tests/docker/floating.sh)、[发布流程](../../.github/workflows/ci.yml) |
| alpha.2 | [多选、复制文件、拖放、指定位置、空格预览](../file-integrations.md)、收藏、保存搜索 | 拖放受目标程序支持限制。长文档连续滚动，预览保留 256 KiB 文本上限。PDF 和 Office 显示提取文字。Typst 仅支持静态排版子集 | `TestDirectoryDispatch`、`TestSavedSearchScopeAndOptions`、`TestVirtualPreviewScrollResizeAndModeSwitch`、[跨平台界面流程](../../tests/desktop/workflow/main.go) |
| alpha.3 | 收藏里的[快捷链接](../quicklinks.md)、[文本片段](../snippets.md)和受限模板。示例关键词为 `wiki`、`hi`、`diag` | 允许删除示例。片段粘贴需启用且目标可验证，Wayland 或失焦时可手动粘贴 | `TestDefaultExamplesAreInteractiveAndRemovable`、`TestTemplateInteractionsAndPrivacy` |
| alpha.4 | [MoeLua 脚本和宿主 API](../plugin-sdk/lua.md)、独立执行进程、权限授予与撤销 | 需显式启用。脚本在普通权限下运行，授权按来源及用途区分 | `TestRealLuaWorker`、`TestBrokerFences`、`TestNativeScriptLifecycle` |
| alpha.5 | 「设置 → 脚本与插件」提供安装、更新、回退、启停与卸载。[SDK](../plugin-sdk/README.md) 包括列表、详情、表单、结果动作、动态查询、预览和[筛选项](../plugin-sdk/manifest.md#搜索筛选栏) | 内置目录提供全预览和离线科学计算器。计算器需先安装并启用。旧教学包仍可从 SDK 手动安装。筛选项由宿主解析，没有逐条读取结果的回调 | `TestFilterOnlyPluginLifecycle`、`TestLiveFilterBarAndInlineCalculator`、`TestPluginExamplesAndExplicitTargets` |
| alpha.6 | `deziromenuctl`、[MCP 标准流服务](../mcp.md)和[通用选择器](../selector.md) | MCP 搜索需授权。选择器需要图形环境，Wayland 窗口定位由合成器决定 | `TestStdioIndexProjection`、`TestMenuToolsWithoutGUI`、`TestFrameAndOriginalIndices` |
| alpha.7 | 手动导入书签 HTML 并确认合并、[跳转到目录](../file-integrations.md#在打开或保存时定位文件夹)、[外部程序示例](../plugin-sdk/README.md#外部命令示例) | 两端只能复制目录路径或打开文件管理器。尚不能直接切换其他应用的打开或保存对话框。外部示例只查询授权 Git 的版本 | `TestBookmarksRequireLivePreview`、`TestJumpFallbackFileAndDirectory`、`TestGitVersionExplicitGrant` |

## 2026-12-16 本地复测

- Windows x64 使用独立桌面和临时配置，分别从启动台与后台唤出悬浮框。确认组合键注册后，向测试窗口投递 `WM_HOTKEY`。检查焦点、输入展开时的位置、再次隐藏、跨进程切换及恢复常规搜索。独立桌面没有 Explorer，未模拟物理按键。
- Linux X11 使用 Xvfb 和 Openbox，重复十轮前台启动和十轮后台启动。用 `xdotool` 发送组合键、输入和点击其他窗口，检查任务栏恢复和短暂失焦。后台启动时焦点应留在原窗口，示例应等到第一次唤出时才写入。见[桌面回归脚本](../../tests/docker/floating.sh)。
- [文档预览测试](../../internal/ui/mygo/preview_test.go)用约 18,000 行 Markdown 检查首屏渲染量、滚动到末尾、缩放窗口、切换源码后恢复位置和跨行块复制。预览窗口只渲染可见区及其附近的内容。超出文本上限的部分不载入，另有截断提示。

## 实机验证与升级检查

- 用安装版在真实 Windows 桌面检查快捷键冲突、任务栏跨屏、Explorer 拖放，以及大卷 NTFS 特权索引下的首屏与连续加载。临时目录的普通 SeekFS 测试无法覆盖真实卷日志追赶。
- 在实际 Linux 桌面检查托盘、系统输入法、外部应用拖放和 Wayland 的桌面快捷键。无显示器的 GTK 测试不能覆盖所有桌面策略。
- 从 RC.5 升级时按[升级验证步骤](../../tests/release/README.md)核对安装包与构建证明，检查原有收藏、旧插件和授权。删除示例、隐藏筛选项后重新打开，确认个人选择仍然保留。

持续同步浏览器数据、插件商店、其他语言运行时和特定外部应用专用适配不在 r1 交付范围内。
