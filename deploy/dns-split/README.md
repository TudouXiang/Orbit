# Orbit DNS split pilot

这是 Orbit 的低带宽 DNS 分流试点工具。它只生成配置、校验策略并做离线查询模拟，不安装 OxiDNS、不修改 Mihomo、不改系统 DNS、不创建路由或 TUN，也不会发起任何 DNS/网络请求。

目标版本固定为 **OxiDNS v1.7.1**。生成的 `oxidns.yaml` 可用同版本二进制执行 `oxidns check -c oxidns.yaml` 验证。

## 策略输入

在「智能分流 → 访问路径」导出清单。最小 JSON 如下。

```json
{
  "version": 1,
  "gatewayDomains": ["example.com"],
  "privateDomains": ["corp.example.org"]
}
```

- `version` 必填，目前只支持整数 `1`。
- `gatewayDomains` 交给本机 Mihomo DNS，适合需要 Fake-IP 或代理分流的域名后缀。
- `privateDomains` 只交给私域解析器，默认直接返回 `REFUSED`，不会进入公网上游。
- 两个数组可省略，默认空数组。每个数组最多 128 条，两组合计最多 128 条。
- 域名会规范化为小写 ASCII（IDNA/punycode）并去掉尾点。规范化后重复、父/子后缀重叠、跨列表重叠都会拒绝。
- 单标签、IP、URL、通配符、端口、空标签、控制字符和非法标签会拒绝。

可选顶层字段包括 `listen`、`exitListen`、`mihomoDns`、`realDns`、`privateDns`、`cacheSize`、`timeoutMs`。未知字段会被拒绝，避免 UI 误把密码或其他配置写进 DNS 策略。`exitListen` 是可选的真实解析专用入口，默认不启用。

## 内置保护后缀

以下后缀及其子域始终被视为私域，禁止写入 `gatewayDomains`：

`localhost`, `local`, `localdomain`, `lan`, `home`, `home.arpa`, `internal`, `intranet`, `corp`, `private`, `invalid`, `test`, `example`, `onion`, `arpa`, `ts.net`, `tailscale.net`, `tailscale.com`, `tailscale.io`, `tailscale`

其中 `tailscale.com` 和 `tailscale.io` 用于避免 Tailscale 管理/登录域名被误送公网解析；`ts.net`、`tailscale.net` 覆盖 MagicDNS/Tailnet 名称。单标签查询也会在生成配置中直接进入私域分支。

## 安全默认值

| 项目 | 默认值 | 说明 |
| --- | --- | --- |
| 监听 | `127.0.0.1:15353` | 仅回环，避开 mDNS 5353 |
| 真实解析入口 | 未启用 | 可传 `--exit-listen 127.0.0.1:15354` |
| Mihomo DNS | `127.0.0.1:1053` | 必须是回环地址 |
| 真实 DNS 上游 | `192.0.2.53:53` | RFC 5737 文档地址，只用于生成/校验，部署时必须显式传 `--real-dns` |
| 私域 DNS | `refused` | 直接返回 REFUSED；也可设为回环 `127.0.0.1:PORT` |
| 缓存 | 2048 条 | 内存缓存，不落盘 |
| 单上游超时 | 1500ms | 每个 forward 仅一个上游，`concurrent: 1` |

`--listen`、`--mihomo-dns`、`--private-dns` 必须使用回环地址。`--real-dns` 接受字面 IP 和端口，不接受域名或 URL。上游不能指向监听器自身。

`--exit-listen` 同样必须是回环地址，且不能与 `listen`、`mihomoDns`、`realDns`、`privateDns` 任一端点相同。启用后，该入口与主入口共用同一个 OxiDNS 进程和同一套私域保护，但使用独立缓存 `cache_exit`（容量为主缓存一半，最小 64），只走真实上游；`gatewayDomains` 在这个入口永远按普通域名处理，不会送给 Mihomo。

## CLI

```bash
python -B orbit_dns_split.py validate --policy policy.json --json

python -B orbit_dns_split.py generate \
  --policy policy.json \
  --real-dns 198.51.100.53:53 \
  --out ./generated \
  --json

python -B orbit_dns_split.py simulate \
  --policy policy.json \
  --entry main \
  --query www.example.com \
  --query router.corp.example.org \
  --json
```

可选覆盖参数：`--listen`、`--exit-listen`、`--mihomo-dns`、`--real-dns`、`--private-dns`、`--cache-size`、`--timeout-ms`。`simulate` 还可用 `--entry exit` 模拟真实解析入口。`generate` 必须显式传 `--out`，目标目录已有同名生成文件时拒绝覆盖，需传 `--force`。写入采用临时文件加原子替换，不触碰目录中的其他文件。

退出码：`0` 成功，`2` 策略/参数校验失败，`1` I/O 或内部错误。加 `--json` 后成功与错误均输出稳定 JSON；错误对象包含 `code`、`message`，策略字段错误还包含 `field`。

## 生成文件

- `oxidns.yaml`：OxiDNS v1.7.1 配置。包含 1 个 worker、内存缓存、独立 `forward_real` / `forward_mihomo` / 可选 `forward_private`、`protected_domain_set`、隔离的 `seq_private` / `seq_gateway`、主入口 UDP/TCP 回环监听；启用 `--exit-listen` 时追加独立 `cache_exit`、`seq_exit` 和真实解析入口监听。
- `mihomo-dns.patch.yaml`：仅含 `dns` 字段的审查片段，显式 `enable: true`，不包含 `tun`，不会覆盖现有 TUN 或路由配置。必须人工合并，不能直接覆盖现有 Mihomo 配置。
- `policy.normalized.json`：规范化后的策略。
- `manifest.json`：版本、文件大小、SHA-256 和未验证限制提示。

