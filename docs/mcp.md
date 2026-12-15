# 本地 MCP 访问

## 从空权限开始

把下面的配置加入支持标准输入输出的本地 MCP 客户端。把 `command` 替换成安装目录下可执行文件的**绝对路径**。Windows 示例路径可写成 `"D:\\Apps\\DeziroMenu\\deziromenuctl.exe"`。若使用便携数据，设置 `"args": ["--portable", "D:\\MenuData", "mcp"]`，与菜单使用同一数据目录。

```json
{
  "mcpServers": {
    "deziromenu": {
      "command": "/usr/bin/deziromenuctl",
      "args": ["mcp"]
    }
  }
}
```

连接后应只看到 `get_version` 与 `get_capabilities`。工具契约版本为 1。数据工具需以普通用户身份运行。协议独占标准输入和输出，诊断走标准错误。进程由客户端按需启动，关闭连接即结束。没有 HTTP 监听和模型请求。

## 授权与撤销

1. 在「命令」中输入 `core.mcp`，或进入「设置 → 历史与数据 → MCP 访问权限」，点击「管理权限」。
2. 在「目录与范围」选择已索引目录或其子目录，选择仅文件名、仅正文或两者。正文授权允许返回短摘录。授权同一目录会替换原范围。调整每次返回上限并保存。没有索引的目录需在应用内另行配置。
3. 需要应用名称时启用「允许搜索可见应用」。在「菜单项目」按名称或 ID 选择每个允许公开的项目。仅列出和允许调用是两种授权。链接和片段仅可列出名称和 ID。私密项目不可授权。
4. 更改后重新连接客户端。旧会话自动失效。「已授权」页可逐项撤销、全部撤销或暂停。进入无痕模式也会暂停。退出无痕模式后须手动恢复。**已交付的数据无法收回。**

当前用户同一数据目录下的本地 MCP 客户端共享这些权限。请只在可信的客户端中配置。服务不根据客户端自报名称授信。权限只约束本接口，无法阻止本来就有系统权限的软件直接访问文件。不要分享权限文件或将其复制给其他用户。

## 可用工具

| 工具 | 用法与边界 |
| --- | --- |
| `list_sources`、`get_index_status` | 返回授权目录、其 ID 和可用状态，分别可用 `scope` 或 `source_id` 限定。不会自动启动索引或触发搜索。 |
| `search_files`、`search_content` | 输入 `query`。有多个可用范围时，`scope` 必须为上一步的一个 ID。`filters.directory` 只能进一步限定到授权子目录，`filters.extension` 接受单个扩展名。 |
| `search_apps` | 需要非空 `query`。只返回可见应用的 ID、名称和可用状态。 |
| `list_commands` | 可选 `prefix`，按命令 ID 前缀过滤。仅返回已批准的元数据和参数定义。 |
| `list_quicklinks`、`list_snippets` | 可选 `query`，不返回 URL、正文或模板。 |
| `invoke_command` | 仅接受单独批准调用的 `id` 和结构化 `args`。服务不跟随返回文本里的链接或指令。 |

例如，只有一个已授权目录时，向 `search_files` 传入以下参数。

```json
{"query":"report","limit":10,"filters":{"extension":"pdf"}}
```

搜索返回的 `ref` 不能用来下载原文。`coverage: partial` 表示存在范围、时限或可用性限制，`count_kind: unknown` 表示没有可靠总数。请求下一页时保留其他参数，将 `next_cursor` 放入 `cursor`。同一会话内每个游标只能使用一次，90 秒后失效。列表使用 `next_offset` 和 `offset`。默认单页 20 条，设置上限为 50。会话同时处理至多两个数据请求，单次最长约 8 秒。无法读取或验证授权时拒绝请求。

## 调用一个命令

先给 `core.version` 选择「允许调用」，重连后向 `invoke_command` 传入 `{"id":"core.version"}`。成功返回 `executed`。只批准列出时会拒绝执行。`core.settings` 需要界面，返回 `requires_interaction`。`requires_confirmation` 表示缺少可在本地完成的确认，客户端不能代为批准。`accepted` 表示已受理，`failed` 表示执行失败。

要试用 [local-text 示例](plugin-sdk/examples/local-text/plugin.toml)，先安装并启用插件。在插件「权限」内允许 `mcp.expose`，再到 MCP 设置允许调用 `plugin.example.local-text.trim`。参数示例为 `{"id":"plugin.example.local-text.trim","args":{"text":"  示例  "}}`。一次性许可会在调用后消耗。修改插件、变更许可或更新版本后需重新核对菜单授权。声明了文件、剪贴板、外部进程等额外能力的插件不能通过 MCP 静默执行。

## 连接问题

- 菜单未运行时，菜单工具返回 `MENU_UNAVAILABLE`。可自行启动普通权限菜单。MCP 不会弹出菜单、申请 UAC 或创建索引位置。
- 索引服务不可用时，索引工具返回 `INDEX_UNAVAILABLE`。可在授权目录后单独允许搜索启动普通权限服务。`--no-start` 禁止自动启动。
- 更换安装文件后请重新连接。遇到范围不匹配、目标变化或授权文件损坏时，检查权限页和实际索引状态。不要把授权文件或原始查询贴入公开日志。

## 诊断活动

在菜单「设置 → 历史与数据 → 系统与引擎诊断」点击刷新。MCP 活跃数表示已经通过授权且仍在处理的数据请求。进程号只列出本用户当前数据目录中已处理过这类请求、仍在运行的本地 stdio 服务。公开的版本和能力查询不会登记。每次手动检查最多查看 64 条会话记录，超出时显示省略号。

记录存放在运行目录的 `mcp-status` 下，只有进程号、活动数量、超时、取消数、最近错误类型和时间。没有输入、路径、结果、正文或授权数据。会话退出时删除。异常退出后文件锁自动释放，后续检查会排除失效会话。诊断不会定时轮询或唤醒插件。
