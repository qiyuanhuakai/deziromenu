# 用 Lua 创建命令

以普通用户身份启动 DeziroMenu。在综合搜索输入 `> core.scripts.new`，或打开「设置 → 脚本与插件 → 新建 Lua 命令」。新建命令自带 `run(args)` 示例。在「命令信息」中修改名称和关键词，回到 Lua 页签，点击「语法检查」。试运行参数填写 `{"text":"Hello"}`，点击「试运行」检查返回的文字。保存后点「启用」，然后在命令页搜索该名称。试运行不使用已保存的授权。

从「设置 → 脚本与插件 → 安装与管理」也可选取 UTF-8 编码的 `.lua` 文件导入。导入后编辑的是本地副本。管理员身份运行的启动器禁用脚本和插件，NTFS 特权服务不参与。

### 使用外部编辑器

编辑时打开「外部编辑」，点「另存为新文件」选择一个尚不存在的 `.lua` 文件，用你选择的文本编辑器修改并保存 UTF-8 文本。回到启动器点「载入并替换草稿代码」，选择该文件，检查内容后再保存命令。此操作保留编辑中的名称和参数。复制的只有代码，不包含设置和授权。应用不会监视外部文件，也不会通过系统关联执行脚本。脚本源文件可能包含私密文字，请选择可信的存放位置。

## 第一个命令

1. 在“命令信息”把名称改成“去掉两端空格”，关键词填 `trim`，类型选 `action`。参数定义填写 `[{"name":"text","type":"text","required":true}]`。
2. 在 Lua 页替换代码。用 `{"text":"  你好，世界  "}` 试运行，结果应为“你好，世界”。
3. 保存后打开管理页，检查权限并启用。在应用中搜索 `> trim`，按 Enter，填写文本并运行。按 Esc 返回。
4. 若要允许命令行调用，在编辑器勾选相应选项，保存并重新启用。用 `deziromenuctl commands list --query trim --json` 查找实际命令 ID。调用示例为 `deziromenuctl commands invoke <ID> --args-json '{"text":" hi "}' --json`，请按终端规则处理引号。

```lua
local menu = require("deziromenu")

function run(args)
    local text = args.text:match("^%s*(.-)%s*$")
    return menu.result.detail { title = "处理结果", text = text }
end
```

“语法检查”只编译源码。“试运行”另开一次受限执行，不复用已保存的权限。需要宿主能力时请先保存并授权。脚本源和插件数据保存在本机，未加密，不要把密码、令牌写进源码、测试输入或默认值。

## 交互与权限

脚本每次均在新的 MoeLua State 中执行。每次使用参数表进入 `run`。返回字符串可显示纯文本，返回空值表示结束。事件通过同一入口再次传入，使用 `menu.context().operation`、`item_id` 和 `action_id` 区分。全局变量不会保留。列表和按钮的 ID 由脚本提供，在当前视图内须唯一。宿主校验用户选择的页面、命令修订版、行和动作。传回未知字段、越界参数或伪造的旧动作会被拒绝。

- `action` 允许在用户提交并授权后执行。初次 `query` 和 `view` 只能读取允许的数据、构造结果。明确选中的动作才进入执行阶段。
- 在“权限”中选择调用来源和期限。下次调用的授权只使用一次，会话许可在当前菜单进程结束时失效，持续授权保留至撤销或版本变化。读取剪贴板不提供持续授权。试运行、CLI 与菜单内调用的权限相互隔离。
- 保存新版本会停用命令并清除授权。停用、撤销、卸载会取消活动调用。已经打开的程序和已经复制的内容无法撤回。关闭命令页、隐藏窗口后会停止当前交互任务。
- 授权是本应用的接口限制。同一操作系统账号下的其他程序仍可使用其本身的权限。请仅启用可信代码。

## SDK v1

所有接口来自 `local menu = require("deziromenu")`。表格中的字符串使用 UTF-8。目录和文件路径必须是绝对路径。

