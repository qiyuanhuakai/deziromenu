# DeziroMenu 插件 SDK v1

Windows 在安装目录的 `docs\plugin-sdk` 查看这些文件，Linux 在 `/usr/share/doc/deziromenu/docs/plugin-sdk`。内置目录提供 [8 个离线工具](tools.md)，可整理清单、批量处理文件名、转换路径、缩放图片和打开项目。独立的行整理、Markdown 链接、WSL 路径和颜色对比度工具仍提供 SDK 源码。安装应用不会自动安装、启用或执行插件。

## 在应用中创建插件

1. 以普通权限打开「设置 → 脚本与插件 → 创建指南 → 插件」。点击「创建插件项目」，选择父目录。应用在新子目录生成 `plugin.toml` 和 `main.lua`，保留父目录中已有文件。
2. 在 `plugin.toml` 设置唯一 ID、名称、命令标题和别名。在 `main.lua` 编辑 `run(args)`。清单的 `handler` 必须匹配函数名。模板只显示传入的文字，无需系统权限。
3. 选择「检查此项目」，或在「设置 → 脚本与插件 → 安装与管理 → 从目录安装」中选择这个子目录。检查后如有改动，请重新检查。确认来源和权限，安装，再单独启用。
4. 在命令页输入 `demo Hello` 后按 Enter，确认参数并运行。若改了别名，请把 `demo` 换成新别名。更新时保持 ID 不变，递增版本，重新安装和授权。

## 使用内置插件

进入「设置 → 脚本与插件 → 内置插件」。点击「查看并安装」核对来源、版本、摘要和权限。内置包来自当前应用的构建，安装后默认停用。已安装包的内容与内置版本一致时，可直接「管理」。相同 ID 对应不同内容时，需要先审查替换。已有本地目录或归档也可从「脚本与插件」安装。

### 离线科学计算器

在「设置 → 脚本与插件」安装并启用「离线科学计算器」，然后在综合搜索输入 `calc 12 km to mi`。停顿片刻可直接看到结果，按 Enter 查看详情。计算不访问网络和剪贴板。只有主动选择复制结果才需要授权写入剪贴板。

