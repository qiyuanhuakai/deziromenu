# DeziroMenu v0.2.0-alpha.3

这次预览加入快捷链接和文本片段。在搜索页点“收藏”新建，也可输入 `>` 查看创建命令。支持关键词调用、分组或说明、修改、停用和固定到启动台。使用 `deziromenuctl quicklinks list --json` 或 `deziromenuctl snippets list --json` 查看非私密元数据。

- [快捷链接](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-alpha.3/docs/quicklinks.md)只接受主机固定的 HTTP 和 HTTPS 模板。检查生成的网址，再选择复制或交给浏览器。
- [文本片段](https://github.com/qiyuanhuakai/deziromenu/blob/v0.2.0-alpha.3/docs/snippets.md)只在明确展开时读取所需的剪贴板文字。私密标记会遮盖预览并隐藏命令行条目。正文在本机以明文保存，请勿保存密码。
- 粘贴到原窗口默认关闭。启用后也要主动选择粘贴。支持部分 Windows Edit 和 RichEdit 控件及可确认目标的 X11 客户端。Wayland 和目标不明确时保留复制结果，需手动粘贴。目标应用可能忽略粘贴请求。

### Windows 搜索修复

修复普通扫描服务从休眠恢复时，更新索引与正文分页同时进行可能触发的访问冲突。排序和游标生成使用同一份有效索引，只让当前页的副本离开读锁。这样可以在索引切换后继续输出结果。连接已知服务时也处理命名管道短暂交接，不重发已经提交的请求。

### 验证范围

AC2-LNK-01–02、SNP-01–03 由 library、AppCore、MyGo、桌面端口和 menu IPC 实现。覆盖中文参数及特殊字符、危险 URL、单次模板展开、敏感值遮盖、损坏数据、撤销焦点、菜单权限和复制降级。Ubuntu 24.04 Docker 使用 GTK 4.14.5、Xvfb 和 Weston。X11 使用独立接收进程验证原窗口与错误目标。Windows 托管机已通过跨进程文件引用传递和从 alpha.2 升级、重装、卸载测试。原生文本粘贴测试未取得可用的前台输入控件，已跳过。未验证所有实际编辑器、Linux 真机、输入法和原生 ARM64 设备。

Windows x64 使用临时目录和实际 SeekFS 服务测试休眠期间新增文件、唤醒后分页和同一进程复用。带跟踪的 12 轮对照中，修复前 3 轮出现访问冲突，修复后 12 轮均通过。另通过 Windows 竞态检测和双架构集成检查。这是小规模功能测试，未重新测试整盘峰值。

沿用旧索引、应用和收藏。片段正文独立保存在用户目录，不写入历史或设置导出。预览升级前请备份。Windows 安装包不使用自签名，以 GitHub Actions 生成的清单和证明核验。本次仍不包含可安装插件、完整 MCP、选择器、书签导入和文件对话框跳转。
