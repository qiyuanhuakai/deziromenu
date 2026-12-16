# 命令与搜索

## 从顶栏进入

- **搜索**　输入应用名称、文件名或正文关键词。在文件、目录、正文命中或命令结果上点击星标，设置名称并保存后继续查看原来的结果。输入有效查询后可点「保存搜索」，保留当前搜索范围和筛选条件。
- **收藏**　打开后可直接输入文字筛选。按 Ctrl+L 重新聚焦筛选框，点击名称使用，或选择「编辑」修改关键词。图钉将启用的常用项放入启动台顶部的快捷入口，最多显示四项。点「快捷入口」可查看全部固定项。私密片段正文不参与筛选。
- **命令**　直接输入名称、别名或命令 ID，无需前缀。试试 `core.settings` 和 `core.version`。从搜索切到命令，再点「搜索」或按 Esc 可以恢复之前的搜索。执行布局或搜索范围命令时，按该命令打开指定的界面。
- **启动台**　启动应用、整理文件夹和使用已固定的收藏。Tab 仍在搜索和启动台间切换。需要按焦点顺序操作时，可在「启动与快捷键」关闭切页。

综合搜索中输入 `> core.settings` 同样会进入命令模式。若要搜索以大于号开头的文本，切到文件范围或输入 `\>`。综合搜索只补充少量匹配的命令。收藏或命令页的「创建指南」提供链接、片段、Lua 脚本与插件的操作示例。

## 试用内置示例

首次以普通权限打开本版菜单后，进入「收藏」，在筛选框输入「示例」。每项都可修改、固定或删除。删除后重启不会再生成。若已有相同内容则跳过，关键词已被占用时保留原来的绑定。

| 在综合搜索中输入 | 确认后执行的操作 |
| --- | --- |
| `wiki 虚拟列表` | 预览编码后的英文维基百科搜索地址，可选用系统浏览器打开 |
| `hi 小明` | 把姓名和当天日期填入问候模板，预览后可复制 |
| `> diag` | 从命令结果打开系统诊断页 |

可在「设置 → 脚本与插件」中查看创建指南、管理已安装项目及启用离线科学计算器。

## 键盘和紧凑面板

- 启动台按方向键在图标、大小文件夹与分页间移动。选中文件夹后按 Enter 进入，Esc 返回。搜索和收藏按 ↑、← 选上一项，↓、→ 选下一项。
- 选中后按空格打开[全预览](file-integrations.md#传输和预览)，用方向键切换，按空格或 Esc 关闭。打开预览不会执行选中的动作。
- 输入中文或带空格的查询时，左右键移动光标，空格可选词或继续输入。按 ↑ 或 ↓ 开始浏览结果，Ctrl+L 返回输入框。

按 Ctrl+K 打开当前结果的操作菜单，也可以右键单击。按方向键选择，Enter 执行，Esc 先关闭菜单。自定义快捷键位于「启动与快捷键」。

在命令页执行「紧凑搜索」会清空命令词并立即收起窗口。点击右侧箭头、输入文字或按 ↓ 展开。执行「完整搜索面板」可以退出紧凑模式。只想修改偏好时，可在「外观与语言」切换紧凑搜索，保留正在输入的搜索词。

### 单独唤出悬浮搜索

开启常驻任务栏后，按 **Ctrl+Alt+空格** 在当前屏幕上方唤出空白的临时搜索框。键入时展开，再按该快捷键隐藏。重新打开普通搜索时，原来的关键词、目录、筛选和排序会恢复。可在「设置 → 启动与快捷键」更改或关闭悬浮搜索快捷键。系统提示冲突时请选择其他组合。

桌面环境也能把自定义快捷键绑定到 `deziromenu --floating-search --toggle`。省略 `--toggle` 总是打开空的临时搜索框。Wayland 上快捷键授权与窗口位置由桌面环境决定。

### 指定目录和筛选

在搜索框旁点「指定目录」，输入关键词。点位置旁的 × 解除限制，详见[文件和目录](file-integrations.md#搜索指定位置)。展开「筛选」，点击排序名称选择顺序。应用支持相关度和名称正反序，文件及正文另支持修改时间、体积正反序。目录没有文件大小，按体积排序时放在最后。

在「设置 → 搜索筛选栏」或筛选栏末尾的「…」中，可隐藏任一按钮或全部隐藏。已生效的隐藏条件仍会显示移除按钮。清除筛选会同时重置排序，保留输入框中的文字和已选目录。恢复默认后，已启用的插件和 Lua 脚本仍可提供[自定义按钮](plugin-sdk/manifest.md#搜索筛选栏)。

## 命令行

```sh
deziromenuctl commands list --json
deziromenuctl commands list --query settings --limit 10 --offset 0 --json
deziromenuctl commands invoke core.version --json
deziromenuctl search --scope apps --query editor --json
deziromenuctl --start-menu commands list --json
```

命令清单由登录用户的菜单进程提供。未运行时返回 `MENU_UNAVAILABLE`，退出码 3。加 `--start-menu` 可明确要求启动后台菜单。`commands invoke` 接收 `--args-json` 和可选 `--revision`，需要界面的操作返回 `requires_interaction`。`next` 为下一页 offset，缺省表示无后续项。文件、正文、索引和源管理命令仍可直接连接索引服务。JSON 输出与诊断分离，用户输入不写进命令日志。

## 更多入口

```sh
deziromenuctl links list --json
deziromenuctl snippets list --json
deziromenuctl favorites list --json
deziromenuctl plugins list --json
deziromenuctl plugins validate ./example.dzplugin --json
deziromenuctl search --scope files --query "report ext:pdf" --json
deziromenuctl --no-start index status --json
```

`links` 和 `quicklinks` 均可使用。命令目录、应用、收藏与插件清单由菜单负责，`plugins validate` 只校验本地包。索引服务和菜单可独立运行。便携模式在每条命令上使用同一个 `--portable DIR`。Windows 从 RC.5 开始按便携数据目录区分普通索引连接、NTFS 特权会话和受保护的索引目录。单独指定 `--ipc` 只会改变普通连接地址。请先退出旧版便携实例再升级。便携目录首次启用 NTFS 或移动后，可能需要重新同意提权并建立该目录专用的卷索引。安装版可继续使用原索引。

Windows 上，若命令行或 MCP 查询临时唤醒了已待机的引擎，最后一次查询结束约 15 秒后会重新按原设置待机。在此期间从界面搜索会取消这次自动待机。

- [插件命令与示例](plugin-sdk/README.md)说明参数、调用来源和权限。
- [独立选择器](selector.md)可在脚本里用 `deziromenuctl select` 返回用户选择的行。
- [MCP 访问](mcp.md)说明如何为本地客户端单独授权。`deziromenuctl mcp` 只处理标准输入输出协议。
