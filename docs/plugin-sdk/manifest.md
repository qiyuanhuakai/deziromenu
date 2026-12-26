# plugin.toml 校验规则

`deziromenuctl plugins schema --json` 导出 TOML 解码后对象的 JSON Schema。`plugins validate PATH --json` 在此基础上检查当前平台、文件、引用、版本、权限和脚本语法。字段名和枚举值按下表的小写拼写，未知字段会拒绝。

## 根表

| 字段 | 规则 |
| --- | --- |
| `id` | 由点分隔的两个或更多小写 ASCII 段，每段可含字母、数字、`-`、`_`。合计最多 104 字节。`core.`、`user.`、`plugin.`、`script.` 前缀保留 |
| `name`、`version`、`api_version` | 非空标题，最多 256 字节。版本采用如 `1.0.0` 的三段式版本。整数 API 为 `1` |
| `runtime`、`entry` | `moelua` 和根目录下的 Lua 文件名，例如 `main.lua` |
| `platforms`、`license`、`icon` | 可选。平台数组可含 `windows`、`linux`。许可证为字符串。图标可用 `symbol:command`、`symbol:search`、`symbol:apps`、`symbol:text`、`symbol:copy`、`symbol:file`、`symbol:settings`、`symbol:calculator` 或包内图像路径。界面可回退到内置符号 |
| `commands`、`providers`、`previewers`、`result_actions` | 表数组，合计最多 48 个，局部 ID 不重复。只声明筛选栏时可省略 |
| `settings`、`permissions` | 可选，分别为参数表数组、权限表数组 |
| `filters`、`hide_filters` | 可选，添加按钮和隐藏系统按钮。与命令表至少提供一项 |

## 搜索筛选栏

把 `hide_filters` 写在根表内，放在第一个表数组之前。下面的 `plugin.toml` 可搭配只含一行 `-- filters only` 的 `main.lua`。从目录安装并启用后，文件搜索出现「最近笔记」。点击一次同时应用扩展名、修改时间和排序，再次点击可取消。

```toml
id = "demo.notes"
name = "笔记筛选"
version = "1.0.0"
api_version = 1
runtime = "moelua"
entry = "main.lua"
hide_filters = ["type-video", "size-10m"]

[[filters]]
id = "notes"
title = "最近笔记"
scope = "files"
query = "ext:md,txt modified:7d"
sort = "modified_desc"
```

- 每个插件最多 8 个按钮，局部 `id` 不重复。`title` 最多 24 个字符、96 字节。`query` 最多 384 字节，支持 `type:`、`ext:`、`kind:`、`size:`、`modified:`，最多 16 个扩展名，文件种类、大小和日期各一项。普通搜索词、目录与任意代码均不接受。仅设置排序时填 `query = ""`。
- `scope = "files"` 用于综合和文件，`"content"` 用于正文，省略则两者都可用。所有自定义项都不进入应用搜索。文件夹用 `kind:folder`，仅用于 `files`，不能同时指定文件类型、扩展名或大小。图片、音视频、压缩包等非正文分类也须使用 `files`。
- 可选 `sort` 接受 `relevance`、`name_asc`、`name_desc`、`modified_asc`、`modified_desc`、`size_asc`、`size_desc`。按钮仅替换声明的维度和不相容的条件，其余条件保留。相对日期在搜索时解析。
- 可隐藏的系统按钮为 `type-document`、`type-code`、`type-image`、`type-archive`、`type-audio`、`type-video`、`kind-file`、`kind-dir`、`mod-today`、`mod-7d`、`mod-30d`、`size-10m` 和 `sort`。
- 用户在「设置 → 搜索筛选栏」的显示选择优先。全部隐藏且没有正在使用的条件时，筛选栏和展开按钮都会收起。可在同一页恢复。停用或卸载扩展会撤去它的按钮和隐藏声明。已经应用的条件仍然可见、可移除，也可以保存为搜索。显示或点击筛选按钮不执行 Lua，插件不会收到关键词、路径或结果。

## 命令表

必填 `id`、`title`、`kind`。Lua 动作还须填写 `handler`。ID 和处理函数名匹配 `[A-Za-z_][A-Za-z0-9_-]{0,63}`。完整 ID 为 `plugin.<包 ID>.<局部 ID>`。可选 `subtitle`、`icon_ref`、`keywords`、`aliases`、`args`、`kinds`、`extensions`、`expose`。标题等标签不允许控制字符和双向控制符。关键词最多 32 个，别名最多 12 个，不能使用保留的查询运算符。

- 命令类型为 `action`、`view` 或 `query`。`expose` 默认为 `["ui"]`，可显式添加 `cli` 或 `mcp`。公开入口不自动授予操作权限。
- `providers` 用 `kind="query"`。使用单个 `text` 参数开启显式动态查询页，其他参数组合按表单提交。只在用户选中命令后查询，禁止隐式写入和打开。结果可用 list、grid、table、text、detail、buttons 或 actions。
- Lua `previewers` 用 `kind="view"`，须列出带点的小写 `extensions`，不带参数。仅显式预览当前选中文件，只有已授权的 `fs.read` 可读取这个文件，禁止列目录和返回可执行动作。结果用 detail 或 text。
- `result_actions` 用 `kind="action"`，`kinds` 至少包含 `app`、`file`、`folder`、`content_hit` 之一，可同时指定扩展名。Lua 预览器和结果动作通过 `menu.context().selected` 读取 `kind`、`name` 和本次选择的 `path` 或 `app_id`，收不到索引正文。

