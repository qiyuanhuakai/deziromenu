# 预览版升级复验

每个已发布版本使用独立目录，目录名不带 v。先核对两个目录中的官方工作流、完整 tag、签名证明及清单。Windows 上的 `TestAttestedRelease` 还会用应用自己的更新验证器检查每个文件和三个拒绝样例。在 amd64 上还会从版本发现运行至安装器交接，用进程内传输回放真实文件，拒绝错名、错标签、错摘要、落盘后损坏与预览通道关闭。只替换启动安装器的最后一步，验证时不会退出当前程序。可用 `DEZIROMENU_RELEASE_META` 指定 GitHub `releases/tags/v<版本>` 返回的完整 JSON 文件，`DEZIROMENU_UPGRADE_FROM` 指定来源版本。未发布构建使用相同格式的本地元数据。所有检查完成后再执行安装包或构建配方。

针对已经发布的稳定版，还会把测试客户端的当前版本设为与之同系列的假定 `rc.1`，分别经稳定和预览通道校验到锁定安装包交接。目的版本的元数据、安装包和证明来自实际发布。跨通道替换标签必须被拒绝，即便文件名和摘要完全相同。这样可在 v0.2.0 正式发布前检验升级规则，无需制作模拟签名或发布额外标签。

```sh
set -eu
# 示例版本号，复验候选版时分别填入实际的来源版与目标版。
prev=0.1.10
cur=0.2.0-alpha.5
repo=qiyuanhuakai/deziromenu
for v in "$prev" "$cur"; do
  (cd "bundles/$v"
   gh attestation verify SHA256SUMS.txt --repo "$repo" \
     --source-ref "refs/tags/v$v" --bundle "deziromenu-$v.sigstore.json"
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
- Windows 的 `windows-upgrade.ps1` 仅在一次性 GitHub Windows runner 上运行。`previous` 填入上个公开版本。先验证来源包，再分别从 v0.1.10 和上个预览升级，验证设置、CLI、菜单、选择器、降级拒绝、重装期间的 MCP 退出和卸载。安装测试使用临时目录，不需要修改开发者的系统。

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
