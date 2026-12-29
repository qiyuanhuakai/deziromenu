# 稳定版与预览版升级复验

每个已发布版本使用独立目录，目录名不带 v。先核对两个目录中的官方工作流、完整 tag、签名证明及清单。Windows 上的 `TestAttestedRelease` 还会用应用自己的更新验证器检查每个文件和三个拒绝样例。在 amd64 上还会从版本发现运行至安装器交接，用进程内传输回放真实文件，拒绝错名、错标签、错摘要、落盘后损坏与预览通道关闭。只替换启动安装器的最后一步，验证时不会退出当前程序。可用 `DEZIROMENU_RELEASE_META` 指定 GitHub `releases/tags/v<版本>` 返回的完整 JSON 文件，`DEZIROMENU_UPGRADE_FROM` 指定来源版本。未发布构建使用相同格式的本地元数据。所有检查完成后再执行安装包或构建配方。

针对已经发布的稳定版，还会把测试客户端的当前版本设为与之同系列的假定 `rc.1`，分别经稳定和预览通道校验到锁定安装包交接。目的版本的元数据、安装包和证明来自实际发布。跨通道替换标签必须被拒绝，即便文件名和摘要完全相同。对 v0.2.0 设置 `DEZIROMENU_UPGRADE_FROM=0.2.0-rc.8` 可验证从最后一个候选版升级。

```sh
set -eu
# 按需更换来源版与目标版。
prev=0.3.0-rc.3
cur=0.3.0-rc.4
repo=qiyuanhuakai/deziromenu
for v in "$prev" "$cur"; do
  (cd "bundles/$v"
   gh attestation verify SHA256SUMS.txt --repo "$repo" \
     --source-ref "refs/tags/v$v" --signer-workflow "$repo/.github/workflows/ci.yml" \
     --deny-self-hosted-runners --bundle "deziromenu-$v.sigstore.json"
   sha256sum -c SHA256SUMS.txt)
done
curl -fsSL --retry 3 "https://github.com/$repo/archive/refs/tags/v$cur.tar.gz" -o "bundles/$cur.tar.gz"
docker build -f tests/docker/Dockerfile.linux-test -t deziro-check .
docker run --rm --network=none --user root \
  -e DEZIROMENU_DISTRIBUTION_TEST=1 -e PREV="$prev" -e CUR="$cur" \
  -e SOURCE_ARCHIVE=/tag.tar.gz -v "$PWD/bundles/$cur.tar.gz:/tag.tar.gz:ro" \
  -v "$PWD/bundles/$prev:/old:ro" -v "$PWD/bundles/$cur:/new:ro" \
  -v "$PWD:/workspace:ro" deziro-check bash /workspace/tests/release/linux-packages.sh
```

- 容器使用 root 安装、升级和卸载 DEB。应用、索引、Xvfb、插件校验与包检查均由 UID 1050 执行。最小 Ubuntu 镜像默认排除文档，测试在 dpkg 命令中明确保留本包的 `/usr/share/doc/deziromenu/*`。
- 旧版生成一个带中文路径的实际索引，升级后比较原文件摘要和查询所得的来源、条目标识。卸载后验证索引与用户数据保留。旧设置样例由 v0.1.10 的存储代码生成，只在测试时更新历史日期以免过期。
- DEB 和 RPM 按两种架构检查元数据、ELF、构建标记、许可、文档和示例。仅 AMD64 会实际启动。Arch 使用 makepkg 校验签名清单涵盖的配方、源码摘要与 SRCINFO，在 Ubuntu 中跳过发行版依赖解析，离线构建后用 pacman 检查 x86_64 包。此流程不覆盖 RPM/Arch 桌面安装。
- Windows 的 `windows-upgrade.ps1` 仅在一次性 GitHub Windows runner 上运行。`previous` 填入上个公开版本。先验证来源包，再分别从 v0.1.10 和 `previous` 指定的版本升级，验证设置、CLI、菜单、选择器、降级拒绝、重装期间的 MCP 退出和卸载。安装测试使用临时目录，不需要修改开发者的系统。

## 预览版收藏、插件和权限

可额外检查从稳定版或预览版升级到同一存储格式的后续版本。用上面的流程分别对两个版本验签、核对清单并构建镜像，再在新的离线容器内执行。下面以 v0.3.0-rc.3 升级到 v0.3.0-rc.4 为例。

