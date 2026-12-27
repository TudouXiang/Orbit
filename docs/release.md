# Orbit 版本构建与草稿发布

[Orbit CI and draft release](../.github/workflows/orbit.yml) 在每次分支推送和拉取请求中分别用 Windows 与 Ubuntu 运行模块校验、`go vet` 和 `go test`。Go 版本从 `go.mod` 读取，当前为 1.26.1。Windows 在发布前编译并测试 Rust 客户端，交给打包步骤嵌入 Windows 单文件。Ubuntu 还检查内嵌脚本语法，并针对快照、服务发现和设备控制运行竞态测试。

CI 与发布任务在构建前[校验分仓源码](sources.md)。

## 准备 v0.2.0

选择以下任意一种方式。两种方式都先跑完测试，成功后生成未公开的 GitHub Release 草稿。

- 手动构建时，在仓库「Actions → Orbit CI and draft release → Run workflow」选择已验证的分支，输入 `v0.2.0`。工作流会使用该次运行检出的提交作为目标。
- 已准备好标签时，推送指向目标提交的 `v0.2.0` 标签。以后使用新的 `v主版本.次版本.修订号` 标签，同样会自动生成草稿。

如果同名标签指向其他提交，或已存在同版本草稿或正式发布，工作流会停止并保留原内容。不要移动已发布的标签。正式发布前在「Releases」核对版本、目标提交、说明及附件，再手动发布。仅草稿步骤拥有仓库内容写权限。不会修改 Windows 或 LubanCat 的运行环境。

## 检查附件

- `Orbit-windows-amd64.exe` 适用于 x64 Windows。
- `orbit-linux-arm64` 是 Linux ARM64 的独立可执行程序。下载后按需设置执行权限。
- `Orbit-LubanCat-arm64.tar.gz` 由 [pack.py](../deploy/lubancat/pack.py) 生成，含 ARM64 程序、部署脚本、服务配置及包内校验表。参阅 [LubanCat 安装与升级](../deploy/lubancat/README.md)。
- `SHA256SUMS` 列出以上三个附件的 SHA-256。草稿使用本次构建上传的产物，并在创建前再次核对校验表。两个可执行文件均通过 `-X main.buildVersion=v0.2.0` 写入对应版本。

将四个文件下载到同一目录，在 Linux 中运行以下命令校验。

```sh
sha256sum -c SHA256SUMS
```

在 Windows PowerShell 中校验下载的 Windows 可执行文件。

```powershell
$entry = Select-String -LiteralPath .\SHA256SUMS -Pattern '^([0-9a-f]{64}) [ *]Orbit-windows-amd64\.exe$'
if ($null -eq $entry -or (Get-FileHash -LiteralPath .\Orbit-windows-amd64.exe -Algorithm SHA256).Hash -ne $entry.Matches[0].Groups[1].Value) {
    throw "Windows 程序校验失败"
}
```

## 本地复核

在干净的源码目录中使用 Go、Python 3 和 Bash。以下命令只生成附件，保留已有部署和草稿。

```bash
set -euo pipefail
python3 -B scripts/sync_sources.py
go mod download
go mod verify
go vet ./...
go test -count=1 ./...
export CGO_ENABLED=0
version=v0.2.0
flags="-s -w -X main.buildVersion=$version"
# 先按 native/README.md 在 Windows 构建，复制同一版本的 native/Orbit-Desktop.exe 到此目录下的 native/。
GOOS=windows GOARCH=amd64 go build -tags orbit_native -trimpath -ldflags "$flags" -o Orbit-windows-amd64.exe .
GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$flags" -o orbit-linux-arm64 .
python3 -B deploy/lubancat/pack.py
sha256sum Orbit-windows-amd64.exe orbit-linux-arm64 Orbit-LubanCat-arm64.tar.gz > SHA256SUMS
sha256sum -c SHA256SUMS
```

更多本地回归方法见 [开发与验证](../CONTRIBUTING.md)。构建与校验通过后，仍需分别在目标机器核对启动、版本和 Tailscale 入口。