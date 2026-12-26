# DeziroMenu 安装与验证

本版 DeziroMenu 采用 MITNC-1.0（MIT + NO CLAUDE）。DeziroUI Native v0.8.4 及随附的澄湾和折页主题选用 MITNC-1.0。平白和液态玻璃使用 v0.8.0 的原始 MIT 配方，SeekFS 保留 MIT 许可。完整条款和第三方声明随安装包提供，见 `LICENSE` 和 `THIRD_PARTY_NOTICES.md`。

## 选择版本

从[发布页](https://github.com/qiyuanhuakai/deziromenu/releases)选择稳定版或标注为 Pre-release 的预览版。下文的 `<版本>` 取自标签，去掉开头的 `v`，保留完整后缀。程序、安装器和证明要来自同一份 Release。不要按源码标签猜测可安装版本。

[v0.3.0-rc.2](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.3.0-rc.2) 是候选版。在 Windows 的「设置 → 软件更新」打开预览通道后检查更新，或手动下载对应架构的安装程序。Linux 请从同一发布页面选择软件包。试用前请退出应用并备份配置、状态和插件数据。参见[工具与升级指南](https://github.com/qiyuanhuakai/deziromenu/blob/v0.3.0-rc.2/docs/plugin-sdk/tools.md)。

v0.1.10 和 v0.2.0 预览版可直接升级到 [v0.2.0 正式版](https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.2.0)。在 Windows 的「设置 → 软件更新」检查更新即可，无需加入预览通道。Linux 请用对应的包管理器升级。稳定通道默认不显示预览。手动安装预览版后，桌面应用在未选择过通道时默认跟随预览。已明确选择稳定通道的用户可在「软件更新」中切换。关闭后不会自动降级。升级前建议备份配置、历史和收藏。若发现数据版本过新，请恢复对应备份或切回支持该格式的程序。

## Windows 11

根据设备架构选择 `deziromenu-<版本>-windows-amd64-setup.exe` 或 `deziromenu-<版本>-windows-arm64-setup.exe`。安装到当前用户目录。开始菜单提供搜索和启动台两个入口。旧版仍在运行时，建议先从托盘退出旧版再安装。卸载保留 `%LOCALAPPDATA%\DeziroMenu` 的配置和数据。

| 文件 | 用途 |
| --- | --- |
| `deziromenu.exe` | 搜索、启动台、快捷键与托盘 |
| `deziromenuctl.exe` | 命令行 |
| `deziromenud.exe` | 用户会话的 IPC 接口，也提供单独提权的会话控制入口 |
| `seekfs.exe` | 目录、NTFS 和正文索引服务 |
| `deziromenu-worker.exe` | 按需启动的预览和 Lua 工作进程 |

首次运行可以直接使用启动台。需要文件搜索时，在“搜索位置与索引”里添加目录。每次运行首次打开面板时，若没有可复用的特权会话，会先询问是否启用 NTFS 加速。点“是”才会出现 Windows 管理员授权提示。点“否”、按 Esc 或关闭弹窗后，可在设置中手动启用。自动模式未获授权时只在系统盘个人目录中搜索。选择普通扫描可以指定其他目录。正文仅在所选目录内以普通权限索引。

从托盘退出时，程序会结束本应用的索引工作进程，默认只保留轻量的提权会话供下次启动复用。勾选“退出时停止本应用启动的特权服务”后也会结束该会话。独立安装的 seekfs 由其管理员维护。

在“设置 → 性能”中选择运行方式。切换档位自动保存，高级参数单独保留。

| 档位 | 隐藏后的行为 |
| --- | --- |
| 平衡（默认） | 15 秒后释放空闲缓存并裁剪搜索进程工作集。保留窗口、搜索进程和索引映射。 |
| 低性能 | 降低特效、纹理预算和预加载。隐藏后释放图标缓存，3 秒后卸载空闲搜索进程。保留全局快捷键、窗口和提权会话。 |
| 高级 | 单独设置界面特效、渲染方式、后台裁剪时间（1–86400 秒）、缓存和进程行为。关闭引擎内存清理会同时禁止自动卸载。 |

Windows 面板隐藏约 350 毫秒后，应用会先请求专用 SeekFS 暂停后台更新和内容提取。即使关闭引擎内存清理也会请求暂停。提前打开面板可取消尚未到期的回收。首次建库与进行中的索引写入会先完成。暂停期间新增的文件会在下次搜索时补查。卸载后的首次文件查询可能较慢。

覆盖安装时，安装程序会在新文件就位后通知旧的专用提权会话退出。新版在用户确认启用加速后请求 UAC 授权并复用已有磁盘索引。普通退出仍遵守“退出时停止本应用启动的特权服务”设置。

### 验证来源

发布文件与 SHA256SUMS.txt 使用 GitHub Actions 的 Sigstore 构建证明。Windows 安装包没有 Authenticode 发布者签名，系统可能显示未知发布者。请在运行安装器前核对证明与摘要。

下载安装包、`SHA256SUMS.txt` 和 `deziromenu-<版本>.sigstore.json` 到同一目录。以下命令适用于 PowerShell 和 GitHub CLI。按提示输入完整版本，例如 `0.2.0` 或 `0.3.0-rc.2`。ARM64 用户把 `amd64` 换成 `arm64`。

```powershell
$version = Read-Host '版本号（不含 v）'
$file = "deziromenu-$version-windows-amd64-setup.exe"
$bundle = "deziromenu-$version.sigstore.json"
foreach ($asset in @('SHA256SUMS.txt', $file)) {
    gh attestation verify $asset --repo qiyuanhuakai/deziromenu --source-ref "refs/tags/v$version" `
        --signer-workflow qiyuanhuakai/deziromenu/.github/workflows/ci.yml --deny-self-hosted-runners --bundle $bundle
    if ($LASTEXITCODE) { throw "构建证明验证失败 $asset" }
}
$hash = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
if ((Get-Content -LiteralPath 'SHA256SUMS.txt') -notcontains "$hash  $file") {
    throw '安装包摘要或文件名不匹配'
}
```

手动验证使用工作流为对应文件生成的[构建证明](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations)。证明用于核对仓库与构建来源。Windows 对发布者的信任由代码签名证书链决定。遇到旧版自签证书不受信任，请核对来源并获取受信任的签名版本，避免将随包提供的证书加入根信任库。v0.1.8 的应用内更新要求系统信任 EXE 签名，升级到修复版需要先手动安装一次。从 v0.1.9 起，应用会先用内置的 Sigstore 公共信任根验证 GitHub Actions 构建证明，核对仓库、发布工作流、标签、架构、文件名和 SHA-256，再停掉后台并启动安装程序。验证失败时保留正在运行的应用。用户无需安装 GitHub CLI。

维护者更新信任根时，使用 `gh attestation trusted-root` 获取已验证的根，选取包含 `https://rekor.sigstore.dev` 的公共实例并更新 `internal/updater/sigstore-public-root.json`，再运行 Windows 更新验签测试。

### 在源代码目录构建

使用 PowerShell 7、Go 1.27.5 和 NSIS。构建需要访问固定版本的 seekfs Go 模块或有对应的本地缓存。

```powershell
.\packaging\windows\build-installer.ps1
.\packaging\windows\build-installer.ps1 -Arches amd64 -StageOnly
```

默认生成未签名开发包。也可使用 `-UseWSL` 从 WSL 调用 makensis。正式本地签名需要 Windows SDK 的 SignTool 和已受信任的发布者证书。配置 `DEZIRO_SIGN_THUMBPRINT`，或在安全环境中配置 `DEZIRO_SIGN_PFX` 与 `DEZIRO_SIGN_PASSWORD`，再运行 `.\packaging\windows\build-installer.ps1 -Sign`。不要将私钥、PFX 或密码提交到仓库。

GitHub Actions 的 `v*` 标签构建要求标签匹配版本，签署全部发布文件的构建证明。仅在手动选择 `sign_windows` 时，才额外使用 `windows-signing` 环境签署 Windows 发布者证书。准备 [Microsoft Artifact Signing](https://github.com/Azure/artifact-signing-action) 的签名账户、公共信任证书配置和受限的 Azure OIDC 身份。给该身份授予签名所需的证书配置权限，设置环境变量 `AZURE_CLIENT_ID`、`AZURE_TENANT_ID`、`AZURE_SUBSCRIPTION_ID`、`AZURE_SIGN_ENDPOINT`、`AZURE_SIGN_ACCOUNT`、`AZURE_SIGN_PROFILE`。工作流会先签名并校验两套应用程序，再封装并签名安装包。工作流只上传构建产物及证明，发布 Release 是单独的操作。

## Linux

需要 GTK 4.14 以上。Debian、Ubuntu 和 Linux Mint 可选择 `amd64` 或 `arm64` 的 deb。安装后提供 `deziromenu`、`deziromenuctl`、`deziromenud`、正文提取进程 `deziromenu-extractor` 和预览及脚本进程 `deziromenu-worker`。使用发布包时，先下载对应的安装包、`SHA256SUMS.txt` 和 `deziromenu-<版本>.sigstore.json` 到同一目录。

下面以 amd64 的 DEB 为例。在该目录运行，按提示输入不含 `v` 的完整版本号。其他架构、RPM 或 Arch 配方请把 `file` 改成发布页中对应的完整文件名。需要 GitHub CLI 和 `sha256sum`。验证失败时请停止安装。

```sh
(
  set -eu
  printf '版本号（不含 v） '
  read -r version
  file="deziromenu_${version}_amd64.deb"
  repo=qiyuanhuakai/deziromenu
  for asset in SHA256SUMS.txt "$file"; do
    gh attestation verify "$asset" --repo "$repo" --source-ref "refs/tags/v$version" \
      --signer-workflow "$repo/.github/workflows/ci.yml" --deny-self-hosted-runners \
      --bundle "deziromenu-$version.sigstore.json"
  done
  awk -v file="$file" '$2 == file {print}' SHA256SUMS.txt | sha256sum -c -
)
```

确认所选文件校验通过后再用系统包管理器安装。需要从源码自行构建 DEB 时，在仓库根目录执行以下命令。

```sh
ARCH=amd64 bash packaging/linux/build-deb.sh
version=$(go run ./scripts/version.go)
sudo apt install "./dist/deziromenu_${version}_amd64.deb"
```

RPM 构建说明见 `packaging/linux/deziromenu.spec`，Arch 预览在应用内提供对应发布页的 `PKGBUILD` 链接。用发布附件中的构建配方和源文件摘要，运行前检查内容与证明。仓库中的 `packaging/linux/aur/` 为打包模板。Linux 使用用户权限扫描、inotify 监听和本地索引。若桌面限制全局快捷键，可将 `deziromenu --search` 和 `deziromenu --launchpad` 绑定到系统快捷键。Wayland 面板集成还取决于桌面环境和 `libgtk4-layer-shell.so.0`。

## 快捷操作

双击 Ctrl 搜索，双击 Alt 打开启动台。可改为长按或组合键。搜索为空时先看最近文件，正文搜索需要在索引设置选择目录。Windows 可打开“常驻任务栏”，拖动图标或选择左侧、中间、右侧、系统排列。任务栏无空位时由系统安排按钮。选择开机启动后默认在后台运行，按快捷键或点击托盘图标可打开。

## 使用指南

安装目录的 [命令](docs/commands.md)、[文件集成](docs/file-integrations.md)、[快捷链接](docs/quicklinks.md)、[文本片段](docs/snippets.md)、[MCP 授权](docs/mcp.md)、[选择器](docs/selector.md)、[插件 SDK](docs/plugin-sdk/README.md) 和 [内置工具](docs/plugin-sdk/tools.md) 可离线阅读。Linux 位于 `/usr/share/doc/deziromenu/`。示例插件默认不加载，需在普通用户界面确认安装和启用。