| 调用 | 权限及返回值 |
| --- | --- |
| `menu.context()` | 平台、语言、调用来源、命令 ID、当前操作、事件 ID 和当前已授权的 `scopes` |
| `menu.result.text`、`detail`、`list`、`form`、`actions` | 输入表，返回带有类型的声明。文本和详情也接受一个字符串 |
| `menu.notify(text)` | 仅执行阶段，最长 512 字节。未返回其他内容时展示最后一条通知 |
| `menu.fs.list(path, limit)` | `fs.read`，返回 `{items, truncated}`，每项有 name、path、directory、size。最多 50 条 |
| `menu.fs.read(path, max_bytes)` | `fs.read`，最多 65,536 字节，返回 `{text, truncated}`。拒绝二进制、软链接、重解析点、多重硬链接及跨出授权的路径 |
| `menu.search.files(query, limit)`、`menu.search.content(query, limit)` | 同名权限各自授权，返回 items、coverage、count_kind、truncated。按单个根限制并复核实际文件，最长 50 条。无连接时返回 INDEX_UNAVAILABLE |
| `menu.search.apps(query, limit)` | `search.apps`，只返回可见应用的名称、ID 和可用状态 |
| `menu.storage.get(key)`、`menu.storage.set(key, value)` | 声明 `storage.private`，读写本插件的字符串。写仅限执行阶段。单值最多 64 KiB，每插件合计最多 2 MiB |
| `menu.config.get(key)` | 本插件清单定义的非敏感配置 |
| `menu.clipboard.read_text()`、`menu.clipboard.write_text(text)` | 分别需要 `clipboard.read`、`clipboard.write`。仅执行阶段，不监听历史 |
| `menu.open.url(url)`、`menu.open.file(path)`、`menu.open.app(id)` | 分别授权，仅执行阶段。限 HTTP(S)、授权范围内的常用文档与媒体文件、已验证的可见应用 |
| `menu.process.run {tool="git", args={"--version"}}` | 仅支持 [Git 版本示例](README.md#外部命令示例)，需 `process.run` 独立授权，其他参数拒绝 |
| `menu.fs.write`、`menu.http.request` | 暂不提供，返回 UNSUPPORTED |

参数可用 text、string、number、boolean、file、directory、choice 或 select，选择类还需 `options` 字符串数组。可声明 `title`、`required`、`default` 和 `sensitive`。敏感字段不能有默认值。选择一个路径只提供本次参数，文件读取仍需单独授权。

每个文件最多 256 KiB，全包 Lua 最多 2 MiB。工作进程按需启动，默认 16 MiB VM 预算、50 万条指令。查询限时 1 秒，普通动作 5 秒。超时后给进程短暂退出时间，再终止尚未退出的进程。最多 64 次回调，每帧小于 1 MiB。虚拟机预算不代表进程工作集上限。系统库、磁盘加载、动态字节码和任意 shell 均不开放。

运行异常时先检查参数定义和声明，在管理页核对授权来源。常见错误为 `LUA_SYNTAX`、`LUA_HANDLER_MISSING`、`INVALID_ARGUMENT`、`REQUIRES_INTERACTION`、`PERMISSION_REQUIRED`、`TARGET_CHANGED`、`BUDGET_EXCEEDED` 和 `TIMEOUT`。

## 添加和隐藏筛选按钮

打开脚本编辑器，把以下两行写在文件开头，保留脚本原来的 `run(args)`。保存、检查筛选栏变化并启用。打开「搜索 → 文件 → 筛选」，点「最近笔记」即可查找最近改过的 Markdown 和 TXT 文件。

```lua
-- @filter {"id":"notes","title":"最近笔记","scope":"files","query":"ext:md,txt modified:7d","sort":"modified_desc"}
-- @hide-filter type-video
```

每条声明占用一行，只读取文件开头的注释。首个代码行之后的声明无效。移除相应注释并保存即可撤销，停用或删除脚本也会撤去声明。按钮字段、可隐藏的系统项和优先级见[清单规则](manifest.md#搜索筛选栏)。普通插件请用 `plugin.toml`，注释写法仅用于自定义 Lua 命令。
