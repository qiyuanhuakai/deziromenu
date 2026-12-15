# 命令与搜索

在综合搜索输入 `>` 或点击“命令”。输入 `> core.settings` 按 Enter 进入设置，Esc 返回原查询。输入 `> core.version` 显示当前版本。应用、文件、正文范围各自保留原语义。需要以大于号开头的文件查询，可切到文件范围或输入 `\>`。综合搜索只补充少量静态命令。

按 Ctrl+K 打开当前结果的操作菜单，也可以右键单击。按方向键选择，Enter 执行，Esc 首先关闭菜单。自定义快捷键位于“启动与快捷键”。“外观与语言 → 紧凑搜索”打开后，空查询只保留一行搜索框。输入或按 ↓ 展开，共用完整搜索的结果和选择。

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

`links` 和 `quicklinks` 均可使用。命令目录、应用、收藏与插件清单由菜单负责，`plugins validate` 只校验本地包。索引服务和菜单可独立运行。便携模式在每条命令上使用同一个 `--portable DIR`。为避免和默认配置串用，Windows 的便携模式按数据目录区分索引连接。请先退出旧版便携实例再升级。

- [插件命令与示例](plugin-sdk/README.md)说明参数、调用来源和权限。
- [独立选择器](selector.md)可在脚本里用 `deziromenuctl select` 返回用户选择的行。
- [MCP 访问](mcp.md)说明如何为本地客户端单独授权。`deziromenuctl mcp` 只处理标准输入输出协议。
