# 后端与桌面验证记录

2026-12-13 · 本地预览版 0.1.6 · Go 1.27.5

在 Windows 11 x64 和 WSL2 Ubuntu 的 Linux 文件系统内测量。以下均为单机样本。Windows 使用普通用户权限，没有弹出真实 UAC、替换已安装版本、停止原有提权进程或修改证书信任库。ARM64 完成构建及包内文件检查，未在 ARM64 主机运行。

## 版本和进程归属

| 场景 | 实际承担索引的进程 | 退出行为 |
| --- | --- | --- |
| Windows 普通扫描、正文 | 普通用户的 `seekfs.exe service`，由 `deziromenud.exe` 对接界面和命令行 | GUI 所有的普通后台随应用退出 |
| Windows NTFS | 提权的 `seekfs.exe service`，由独立的 `deziromenud.exe seekfs-session` 控制卷选择和进程生命周期 | 默认留在本次登录会话。仅勾选“退出时停止本应用启动的特权服务”才随应用退出 |
| 外部 seekfs 服务 | 已运行的服务，按其已有配置查询 | 应用不改配置、不停止 |
| Linux | `deziromenud` 的 DZN2、inotify、增量和正文索引 | 正文按需使用 `deziromenu-extractor`，空闲后回收工作进程 |

Windows 主实例在取得单实例锁后探测特权服务，缺少时请求一次 UAC。拒绝后不会在后台循环申请。手动重试入口在索引设置。仅有普通服务时仍会申请提权，登录时的后台启动也遵循这条规则。独立调试 IPC、`--no-daemon`、截图和退出命令不申请。服务未就绪时自动模式会标明回退覆盖范围。初次切换保留旧数据，迁移逻辑位置和策略，Windows 会生成新的 `.gsi` 文件。详见 [ADR-007](adr/007-platform-indexing.md)。

## Windows 大卷模拟

