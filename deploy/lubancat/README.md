# LubanCat 上的 Orbit

## 使用

在已登录同一 Tailscale 账号的设备上打开 Tailscale Serve 显示的 9780 HTTPS 地址，即可直接管理服务。启用[默认 HTTPS 首页](#默认-https-首页)后，也可以直接打开 `https://lubancat.example.ts.net/`，请将示例域名替换为设备的完整 MagicDNS 域名。

右上角的「设置 → 账号与登录」可按需启用面板密码。登录默认关闭。若已启用，下面的免登录检查会提示需要登录，这是预期行为。设置内的「插件设置」可维护本机实例和连接，原生工具的账号与面板登录相互独立。

面板由 systemd 以专用用户 `orbit` 启动，仅监听 `127.0.0.1:9780`。Tailscale Serve 单独维护 HTTPS 管理入口。面板的账号绑定存放在 `/var/lib/orbit/services.json.owner`，配置放在同目录的 `services.json`。主机名、所属账号或域名变化时要重新核对绑定和 Serve 配置。

Magpie 的网页和 API 共用 `magpie.service`，操作其中一个会影响另一个。Mihomo 关联 `mihomo.service`，停止它可能中断代理连接。面板可以管理这两个系统服务，在自己的用户权限内托管程序，通过受限命令维护其他本机端口的共享。首页收录服务不会自动开放其端口。Windows 的插件实例、配置及密钥独立保留。面板正常退出时会撤销通过专用代理转发的“仅本人”共享。升级前记录这些入口，重启后按需重新开启。面板自身的 9780 入口是单独配置的。

## 默认 HTTPS 首页

此选项默认关闭。先确认 `:9780` 管理入口可用，并使用支持 `defaultHTTPS` 的 Orbit 版本。以下操作由板上管理员执行。

1. 用 `tailscale serve status --json` 和 `tailscale funnel status` 核对 443 端口。若已有网站、TCP 转发、路径规则或 Funnel 占用，保留现状，继续使用 `:9780`。不要重置 Serve 或开放公网访问。
2. 备份 `/var/lib/orbit/services.json.owner`，在原 JSON 对象中添加 `"defaultHTTPS": true`。保留原有的 `account` 和包含 `:9780` 的 `host`，文件属主仍为 `orbit:orbit`，权限为 `0600`。只读预览绑定不支持此选项。
3. 选择可短暂中断托管服务的时间，执行 `systemctl restart orbit.service`，再次确认原入口可用。仅在 443 仍为空闲时，执行以下命令添加入口。

```sh
tailscale serve --bg --https=443 --set-path=/ http://127.0.0.1:9780
tailscale serve status
```

在同一账号的电脑上运行 `python deploy/lubancat/check.py --default-https`。脚本先核对 9780 入口和 443 私网映射，再验证无端口首页和本人管理权限。跳转到其他地址会判定失败。面板启用密码时，请改用浏览器在两个入口分别登录验证。

回退时先确认 443 仍只有本次添加的根路径规则，再执行 `tailscale serve --bg --https=443 --set-path=/ off`。移除 `defaultHTTPS` 字段并重启 Orbit，原有 9780 入口不受影响。

## Magpie WebKey

「设置 → 插件设置 → Magpie」使用专用助手 `/usr/local/sbin/orbit-magpie-key`。设置 API 只用于状态检查和更新，不回显原值。受限的 `--gateway` 子命令只为本机 Orbit 代理读取当前 WebKey。助手使用 root 所有、权限为 0700 的 /etc/magpie 目录和权限为 0600 的 web.env，配置中仅含一行 MAGPIE_WEB_KEY。密钥更新失败时会尝试恢复原文件和服务。旧版手动升级时需要同时安装助手、更新 sudoers 与 systemd 单元，再运行 daemon-reload 并重启 Orbit。不要将环境文件上传到项目中。

### 通过 Tailscale 自动登录 Magpie Web

仅在单用户设备上启用。先升级 Orbit，安装同版本的 `orbit-magpie-key`、`serve-control` 和 `orbit.sudoers`，使用 `visudo -cf` 核对授权。保留本机已有的 sudoers 条目。安装后本机 `orbit` 用户可读取当前 WebKey，请只运行信任的插件和托管程序。

1. 备份配置、账号绑定和 Serve 状态。确认 3430 空闲或只用于 Magpie Web。若已在普通服务列表中直接分享 3430，先从原位置关闭该共享。勿覆盖其他路径、Funnel 或 TCP 规则。
2. 在原 `services.json.owner` 文件中增加 `"magpieWeb": true`，保留带端口 9780 的 `host`、账号及 `defaultHTTPS`，重启 Orbit。无需启用旧 Harbor 网关。
3. 在「设置 → 插件设置 → Magpie 入口」启用共享。也可以在核对端口后用 `tailscale serve --bg --https=3430 --set-path=/ http://127.0.0.1:9780`。已启用默认首页时，设备域名下的 `/magpie` 会跳转到这个入口。
4. 在同一账号的其他设备上用新的浏览器会话打开 Magpie。Orbit 在本机验证连接的目标用户，代为设置上游的认证 Cookie。更换 WebKey 后新连接使用新值。在设置里关闭共享后，可移除绑定中的 `magpieWeb` 并重启 Orbit。

该入口只用于 Web 控制台。3425 模型 API 继续使用 Magpie 自己的网关密钥和网络共享设置。

## Tailscale 出口与 SmartClash

已安装 SmartClash 的板子可使用[透明转发组件](exit/README.md)接入现有节点组。组件独立运行，安装和停用均不修改出口发布、客户端选择或其他 Serve 规则。

## 板上的插件

可选工具包括官方 Linux ARM64 版 [File Browser 2.63.23](https://github.com/filebrowser/filebrowser/releases/tag/v2.63.23) 和 [ntfy 2.39.0](https://github.com/binwiederhier/ntfy/releases/tag/v2.39.0)，路径分别为 `/var/lib/orbit/tools/bin/filebrowser/filebrowser` 和 `/var/lib/orbit/tools/bin/ntfy/ntfy`。主程序升级包不包含这些独立工具。模板初始停用自启动。当前共享以面板的 Tailscale 列表为准。各工具有独立的账号与数据目录。

在「设置 → 插件设置」搜索工具名称，进入「管理账号」。File Browser 首次运行后可修改管理员密码。ntfy 添加首位管理员将启用认证，未登录的访问权限由 everyone 规则控制。已有服务如果要收紧匿名权限，请先更新通知客户端。配置完成后按需启动。在手机上打开需先通过 Orbit 为对应 HTTP 实例开启「仅本人」共享，随后从列表打开。详情见 [原生账号与权限](../../docs/plugin-accounts.md)。

## Tailscale 控制与 SmartClash

打开「Tailscale → 管理网络」检查板子的网络状态和出口节点。详见[权限与操作影响](../../docs/tailscale.md)。原有「端口共享」仍可单独使用。板上由 `orbit` 用户读取设备和偏好。只有受限助手可以修改连接、出口节点与指定网络开关，管理面板的 9780 和可选 443 映射仍需管理员单独维护。

升级旧安装时，从已校验的包中一并替换以下两个文件。先确认 `/etc/sudoers.d/orbit` 已包含本仓库 `orbit.sudoers` 中对 `/opt/orbit/serve-control` 的授权。不要将整个 `tailscale` 命令交给免密 sudo。

```sh
install -o root -g root -m 0755 serve-control /opt/orbit/serve-control
install -o root -g root -m 0755 tailscale /opt/orbit/commands/tailscale
runuser -u orbit -- /opt/orbit/commands/tailscale status --json >/dev/null
runuser -u orbit -- /opt/orbit/commands/tailscale debug prefs >/dev/null
```

### 独立运行 SmartClash

只使用 Orbit 插件时无需额外安装 Web 后台。若希望 Orbit 升级期间仍可独立运行代理，可使用 [smartclash.service](smartclash.service)。从 [SmartClash](https://github.com/TudouXiang/SmartClash) 仓库用与 [Orbit 锁定版本](../../scripts/sources.lock.json) 一致的源码构建 `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o smartclash-web .`，另行将程序和服务文件传到板子并校验。需要可执行的 `/usr/local/bin/mihomo`。以下命令用于已装好 Orbit 的板子，由 root 执行。

```sh
install -d -o orbit -g orbit -m 0700 /var/lib/orbit/services.json.smartclash
install -o root -g root -m 0755 smartclash-web /opt/orbit/smartclash-web
install -o root -g root -m 0644 smartclash.service /etc/systemd/system/smartclash.service
systemctl daemon-reload
systemctl enable --now smartclash.service
curl --noproxy '*' -fsS http://127.0.0.1:17930/desktop-status
```

两个入口以同一系统账号打开同一数据目录，只有一个进程持有代理。先在「工作台 → 智能分流」导入订阅并开启代理。Web 控制台在 `127.0.0.1:17930`，HTTP 和 SOCKS5 共用的端口以面板或 `desktop-status` 返回值为准。独立版新配置默认 17890，既有插件配置可能为 17891。原有 Mihomo 服务和系统路由保持独立，应用要使用智能分流时需指定这个代理端口。远程管理走 Orbit 已绑定的 HTTPS 入口，避免把独立控制台和代理端口直接开放到网络。

订阅与节点凭据保存在板子本地。跨设备复制配置时，只在目标目录没有现有配置且两个后台都已停止时，通过加密通道传输 `smart.json`，设为 `orbit:orbit` 和 `0600`。不要复制运行锁、会话文件或将配置放进发布包。两个设备之后各自维护订阅和选线。

## 日常核对

在使用同一 Tailscale 账号的 Windows 电脑上，进入 Orbit 项目目录运行 `python deploy/lubancat/check.py`。脚本通过本机 Tailscale 客户端查找同一账号下唯一一台主机名为 `lubancat` 的设备，再通过 HTTPS 检查首页能否免登录打开，并核对本人管理权限、共享入口和三个初始端口的就绪状态。连接失败时会额外运行 Tailscale 连通性检查。整个过程不会启停服务或调整共享。

在板上执行以下命令。最后一行应直接返回 200。

```sh
systemctl is-enabled orbit.service
systemctl is-active orbit.service
journalctl -u orbit.service -n 30 --no-pager
tailscale serve status
curl --noproxy '*' -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:9780/
```

如果电脑访问超时，但上面的本机检查仍返回 200，可在电脑执行 `tailscale ping lubancat`，同时在板上核对 `journalctl -u tailscaled --since "-10 minutes"`。部署测试期间两台机器有时经中继连接，曾出现中继连接中断。此时先等链路恢复，重复检查即可，无需重装面板或删除共享。

更新前请备份配置和权限文件。旧备份中的 systemd 单元可能仍要求密码文件，恢复前请先核对登录方式。

## 打包和升级

在 Orbit 项目目录执行 `python deploy/lubancat/pack.py`。它读取现有的 `orbit-linux-arm64`，生成 `Orbit-LubanCat-arm64.tar.gz`，只包含主程序、安装和权限文件以及校验清单。传输到主机后先核对压缩包 SHA-256，再解压到 root 独占的空目录。

已有部署仅升级主程序时，先核对板上没有需要保持运行的托管进程，进入解压目录，由 root 执行以下命令。出现故障可把本次升级保存的旧程序装回原路径，再重启 Orbit。

```sh
set -eu
sha256sum -c SHA256SUMS
backup=$(mktemp -d /var/backups/orbit-update.XXXXXXXX)
cp -a /opt/orbit/orbit /var/lib/orbit "$backup/"
echo "$backup"
install -m 0755 orbit /opt/orbit/orbit.new
mv -f /opt/orbit/orbit.new /opt/orbit/orbit
systemctl restart orbit.service
systemctl is-active orbit.service
```

若从旧版首次切换至免登录，需同步更新 systemd 单元。确认新程序支持 `ORBIT_TAILSCALE_SSO=1` 后，在上面的 `systemctl restart` 之前执行 `install -m 0644 orbit.service /etc/systemd/system/orbit.service` 和 `systemctl daemon-reload`。已开启免登录的部署仅升级程序即可。

随后从另一台设备打开上面的 HTTPS 链接，检查是否能直接看到服务列表和运行状态。仅替换程序不会覆盖账号绑定和 systemd 权限。

## 仅首次全新安装

`sh install.sh` 用于已登录 Tailscale 且主机名为 `lubancat` 的 ARM64 设备，依赖已安装的 Magpie 和 Mihomo。它要求 Serve 配置为空，检测到已有部署会退出。安装时会绑定当前 Tailscale 账号并自动启动本地服务。确认本机首页返回 200 后，由管理员执行以下命令建立独立管理入口。

```sh
tailscale serve --bg --https=9780 --set-path=/ http://127.0.0.1:9780
tailscale serve status
```

若要停用远程管理，先按上文撤销已启用的默认 HTTPS 首页。核对 9780 的目标仍为上面的本机服务后，再执行 `tailscale serve --bg --https=9780 --set-path=/ off`。不要重置整台机器的其他共享。
