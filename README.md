# DeziroMenu

Windows 11 和 Linux 上的原生启动台、文件名与正文搜索。支持 amd64 和 arm64。界面采用 Go、MyGo Native 和 DeziroUI v0.8.4，使用 `mygo_nowebview` 构建。

[v0.2.0 正式版](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.2.0) 提供 GitHub Actions 签署的构建证明和 SHA-256 清单。Windows 安装包没有 Authenticode 发布者签名。打包与签名说明见 [安装指南](packaging/README.md)，更新内容见 [变更日志](CHANGELOG.md)，后端测试方法见 [后端验证记录](docs/backend-verification.md)。

## v0.3.0-rc.3 预览版

[下载候选版](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.3.0-rc.3) · [发行说明](docs/releases/v0.3.0-rc.3.md) · [8 个内置工具与示例](docs/plugin-sdk/tools.md) · [静置与唤回实测](docs/benchmarks/v0.3-idle.md)

RC.3 减少了 Windows 任务栏常驻和 SeekFS 待机时的内存回涨。启动台复用已排序的应用目录。在高级模式下启用「空闲后销毁渲染窗口」后，窗口会立即隐藏，连续空闲达到设定时间才释放，短时间内重新唤出可复用窗口。

在「设置 → 外观与语言 → 材质主题」切换到 **澄湾** 或 **折页**。澄湾采用蓝绿色调、胶囊搜索框和浮动卡片。折页使用纸张底色、细分隔线和下划线标签。升级会保留原有主题、深浅色与不透明度设置。

在「设置 → 脚本与插件」查看源码、安装并启用工具。在搜索结果中右键或按 Ctrl+K，可以批量改名、复制相对路径或生成图片副本。在命令页输入 `text` 整理清单或比较两组数据，输入 `paths` 批量转换路径或生成 Markdown 链接、CSV 清单。已有的工具可在内置目录中审查更新。

Windows 用户可在「软件更新」加入预览通道。稳定通道仍使用 v0.2.0，关闭预览不会自动降级。

## v0.2.0 使用指南

