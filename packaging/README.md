# DeziroMenu 0.1.7 安装与验证

## Windows 11

根据设备架构选择 `deziromenu-0.1.7-windows-amd64-setup.exe` 或 `deziromenu-0.1.7-windows-arm64-setup.exe`。安装到当前用户目录。开始菜单提供搜索和启动台两个入口。旧版仍在运行时，建议先从托盘退出旧版再安装。卸载保留 `%LOCALAPPDATA%\DeziroMenu` 的配置和数据。

| 文件 | 用途 |
| --- | --- |
| `deziromenu.exe` | 搜索、启动台、快捷键与托盘 |
| `deziromenuctl.exe` | 命令行 |
| `deziromenud.exe` | 用户会话的 IPC 接口，也提供单独提权的会话控制入口 |
| `seekfs.exe` | 目录、NTFS 和正文索引服务 |

首次正常启动会检查提权服务。没有可用进程时会请求一次管理员授权。取消后可在“索引”中手动重试。自动模式未获授权时只在系统盘个人目录中搜索。选择普通扫描可以指定其他目录。正文仅在所选目录内以普通权限索引。

提权进程默认保留到当前登录会话结束。若需要随应用退出，打开“退出时停止本应用启动的特权服务”，再通过托盘退出。隐藏面板不会停止服务。升级时可以继续复用当前会话，下次启动服务才会载入新版镜像。外部安装的 seekfs 由其管理员维护。

### 验证来源

v0.1.7 的安装包和 SHA256SUMS.txt 由 GitHub Actions 使用 Sigstore 签署构建证明。Windows 版本没有 Authenticode 签名，系统可能显示未知发布者。建议从 Release 下载并验证后手动安装。

```powershell
$file = '.\deziromenu-0.1.7-windows-amd64-setup.exe'
Get-FileHash -LiteralPath $file -Algorithm SHA256
gh attestation verify $file --repo qiyuanhuakai/deziromenu --source-ref refs/tags/v0.1.7
gh attestation verify .\SHA256SUMS.txt --repo qiyuanhuakai/deziromenu --source-ref refs/tags/v0.1.7 --bundle .\deziromenu-0.1.7.sigstore.json
```

最后一条命令需要 GitHub CLI 和工作流为该文件生成的[构建证明](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations)。证明用于核对仓库与构建来源。Windows 对发布者的信任由代码签名证书链决定。遇到旧版自签证书不受信任，请核对来源并获取受信任的签名版本，避免将随包提供的证书加入根信任库。应用内 Windows 更新会在停止后台前复核 SHA-256 和系统签名信任。

### 在源代码目录构建

使用 PowerShell 7、Go 1.27.5 和 NSIS。构建需要访问固定版本的 seekfs Go 模块或有对应的本地缓存。

```powershell
.\packaging\windows\build-installer.ps1
.\packaging\windows\build-installer.ps1 -Arches amd64 -StageOnly
```

默认生成未签名开发包。也可使用 `-UseWSL` 从 WSL 调用 makensis。正式本地签名需要 Windows SDK 的 SignTool 和已受信任的发布者证书。配置 `DEZIRO_SIGN_THUMBPRINT`，或在安全环境中配置 `DEZIRO_SIGN_PFX` 与 `DEZIRO_SIGN_PASSWORD`，再运行 `.\packaging\windows\build-installer.ps1 -Sign`。不要将私钥、PFX 或密码提交到仓库。

GitHub Actions 的 `v*` 标签构建要求标签匹配版本，签署全部发布文件的构建证明。仅在手动选择 `sign_windows` 时，才额外使用 `windows-signing` 环境签署 Windows 发布者证书。准备 [Microsoft Artifact Signing](https://github.com/Azure/artifact-signing-action) 的签名账户、公共信任证书配置和受限的 Azure OIDC 身份。给该身份授予签名所需的证书配置权限，设置环境变量 `AZURE_CLIENT_ID`、`AZURE_TENANT_ID`、`AZURE_SUBSCRIPTION_ID`、`AZURE_SIGN_ENDPOINT`、`AZURE_SIGN_ACCOUNT`、`AZURE_SIGN_PROFILE`。工作流会先签名并校验两套应用程序，再封装并签名安装包。工作流只上传构建产物及证明，发布 Release 是单独的操作。

## Linux

需要 GTK 4.14 以上。Debian、Ubuntu 和 Linux Mint 可选择 `amd64` 或 `arm64` 的 deb。安装后提供 `deziromenu`、`deziromenuctl`、`deziromenud` 和隔离正文提取进程 `deziromenu-extractor`。

```sh
ARCH=amd64 bash packaging/linux/build-deb.sh
sudo apt install ./dist/deziromenu_0.1.7_amd64.deb
```

RPM 构建说明见 `packaging/linux/deziromenu.spec`，Arch 构建文件在 `packaging/linux/aur/`。Linux 使用用户权限扫描、inotify 监听和本地索引。若桌面限制全局快捷键，可将 `deziromenu --search` 和 `deziromenu --launchpad` 绑定到系统快捷键。Wayland 面板集成还取决于桌面环境和 `libgtk4-layer-shell.so.0`。

## 快捷操作

双击 Ctrl 搜索，双击 Alt 打开启动台。可改为长按或组合键。搜索为空时先看最近文件，正文搜索需要在索引设置选择目录。Windows 可打开“常驻任务栏”，拖动图标或选择左侧、中间、右侧、系统排列。任务栏无空位时由系统安排按钮。选择开机启动后默认在后台运行，按快捷键或点击托盘图标可打开。