输入 `calc` 并按 Enter 打开交互面板。可直接输入算式，或点击按键组合函数。试着依次点 `sin`、`rad`、`3`、`0`，结果为 `0.5`。函数键会自动补上括号，也可以先选中一段表达式再点函数键。按 Enter 或点 `=` 使用计算结果继续运算。点 `AC` 清空。下方的换算示例可以直接改数值。新版本的键盘由 [SDK v1 清单](manifest.md#查询键盘)声明，可在自己的查询工具里使用。

还可以试试 `calc 240 × 15%`、`calc sqrt(81) + 2^3`、`calc (2+3) GiB -> MiB` 和 `calc 1英里转米`。三角函数默认使用弧度，可用 `rad(30)` 换算。表达式由插件自行解析，输入不会作为 Lua 代码执行。只有与随应用提供的计算器内容摘要一致、已启用且关键词匹配唯一时才会自动试算。

### 自定义筛选栏

[插件清单](manifest.md#搜索筛选栏)与 [Lua 文件开头的注释](lua.md#添加和隐藏筛选按钮)都可以添加或隐藏筛选按钮。只需创建一个按钮就能应用扩展名、日期、文件大小和排序的组合，无需让脚本读取查询内容。

## 从示例开始

1. 在本目录执行 `deziromenuctl plugins validate ./examples/local-text --json`。也可传入本地 `.dzplugin`。这个命令不需要菜单运行，校验包内容并用配套 worker 编译语法，不执行入口脚本。
2. 普通权限打开菜单，进入「设置 → 脚本与插件 → 安装与管理 → 从目录安装」，选中 `examples/local-text`。核对来源、ID、版本、摘要和权限，然后安装。相同 ID 会进入更新确认。
3. 在插件管理页启用。综合搜索输入 `> trim`，按 Enter，输入两端带空格的文本，提交后可以看到处理结果。
4. 用 `deziromenuctl plugins list --json` 查看菜单管理的插件。可执行命令由 `deziromenuctl commands list --query trim --json` 列出。只有显式开放给 CLI 的命令可以从终端调用。菜单未启动会返回 `MENU_UNAVAILABLE`，需要时可加全局选项 `--start-menu`。
5. 在 Bash 或 PowerShell 7 中运行 `deziromenuctl plugins invoke plugin.example.local-text.trim --args-json '{"text":"  你好  "}' --json`。也可使用同一 ID 和参数调用 `commands invoke`。

| 示例目录 | 入口 | 检查方法 |
| --- | --- | --- |
| [calculator](examples/calculator/plugin.toml) | `calc` | 离线表达式、科学函数和单位换算，演示多模块动态 Provider 与可选复制动作 |
| [local-text](examples/local-text/plugin.toml) | `trim` | 演示包内 `require("modules.clean")`。UI 和 CLI 不需额外授权，可按 [MCP 指南](../mcp.md) 单独批准客户端调用 |
| [greetings](examples/greetings/plugin.toml) | `hello` | 用上下键选择语言，Enter 打开表单，生成问候语。通过确认页面允许本次复制。设置可更改句尾符号 |
| [projects](examples/projects/plugin.toml) | `proj` | 授予 UI 当前会话的 `fs.read` 目录，进入命令页后输入关键词。只浏览第一层，最多 50 项。连续输入以最后一次结果为准 |
| [全预览 2.0](examples/text-preview/plugin.toml) | 搜索结果动作 | 搜索并选中应用、文件、目录或正文结果，按 Ctrl+K 选择「全预览」。由宿主打开与空格一致的 DeziroUI 预览窗口。文件类结果还可选择「查看文件名」 |
| [git-version](examples/git-version/plugin.toml) | `gitver` | 选择本机 Git 程序，查询版本，验证独立授权和进程退出 |

按空格使用全预览无需安装示例。原「文本预览」用户可在内置插件中审查相同 ID `example.text-preview` 的 2.0.0 更新，替换后重新启用。旧版读取文件开头的脚本和目录读取授权会一并撤销。新版只声明[宿主预览入口](manifest.md#宿主预览)，不申请 `fs.read`。

## 外部命令示例

安装 `examples/git-version`，启用后进入「权限」，选择 `process.run`。指定信任的本机 Git 可执行文件，例如 Windows 的 `C:\\Program Files\\Git\\cmd\\git.exe` 或 Linux 的 `/usr/bin/git`。选“一次”并授权。此时只检查程序是否可用并记录文件身份和 SHA-256。主动运行 `> gitver` 才会启动 Git。成功时会看到版本文本。未安装或程序已更换时显示 `TOOL_UNAVAILABLE`，重新选择后再授权即可。取消或撤销会停止在途任务。

本版只接受 `menu.process.run {tool="git", args={"--version"}}`，只在菜单交互动作中调用，每次动作至多调用一次。返回 `stdout`、`exit_code` 和 `truncated`。成功输出为单行，限 4 KiB，超限则拒绝。二进制文件限 64 MiB，Git 限时 2 秒，独立助手限时 3 秒。没有脚本解释器、任意参数、继承的用户环境或提权选项。不会通过查询、预览、CLI 或 MCP 调用。外部程序仍有当前用户的操作系统权限，请确认所选程序及其安装目录可信。

## 全局快捷键

在管理页启用插件，点击可见命令旁的「全局快捷键」。输入 `Ctrl+Alt+P` 一类组合，至少使用 Ctrl、Alt、Shift 中的两个，加一个英文字母或数字。最多可设置 24 项。无参数的动作会在按键后立即运行，请先确认插件及授权可信。表单需要用户继续提交。停用、更新和卸载都会清除该插件的绑定。系统不支持或拒绝注册时会显示警告。Wayland 的实际绑定取决于桌面授权，可改用系统快捷键调用 `deziromenu --query "> plugin.example.local-text.trim"`，随后按 Enter。

## 制作与调试

复制一个示例目录，改成自己的 ID 与标题。开发时可以选择「加载开发目录」。每次调用前、回调时及返回前会复查开发目录，修改后须重新检查、安装并启用。没有文件监听器。在要分发的目录内执行 `zip -r ../sample.dzplugin plugin.toml main.lua modules`，只列出实际存在的目录。Windows 可用 `Compress-Archive -Path plugin.toml,main.lua,modules -DestinationPath ..\sample.zip` 后把副本改名为 `sample.dzplugin`。清单须在包根目录，避免包含编辑器配置和符号链接。发布前从压缩包再运行一次 validate。

核对 [清单字段和验证规则](manifest.md)、[Lua API 与运行限制](lua.md)。源代码仓库中可运行 `go test -tags mygo_nowebview ./internal/extension ./internal/appcore -run 'Plugin|Extension'`。界面和命令行的错误码含义相同。`PLUGIN_API_MISMATCH` 表示 API 不兼容，`INVALID_PACKAGE` 表示目录或归档不合规，`INVALID_MANIFEST` 表示清单校验失败。`PLUGIN_DISABLED` 要求用户在菜单启用，`TARGET_CHANGED` 要求重新核对当前目标，`PERMISSION_REQUIRED` 提示检查调用来源、能力、范围及有效期。`WORKER_UNAVAILABLE` 时检查主程序同目录的配套 worker。`requires_interaction` 表示需要在菜单完成交互。

## 安装与授权

- 安装时校验包结构，确认后重新读取并核对 SHA-256。摘要只用于检查内容变化，请自行核实来源。包保存在用户私有目录中，不按 ZIP 路径解压到磁盘。没有远程插件商店或自动更新。
- 更新采用原子提交，保留上一个版本供回退。更新、回退后须重新启用和授权。停用和撤销会作废旧授权与执行中的调用。卸载可保留本插件私有 KV。第三方文件和授权目录保持原样。
- UI、CLI 和 MCP 分别授权。一次授权在下一次同来源调用开始时消耗，包括失败或取消。需要多次动态查询时建议选择会话。读取剪贴板不能持久授权。授权及确认界面均由宿主绘制。
- 插件没有文件系统、网络、进程或索引的直接入口。Lua 可用能力受宿主约束，独立进程提供故障隔离。Windows 使用 Job Object，Linux 使用进程组和父进程退出信号。当前进程仍以本机普通用户身份运行，操作系统级隔离有限。不要加载未知来源的代码。