生成配置的关键行为：

1. 单标签名称用 `goto seq_private`，直接拒绝或交给私域上游。
2. 内置保护后缀和 `privateDomains` 用 `goto seq_private`。
3. `gatewayDomains` 用 `goto seq_gateway` 交给 Mihomo。
4. 只有普通域名才进入 `cache_pilot`，随后执行 `forward_real`。OxiDNS 的缓存是 with-next 执行器，会先继续执行后续规则，再把后续响应写入缓存。
5. 缓存命中时直接返回，未命中时由紧随其后的 `forward_real` 获取真实答案并写回缓存。

主入口的缓存放在私域和网关匹配之后，避免把 Mihomo Fake-IP 虚拟地址缓存下来，再误供给后续真实解析请求。启用 `--exit-listen` 后，`seq_exit` 复用 `seq_private` 的保护逻辑，但只使用独立 `cache_exit` 与 `forward_real`，完全不引用 `gateway_domain_set` 或 `forward_mihomo`。

`goto` 会永久离开主链，因此私域或 Mihomo 上游失败时应返回解析错误或超时，不会继续落到公网上游。私域和网关分支各自隔离，避免失败后泄漏查询。

## 验证

本地测试只使用 Python 标准库：

```bash
python -B -m unittest discover -s . -p 'test_*.py' -v
```

使用 OxiDNS v1.7.1 full 检查插件引用和配置结构。在生成目录的上一级运行以下命令。

    oxidns check -c ./generated/oxidns.yaml

Orbit 仓库中的 `tests/dns_loopback.py` 可进一步启动隔离的 OxiDNS 和 Mihomo，使用本机模拟上游验证两套缓存、私域失败、虚拟地址还原和 SOCKS 连接。运行期间只使用临时目录和回环端口。

    python -B tests/dns_loopback.py --oxidns /path/to/oxidns --mihomo /path/to/mihomo

### 本地验证范围

在 Windows 上使用 OxiDNS 1.7.1 full 和 Mihomo 1.19.35。测试将网页导出的合成域名清单直接交给生成器，用独立的本机回环进程校验。普通域名和出口入口能把上游返回的 A、AAAA、SVCB 和 HTTPS 答案带回客户端。示例网关采用 IPv4 虚拟地址池，在该版本的 Mihomo 下，网关域名只拿到虚拟 A 记录，AAAA、SVCB 和 HTTPS 返回空答案。虚拟地址通过同一实例的 SOCKS 入口恢复域名并完成回环数据收发。

这组测试未接入真实 iPhone、蜂窝网络、子网路由、Peer Relay、NAT64 或公网节点。回环端口不能从手机直接访问。默认拒绝私域时，Tailscale 管理域也会收到拒绝响应。上线前要保留管理域和 MagicDNS 原有解析路径，或显式配置可信的私域上游，避免设备失联。

## 明确限制与部署前检查

- 本工具只覆盖主动发往其回环监听器的查询。系统 DNS、浏览器 DoH/DoQ、已有缓存、直接 IP 连接、未改变的系统路由和 TUN 流量都会绕过它。
- Mihomo Fake-IP 响应只有在后续流量确实经过同一个 Mihomo 实例时才有意义。试点不自动修改路由，也不保证客户端能消费 Fake-IP。
- 参考环境的 Mihomo Fake-IP 池为 `198.18.0.0/16`，而现有路由覆盖 `198.18.0.0/15`。不要新增重叠 Fake-IP 池，也不要直接套用旧文章的池配置。
- 生成的 Mihomo 片段保留 `198.18.0.0/16` 作为审查参考，但实际合并前必须核对板上当前配置；若现有配置不同，以现有配置为准并重新评估路由。
- 不全局拒绝 HTTPS/SVCB（qtype 65）或 AAAA，也不假设 UDP/QUIC 或加密 DNS 已被拦截。
- 真实 DNS 上游默认的 `192.0.2.53` 不会回答查询，部署时必须传入实际可达且返回真实地址的解析器。
- `privateDns` 只允许 `refused` 或回环地址，避免把私域/MagicDNS 名称误送到公网解析器。
- 生成器不会自动安装、启动或重启任何服务。部署前应先运行 `oxidns check`，再在隔离的回环 mock 上游上验证 A/AAAA/HTTPS、单标签、保护后缀、私域和网关分支，最后才考虑接入系统 DNS。
- 本工具是离线策略模型。`simulate` 输出用于检查规则表，不等同于 OxiDNS 运行时的 DNS 报文级测试。

## 建议试点顺序

1. 保留现有系统 DNS 和 TUN 不变，只在 `127.0.0.1:15353` 启动 OxiDNS 试点实例。
2. 用本地回环 mock DNS 上游验证：主入口的 `gatewayDomains` 只到 Mihomo，`privateDomains`、保护后缀和单标签只到私域或 REFUSED，普通域名只到真实上游；若启用 `--exit-listen`，再验证该入口的 `gatewayDomains` 也只到真实上游且使用独立缓存。
3. 核对 Mihomo 当前 DNS 配置和 Fake-IP 池，人工合并 `mihomo-dns.patch.yaml` 的 DNS 字段，不修改 TUN 或路由。
4. 仅在单机客户端显式指向 `127.0.0.1:15353` 做小范围测试，观察延迟、缓存命中、失败回退和是否出现 DNS 环路。
5. 确认无泄漏、无环路、低带宽占用可接受后，再单独设计系统 DNS 接管和回滚方案。

## 回滚

试点没有修改系统配置，因此回滚只需停止试点 OxiDNS 进程并删除生成目录。若之后人工合并了 Mihomo DNS 片段，按合并前备份恢复 Mihomo 配置并重启 Mihomo。不要删除或重写与本工具无关的现有文件。
