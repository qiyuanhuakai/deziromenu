# v0.2.0 预览验收记录

本页按开发规格 r1 的第 19、20 节追踪 53 项验收。阶段以通过检查并公开的 GitHub Release 为准。仅构建过的标签不作为下载来源。点开每阶段的发布说明可查看变化、升级路径和限制。

| 阶段 | 实现范围 | 验证入口 |
| --- | --- | --- |
| E0、E1 | 版本、分发、Docker、命令目录、菜单服务、紧凑面板 | [Alpha.2](alpha.2.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49466401282) |
| E2 | 文件引用、目录、收藏、保存搜索、独立预览 | [Alpha.2](alpha.2.md) |
| E3 | 快捷链接、片段、模板和显式插入 | [Alpha.3](alpha.3.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49472365810) |
| E4 | MoeLua、原生界面、插件、权限和工作进程 | [Alpha.5](alpha.5.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49480207903) |
| E5、E6 | CLI、MCP、选择器、手动导入书签、目录工具、诊断和安装升级 | [Alpha.11](alpha.11.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49508605458) |
| Beta | 冻结功能和权限，复测升级、收藏保存、索引回退与资源回收 | [Beta.4](beta.4.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49524418294) |
| RC | 升级自 v0.1.10 或 Beta.4，复验签名、安装内容和多选文件拖放 | [RC.1](rc.1.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49532165710) |
| RC | 升级自 v0.1.10 或 RC.1，复验启动台间距、收藏、命令、主题和创建指南 | [RC.2](rc.2.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49557429349) |
| RC | 升级自 v0.1.10 或 RC.2，复验 Windows 主进程静置和重新唤起 | [RC.3](rc.3.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49567753076) |
| RC | 升级自 v0.1.10 或 RC.3，复验索引恢复、键盘预览、收藏和主题 | [RC.4](rc.4.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49595947668) |
| RC | 升级自 v0.1.10 或 RC.4，复验搜索进程待机和便携版特权隔离 | [RC.5](rc.5.md) · [构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49618507053) |
| RC | 升级自 v0.1.10 或 RC.6，复验静置与唤回、悬浮搜索、片段和更新 | [RC.7](rc.7.md) · [标签构建](https://github.com/qiyuanhuakai/deziromenu/actions/workflows/ci.yml?query=branch%3Av0.2.0-rc.7) |
| RC | 升级自 v0.1.10 或 RC.7，复验主题迁移、启动台刷新、搜索与许可文件 | [RC.8](rc.8.md) · [标签构建](https://github.com/qiyuanhuakai/deziromenu/actions/workflows/ci.yml?query=branch%3Av0.2.0-rc.8) |
| 正式版 | v0.1.10 和 RC.8 升级、紧凑搜索的隐藏与恢复、透明窗口状态标签 | [v0.2.0](../releases/v0.2.0.md) · [标签构建](https://github.com/qiyuanhuakai/deziromenu/actions/workflows/ci.yml?query=branch%3Av0.2.0) |

## 如何阅读

- 表中的“两端”表示 Windows amd64 和 Ubuntu 24.04 容器 amd64 上的自动测试。代码列的包名相对于 `internal/`，单元测试使用真实函数名。桌面流程见 [workflow](../../tests/desktop/workflow/main.go)，安装和升级步骤见[分发测试](../../tests/release/README.md)。
- Windows 使用原生 Go 1.27.5 构建、独立桌面及 GitHub 托管测试机。实际安装、卸载、剪贴板、OLE 拖放与 Win32 文本框只在临时测试机操作。高权限宿主拒绝运行脚本，成功执行路径另在普通权限桌面验证。
- Windows 任务栏单独启用 `DEZIROMENU_DESKTOP_TEST=1` 运行，只向临时测试按钮发送消息。主屏测试依次核对左、中、右和自定位置，避开现有控件并移除测试按钮。MCP 的普通权限联动另通过 `DEZIROMENU_TEST_BIN` 指向打包目录。
- Linux 使用 [Docker 测试镜像](../../tests/docker/Dockerfile.linux-test)，在容器文件系统中以非 root 用户、隔离 HOME 和 XDG 目录运行。全量测试包含第二 UID、Xvfb 和独立 D-Bus、Weston headless、带输入席位的嵌套 Weston。测试阶段禁用外网。X11 和 Wayland 分别保留窗口截图与退出码。
- 只对下表列出的路径给出结论。「降级」为已实现的手动替代操作。「未测」表示当前环境无法判断真实互操作性。Windows 真实整盘特权负载、真实 ARM64 设备和各 Linux 桌面的系统集成不在本轮结果中。

## 搜索与文件

| 编号 | 实现和检查内容 | 测试或脚本 | 平台与结果 |
| --- | --- | --- | --- |
| AC2-CMD-01 | appcore 在索引离线时提供应用、命令和链接 | `TestMenuWithoutIndex`、`TestTemplateInteractionsAndPrivacy` | 两端通过 |
| AC2-CMD-02 | extension 核对四个示例，在全部启用后重启并枚举，进程启动次数为零 | `TestPluginExamplesAndExplicitTargets` | 两端通过 |
| AC2-CMD-03 | command、query 区分来源、别名、盘符和路径 | `TestRoutesAndInvocation`、`TestWindowsDrivePathDisambiguation`、`TestDirectoryIsData` | 两端通过 |
| AC2-CMD-04 | appcore 发新查询和退出页面均取消旧请求，丢弃延迟回复 | `TestSupersededProviderAfterWorkerStart` | 两端实进程通过 |
| AC2-CMD-05 | ui/mygo 按稳定 ID 选择，原目标消失后 Enter 不误触 | `TestActionSheetKeyboardAndCompact`、`TestCoreStableSelectionEnterAndActionsHistoryFencing` | 两端通过 |
| AC2-CMD-06 | ui/mygo 表单输入、列表分页、详情返回、Tab 和组合输入 | `TestExtensionEditorAndNavigation`、`TestLauncherUIViewsSeparatedSurfacesI18nAndIMEGuard` | 两端通过合成事件，系统输入法候选窗未测 |
| AC2-UX-01 | appcore 和 ui/mygo 共享面板状态，隐藏、重开、启动台切换 | `TestCommandScopeAndNavigation`、`TestTabSwitchesLauncherAndCanRestoreFocusTraversal`、workflow | 两端通过 |
| AC2-UX-02 | appcore 来源未就绪时仍可输入并先显示本地结果 | `TestMenuWithoutIndex`、`TestCoreEmptyInputScopeSwitchAndStaleQueryIsolation`、`TestContentFirstPageAndPartialPreview` | 两端通过，未用整盘计时 |
| AC2-FILE-01 | desktop 将含中文、空格和特殊字符的文件及目录交给独立接收进程 | `windows-transfer.ps1`、`tests/desktop/transfer`、workflow | Windows、X11、带席位的 Weston 通过，第三方文件管理器未测 |
| AC2-FILE-02 | ui/mygo 拖放只发复制请求，取消和接受均保留源与选择，换查询后作废 | `TestFileDragLifetime`、`drag_windows.go`、`workflow-drag.sh`、`wayland-drag.sh` | Windows、X11、嵌套 Weston 的跨进程拖放通过。第三方文件管理器未测 |
| AC2-FILE-03 | appcore 在交接前核对路径、对象和可读性，无效项提示并跳过 | `TestTransferInvalidation`、`TestSelectionBoundedAndStable` | 两端通过 |
| AC2-DIR-01 | cmd/deziromenuctl 与 appcore 结构化传入路径，目录范围和查询分别处理 | `TestDirectoryIsData`、`TestDirectoryDispatch`、`TestParseFlags`、workflow | 两端通过，Explorer 和 Linux 文件管理器菜单实点未测 |
| AC2-DIR-02 | appcore 标注未覆盖或失效位置，只经用户操作浏览本层 | `TestBrowseExplicitNonrecursiveAndStale`、`TestDirectoryDispatch` | 两端通过 |
| AC2-FAV-01 | library 保存稳定引用，手动修复路径，重算日期并保留搜索设置 | `TestLibraryFavoriteAndRelocation`、`TestLibrarySaveFailureKeepsDraft`、`TestSavedSearchScopeAndOptions`、`TestPresetReevaluatesDates`、`TestCatalogAtomicRevisionsAndCorruption` | 两端通过 |

## 链接、片段和预览

| 编号 | 实现和检查内容 | 测试或脚本 | 平台与结果 |
| --- | --- | --- | --- |
| AC2-LNK-01 | library 对路径和查询参数分别编码，appcore 只在确认后打开，记录使用次数需另行开启 | `TestLinkComponents`、`TestTemplateInteractionsAndPrivacy`、`TestQuicklinkUsageOptIn` | 两端通过 |
| AC2-LNK-02 | library 固定协议与主机，拒绝危险模板和 URI | `TestLinkComponents`、`TestTemplatesLimitsAndFields` | 两端通过 |
| AC2-SNP-01 | library、ui/mygo 处理分组、别名、日期、变量校验和显式正文搜索 | `TestTemplateInteractionsAndPrivacy`、`TestSnippetSingleExpansionAndPrivateStore`、`TestExplicitSnippetTextButton` | 两端通过 |
| AC2-SNP-02 | appcore 不提前读取剪贴板，不向搜索、导出或 MCP 泄露私密内容 | `TestBodySearchSkipsPrivateAndStale`、`TestMenuAccessRevisionsAndPrivacy`、`TestTemplateInteractionsAndPrivacy` | 两端通过 |
| AC2-SNP-03 | desktop 复查焦点，不能安全插入时只复制 | `TestHostedWin32Paste`、`TestX11PasteTarget` | Windows 原生控件和 X11 通过，Wayland 降级为复制 |
| AC2-PRV-01 | worker、extractor 预览文本、图片和提取的文档文字 | `TestIsolatedPreview`、`TestPoolWorkerPDFAndOOXML`、workflow | 两端通过，PDF 和 Office 不保留排版 |
| AC2-PRV-02 | 识别超大图片、损坏文档和超限容器，限制解压和解码 | `TestIsolatedPreview`、`TestPDFExtractionAndClassifications_AC_TXT_02_03`、`TestOOXMLExtractionAndAntiAbuse_AC_TXT_02_03` | 两端通过 |
| AC2-PRV-03 | appcore 跟踪目标变化，切换和关闭时取消旧任务，释放临时图像 | `TestRapidPreviewCancellationAndClose`、`TestPreviewTracksRevisionAndRejectsReplacedObject`、`TestHiddenPanelReleasesTransientContent`、workflow | 两端通过，桌面流程切换五次 |

## Lua 与插件

| 编号 | 实现和检查内容 | 测试或脚本 | 平台与结果 |
| --- | --- | --- | --- |
| AC2-LUA-01 | appcore、ui/mygo 显示文本、列表、表单和受限动作，校验会话及参数 | `TestNativeScriptLifecycle`、`TestExtensionEditorAndNavigation`、`TestPluginExamplesAndExplicitTargets` | 两端普通权限通过，高权限宿主禁止执行 |
| AC2-LUA-02 | worker 限制指令和虚拟机分配，超时取消，宿主回调阻塞时仍能退出 | `TestRealLuaWorker`、`TestBlockedHostCallbackDoesNotBlockShutdown` | 两端通过，VM 预算不等于整个进程的内存上限 |
| AC2-LUA-03 | worker 限制系统库、外部模块和宿主能力 | `TestRealLuaWorker`、`TestBrokerFences` | 两端通过 |
| AC2-PLG-01 | extension 校验清单、归档路径、大小、重复文件和 API 版本 | `TestManifestArchive`、`TestReviewReloadsBytesAndRejectsChangedTrust` | 两端通过 |
| AC2-PLG-02 | extension 原子安装、启用、更新、撤回授权、回退和移除 | `TestPluginLifecycle`、`TestReviewReloadsBytesAndRejectsChangedTrust` | 两端通过 |
| AC2-PLG-03 | capfs 和 extension 核对授权根、目标身份及调用来源，拒绝越界与写入 | `TestAuthorizedObject`、`TestDeniedObjects`、`TestBrokerFences`、`TestDOSAliasGrantAndExclusions` | 两端通过，DOS 别名仅 Windows |
| AC2-PLG-04 | extension 提交权限变化时撤销有效任务，校验返回时的版本 | `TestBrokerFences`、`TestMenuAccessRevisionsAndPrivacy`、`TestExplicitToolGrantsAndActiveRevocation` | 两端通过，单次授权消耗与主动撤权分开检查 |
| AC2-PLG-05 | worker 拒绝损坏、重复、混合、错会话及超长回复，下一项可运行 | `TestInvalidWorkerExitAndRecovery`、`TestRealLuaWorker` | 两端独立子进程通过 |
| AC2-PLG-06 | extension 记录测试进程的每次启动，执行一项命令只启动一个，结束后退出 | `TestPluginExamplesAndExplicitTargets`、`TestNativeScriptLifecycle` | 两端通过 |

## CLI、MCP 与选择器

| 编号 | 实现和检查内容 | 测试或脚本 | 平台与结果 |
| --- | --- | --- | --- |
| AC2-API-01 | cmd/deziromenuctl 保留旧版检索命令、退出码和独立 JSON 输出 | `TestAC_REL_03_HeadlessCLI`、`TestCLIHeadlessSearchSourcesAndDiagnostics`、`TestCLINoStartReturnsBackendUnavailable` | 两端通过 |
| AC2-API-02 | menuapi、command 共用操作 ID 和参数，需交互时交还菜单，单独处理菜单离线 | `TestService`、`TestMenuWithoutIndex`、`TestRoutesAndInvocation`、`TestMenuToolsWithoutGUI` | 两端通过，显式启动另在安装流程验证 |
| AC2-MCP-01 | mcpserver 仅用标准流握手、列举工具、执行与取消 | `TestStdio`、`TestExplicitToolGrantsAndActiveRevocation` | 两端通过 |
| AC2-MCP-02 | mcppolicy、capfs 限定目录、正文和返回字段，禁止泄露全局计数与路径 | `TestSearchScopeNeverLeaksGlobalMetadata`、`TestStdioIndexProjection`、`TestDirectoryAccessIsPerRequest` | Linux DZN2 和 Windows 普通模式 SeekFS 实索引通过 |
| AC2-MCP-03 | appcore、mcpserver 不因客户端自报身份授予权限，插件还需单独授权 | `TestMenuAccessRevisionsAndPrivacy`、`TestExplicitToolGrantsAndActiveRevocation` | 两端通过 |
| AC2-MCP-04 | 策略变更阻断在途调用和旧分页，离线时不升权 | `TestExplicitToolGrantsAndActiveRevocation`、`TestStdioIndexProjection`、`TestMenuToolsWithoutGUI` | 两端验证服务中途退出、旧授权失效和禁止重启 |
| AC2-SEL-01 | selector 保留原行、空行和重名项的索引 | `TestFrameAndOriginalIndices`、`windows-selector.ps1`、`selector.sh` | Windows 和 Linux 容器通过 |
| AC2-SEL-02 | selector 处理 Esc、输入限制和无图形环境，独立于常用菜单 | `TestRejectRatherThanTruncate`、`TestSelectorConsoleErrors`、`windows-selector.ps1`、`selector.sh` | Windows、X11、Weston 按能力验证 |

## 有限集成、资源与发布

| 编号 | 实现和检查内容 | 测试或脚本 | 平台与结果 |
| --- | --- | --- | --- |
| AC2-WEB-01 | library 解析用户选定的 HTML，检查重复与不安全链接，预览确认后合并 | `TestBookmarksReviewAtomicImport`、`TestBookmarkInputLimits`、`TestBookmarksRequireLivePreview`、workflow | 两端通过 |
| AC2-DLG-01 | appcore 提供「跳转到目录」，核对当前文件及目录，展示降级原因 | `TestJumpFallbackFileAndDirectory`、workflow | 两端手动降级通过，可复制路径或打开目录。无通用第三方对话框控制 |
| AC2-EXT-01 | gittool 校验用户选择的可执行文件、摘要和固定参数。appcore 临时浏览仅查看本层 | `TestGitProbeMissingAndBounded`、`TestGitVersionExplicitGrant`、`TestBrowseExplicitNonrecursiveAndStale` | 两端通过，Git 示例只执行 `git --version` |
| AC2-RES-01 | worker、ui/mygo 取消旧任务，隐藏后释放画面和表单，诊断按需刷新 | `TestHiddenPanelReleasesTransientContent`、`TestTaskDiagnosticsManualFreshness`、`TestLowPresetReleasesWorkersAndKeepsLauncher`、workflow、`idle-panel.py` | 两端通过，无新增空闲常驻进程 |
| AC2-REL-01 | persistence 兼容旧状态，安装、拒绝降级和保留数据 | `TestAC_REL_01_ConfigMigrationAndCrossOSExport`、`TestImportedNTFSPreferenceFallsBackToDirectoryWalk`、`profile.py`、`windows-upgrade.ps1`、`linux-packages.sh`、`preview-data.sh` | 两端迁移测试通过，真实升级按发布批次记录 |
| AC2-REL-02 | packaging 检查应用、无界面 CLI、索引服务、worker、许可、文档及示例 | `check-linux-assets.sh`、`windows-upgrade.ps1`、`TestAC_REL_03_HeadlessCLI` | 两架构打包，amd64 运行，ARM64 仅交叉构建与静态检查 |
| AC2-REL-03 | desktop 热键、传输、驻留按钮和输入事件 | `TestX11Gestures`、`TestX11Taskbar`、`TestSecondaryBarVisibility`、`TestDesktopButton`、`desktop.sh` | X11 容器通过。Windows 主屏已测四种位置和两种点击，副屏仅几何测试。Wayland 权限、系统托盘、桌面定位和输入法未在实体 Linux 桌面验证 |
| AC2-REL-04 | 退出时停止插件、预览、已排队任务和相应安装目录中的进程 | `TestUpgradeClosesActiveAndQueuedWorker`、`TestInstallationLifetime`、`TestInstallerSignalScope`、`TestUpgradeRetiresOnlyProbedSession` | 两端通过，特权服务交接另按进程归属判断 |
| AC2-VER-01 | release、updater 比较预览序号、渠道、草稿与正式版顺序 | `TestVersion`、`TestPreviewChannel`、`TestUpgradeSequence`、`TestReleaseRateLimit`、`TestReleaseRetryHeaders`、`TestLocalizedUpdateLimit`、`TestChannelChangeRejectsOldCheck`、`TestPreviewChannelCommit`、`check-versions.sh` | 两端通过。RC 到正式版通过模拟来源检查，另见下方签名验证 |
| AC2-VER-02 | updater 绑定精确标签、工作流、仓库、证书、文件名及摘要。拒绝校验失败和中途退出预览 | `TestAttestedRelease`、`TestReleaseProvenance`、`TestDownloadIntegrityAndCancellation` | Windows amd64 真实签署文件回放，最后的启动安装器动作由测试接管 |
| AC2-VER-03 | release 统一 PE、DEB、RPM 与 Arch 元数据 | `TestVersion`、`windows-upgrade.ps1`、`linux-packages.sh`、`check-versions.sh` | 用包管理工具核对版本和内容，实包结果按批次记录 |
| AC2-LNX-01 | 使用容器内文件、两个 UID 和真实 IPC，拒绝跨用户请求并验证撤权 | `run-linux-tests.sh`、`menu.sh`、`TestService`、`TestStdioIndexProjection`、`TestRealLuaWorker` | Ubuntu 非 root 容器通过 |
| AC2-LNX-02 | 显式连接 X11 和 Wayland，窗口、选择器、传输、预览和退出出错时返回非零 | `desktop.sh`、workflow、`tests/desktop/transfer` | Xvfb、Weston 通过。在嵌套 Weston 另测跨进程复制和拖放 |
| AC2-LNX-03 | 测试容器安装、升级和卸载 DEB，验证源、条目与用户设置保留 | `linux-packages.sh`、`profile.py` | 每批用签署的 amd64 包验证。RPM、Arch 另用相应工具核对构建和清单 |

## 性能与兼容性补充

- Windows 保留 SeekFS 服务所有权、磁盘索引和按设置回收的策略。`TestRealSeekFSWalkService` 启动普通模式服务，`TestHiddenReleaseDelayAndCancellation` 核对回收延迟，`TestCoreNTFSHelperStatusAndSourceModeToggle` 检查状态切换。NTFS 回放的树更新用小型输入核对顺序和增量。未主动请求 UAC，也未重新扫描用户系统盘。
- Linux 的 `TestIdleReturnsMappedPagesAndPreservesReader`、`TestLinuxPauseDuringExtractionAndRestore`、`TestLinuxCachedTreeOfflineEditsAndLiveWatches` 分别覆盖缓存、提取暂停恢复和目录变更。未测长期常驻时各桌面的工作集。
- 稳定版默认仅接收正式更新。在未设置通道时，手动安装的预览版会跟随预览。从 v0.1.10 首次加入预览须手动下载并验证。新配置按需建立，隐私和授权分别管理。关闭预览不会自动回退。跨版本操作前建议备份，安装器拒绝降级时保留当前版本。没有给 Windows 安装包添加自签名或 Authenticode 发布者签名。

## 功能冻结与分发结果

### [Alpha.11](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.2.0-alpha.11)

- Windows amd64 托管机分别从 v0.1.10 与 Alpha.5 升级。验证了安装后的启动和菜单通信、拒绝降级、文件仍被占用时中止、重装和卸载。使用本地普通权限的隔离桌面补测了 Lua，未操作用户的安装目录。
- Ubuntu 24.04 amd64 两个独立容器分别从 v0.1.10 与 Alpha.5 升级 DEB，检查启动、数据保留和卸载。RPM 核对元数据及内容。Arch 从标签源码执行 `makepkg`，检查包版本、程序、工作进程、文档和示例。双用户、Xvfb、Weston 和截图归档均通过。
- 以 GitHub Actions 的签名清单逐项核对两架构的八个分发文件。公开后核对十个资产的文件名、长度和摘要，用公开元数据回放 Alpha.5 的预览更新，校验到锁定安装包交接。安装包实测与回放分开进行。
- Windows 普通扫描的小样本含 24 个文本文件。暂停后先观察 4 秒，再清理缓存并观察 5 秒。同一 SeekFS 进程的工作集从 35.39 MiB 降到 0.46 MiB，后者私有提交量为 58.93 MiB。两段采样未观察到新增 CPU 时间、缺页或文件写入。后续查询和增量恢复复用了同一进程，显式卸载后退出。这组短时结果仅用于核对暂停与回收行为，不能推算整盘 NTFS 负载。

### [Beta.1 功能冻结](beta.1.md)

- [Beta.1 构建](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49513794394)对应提交 `1c0a2e7`。Windows amd64 的全量竞态、原生文件引用、文本框粘贴和隔离桌面流程通过。普通权限下两次启动 MCP，收窄目录和正文授权并验证服务断开。Ubuntu 24.04.5、GTK 4.14.5、Go 1.27.5 容器通过两个 UID、Xvfb 与 Weston 全量流程，另一用户可归档 70 个非私有测试文件。
- 冻结后追加复测发现，运行期间外部替换配置时切换通道可能覆盖高版本或损坏的配置。预览与稳定通道来回切换时，旧请求也可能影响新的结果。Beta.1 只保留标签与构建记录，跳过公开发布。
- Beta.2 修复上述失败。用临时文件模拟更高版本、损坏配置、不可读路径和正常切回，两端重复运行时均保留原有数据。Windows 和 Linux 分别复测取消、拒收迟到结果、错误翻译和限流恢复。没有新增配置格式或后台任务。
- Windows 测试客户端模拟已安装 `0.1.10-rc.1`，通过两个更新通道回放 v0.1.10 官方稳定版的发布元数据、安装包及构建证明，均完成验签和锁定交接。相同文件换用其他标签的证明被拒绝。v0.2.0 的 RC 与正式版顺序另用版本测试和各分发工具确认。该次验证尚未涉及 v0.2.0 正式版安装包。

### [Beta.2 构建与收藏复验](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49516859640)

- Beta.2 的 Linux 测试通过，Windows 托管机的收藏保存测试在 1 秒轮询期限内未读到条目，未公开发布。原测试在本地 Windows 连续运行 40 次均通过，未复现该次超时，无法从原错误判断写盘原因。
- Beta.3 按应用的异步保存和命令完成通知检查结果，从磁盘重新加载目标、标识和修订版，同时核对移动前后文件身份。模拟写入路径被占用，确认报错、保留原文件并能重试。Windows 与 Linux 的三项相关竞态测试分别重复 20 次通过。
- 采用 Alpha.11 旧版源码准备数据，在离线容器从 Alpha.11 升级到 Beta.1 构建，验证两次菜单启动、私密片段隐藏、无额外授权、旧版读取以及卸载保留。见[同格式预览数据测试](../../tests/release/README.md)。

### [Beta.3 构建与索引复验](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49520970935)

- 托管机的 Windows 收藏测试与实际 SeekFS 测试、Linux 全量流程已通过。DZN2 导入 NTFS 偏好后回退到普通扫描的测试超出原先的 5 秒等待时间，未公开发布。原测试在本地 Windows、Linux 各重复 32 次未复现，原日志无法区分扫描和提交延迟。
- Beta.4 为该项测试订阅扫描状态，按其他扫描测试的 15 秒期限等待提交与空闲，另给查询独立的 5 秒期限。比对返回的模式与原因、就绪状态和磁盘清单，再以摘要重开索引并查找目标。Windows 和 Linux 的该项竞态测试各重复 40 次通过。Windows CI 同时运行的 Go 包数量限制为两个，保留全部测试与竞态检测。程序的扫描和搜索时限不变。
- Beta.3 本地 Windows amd64 打包目录中，用临时数据、独立桌面、24 个文本文件运行菜单及其普通权限索引服务。平衡档两次隐藏后同一 SeekFS 进程的工作集分别为 0.48 和 0.47 MiB，私有提交分别为 58.16 和 58.36 MiB。第一次回收后的 4 秒内无新增 CPU 时间或文件写入，出现 3 次缺页。低性能档两次卸载空闲引擎，唤起并查询时能补入新文件。高级档保留卸载选项但关闭内存清理后，两次隐藏均复用原进程。
- 单测启动台时关闭索引服务。在隔离的 Windows 桌面，平衡档隐藏约 23 秒后工作集 4.67 MiB，私有驻留 1.96 MiB，私有提交 123.86 MiB。隐藏后工作集有回升，同期进程读写字节计数未增长。未测长时间静置。
- X11 图形测试的强制渲染设置会影响内存测量。[启动台复测](../../tests/release/README.md)提供默认与指定 Cairo 两种方式。嵌套 Weston 在退出时报告图层警告，经确认测试客户端已退出，单独用 Weston 自带的 `weston-simple-shm` 可复现同一警告。

### [Beta.4 公开测试版](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.2.0-beta.4)

- Windows 托管测试机分别从 v0.1.10 和 Alpha.11 实装升级，验证启动、菜单通信、拒绝降级、重装和卸载。Ubuntu 24.04 的两个离线容器分别从这两个版本升级 DEB，核对设置、原索引、查询结果和卸载保留。DEB 和 RPM 各检查两种架构。用 makepkg 校验源码、从标签构建 x86_64 包并核对版本与内容。
- 两个 Windows 安装包的程序、PE 资源、版本、说明、SDK 示例及许可均核对通过。用实际安装包中的 amd64 程序在独立桌面从 Alpha.11 切换到 Beta.4，核对置顶链接、普通与私密片段、插件和授权。六个原文件摘要一致，MCP 只返回一项已授权链接，没有模板、网址或片段正文。Linux 对应的 DEB 升级和卸载保留检查通过。
- 公开发布后，十个资产的名称、大小和摘要与通过验证的构建一致。用 Alpha.11 标签中的 Windows 更新器匿名发现 Beta.4、跳过已忽略版本、通过 HTTPS 下载，验证工作流、完整标签、证明和摘要，直至锁定安装器交接。测试接管最后的启动动作。稳定通道仍返回 v0.1.10。
- 在 Windows 独立桌面用签署构建中的 amd64 程序和 24 个临时文件，菜单管理普通目录扫描。平衡档两次隐藏后，同一 SeekFS 进程的工作集为 0.55、0.54 MiB，私有提交为 58.59、58.27 MiB。首次回收后观察 4 秒，CPU 时间、缺页、写入字节数均无增长。唤起后可查询并补入新文件。低性能档两次卸载空闲引擎，二次唤起后首次查询含启动客户端约 0.92 秒。高级档关闭引擎清理后不卸载。单独测平衡档启动台，隐藏 23 秒后工作集 3.68 MiB，私有驻留 1.57 MiB，私有提交 126.87 MiB。
- Ubuntu 容器中对发布包测两次显示和隐藏，X11 下平衡档和低性能档的文件名与正文索引映射合计从 32 KiB 驻留降至 0，原 DZN2 服务能复用。高级档关闭清理后保留 32 KiB。平衡档两段 4 秒观察均无 CPU 计时、重大缺页和磁盘读写增长，第二段有 20 次轻微缺页。单测低性能档启动台时，第二次隐藏 10 秒后的 RSS 为 75.86 MiB，强制 Cairo 的对照为 148.96 MiB。此处内存是短测快照，不代表所有桌面或整盘工作负载。

### [RC.1 候选版](rc.1.md)

- 延续 Beta.4 功能、权限及数据格式。新增多选文件从应用窗口拖入独立进程的测试，先取消，再核对两条原生路径、源文件和选择。Windows 使用临时托管桌面上的 OLE。Linux 在 Xvfb 和嵌套 Weston 各运行一次。Wayland 的辅助发送窗口等到点击才复制，防止把上一个发送窗口的选择误当成新数据。
- RC.1 版本资源为 Windows `0.2.0.40001`、DEB/RPM `0.2.0~rc.1` 和 Arch `0.2.0rc1`。本地 Go 1.27.5 的 vet 与竞态检查通过，Windows 有 33 个包运行测试，Linux 容器有 31 个。Ubuntu 24.04、GTK 4.14.5 的完整和快速流程都覆盖 X11 与 Wayland，另以第二个 UID 读取 80 和 71 份测试记录。X11 的双击、粘贴和任务栏检查在 1024×768、1920×1080 各重复两次。
- Windows amd64 独立桌面运行本地打包目录的程序，检查筛选、多选、预览、书签、片段、Lua、菜单退出和更新替换信号。选择器能区分重名、空行和 Esc。两次普通权限 MCP 实索引检查通过。液态玻璃使用浅色、深色的 0% 不透明度和深色的 100% 对照，面板空白区域取样的 Alpha 为 0、0、255。截图能检验应用绘制的图层，最终桌面合成仍取决于系统。
- 在独立临时目录用 24 个文件、普通权限 SeekFS 同时建立文件名和正文索引，暂停后新增一份文件。两次试验分别等 4 秒和 9 秒才请求清理。清理后观察 24 秒、38 秒，系统报告 512、480 次缺页，结束时工作集 2448、2528 KiB。进程读写字节增量均为 0，采样未见该目录的索引映射重新驻留。两次都能复用原进程并在唤起后查到新文件。进程启动约 30 秒时主要是系统库页面增加。只休眠的对照程序同期也有少量系统库页面增加。无法据此归因全部缺页，也不能推断长时间或整盘使用的占用。
- [分支复验](https://github.com/qiyuanhuakai/deziromenu/actions/runs/49528619108)的 Windows 和 Linux 测试均已通过。候选安装包与签署证明只取自完整候选标签对应的工作流。发布前重复两条升级路径、前一预览的数据和授权检查、正常启动与卸载，并核对包内的程序、文档、许可和示例。步骤见[分发复验](../../tests/release/README.md)。本阶段不发布正式版。

### [RC.2 候选版](rc.2.md)

- **版本与升级**　Windows 资源版本 `0.2.0.40002`，DEB 和 RPM 使用 `0.2.0~rc.2`，Arch 使用 `0.2.0rc2`。升级来源为 v0.1.10 和 RC.1。签署、证明复核、拒绝降级与卸载的步骤见[分发复验](../../tests/release/README.md)。本次不调整稳定通道。
- **网格**　`TestLaunchpadDynamicRowsAndLastPageAlignment` 对 920 × 640 的满页核对控件边界。末行控件底部至窗口底边曾有约 139 个逻辑像素，现将这段含翻页器的距离限制在 40 到 66 个逻辑像素之间。另检查不满页时第一项仍在左上方。Windows 独立桌面在 150% 缩放、15 号字下复核了 40 和 64 像素图标，对应 7 列 5 行和 7 列 3 行。另在 X11 中对比 RC.1 与本次构建，使用 47 个测试应用、920 × 640 窗口、舒适密度、15 号字、54 像素图标及 10 字标签，未固定快捷入口。第一页从 7 列 3 行变为 7 列 4 行，截图上末行文字下沿到翻页器上沿的间距从 166 像素降为 33 像素，总页数从 3 页降到 2 页。
- **交互**　`TestPrimaryTabsCommandInputAndLayout` 实际点击顶栏、星标、更多菜单与展开箭头，验证保存、取消、逐字输入及恢复搜索。保存后星标和菜单都应显示「编辑收藏」，按 Esc 只关闭菜单。独立桌面另做 10 轮切换，每次收起都为 1382 × 114 像素，展开为 1382 × 960。一次初始窗口宽度为 1381 像素，首次切换后差异没有累积。`TestLibraryFavoriteAndRelocation` 检查收藏时保留当前查询和选中项，原文件被替换时需重新定位。`TestFavoriteCommandKeepsOneRowAndRoute` 检查原命令和同名收藏合并显示，关键词仍指向收藏。
- **创建与权限**　`TestFavoritesGuidedCreationAndPin` 从指南填入链接和片段、固定、按关键词查找并展开预览。`TestPluginGuideAndBuiltinsThroughControls` 覆盖创建示例项目与内置插件的审查、安装和启用。`TestLiquidGlassControlsRetainTintAndGeometry` 在浅色和深色下分别用 11、16、22 号字、两种已知背景检查按钮像素、尺寸及禁用状态。`TestHistoryActionColumnTracksLocalizedLabels` 以中文、英文和世界语检查操作列宽度、窄窗口换行和无痕开关。
- **桌面验证**　在临时用户数据目录运行 Windows amd64 原生程序及 Ubuntu 24.04 amd64 容器里的 X11 和嵌套 Weston。图形流程包括设置、权限、内置插件、收藏、预览、书签、脚本与目录跳转。该环境无法代替实际桌面上的多显示器、输入法和 ARM64 硬件测试。

### [RC.3 候选版](rc.3.md)

- **版本与升级**　Windows 资源版本 `0.2.0.40003`，DEB 和 RPM 使用 `0.2.0~rc.3`，Arch 使用 `0.2.0rc3`。升级来源为 v0.1.10 和 RC.2。沿用 RC.2 的收藏、权限和索引格式。
- **定位**　在 Windows amd64 独立桌面，用临时用户目录启动、唤起再隐藏启动台。RC.2 安装包即使带 `--no-daemon` 也能复现，隐藏后第 121 秒，私有驻留从 3.06 MiB 增至 16.27 MiB。内存回涨与 Go 1.27.5 的定时回收相符，`GODEBUG=gctrace=1` 记录的空闲回收时刻与缺页峰值一致。当时私有提交量变化很小，进程没有成比例的文件读取。缺页计数包含软缺页。
- **有搜索服务的对照**　在同一机器使用高级档、15 秒引擎清理延迟、保留工作进程、启用任务栏常驻和隐藏后裁剪。普通目录中放入 24 个临时文件，确认按文件名和正文均能搜索，隐藏后再写入一个。关闭诊断日志，分别比较 RC.2 安装包与应用本次修复后的本地构建。RC.2 主进程相邻两次采样中，私有驻留从 5.29 MiB 升到 19.91 MiB，增加 3,986 次缺页，进程读写字节没有增加。修复版在对应时段约 5 MiB。实际数字随应用数量、系统组件、时间和桌面配置而异。
- **较长静置**　另一轮开启回收日志，按高级档隐藏并等待引擎清理，接着观察 950 秒。结束时主进程私有驻留 6.69 MiB，总工作集 17.06 MiB，观察期间该进程的读取和写入字节增量均为零。日志中下一次定时回收出现在唤起时。SeekFS 在结束时私有驻留 4.39 MiB。两次搜索由独立命令行发起，原进程返回已有文件和新增文件共用 156 毫秒。该轮使用相同的 24 个临时文件，没有打开任务栏常驻。
- **两次缺页的区别**　在独立测试进程中用 Windows 的 [GetWsChangesEx](https://learn.microsoft.com/windows/win32/api/psapi/nf-psapi-getwschangesex) 记录触发缺页的指令所属模块。RC.2 关闭引擎时，两分钟峰值中捕获的 1,502 条记录里有 1,482 条来自主程序，多处位于 Go 的 `spanSet.reset`、`tryDeferToSpanScan` 和 `scanblock`。峰值有丢样，不能据此推算所有缺页的比例。RC.3 在启动约 300 秒后仍有一次较小波动。只在后台启动、打开后隐藏、接入搜索并常驻任务栏这三组都能观察到，捕获的指令集中在 Windows 库。后两组的私有驻留在这段时间各增加约 0.7 MiB。单靠缺页无法判断是否发生了跨进程通信。
- **回收边界**　只对 Windows 主窗口进程执行。按原策略清理一次后，用 Go 管理的内存加 8 到 16 MiB 余量作为临时软上限，受原有上限约束。发生内存压力仍会自动回收。唤起、还原或退出时恢复原有设置。高级档关闭「隐藏后主动裁剪工作集」时不进入该策略。Windows 仍可能重新载入系统库，工作集总量包含共享页，和私有驻留不同。
- **回归**　`TestHiddenLimit`、`TestIdleHeapResumeAndReopenDuringCollection`、`TestIdleHeapPreservesExplicitRuntimeSettings` 和 `TestIdleHeapStillCollectsOnAllocationPressure` 检查重复隐藏、重新打开、退出、内存压力和自定义上限。另在独立桌面连做 8 轮快速开关，再在隐藏时执行 36 次版本命令。分档复测方法见 [Windows 启动台静置复测](../../tests/release/README.md#windows-启动台静置复测)。本次数据不代表长期整盘 NTFS 负载或多显示器实机结果。

### [RC.4 候选版](rc.4.md)

- **版本与升级**　Windows 资源版本 `0.2.0.40004`，DEB 和 RPM 使用 `0.2.0~rc.4`，Arch 使用 `0.2.0rc4`。升级来源为 v0.1.10 和 RC.3。配置和索引格式不变。
- **NTFS 日志恢复**　`TestDeziroMenuRecovery` 在临时目录建立映射索引，用模拟卷推进日志起点，验证旧索引仍可搜、恢复成功后能搜到新内容。注入写入失败并在 Windows 上实际占用旧索引文件，验证替换失败后旧索引可重新打开，状态显示错误。`TestIndexingNTFSSnapshotRecovery` 和 `TestPublishedVolumeRecovery` 验证恢复进度、旧条数与错误提示。另在 Windows 对服务运行带并发检测的 `TestDeziroMenuActiveSearchSnapshot`，在写入状态的同时查询。没有重置真实系统卷的 USN 日志。
- **光标与内存**　独立 Windows 桌面中，隐藏窗口后原先约每 530 毫秒会收到一次光标计时消息。释放隐藏窗口持有的键盘焦点后，26 秒观察期间这组消息从 52 至 53 次减少至 0 次。`TestReleaseHiddenFocus` 检查隐藏与重新聚焦。不会因此停止全局快捷键或搜索进程。系统仍可能重新载入共享页。
- **键盘和焦点**　`TestLaunchpadKeyboardViewer`、`TestGridNavigationAcrossSpansAndPages`、`TestFolderKeyboardViewer`、`TestSearchKeyboardViewer`、`TestFavoriteKeyboardViewer` 检查选中项、跨页、文件夹、关闭后原位置和工具栏。`TestViewerTextInputAndIME` 检查输入法、空格、快速输入和关闭预览后继续打字。分别覆盖 Windows 按键后收到字符和 GTK 输入法直接提交文字的情况。
- **预览边界**　`TestIsolatedPreview` 检查文本、文档提取、图片尺寸、压缩包目录、加密与损坏文件。`TestFavoritePreviewUsesSavedRevisionAndHonorsPrivacy` 检查条目修订和私密内容。`TestNativePreviewerIsDeclarative` 验证宿主预览不能调用 Lua。使用 RC.3 内置插件原件做更新演练，确认需要批准替换，更新后旧授权清除、旧入口失效且保留回滚版本。
- **主题与收藏**　`TestResizableDialogsUseDeziroUIRecipe` 检查明暗主题、液态玻璃、云母、亚克力和低性能模式。收藏复用设置侧栏、搜索框和虚拟列表行。`TestFavoritesGuidedCreationAndPin` 检查创建、固定、编辑与保留筛选内容。Linux X11 独立桌面另测 760 × 540、22 像素字号和中英文界面。实机透明度受桌面合成器影响。
- **滑杆交互**　Linux amd64 的并发检查中，原来的 `TestSlidersRapidDragNoFreeze` 曾两次超过 50 毫秒。改用固定标签、独立数值和每次拖动一个计时器后，在同一容器环境分别运行 18 轮计时测试。每轮模拟 100 次连续调整，原实现用时 23.3 至 33.3 毫秒，新实现用时 15.1 至 20.6 毫秒。此项衡量状态更新耗时，不含屏幕合成。`TestSliderSavesFinalValueAndStopsOnClose` 通过模拟时间验证各自的最终值和退出取消。

### [RC.5 候选版](rc.5.md)

- **版本与升级**　Windows 资源版本 `0.2.0.40005`，DEB 和 RPM 使用 `0.2.0~rc.5`，Arch 使用 `0.2.0rc5`。升级来源为 v0.1.10 和 RC.4。沿用安装版索引格式和目录。
- **窗口订阅**　Linux 在启动台首次挂载时出现过等待。界面持锁注册订阅，初始快照和并发更新可能同时写入容量为 1 的队列，回调又在等同一把锁。现改为预先排入一个通知，按需复制最新状态。Windows 上用 `TestSubscribeDuringWindowMount` 配合竞态检查对照 300 轮，旧实现复现 6 次，新实现全部通过。`TestSubscribeWindowShutdown` 和 `TestSubscribeShutdownWhileDelivering` 检查同时退出、等待回调结束、重复取消以及退出后再次订阅。
- **测试环境**　Linux 容器按包依次执行，避免并行编译挤占滑杆计时区间。保留包内并发、竞态检查和 50 毫秒限值。Windows 卸载保护测试改用独立的本地命名管道，同时覆盖三、四、五位进程号。四位进程号的 JSON 对象正好占 64 字节，原先无缓冲的模拟管道会在最后的换行符处互相等待。
- **待机重试**　Windows amd64，用 24 个临时文档启动实际 SeekFS 普通进程，模拟另一进程一直未确认待机。分别运行 RC.4 和 RC.5 开发构建 188 秒。正常进程清理次数从 7 次降至 1 次，两组都能唤回同一进程。在第 5 至 186 秒间每约 200 毫秒取样，累计缺页增量分别为 12,371 和 554 次。后者进程读写字节计数没有增加。缺页计数包括软缺页，不能据此推断磁盘读写量。这个对照只反映重试场景。
- **内存策略**　`TestDeziroMenuStandbyHeap` 和 `TestDeziroMenuStandbyPressure` 检查清理被取消、失败、仅暂停、索引维护、唤回和内存压力。未清理时沿用原来的设置。Windows 仍可能调入共享库页面。
- **模拟卷**　在 Windows amd64 上用 500 万条模拟 NTFS 记录运行 `TestDeziroMenuService`。两轮生成记录并发布索引用时分别为 17.1 和 27.4 秒，峰值工作集均约 788 MiB。待机 162 秒后工作集分别为 7.8 和 15.8 MiB。唤回后首个精确查询分别用时 35 和 38 毫秒，查询后工作集分别为 91.4 和 99.1 MiB。第二轮与跨平台回归同时运行，额外核对清理次数和唤回后的内存上限。测试使用实际索引读写和查询逻辑，未测量物理卷读取、真实日志追赶或复杂模糊查询。
- **查询与卸载**　`TestStandbyRetriesOnlyUnconfirmedWorker`、`TestStandbyRefreshesOnlyOwnedWorker`、`TestStandbyCancelsBlockedProbe`、`TestStandbyUnloadRequiresCurrentWorker` 和 `TestBackgroundSearchRestoresOnlyBorrowedStandby` 覆盖重试、换进程、搜索打断、临时查询和用户偏好。另用真实进程复测不清理、平衡、卸载、前台打断四种情况。
- **便携隔离**　`TestPortableSessionNamespaces` 在不同便携目录间测试授权、发现、唤回和退出，覆盖手动设置普通 IPC 地址的情形。模拟控制器不连接真实特权会话。复测方法见 [Windows 搜索进程待机](../../tests/release/README.md#windows-搜索进程待机)。

### [RC.6 候选版](rc.6.md)

- **版本与升级**　Windows 资源版本 `0.2.0.40006`，DEB 和 RPM 使用 `0.2.0~rc.6`，Arch 使用 `0.2.0rc6`。升级来源为 v0.1.10 和 RC.5。测试步骤与平台边界见[分发测试](../../tests/release/README.md)。
- **搜索和筛选**　Windows SeekFS 和 Linux DZN2 复用同一组文件名、日期、大小和路径样本，检查同名项、排除项、七种排序和连续读取。Windows 另用 500 万条模拟记录检查内存。详细数据见[文件名搜索回归](../backend-verification.md#文件名搜索回归)。
- **界面与插件**　开发构建在 Windows 独立桌面、X11 和 Wayland 上验证选定目录、预览和重新打开。X11 另测全局组合键、失焦收起和后台登录。长文档虚拟列表、示例删除、插件和 Lua 筛选项的测试入口见[功能核对表](feature-audit.md)。

### [RC.7 候选版](rc.7.md)

- **版本与升级**　Windows 资源版本 `0.2.0.40007`，DEB 和 RPM 使用 `0.2.0~rc.7`，Arch 使用 `0.2.0rc7`。升级来源为 v0.1.10 和 RC.6。复测步骤见[分发测试](../../tests/release/README.md)。
- **测试环境**　Windows amd64 独立桌面，用同一台机器对比 RC.6 安装包和 RC.7 开发构建。测试使用独立的便携配置、模拟任务栏宿主、普通权限 SeekFS、24 个文本文件和隐藏后新加的文档。确认任务栏图标附着，测量从隐藏开始的 360 秒，随后唤回，核对文件名、正文和增量，再隐藏。两组均关闭诊断日志。
- **静置对照**　高级档设置 5 秒后清理、保留工作进程。`deziromenud.exe` 的新增缺页从 2,147 次降到 530 次，结束时工作集由 6.87 降到 1.68 MiB。`deziromenu.exe` 由 3,643 次降到 3,144 次，工作集由 13.40 降到 11.31 MiB。平衡档下服务的新增缺页由 2,044 次降到 532 次，主进程由 4,604 次降到 4,083 次。平衡档主进程在隐藏后第 4 至 18 秒不再为到期回收发出读写请求。
- **回收后**　单看第 25 到 360 秒，高级档服务的新增缺页由 1,080 次降到 130 次，进程总 CPU 周期增量由 1,690 万降到 240 万。两版服务在该时段均无进程读写计数增长。主进程在该时段的缺页由 2,586 次降到 2,537 次，CPU 周期增量由 3,140 万升到 4,070 万。主进程的改善更多出现在进入待机的阶段，不能据此认定所有机器、所有档位的 CPU 时间都下降。
- **原生最小化**　在系统排列的任务栏模式使用 Windows 最小化和还原操作，按上述高级档设置，核对最小化后第 30 秒。RC.6 未进入隐藏回收，主进程、普通服务和 SeekFS 的工作集分别为 99.71、16.91、32.46 MiB。本次 Windows 打包目录中分别为 7.71、1.27、1.82 MiB。原来一直驻留的页被释放后，部分页面再次访问会产生缺页。该场景与常规隐藏分开统计。
- **边界**　缺页包括软缺页。任务栏、输入法、图形驱动和其他系统组件仍可能调入页面。以上是单机小目录样本，不能推算真实整盘 NTFS 或其他桌面的内存和 CPU。特权控制器使用独立测试通道和空卷配置验证，不更改已安装的特权服务。
- **回归入口**　`TestReconnectSleepsWhilePanelHidden` 使用虚拟时间验证登录时不可用和重连等待期间隐藏两种情况。五分钟内均无重试，重新显示时只连接一次，失败后恢复前台重试。`TestPauseUntilCancelsOnlyOutstandingRequests`、`TestIdleReleaseOwnership` 和 `TestIdleDoesNotRestartLostDaemon` 检查提前唤回、丢失确认、兼容旧服务和断开后不主动重启。实际进程另测关闭独立服务 8 秒、手动唤回、重新连接及查询。可同时[测量多个进程](../../tests/release/README.md#windows-启动台静置复测)，分别比较回收前、回收后与再次唤起时的读写量、CPU 周期和驻留内存。

### [RC.8 候选版](rc.8.md)

- **主题**　`TestBundledRecipesMatchNativeMIT` 对照 v0.8.0 原始 MIT 文件的 SHA-256，并检查 v0.8.1 能否识别两套配方的浅色和深色模式。`TestNativeThemeLicenseDistributed` 核对组件和配方各自的许可全文。`TestLegacyMaterialsSurviveConfigRoundTrip` 从 TOML 读取旧材质，保存后再读，覆盖 0% 不透明度、自定义字体、紧凑布局和深色。
- **透明度**　Windows 隔离桌面捕获 39 个界面状态。`TestRenderedWindowOpacity` 对照配方检查八张原生截图的窗口边缘和底部。液态玻璃在 0%、50%、65% 和 100% 时，空白处的 alpha 分别为 0、128、166 和 255。平白的深浅色都为 255。`TestSettingsPanelsPreserveNativeOpacity` 检查 0% 时设置卡片的空白处能原样透出红蓝底图。`TestZeroPercentOpacityAlphaAndNoMinimizeButton` 覆盖滑块实时变化及来回切换主题。
- **设置同步**　`TestNativeBackdropFollowsZeroAndPerformance` 检查刷新不透明度时不会触发滑块延迟保存。`TestSettingsWatchSeparatesModelChangesAndEdits` 覆盖同一帧内先同步、再手动修改及改回原值。`TestSlidersRapidDragNoFreeze` 连续修改四个滑块各 100 次，核对字号、图标大小、名称长度和不透明度分别保存的值。
- **系统模糊**　Windows 用隐藏的测试窗口检查系统是否接受开启和关闭模糊的请求。X11 在 Xvfb 上用另一个客户端读回窗口的模糊区域属性。Wayland 使用透明表面。截图验证应用绘制的颜色与透明度，桌面实际模糊效果取决于合成器。`TestWindowFollowsAccessibilityWithoutChangingGlass` 检查高对比度、减少透明效果和恢复原设置。
- **启动台与底栏**　Windows 的测试开始菜单和 Linux 的临时应用目录覆盖新增、改名、删除及隐藏后唤回。对要求管理员权限的程序用测试清单复现错误 740，并测试取消、参数与工作目录。未运行用户自己的第三方程序。底栏覆盖三种界面语言、11 至 22 像素字号与 480 至 1400 的布局宽度。
- **搜索**　以下是本轮后端改动在开发构建与 RC.7 之间的本地对照。Windows 的普通目录包含 16,000 个文件和 400 篇正文。八轮交替查询的中位耗时，文件名 `report` 由 57.1 ms 降至 16.0 ms，正文 `findtext` 由 222.8 ms 降至 105.3 ms。单字符 `r` 复测由 18.0 ms 增至 19.3 ms，正文全部就绪时间没有显著改善。Linux 在 85,624 个条目的四轮建库中，累计分配量由 193.6 MiB 降至 109.6 MiB。累计分配量与常驻内存不同。这些样本不能预测真实整盘 NTFS 或其他机器的性能。

### [v0.2.0 正式版](../releases/v0.2.0.md)

- `TestCompactWindowClose` 在宽 760、高 76 的置顶窗口使用 22 px 字体。普通紧凑搜索和临时悬浮搜索都只显示一个可点击的窗口关闭按钮。再次唤起时保留偏好，临时查询结束时恢复原搜索词。
- `TestGlassIndexStatusBadge` 在浅色液态玻璃窗口不透明度为 0% 时，分别验证索引进行中和就绪的背景颜色、无障碍状态和文本数量。窗口自身的底色由 `TestRenderedWindowOpacity` 另行检查。
- [安装与升级测试](../../tests/release/README.md)覆盖稳定版与最后一个候选版的升级路径。Windows 使用 GitHub 托管 runner 验证实际安装、降级保护和卸载。Linux 使用离线容器和隔离用户数据。ARM64 覆盖交叉构建和包内容检查，未在实机运行。
