# Orbit

在一张列表里管理本机服务。找到占用端口的进程，启动或停止服务，再通过 Tailscale 把需要的入口共享给其他设备。

[运行](#运行) · [共享第一个服务](#共享第一个服务) · [日常操作](#日常操作) · [工作台](#工作台) · [完整手册](docs/guide.md)

<picture>
  <source media="(prefers-color-scheme: light)" srcset="docs/images/ink.png">
  <img alt="Orbit 服务总览，显示本机端口、运行状态、Tailscale 共享结果和启停按钮" src="docs/images/overview.png" width="100%">
</picture>

*Orbit Web 实机截图，使用演示数据。查看 [山湖暮色](docs/images/overview.png) · [云岫日景](docs/images/ink.png) · [海角侧栏](docs/images/coast.png)。*

## 运行

Orbit 把 Web 界面和 Go 后台编译进同一个程序，运行时无需 Node.js、数据库或外部 CDN。Windows 还提供 Rust 原生客户端和托盘。只管理本机服务时可以不安装 Tailscale。

### 从源码启动 Web 版

准备 Git、Python 3.9 或更高版本，以及 [go.mod](go.mod) 指定的 Go 工具链。以普通用户运行以下命令，Linux 上可将 `python` 换成 `python3`。

```sh
git clone https://github.com/TudouXiang/Orbit.git
cd Orbit
python -B scripts/sync_sources.py
go run .
```

打开 [本机控制台](http://127.0.0.1:9780/)。如果端口已占用，改用 `go run . -port 9781` 并访问 [9781](http://127.0.0.1:9781/)。首次同步从两个公开仓库获取[锁定版本](docs/sources.md)，并逐文件校验。

| 运行环境 | 入口 |
| --- | --- |
| Windows x64 桌面 | 按 [桌面构建说明](native/README.md) 运行 `.\native\build.ps1`，双击 `dist\Orbit.exe`。关闭窗口后可从托盘唤醒。 |
| Debian / Armbian ARM64 | 参阅 [Linux 运行方式](docs/guide.md#运行)。无桌面时可以用 SSH 隧道访问。 |
| LubanCat 常驻主机 | 使用 [部署与维护指南](deploy/lubancat/README.md) 配置 systemd、权限和管理入口。 |

> 默认只监听 `127.0.0.1`。普通用户首次运行时默认不启用登录密码，本机其他用户和进程也能访问。多人共用主机请先设置 `ORBIT_PASSWORD`，用户名为 `orbit`。未启用面板密码时，部分管理操作需在本机选择配置目录里的 `operator.key`。[账号与授权说明](docs/guide.md#设置)

## 共享第一个服务

假设电脑上已经运行了 Grafana，你想用手机查看仪表盘。先在两端登录 Tailscale，确认电脑的 Tailscale CLI 支持 [Serve](https://tailscale.com/docs/features/tailscale-serve)，并在 Tailnet 中启用 HTTPS。

1. 在 **发现服务** 找到 `3000` 并添加，或在「添加服务」中粘贴 `http://localhost:3000`。先点「打开」确认本机页面可用。保存服务不会自动共享。
2. 打开这一行的 **Tailscale 共享** 开关。只想临时使用，可以改从「… → 临时共享」选 30 分钟。HTTP 服务还可勾选「仅本机所属的 Tailscale 账号可访问」。
3. 在手机连接 Tailscale 后，打开 Orbit 给出的 HTTPS 地址。遇到问题时，点「… → 检查共享」区分需要登录、域名被拒和服务无响应。[核验与排障](docs/guide.md#验证和临时共享)

<details>
<summary>查看临时共享设置与不同协议的访问方式</summary>

<img src="docs/images/sharing.png" width="420" alt="为 Grafana 选择共享 30 分钟，并限制为当前 Tailscale 账号">

HTTP 服务通过 HTTPS 反向代理。已有的 HTTPS 服务和原始 TCP 服务使用 TCP 转发，保留应用原有协议。数据库等没有网页的服务可复制远程地址，用对应客户端验证。Orbit 的本机检查无法验证另一台设备的访问权限。

</details>

**退出 Orbit 后，普通 Serve 规则仍会保留**。端口改作他用前，关闭对应开关并核对 `tailscale serve status`。Orbit 使用 Serve，不会启用公网 Funnel。若想从手机操作 Orbit 本身，请另行配置[面板管理入口](docs/guide.md#通过-tailscale-管理-orbit)。

## 日常操作

- **忘了端口**　按 <kbd>Ctrl</kbd> + <kbd>K</kbd> 搜服务名。回车打开网页或复制 TCP 地址，<kbd>Shift</kbd> + <kbd>Enter</kbd> 查看详情。
- **服务只能查看**　在「编辑服务 → 更多选项」[关联系统服务](docs/guide.md#日常使用)，或配置为[托管程序](docs/guide.md#托管程序)。已有进程占用端口时，Orbit 不会直接接管。[Windows 程序绑定](docs/local-bindings.md)
- **一起启动开发环境**　在「工作场景」里依次加入数据库、后端和前端。已就绪的端口会被复用，其他服务按顺序启动。
- **查看哪些服务已共享**　点搜索框旁的行星图标进入服务星图。绿点表示服务运行中，网络标记表示已共享。点节点可打开详情，手机上从「…」进入启停操作。

<p align="center">
  <img src="docs/images/atlas.png" alt="星环主题中的服务星图，六个节点围绕主机分布" width="75%">
  <img src="docs/images/mobile.png" alt="深蓝主题的手机布局，显示端口、共享开关和常用操作" width="21%">
</p>

## 工作台

| 想完成的事 | 从这里开始 |
| --- | --- |
| 接入现有工具，让 Gatus 监测服务、ntfy 推送故障 | [插件目录与示例](https://github.com/TudouXiang/Orbit-Plugins) · [托管与启停](docs/tools-runtime.md) · [账号权限](docs/plugin-accounts.md) |
| 查找服务中断前后的变化，记录修复办法 | [故障诊断](docs/integrations.md) · [本机知识库](docs/health.md) |
| 查看同网设备、切换出口或让 LubanCat 提供出口 | [Tailscale → 管理网络](docs/tailscale.md) |
| 看网络质量，管理 Mihomo，按站点选择备用线路 | [网络质量](docs/netcenter.md) · [Mihomo 控制台](docs/mihomo.md) · [SmartClash](docs/smartclash.md) |
| 从常在线设备唤醒电脑，检查开发环境是否就绪 | [多设备管理与远程唤醒](docs/fleet.md) |
| 定时执行任务，比较并恢复配置 | [自动化和快照](docs/jobs.md) |

内置插件随 Orbit 编译。第三方程序、服务账号和节点订阅需自行准备。要单独运行智能分流，可以直接使用 [SmartClash 的 Web 或桌面版](https://github.com/TudouXiang/SmartClash)。

## 开发与维护

[源码同步](docs/sources.md) · [插件开发](docs/plugins.md) · [测试与性能对比](CONTRIBUTING.md) · [构建与发布](docs/release.md) · [升级与回退](deploy/update/README.md)
