# LubanCat 上的 SmartClash 透明出口

在已获批的 Tailscale 出口上运行此可选组件。只处理从 tailscale0 进入的公网 TCP 和 UDP。原本机流量、SSH（TCP 22）、本地地址、内网、Tailscale 和常用保留地址继续使用原路由。仅在自己信任的设备上启用出口访问权限。

板上 nftables 通过 TPROXY 将新连接交给独立的 Mihomo 进程。两个监听地址都在回环接口，端口为 17933。它通过 SOCKS5 CONNECT 或 UDP ASSOCIATE 使用 SmartClash 的现有监听端口、订阅、分组和回退策略，无须复制节点信息。TLS 和 QUIC 尽量从握手还原域名，不解密应用内容。无域名或使用 ECH 的请求仍可能只能按 IP 分流。MagicDNS 和出口节点代为执行的系统解析由 Tailscale 自己处理。直接访问公网 DNS 的 TCP 和 UDP 请求按普通流量处理。

## 安装

需要 Linux 双栈策略路由、nf_tables、NFT_TPROXY、conntrack、iproute2、systemd 247+、Python 3.10+ 和支持 TPROXY 的 /usr/local/bin/mihomo。先安装支持出口来源识别的 SmartClash 和 Orbit，两个服务都需要以 orbit 组运行。SmartClash Web 在回环地址的 17930 端口提供 /desktop-status，代理端口由该接口报告。确认 IPv4、IPv6 转发已开启。先在 Orbit 发布出口节点，在 Tailscale 后台批准。下列命令不修改这些配置。

从可信源码的本目录以 root 执行以下命令。首次安装前，检查没有同名系统单元或目录，确认策略优先级 5190、独立表 17933、标记位 0x20000000、回环端口 17933 和 inet orbit_exit 未被占用。升级时先停用旧组件并备份旧文件。

```sh
set -eu
python3 -IB exit.py --check
testdir=$(mktemp -d /run/orbit-exit-test.XXXXXXXX)
sed 's/__SMART_PORT__/17890/' relay.yaml > "$testdir/config.yaml"
/usr/local/bin/mihomo -t -d "$testdir"
install -d -m 0755 /usr/local/lib/orbit-exit
install -m 0644 exit.nft relay.yaml exit.py /usr/local/lib/orbit-exit/
install -m 0644 orbit-exit.service orbit-exit-relay.service /etc/systemd/system/
for unit in smartclash.service orbit.service; do
    install -d -m 0755 "/etc/systemd/system/$unit.d"
    install -m 0644 exit-relay.conf "/etc/systemd/system/$unit.d/"
done
systemctl daemon-reload
systemctl restart smartclash.service orbit.service
systemctl enable --now orbit-exit.service
```

仅启用 orbit-exit.service。它检测本机 SOCKS 握手及双栈监听情况，按需启动 orbit-exit-relay.service，代理端口变化时重新生成临时配置。策略路由同时要求指定标记和 tailscale0 入站接口，不替换主路由，不修改 Serve、Tailscale 的标记位或 Docker 的防火墙链。

## 最近记录中的请求来源

两个服务通过 `exit-relay.conf` 启用 `SMARTCLASH_EXIT_RELAY=1`，使任一服务接管 SmartClash 时都能识别出口请求。安装时重启这两个服务会短暂中断现有连接。本机继续使用 `127.0.0.1`，出口中继在同一端口使用 `127.0.0.2`，每次续租前都要通过 SOCKS5 用户名和口令认证。仅开启普通代理端口无法启用透明出口。

守护进程约每 20 秒读取一次 `tailscale status --json`。它按每台设备的 Tailscale IPv4 和 IPv6 源地址选择对应的 SOCKS5 身份，设备名优先取 HostName，缺失时使用 DNSName 的第一段。设备改名只更新显示名，在线状态和流量变化不会重启中继。地址集合变化时，守护进程暂停分流并重启中继，旧连接可能需要重连。没有匹配到设备、地址冲突、设备列表读取失败或超出前 1024 台的流量会使用无设备名的 Tailscale 标识。名称恢复后新请求会再次带上设备名。

身份和口令由守护进程启动时随机生成，仅存放在 `/run/orbit-exit`。SmartClash 读取组可读的 `peers.json`，Mihomo 通过 systemd 的 `LoadCredential` 读取专用的 `relay.yaml` 副本。不要导出、分享或在诊断日志中打印这两个文件。

## 验收和恢复

在同账号客户端选择 LubanCat 作为出口。关闭测试程序的显式代理，执行客户端仓库中的 `python -B deploy/lubancat/check_exit.py`。比较请求前后的转发计数和 SmartClash 连接记录，分别验证公网请求与管理员入口。检查客户端请求能看到对应的设备名，再从板上通过 SmartClash 普通代理端口访问公网，确认最近记录展示本机来源。默认路由获批并不保证公网目标可达。

```sh
systemctl is-active orbit-exit orbit-exit-relay smartclash tailscaled
nft list set inet orbit_exit ingress
nft list counters table inet orbit_exit
journalctl -u orbit-exit -u orbit-exit-relay -n 20
```

关闭 SmartClash 或握手失败后，守护程序撤销分流，新连接沿用原来的 Tailscale 出口。守护程序卡住时接口授权在 15 秒内过期。这种回退会直接使用板子原有网络，不提供强制代理保障。切换前已建立的连接有时需要重连。UDP 首包超时不会自动重发。

仅停用透明分流时执行 `systemctl disable --now orbit-exit.service`，并核对 nftables 中没有 inet orbit_exit、IPv4 和 IPv6 的策略路由规则中没有本组件条目。无需停用 tailscaled 或重置其他防火墙规则。客户端退回自己的网络时，在该客户端取消出口选择。

彻底移除专用回环监听时，先停用透明分流，再删除本次安装到 `smartclash.service.d` 和 `orbit.service.d` 下的两个 `exit-relay.conf`，执行 `systemctl daemon-reload` 和 `systemctl restart smartclash.service orbit.service`。