```sh
set -eu
prev=0.3.0-rc.3
cur=0.3.0-rc.4
repo=qiyuanhuakai/deziromenu
curl -fsSL --retry 3 "https://github.com/$repo/archive/refs/tags/v$prev.tar.gz" -o "bundles/$prev.tar.gz"
docker run --rm --network=none --user root \
  -e DEZIROMENU_DISTRIBUTION_TEST=1 -e PREV="$prev" -e CUR="$cur" \
  -e PREVIOUS_ARCHIVE=/previous.tar.gz -v "$PWD/bundles/$prev.tar.gz:/previous.tar.gz:ro" \
  -v "$PWD/bundles/$prev:/old:ro" -v "$PWD/bundles/$cur:/new:ro" \
  -v "$PWD:/workspace:ro" deziro-check bash /workspace/tests/release/preview-data.sh
```

脚本按来源包的 PKGBUILD 核对源码摘要，用旧版代码生成置顶链接、两条中文片段、未授予额外权限的已启用示例插件和单项只读 MCP 授权。分别启动升级前后的菜单，对比默认列表，检查私密标题、片段正文、链接地址及仅限界面的命令未被公开。退出后再次用旧版读取数据，比较原始文件摘要，卸载后再次确认数据保留。仅在开发格式冻结的预览版之间要求逐字节一致。

## Windows 启动台静置复测

在装有 Python 和 psutil 的 Windows 上，先打开启动台再隐藏。记下任务管理器「详细信息」中 `deziromenu.exe` 和 `deziromenud.exe` 的 PID，替换下例数字。可继续添加 `--pid` 监视特权控制进程或 `seekfs.exe`。脚本只读系统计数器，不发送菜单请求、不触发裁剪。单个进程退出后停止对它采样，其他进程继续采样。不必提权，权限不足的计数器留空。

```powershell
python -X utf8 tests/release/idle-panel-windows.py --pid 1234 --pid 5678 --seconds 600 > launcher-idle.csv
```

采样期间保持窗口隐藏，不执行搜索或命令。用同一批应用、同一性能档和相同的任务栏设置比较版本。重点看首次回收后两分钟以上的变化，至少覆盖两次原来的回涨周期。再用热键唤起，检查同一主进程能否立即接收输入、搜索和再次隐藏。

- `private_resident_MiB` 是私有驻留的估计值，`working_set_MiB` 也含共享页，`commit_MiB` 为私有提交量。三者不可混用。
- 按 `pid` 分组，按相同时间区间汇总 `delta_cycles` 和 `delta_cpu_ms`。短时 CPU 计时的精度有限，读取为零时也可能消耗了处理器周期。
- `delta_faults` 包括软缺页，不能等同于磁盘读取次数。结合 CPU 时间、进程读写字节及隔离测试的 Go 回收日志判读。不要仅凭一次取样推断泄漏或反复构建索引。
- 在独立测试环境复测「平衡」「低性能」「高级」和高级档关闭「隐藏后主动裁剪工作集」。分别检查开机隐藏、展示后隐藏、原生最小化、快速重开和长时间静置。隐藏后在测试目录加入文档，唤回时检查文件名、正文和新增文档。平衡档保留原搜索进程，低性能档允许卸载和重启。内存数值仅作观察，不能用固定的 MB 数作为所有设备的通过条件。

## X11 启动台隐藏复测

用已核对证明和摘要的 amd64 DEB，沿用上文的 `cur`、`bundles` 和测试镜像。每个容器只提取包，在私有 HOME 下以 UID 1050 运行。平衡和低性能各用独立配置，关闭索引服务，分别通过第二次启动唤起与隐藏两轮，最后退出。测试会检查窗口可见性、原进程存活和空闲时无子进程，内存数值仅供分析。

```sh
docker run --rm --network=none -e DEZIROMENU_DISTRIBUTION_TEST=1 -e CUR="$cur" \
  -v "$PWD/bundles/$cur:/new:ro" -v "$PWD:/workspace:ro" deziro-check \
  timeout 110s dbus-run-session -- xvfb-run -a -s "-screen 0 1440x960x24 -noreset" \
  python3 -u /workspace/tests/release/idle-panel.py
```