### 多选动作

在 `[[result_actions]]` 中可声明 `selection`。省略或设为 `"single"` 时仅接受单项，`"multiple"` 接受 2 至 200 项，`"any"` 接受 1 至 200 项。所有目标都必须符合 `kinds` 和 `extensions`。以下声明应与[批量重命名源码](examples/batch-rename/main.lua)一同使用。

```toml
[[result_actions]]
id = "rename"
title = "批量重命名"
kind = "action"
handler = "rename"
kinds = ["file", "content_hit"]
selection = "any"

[[permissions]]
capability = "fs.rename"
scope = "selection"
reason = "在用户逐项预览并确认后，为选中的文件改名。"
```

### 查询键盘

只有一个非敏感、单行 `text` 参数的 `query` 命令可以声明 `keypad`。`rows` 最多 8 行，每行最多 8 个非空且互不重复的按钮。可选 `hint`、`placeholder` 和最多 8 个 `samples`。没有绑定时点击会插入标签文本。

```toml
[providers.keypad]
rows = [["1", "2", "3", "+"], ["√", "⌫", "AC", "="]]
samples = ["2+3"]

[providers.keypad.bindings]
"+" = "operator:+"
"√" = "wrap:sqrt"
"⌫" = "backspace"
"AC" = "clear"
"=" = "accept"
```

可用 `insert:文字`、`operator:运算符`、`wrap:函数名`、`wrap:`、`backspace`、`clear`、`accept` 和 `close`。绑定只操作这个输入框。查询处理函数返回 `menu.result.detail{title="5",answer="5"}` 后可接受结果并继续输入。参见[完整键盘](examples/calculator/plugin.toml)。支持自定义查询页键盘，综合搜索里的自动试算仍限已启用、通过内容核对的内置计算器。

## 宿主预览

`renderer = "native"` 仅适用于 `[[previewers]]`。在包含运行时和入口文件的插件中加入以下声明，便可从 Ctrl+K 打开与空格相同的 DeziroUI 窗口。

```toml
[[previewers]]
id = "full"
title = "全预览"
kind = "view"
renderer = "native"
kinds = ["app", "file", "folder", "content_hit"]
```

`kinds` 至少列出一种目标。可用 `extensions` 缩小范围。省略 `handler`、`args` 和 `expose`。此入口仅供界面使用，由宿主检查选中项、执行预览并展示内容。它不会调用 Lua、向插件回传内容或授予文件访问权限。参见[完整示例](examples/text-preview/plugin.toml)。

## 参数和权限

`[[commands.args]]` 等参数和 `[[settings]]` 最多 24 个。`name` 使用局部 ID 规则，`type` 见 [Lua 参考](lua.md)。可选 `title`、`required`、`sensitive`、`default`、`options`、`multiline`、`when` 和 `show_for`。参见[联动规则](lua.md#表格宫格与联动)。选择类使用 1 至 64 个字符串选项。字符串参数上限 16384 字节。选择路径不会授予访问权。

每个 `[[permissions]]` 包含不重复的 `capability`、必要的 `scope` 和用户可读的 `reason`。上限 20 项。

| capability | scope |
| --- | --- |
| `ui.render`、`storage.private` | 基础能力，省略或 `invocation` |
| `open.url`、`open.app`、`search.apps`、`clipboard.read`、`clipboard.write`、`mcp.expose` | 省略或 `invocation`。各能力单独授权 |
| `fs.read`、`open.file`、`search.files`、`search.content` | `selected_directory` 或 `selected_file`。索引查询需要目录授权 |
| `fs.rename`、`fs.image_copy`、`project.open` | `selection`。只接受当前结果选择，宿主逐次确认，不保存授权。见[选择动作](lua.md#直接处理选中项) |
| `process.run` | `configured_tool`。仅限菜单中用户明确选择并授权的 `git --version`，须核验执行文件身份与 SHA-256 |

## 归档规则

目录或 ZIP 最多 1024 项、解包内容最多 32 MiB，单项压缩比不超过 200。路径使用相对路径。禁止绝对路径、父目录、链接、设备名、隐藏项、大小写冲突、加密及二进制代码。只允许根目录 `plugin.toml`（64 KiB）、Lua 源文件（根或 `modules/` 下，最多 65 份）、`.png` 和 `.svg`（各 512 KiB）、`.md`、`.txt` 及 `LICENSE`（各 128 KiB）。文本文件使用 UTF-8。

内容摘要按文件名排序，对每个文件依次输入 UTF-8 路径的字节长度、路径、内容字节长度、内容。长度编码为大端 64 位无符号整数。压缩方式和时间戳不会改变摘要。