通过 [集成测试](../scripts/seekfs_service_test.go.in) 生成 4,648,042 条模拟文件系统记录。替代输入为内存中生成的卷记录，执行 seekfs 的真实索引写入、映射加载、六种排序、子树校验和查询。对照取自 [seekfs v1.12.1](https://github.com/holdfast-labs/seekfs/tree/v1.12.1) 的低内存写入和读取路径。只测索引进程，未计 GUI、桥接进程、控制进程或真实磁盘枚举与 USN 回放。这里无法推算本机旧版特权进程的实际 CPU 成因或节省比例。

| 指标 | seekfs 原始写入路径 | 本项目托管的 seekfs |
| --- | ---: | ---: |
| 建库耗时 | 17.92 秒 | 18.55 秒 |
| 建库峰值工作集 | 2,073 MiB | 1,770 MiB |
| 索引文件 | 888.2 MiB | 1,012.3 MiB |
| 空闲 30 秒后 Go 堆 | 125.4 MiB | 1.1 MiB |
| 空闲 30 秒后工作集 | 665.3 MiB | 1.2 MiB |
| 空闲 30 秒后私有提交 | 204.5 MiB | 80.5 MiB |
| 30 秒内累计 CPU 增量 | 0 毫秒 | 62.5 毫秒 |
| 空闲后第一条精确查询 | 4 毫秒 | 28 毫秒 |

对照中的逆排序表在加载时重建，七列共约 124 MiB。托管服务使用 seekfs v9 既有的双列排序段，把逆序表一同写入并由读取器映射。每次查询或加载后延迟回收，等待至少 15 秒空闲，连续两次回收至少间隔两分钟。状态探测不会触发回收。正在建库、检索或处理正文时会延后。

工作集可随分页立即回升。此次空闲后的第一条查询让工作集恢复到 82.3 MiB。较小的常驻堆换来了更大的磁盘文件和较慢的首次查询。模拟输入没有持续的磁盘写入负载，两个版本在这个场景下都没有呈现持续高 CPU。主要风险仍是大卷首建峰值及真实 USN 事件负载。

复测命令需要足够的临时磁盘空间和可用内存。移除两个环境变量可改用小规模功能测试。

```powershell
$env:DEZIROMENU_TEST_ROWS = '4648042'
$env:DEZIROMENU_TEST_IDLE_SECONDS = '30'
go run ./scripts/build_seekfs.go -check-service -out dist/seekfs-check.exe
```

## 普通扫描和正文

使用 [check_idle.py](../scripts/check_idle.py) 对打包产物做隔离实测。创建 200 个目录，每个目录含 100 个 11 字节的文本文件，加上根目录共 20,201 条。正文组只选择第一个目录。首次就绪从提交位置开始计时，到状态和阶段均就绪为止。随后立即核对文件名命中，正文组额外验证 100 个提取结果和真实正文命中。完成查询后等两秒，取两次相隔 30 秒的诊断值。停机时新增一个文件，重启后验证旧结果和新文件都能查到。

Windows 结果为普通权限桥接进程与 seekfs 的合计，私有内存为私有提交。Linux 结果为 `deziromenud`，私有内存来自 `smaps_rollup` 的 Private_Clean 与 Private_Dirty。工作集为 Windows 工作集或 Linux RSS。两平台定义有差别。累计 CPU 是进程消耗的处理器时间，两次采样相减，单位为毫秒，含诊断调用开销。0 表示本次采样精度内未见增长。

| 平台和索引 | 首次就绪 | 空闲工作集 | 私有内存 | 30 秒 CPU 增量 | 重启就绪 | 重启后可查新增文件 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Windows 文件名 | 1.656 秒 | 22.53 MiB | 114.70 MiB | 0 毫秒 | 1.172 秒 | 1.266 秒 |
| Windows 文件名与正文 | 2.484 秒 | 23.66 MiB | 118.43 MiB | 0 毫秒 | 1.063 秒 | 1.203 秒 |
| Linux 文件名 | 0.226 秒 | 10.41 MiB | 10.40 MiB | 9 毫秒 | 0.060 秒 | 0.178 秒 |
| Linux 文件名与正文 | 0.279 秒 | 11.27 MiB | 11.26 MiB | 8 毫秒 | 0.060 秒 | 0.238 秒 |

普通模式没有观察到空闲忙循环。Windows 的另几轮采样合计约 0–16 毫秒 CPU。旧版自研 Windows 文件名引擎在同规模单进程测试中私有提交约 50 MiB。切换到独立 seekfs 服务增加了进程开销，尤其是私有提交和小目录首次建库耗时。Linux 独立采样还确认空闲时正文工作进程已退出。初始扫描、冷启动核对和大量变更期间的用量会更高。以上数字不含界面。

```powershell
python scripts/check_idle.py dist/win-stage-amd64
python scripts/check_idle.py dist/win-stage-amd64 --content
```

```sh
out=$(mktemp -d)
dpkg-deb -x dist/deziromenu_0.1.6_amd64.deb "$out"
python3 scripts/check_idle.py "$out/usr/bin"
python3 scripts/check_idle.py "$out/usr/bin" --content
```

## Linux 专项检查

- 持久化 DZN2 启动时直接提供缓存查询。后台遍历同时核对离线改动并登记 inotify，未变化的树保留原分片。覆盖监听开关、目录改名、移出与移回、暂停、恢复和重启。
- 覆盖 35 个位置、重叠目录、删除后回落到 32 个以内的成员表、超过 64 层的路径、含反斜杠的合法 Linux 文件名，以及 5 万条基础记录上连续 500 个变更的合并。
- 仅正文的候选记录不会出现在文件名结果中。测试覆盖全局与单目录排除、禁用和清除、无效配置回滚、极小队列背压、提取时暂停、重启后续处理，以及旧正文倒排数据保留。
- 实测曾发现最后一份文档提取后、索引提交前可能报就绪。现在 `state=Ready` 表示已有文件名快照可查，`stage=extracting` 或 `stage=committing` 期间的正文查询会标记仍在构建。只有 `stage=ready` 才表示正文快照也已发布。覆盖进度事件和轮询，在可见搜索页完成后只更新一次临时结果。发布时序与界面刷新竞态测试连续通过 12 轮，额外 6 轮 Linux 批量正文与离线恢复验证通过。

## 界面与常驻

- Windows 11 在红蓝双色底图上实测透明窗口。浅色背景两侧分别为 `#f73232` 和 `#3333f8`，深色分别为 `#c6080a` 和 `#0404dc`。失焦、调整尺寸和隐藏再显示时仍能区分两侧颜色。没有调整系统透明设置。
- 使用独立便携目录和 `--background --no-daemon` 验证界面进程。图标启动后没有创建面板。工作集从约 52.1 MiB 降至 1.0 MiB，私有提交约 63.8 MiB。打开面板再隐藏 30 秒后，工作集 6.1 MiB、私有提交 122.5 MiB、累计 CPU 增量约 16 毫秒。左右键都能打开对应界面，连续五次关闭重开后各次隐藏的私有提交约 125–126 MiB。释放窗口后 Windows 仍保留图形和运行时分配，工作集低不代表所有提交已释放。
- 实机任务栏测试在 2560×1600、150% 缩放下验证位置与避让。左、中、右、自选位置使用应用绘制的独立图标，避开已有系统控件，目标处有按钮时会偏移。系统排列使用原生窗口按钮，[Windows 管理系统固定交互](https://learn.microsoft.com/en-us/windows/apps/develop/windows-integration/pin-to-taskbar)。
- 启动台测试覆盖 307 个混合项目在不同大小和网格间重排，每个项目只出现一次。2×2 文件夹占用矩形格，缩略图、标签、翻页和打开操作共用布局。空查询显示最近文件，缺记录时尝试最近修改。测试覆盖系统最近记录、私人条目、禁用历史和隐私模式。
- 在 Ubuntu 24.04.5 以 Xvfb、独立 D-Bus 会话、软件渲染和临时用户目录运行图形程序。搜索、启动台、文件夹、设置和诊断共生成 14 张截图。同一操作中 GTK 的 `gtk_widget_get_parent` 警告从 50 次降至 0 次，滑块的主题读取警告消失。隔离会话仍有桌面门户和 GVfs 环境提示。自动测试检查选项的无障碍角色，以及连续拖动不透明度时的控件标识和值。
- 诊断页按进程显示 PID、工作集、私有内存和累计 CPU。在同一轮独立采样中，普通 seekfs 工作集为 62.18 MiB，私有提交 93.16 MiB，和 Windows 进程计数器一致。诊断页显示某一时刻的数据，不能将打开界面时的读数当成空闲样本。

## 测试与交付边界

Windows 和 Linux 分别通过以下检查。Windows 的 [seekfs 测试](../internal/engine/seekfs/engine_windows_test.go) 会启动隔离的实际服务，覆盖目录查询、正文、权限、缓存、恢复和取消。大结果集合并有 10,000 个候选的预算，超限会报告部分结果。Linux 专项测试在 WSL2 的 ext4 目录执行。没有在独立 Linux 桌面验证所有合成器和全局快捷键。

```sh
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
go vet -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
go mod tidy -diff
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 .github/workflows/ci.yml
```

两个 Windows NSIS 安装包均通过 7-Zip 完整性检查，各包四个程序和五个随附文件逐字节核对，八个 PE 文件的架构、图标和版本资源通过检查。两个 deb 已解包并核对可执行架构，Linux amd64 通过包内二进制验证。没有实际安装或卸载。Windows 本地包未签名。更新器已测试拒绝哈希正确但签名不可信的安装程序，并用系统信任的已签名样本验证通过，未执行样本。

正式发布还需在已授权的测试环境验证真实 UAC 同意与拒绝、NTFS 卷首次构建及 USN 追赶、旧版本安装升级和签名发布。跨应用退出的提权进程属于当前登录会话，系统注销时会结束。GitHub 构建证明与 Windows 发布者信任分别配置，见 [安装和签名说明](../packaging/README.md)。