加上 `--force-cairo` 可复现常规图形测试强制设置 `GSK_RENDERER=cairo` 的环境。两组均限制为软件绘制。Ubuntu 24.04 的 GTK 4.14 在显式指定渲染器时可能额外加载 LLVM 和 Mesa，脚本单独列出这些映射的驻留量。比较时同时记录 RSS、按比例分摊共享页的 PSS、私有驻留、CPU 和磁盘读写。容器共享宿主内核和库页，PSS 会随并行测试变化。这些结果只适用于该容器，不能代表真实显卡或其他桌面环境。

## Windows 搜索进程待机

在普通权限 PowerShell 中运行以下两组测试。它们使用临时目录和测试管道，不需要打开真实 NTFS 卷，也不需要批准 UAC。

```powershell
go test -race -tags mygo_nowebview -count=1 -v ./internal/engine/seekfs -run '^Test(Standby|BackgroundSearch|PortableSession|RealSeekFSWalkService)'
go run ./scripts/build_seekfs.go -check-service -out .scratch/standby-test/seekfs.exe
```

- 第一组在一个进程迟迟没有确认待机时，检查已确认进程只收到一次请求。另测搜索中断等待、控制器换进程、关闭清理、临时查询结束和便携目录隔离。实际普通扫描进程还会检查清理次数和唤回后继续搜索。
- 第二组使用模拟卷、真实索引写入和映射读取。可在独立终端设置 `$env:DEZIROMENU_TEST_ROWS='5000000'` 和 `$env:DEZIROMENU_TEST_IDLE_SECONDS='162'` 后运行，分别记录建库、待机和醒来后首查。大样本需要额外磁盘空间。总工作集包含映射及共享页，私有提交量和私有驻留是两个指标。
- 复测旧版安装包时，v0.2.0-rc.4 及更早版本的便携目录可能沿用同一用户的安装版特权会话。请在独立测试环境使用旧版本。仅更换 `--ipc` 无法隔离旧版特权会话。

## 安装目录中的 MCP 与索引联动

Windows 完成 StageOnly 后，在普通权限 PowerShell 中运行以下测试。它使用临时便携目录、独立的用户管道、打包的命令行程序和普通模式 SeekFS。测试期间不会连接现有特权会话。Linux 容器默认编译独立 CLI 并用 DZN2 执行同一流程。

```powershell
$oldBin = $env:DEZIROMENU_TEST_BIN
try {
    $env:DEZIROMENU_TEST_BIN = (Resolve-Path -LiteralPath 'dist\win-stage-amd64').Path
    go test -race -tags mygo_nowebview -count=1 -v ./internal/mcpserver -run '^TestStdioIndexProjection$'
} finally {
    $env:DEZIROMENU_TEST_BIN = $oldBin
}
```

检查项包括未授权兄弟目录、名称与正文分开授权、索引断开后拒绝无权重启、重新连接后工具收窄以及旧会话拒绝返回。管理员进程不会开放这些工具，若从高权限终端运行该项会显示跳过。

## 文件拖放复验

- 在 GitHub 的临时 Windows 桌面运行 `windows-workflow.ps1`。程序确认托管环境和窗口所属进程，先用 Esc 取消一次 OLE 拖放，再把选中的两个文件拖给独立的接收程序。测试会移动系统指针并使用剪贴板。请勿在日常桌面模拟托管机的环境变量。本地 Windows 的独立桌面测试使用 `DEZIROMENU_SMOKE_NO_CLIPBOARD=1`，跳过这两类输入。
- 用 [Linux 容器](../../README.md) 的 `TEST_PROFILE=full TEST_DISPLAY=all` 复验 X11 和 Wayland。Xvfb 中的 X11 客户端、嵌套 Weston 中的原生 Wayland 客户端分别执行上述两次拖放。只有容器中测试专用的 Weston 开启调试接口，用于定位两个测试窗口。无输入设备的 headless Weston 另测窗口、预览和退出。无需挂载用户的显示服务。
- 核对日志中的 `PASS drag cancel`、`PASS target 2` 和 `PASS drag accept`。接收进程逐一核对两条完整路径，主进程复查选择和源文件。剪贴板另测含中文、空格和特殊字符的文件及目录。以上接收端是独立测试程序，实际文件管理器仍需分别复测。
