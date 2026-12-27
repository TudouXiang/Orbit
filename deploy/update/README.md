# Orbit 本机升级与回退

在「设置 → 账号与登录 → Orbit 版本 → 管理版本」中检查本机预置的构建。核对平台、来源和校验值后确认切换。更新助手保留上一版。如果新程序无法启动或在 25 秒内没有连续四次通过本机 HTTP 检查，会尝试恢复原文件并重新启动。检查只验证控制台入口和进程存活，不代表每个插件运行正常。

更新入口只接受明确操作、确认标志和预览时看到的 SHA-256。没有上传、在线下载、自定义命令或路径参数。校验清单与程序必须来自可信的发布渠道。SHA-256 用于校验文件一致性，不能替代发行者签名。

## Windows x64

使用普通账户运行 `Orbit.exe` 或 `Orbit-windows-amd64.exe`。在程序所在目录建立 `updates/incoming/`，放入 `Orbit-windows-amd64.exe` 和 `SHA256SUMS`。只允许受信任的本机用户写入安装目录及更新目录。请勿放在网络共享或可被插件、其他用户写入的文件服务目录。使用同一账户重新启动，保留原启动参数、工作目录和面板密码。重启后的进程在后台运行。

## LubanCat ARM64

标准部署位置为 `/opt/orbit/orbit`，由 `orbit.service` 使用非特权账户运行，配置位于 `/var/lib/orbit/services.json`，监听 `127.0.0.1:9780`。首次需要管理员先部署含此功能的可信 Orbit 版本，然后在本目录运行 `sudo sh install.sh`。安装程序复制独立的升级助手到 `/opt/orbit/update-worker`，启用 `orbit-update.path`。助手单独维护，更换助手时需再次运行安装脚本。

管理员将下一次发布的 `orbit-linux-arm64` 和 `SHA256SUMS` 以 root 身份放入 `/opt/orbit/updates/incoming/`。建议权限为目录 0755、文件 0644。助手拒绝链接、非 root 所有及组或其他用户可写的文件。调用方只能创建固定更新请求，助手只操作 `orbit.service` 和指定的程序目录。确认已启用可用 `systemctl is-active orbit-update.path`。排错可查看 `journalctl -u orbit-update.service -u orbit.service`。

## 版本与数据

- `SHA256SUMS` 每行包含 64 位十六进制校验值和文件名，例如运行 `sha256sum orbit-linux-arm64 > SHA256SUMS`。同名条目只能有一条。
- `updates/previous/` 保存上一版的可执行文件与校验清单。手动回退成功后该位置保存切换前的版本。`updates/result.json` 记录最近结果，Windows 详细错误见 `updates/last-error.json`。
- 只替换 Orbit 可执行文件。请事先备份配置、插件目录和数据库，跨版本数据迁移不会随可执行文件一起回退。
- 计划切换时保留受保护的 Tailscale 挂载配置。Orbit 短时离线，正在运行的随 Orbit 启动插件会被重启。仅对本次切换，手动停用的自启动插件将被跳过。有运行中的其他托管程序或切换中的进程时，操作会被拒绝。普通系统服务不受 Orbit 版本切换控制。
- 如果磁盘损坏、程序被其他进程锁定或系统突然断电，自动恢复可能失败。请先检查运行状态和日志，再由管理员选择可信备份恢复。不要重复触发更新。

## 隔离回归

运行 `go test -run '^TestUpdate' ./internal/orbit`。Windows 在有 pywin32 与 Playwright Chrome 时还可在临时目录分别构建两版，再用 `python -B tests/updates_windows.py <版本A.exe> <版本B.exe>` 执行真实切换。两版需通过 `-ldflags "-X main.buildVersion=fixture-a"` 和 `-ldflags "-X main.buildVersion=fixture-b"` 设置不同版本号。测试仅使用临时副本、随机回环端口、独立配置和专用 Windows 作业对象，不操作现有服务。