[Windows x64](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0/deziromenu-0.2.0-windows-amd64-setup.exe) · [Windows ARM64](https://github.com/qiyuanhuakai/deziromenu/releases/download/v0.2.0/deziromenu-0.2.0-windows-arm64-setup.exe) · [Linux 安装](packaging/README.md#linux) · [发行说明](docs/releases/v0.2.0.md) · [各平台验收记录](docs/preview/verification.md) · [升级验证步骤](tests/release/README.md)

在启动台、搜索和收藏中用方向键选择，再按空格打开[全预览](docs/file-integrations.md#传输和预览)。预览中用方向键切换，空格或 Esc 关闭。输入查询时可照常打空格，按 ↑ 或 ↓ 进入结果区。收藏左侧按分类筛选，右侧可搜索、固定和编辑。二级窗口跟随当前 DeziroUI 主题。

Windows 上，NTFS 日志缺口恢复期间仍可搜索可用的旧快照，修复进度显示在索引状态中。隐藏窗口后，文件和正文搜索进程分别确认待机。平衡模式保留进程，避免反复清理和重新加载。便携版的特权会话和索引与安装版分开。复测方法见 [Windows 静置检查](tests/release/README.md#windows-启动台静置复测)。

顶栏可切换「搜索」「启动台」「收藏」「命令」。在综合搜索输入 `>` 也能查找命令。按 Ctrl+K 打开当前结果的操作菜单。选择「紧凑搜索」会立即收起面板，按 ↓ 或点击右侧箭头展开。点击最右侧的 × 隐藏窗口，托盘和全局快捷键继续可用。详情见 [命令指南](docs/commands.md) 和 [预览升级与权限边界](docs/adr/008-command-service-and-release.md)。v0.1.10 和 v0.2.0 预览版都可升级到 v0.2.0 正式版。关闭预览通道不会自动降级。每次手动「检查更新」都会重新联网。预览通道访问 GitHub 接口受限时会尝试官方发布订阅，下载后仍核验校验和与构建证明。应用运行期间请避免替换配置文件，恢复备份前先退出。

- [文件操作与目录集成](docs/file-integrations.md)涵盖文件引用、批量选择、预览、临时目录浏览，以及对话框跳转的手动方式。
- 在「收藏」管理[快捷链接和书签](docs/quicklinks.md)、[文本片段](docs/snippets.md)、保存的搜索、常用文件和命令。星标可以直接收藏选中的结果，图钉将常用项放在启动台顶部。
- 在「命令」运行常用操作。在「设置 → 脚本与插件」创建 [Lua 命令](docs/plugin-sdk/lua.md)和管理[插件](docs/plugin-sdk/README.md)。「创建指南」提供四类示例和插件项目模板。
- [本地 MCP 服务](docs/mcp.md)按授权公开数据。[独立选择器](docs/selector.md)从标准输入读取一组选项，原样返回所选文字。
- 在「设置 → 历史与数据」选择「查看诊断」，检查索引进程、插件、预览和 MCP 的状态。在「设置 → 性能」选择资源释放策略。

### 搜索、预览和插件

搜索框旁可[指定目录](docs/file-integrations.md#搜索指定位置)，在「设置 → 搜索筛选栏」控制按钮。任务栏常驻时，Ctrl+Alt+空格唤出[临时悬浮搜索](docs/commands.md#单独唤出悬浮搜索)。收藏含三个可删除的示例。长文本预览使用连续滚动，可切换 Markdown、SVG、Typst 和 JSON 的源码与渲染视图。

在「设置 → 脚本与插件」管理插件，内置目录保留全预览，新增[离线科学计算器](docs/plugin-sdk/README.md#离线科学计算器)。插件和脚本可以[添加或隐藏筛选项](docs/plugin-sdk/manifest.md#搜索筛选栏)。[功能核对表](docs/preview/feature-audit.md)列出各阶段的可用入口与限制。

### 外观、启动台与索引

- 「设置 → 外观与语言」提供平白、液态玻璃、澄湾和折页。平白是新安装的默认主题。旧版「跟随系统」材质和「云母」转为平白，「亚克力」转为液态玻璃。深浅色和已保存的不透明度不变。
- 启动台自动刷新新增、改名和移除的应用。Windows 手动启动要求管理员权限的程序时，会转交系统请求授权。
- 搜索底栏按窗口宽度和字号调整，完整快捷键与索引信息可悬停查看。NTFS 授权、打开文件和移除应用等确认框跟随主题。
- 减少 Windows SeekFS 和 Linux 本地引擎在索引和查询时的临时分配。[测试范围与限制](docs/preview/verification.md#rc8-候选版)

## 使用

- 双击 Ctrl 打开搜索，双击 Alt 打开启动台。可以在设置中改为长按或组合键。X11 使用 XInput 2 识别双击和长按，无需 root。Wayland 或桌面环境未提供全局快捷键时，可绑定 `deziromenu --search` 和 `deziromenu --launchpad`。
- 按 Tab 在搜索和启动台之间切换。要恢复焦点导航，可在“启动与快捷键”中关闭此选项。
- 在“外观与语言”中设置字体大小和界面密度。性能页默认选择“平衡”，窗口隐藏 15 秒后清理空闲缓存，保留搜索进程和窗口。
- “低性能”减少动画、模糊、阴影和图标预加载。窗口隐藏 3 秒后释放搜索缓存，Windows 还会卸载空闲搜索进程。全局快捷键和启动窗口继续可用。下次文件搜索需要重新加载索引。
- “高级”允许单独设置界面效果、缓存清理、后台裁剪时间（1–86400 秒）和 Windows 搜索进程卸载。配置自动保存，切换预设仍保留自定义参数。
- 搜索框为空时，“综合”和“文件”优先展示最近文件。没有可用记录时会尝试从已索引的个人目录中获取“最近修改”。隐私模式和关闭历史记录都会隐藏这两组结果。
- 搜索结果使用“应用、文件、目录、正文”标签区分类型。正文搜索只在正文范围内进行。
- 启动台中，把应用拖到另一个图标中央可创建文件夹，拖到文件夹中央可加入。拖到图标两侧调整顺序，拖到页码或翻页按钮跨页移动。固定应用优先显示。调整窗口或图标大小后会重新分页。
- 点击小文件夹打开主题宫格，点击大文件夹中的图标直接启动应用，点击文件夹名称查看全部。右键子图标可移出文件夹，也可以拖到展开面板底部移出。
- 右键手动应用可从启动台移除入口，磁盘文件不会删除。系统应用可以隐藏，在“已隐藏的应用”宫格中选择后恢复。
- 四种主题都可跟随系统深浅色，也可指定浅色或深色。液态玻璃使用配方原色，窗口不透明度默认为 65%，调至 0% 时关闭窗口底色与系统模糊。控件保留各自的样式，实际模糊效果取决于桌面合成器和系统设置。支持简体中文、英文和世界语。
- 澄湾与液态玻璃共用不透明度设置。澄湾在 0% 时清除窗口底板，在 100% 时使用实色。中间值调节配方底色的强度。桌面无法提供模糊时，中间值回退到实色。低性能模式和系统减少透明度设置会使澄湾保持实色。折页和平白隐藏滑块，切回透明主题可继续使用原值。
- Windows 的“启动与快捷键 → 常驻任务栏”支持左侧、中间、右侧、拖动定位和系统排列。固定位置会在各显示器已有的任务栏上独立寻找空位，主任务栏空间不足时退回系统排列。点击图标打开搜索，右键打开启动台。系统排列由 Windows 管理。
- X11 可在提供工作区边界的面板上选择左、中、右或拖动定位。自定义图标覆盖在面板上，若挡住已有按钮，可拖到空位或选“系统排列”。Wayland 或无法识别面板时自动使用系统排列。
- 登录启动使用 `--background`。关闭面板会保留热键和托盘入口，托盘“退出”会结束应用。

## 索引和权限

首次启动可直接搜索和启动应用。文件索引范围由你在“设置 → 搜索位置与索引”中添加。升级后保留已有搜索位置。正文需要选择目录并启用，支持纯文本、HTML、PDF 和 Office Open XML。索引配置支持仅文件名、仅正文或两者并用。暂停位置会隐藏它的命中，恢复时核对期间的文件变化。清除正文索引会关闭相应正文任务，保留目录选择和原文件。

| 选项 | Windows | Linux |
| --- | --- | --- |
| 自动 | 固定 NTFS 卷优先使用提权的 seekfs。未授权的整盘位置只搜索可用的个人目录，并显示覆盖范围 | 普通目录扫描 |
| 普通目录扫描 | 普通用户权限的 seekfs 目录索引和监听。明确选择整盘会扫描整盘 | DZN2 文件名索引、inotify 和增量合并 |
| NTFS 特权加速 | seekfs 读取卷元数据并跟进 USN 变更。不可用时显示回退原因 | 导入的该选项会回退到目录扫描 |
| 正文 | 仅普通权限的 seekfs 服务处理所选目录 | 用户进程调度隔离的 `deziromenu-extractor` |

覆盖安装完成后，安装器会通知旧的专用提权会话退出。Windows 首次显示面板时检查特权会话。没有可用会话时，先在应用内询问是否启用 NTFS 加速，只有点击“是”才会请求 UAC。选择“否”或关闭后本次运行不再询问。后台自启时不弹窗。可在索引设置中手动重试。当前源码版在退出时释放索引工作进程，默认保留提权会话以复用授权。勾选“退出时停止本应用启动的特权服务”后也会关闭该会话。外部安装的 seekfs 服务由其所有者管理。

面板隐藏后，Windows 会先暂停专用 seekfs 服务的日志回放和正文处理。后台裁剪时间控制缓存释放和可选的进程卸载。再次搜索会唤醒服务并继续同步。Linux 空闲回收会释放只读文件名及正文索引的驻留页，后续查询按需读取。正在构建或查询的索引会跳过这次映射回收。

Windows 首次切换会保留旧配置和 DZN2 文件，导入目录、规则和暂停状态，并由 seekfs 创建自己的缓存。旧版整盘正文没有指定目录时，需在设置中重新选择明确的正文目录。新版不会启动旧版 NTFS 助手。详见 [ADR-007](docs/adr/007-platform-indexing.md)。

## 命令行

```sh
deziromenuctl sources list --json
deziromenuctl sources add --mode directory_walk --content ./docs
deziromenuctl search --scope files --query "report ext:pdf"
deziromenuctl search --scope content --query "design"
deziromenuctl index status --json
deziromenuctl diagnostics --json
```

可用 `sources update --source <id> --names=false --content=true` 切换到仅正文。`content configure --source <id> --enable=false` 会保留其他正文设置。`content clear --source <id>` 清除该位置的正文，不指定 `--source` 会作用于所有位置。

## 已知限制

- 在文件结果上按 Ctrl+K 选择「跳转到目录」后，可以复制目录路径，或在文件管理器打开。Windows 与 Linux 的打开和保存对话框仍需手动切换目录，应用不会替你提交对话框。
- 将片段粘贴到原窗口需要手动开启。Wayland 或无法确认原窗口时只复制。X11 目标应用仍可能拒绝粘贴。全局快捷键和面板按钮的可用性取决于桌面环境。
- 脚本和插件不随应用提权。Windows 请用普通权限启动菜单，NTFS 加速由独立进程承担。MCP 默认只提供版本和能力，查看内容及调用命令需要各自的授权。
- ARM64 版本已交叉构建并检查包内容，尚未在 ARM64 设备运行。Linux 桌面检查在 Xvfb 与 Weston 容器中完成，具体文件管理器、输入法和系统托盘的兼容性可能不同。

## 构建与验证

需要 Go 1.27.5 或支持自动下载该工具链的 Go。Linux 图形环境需要 GTK 4.14 以上。Windows 开发构建要把 `seekfs.exe` 放在 `deziromenud.exe` 同一目录，完整打包脚本会自动处理。

```sh
make build
go vet -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```

[Windows 构建脚本](scripts/build_seekfs.go) 校验 [seekfs v1.12.1](https://github.com/holdfast-labs/seekfs/tree/v1.12.1) 模块摘要，在临时目录加入服务集成代码。Windows 测试会构建并运行隔离的 seekfs 服务。Linux 不需要下载 seekfs。详见 [CI 工作流](.github/workflows/ci.yml) 和 [第三方许可](THIRD_PARTY_NOTICES.md)。

### Linux 容器测试

在仓库根目录运行。PowerShell 入口会构建镜像并把结果写到 `dist/linux-verification`。

```powershell
.\tests\docker\run-linux-tests.ps1 -Profile full -Display all
```

也可用 Docker 命令。镜像构建需要网络，测试时只读挂载仓库，使用容器内的两个普通用户和独立显示会话。

```sh
docker build -f tests/docker/Dockerfile.linux-test -t deziromenu-linux-test:020 .
docker run --rm --network=none -v "$PWD:/workspace:ro" \
  -e TEST_PROFILE=full -e TEST_DISPLAY=all deziromenu-linux-test:020
```

`TEST_PROFILE` 可用 `quick`（默认，Go 短测试）和 `full`。`TEST_DISPLAY` 可用 `x11`（默认）、`wayland` 和 `all`。X11 使用 Xvfb，Wayland 使用 Weston。完整测试在 X11 与嵌套 Weston 中分别核对文件拖放、取消和剪贴板传输。运行界面检查无需挂载日常桌面、真实的索引目录或用户主目录。容器不能完整复现各桌面的托盘、输入法、系统快捷键授权和文件管理器行为。

[历史版本](CHANGELOG.md) · [回归测试索引](docs/ci-regression-policy.md) · [设计记录](docs/adr/) · [早期版本验收记录](docs/verification-report.md) · [基准数据集](docs/benchmarks/manifest.md)

## 许可

DeziroMenu 自 v0.2.0-rc.8 起采用 [MITNC-1.0（MIT + NO CLAUDE）](LICENSE)，标识为 `LicenseRef-MITNC-1.0`。请阅读其中的排除条款。

本版按 MITNC-1.0 使用 [DeziroUI Native v0.8.4](https://github.com/qiyuanhuakai/deziro-ui/blob/v0.8.4/packages/ui-native/LICENSE) 及其[澄湾和折页主题](https://github.com/qiyuanhuakai/deziro-ui/blob/v0.8.4/docs/native-skins.md)。[平白和液态玻璃](internal/ui/mygo/themes/LICENSE)使用 v0.8.0 的原始 MIT 配方，由新版组件库[自动匹配控件](https://github.com/qiyuanhuakai/deziro-ui/blob/v0.8.4/packages/ui-native/README.md#use-an-original-theme)。SeekFS、其他第三方依赖和单独声明许可的插件示例按各自的许可分发。详见[第三方声明](THIRD_PARTY_NOTICES.md)。
