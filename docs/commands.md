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
