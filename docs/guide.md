# Orbit 使用手册

[返回首页](../README.md) · [本机运行](#运行) · [远程管理](#通过-tailscale-管理-orbit) · [密码与设置](#设置) · [服务启停](#日常使用) · [端口共享](#tailscale-共享) · [工作台](#工作台) · [外观](#液态玻璃与星图) · [数据与构建](#数据和构建)

## 运行

首次使用请先按[源码运行步骤](../README.md#从源码启动-web-版)启动 Web 版，或按 [Windows 桌面构建说明](../native/README.md)生成包含原生客户端的程序。

LubanCat 的安装、备份和升级见 [LubanCat 维护说明](../deploy/lubancat/README.md)。

- Windows x64 单文件发布版双击 `Orbit.exe`，在同一台电脑打开 [http://127.0.0.1:9780](http://127.0.0.1:9780)。也可点击托盘图标打开原生桌面，或使用 `Orbit.exe -open` 直接显示主窗口。保留后台进程即可，关闭主窗口会回到托盘。
- Debian / Armbian ARM64 将 `orbit-linux-arm64` 复制到设备后执行 `chmod +x orbit-linux-arm64` 和 `./orbit-linux-arm64`。无桌面时，从电脑执行 `ssh -N -L 9780:127.0.0.1:9780 用户名@设备地址` 并打开上面的地址。电脑本地已经使用 9780 时，可让设备端执行 `./orbit-linux-arm64 -port 9781`，隧道两端和浏览器同时改用 9781。
- 面板仅监听 IPv4 回环地址。普通账户默认无需登录，本机其他用户和进程也可调用它。多人主机上请在运行前设置环境变量 `ORBIT_PASSWORD`，用户名固定为 `orbit`。以管理员或 root 运行且未指定密码时，启动终端会打印一次性生成的本次运行密码。请优先使用只具备所需权限的普通账户。
- 默认只允许在本机管理。普通服务列表拒绝挂载面板自身端口。获取系统服务或 Tailscale 的操作权限需要由操作系统单独授权。

### 通过 Tailscale 管理 Orbit

默认关闭。仅在可信主机上使用。Orbit 启动时读取配置文件旁的账号绑定文件。其中 `host` 为完整的节点域名和 HTTPS 端口，`account` 为 Tailscale 登录名转小写后按 UTF-8 计算的 SHA-256 十六进制小写摘要。没有绑定文件或身份不匹配时拒绝远程访问。

- `services.json.owner` 启用完整管理。该账号下能访问此节点的个人设备都可操作服务、托管程序、端口共享及工作台。远程无需传输 `operator.key`。Windows 未设置面板密码时，Orbit 还会核对转发连接属于本机 Tailscale 服务。Linux 默认要求 `ORBIT_PASSWORD`。单用户设备可让普通账户运行 Orbit，设置 `ORBIT_TAILSCALE_SSO=1` 并移除 `ORBIT_PASSWORD`，用已绑定的 Tailscale 账号直接管理。此模式要求本机 tailscaled 以 root 运行，且 Orbit 能读取 `/proc/net/tcp` 核对本机代理连接。板上本地回环访问也无需密码。
- `services.json.preview` 只允许查看服务状态和工作台。管理文件优先。切换模式时只保留一个文件并重启 Orbit，刷新已打开的网页。

使用默认端口时，先确认 Serve 的 9780 端口空闲，再在主机上运行 `tailscale serve --bg --https=9780 http://127.0.0.1:9780`。使用同一账号的设备连接 Tailscale 后，在浏览器打开命令返回的 HTTPS 地址。若主机设置了登录密码，仍需登录。入口依赖 [Serve 的用户身份头](https://tailscale.com/docs/features/tailscale-serve)，带标签且没有用户身份的设备无法使用。不要使用 Funnel 或原始 TCP 转发。

需要直接用设备域名打开 Orbit 时，可在原 `services.json.owner` 中增加 `"defaultHTTPS": true`，保留带 `:9780` 的 `host` 和原账号，重启 Orbit。确认 443 空闲且没有 Funnel 后，在主机上运行 `tailscale serve --bg --https=443 --set-path=/ http://127.0.0.1:9780`。已有指向此面板的 443 私网根映射时无需重建。现在可同时使用 `https://device.example.ts.net/` 和原端口。两个入口各自校验请求来源。若 443 已用于其他服务，请保留其配置。参见[双入口验收和撤销方法](../deploy/lubancat/README.md#默认-https-首页)。

关闭 9780 入口可运行 `tailscale serve --https=9780 off`。后台规则独立于 Orbit 进程，在停用 Orbit 或更换本机端口前应先关闭。若要同时撤销应用授权，移走账号绑定文件并重启 Orbit。

## 设置

右上角齿轮集中管理四类设置。外观与常规保留场景配色、点击效果、动态效果、自动刷新、提醒和导入导出。在「账号与登录 → 管理版本」查看当前构建、[预置升级与回退版本](../deploy/update/README.md)。设计规范显示当前主题的实际色值、字级、间距、圆角和材质。插件设置按已启用插件列出本机实例、启动方式与连接，可搜索名称定位。

普通用户运行时默认关闭面板密码。在「账号与登录」中启用并保存后，浏览器会要求使用新账号登录。启用时只保存加盐的密码摘要。关闭后移除凭据。本机管理需已验证操作密钥，已绑定的 Tailscale 管理设备直接进入设置。启动环境指定的密码和管理员运行时的登录由启动方式控制。

若忘记自行设置的面板密码，设备管理员可以先停止 Orbit，移走配置文件旁的 `services.json.account`，再启动并重新设置。请保留 `services.json.owner` 以及 `operator.key`。管理插件原生账号请参阅 [File Browser 和 ntfy 账号权限](plugin-accounts.md)。

### Magpie 与原 Harbor 入口

在「设置 → 插件设置 → Magpie」中可以更换这台设备的 WebKey。仅显示是否配置和运行状态。输入两遍新值，确认允许重启后保存。WebKey 为 16–4096 个英文字母、数字或 `-._~`。更新前请保存工作，运行中的网页和 API 会一起短暂中断，已停止时仅更新配置。Windows 写入原来的 Magpie.url，LubanCat 通过专用助手更新服务环境。WebKey 与 API 网关令牌、面板密码相互独立。

Windows 迁移节点需在本机配置中显式启用 `"gateway": true`，并保留设备所有者绑定。Orbit 在 9780 按 Tailscale HTTPS 入口区分服务。点击「设置 → 插件设置 → 原 Harbor 入口」可单独开关或打开原地址。只接受同一所属账号的 Serve 连接，拒绝 Funnel。Magpie Web 8443、Paseo 8444、MetaCubeXD 8447 分别对应本机 3430、6767、9098。MetaCubeXD 保留同源的 /mihomo/ 控制器。原 443 首页默认跳转到 9780，开启 `defaultHTTPS` 后直接显示 Orbit。/magpie、/paseo、/clash 保留跳转。443 开关只控制首页和短链接。Paseo 的独立 6767 共享仍在 Tailscale 列表中单独控制。

这组入口依赖 Orbit 运行。桌面端退出后重新打开 Orbit.exe 即可恢复，无须手动重挂。不要同时运行旧 Harbor 的规则同步程序。原入口发生冲突时会停止自动修改，请先核对其他服务的 Serve 配置。

## 日常使用

- **添加服务** 在「发现服务」里找到本机端口，点击「添加」。也可以从首页手动填写名称、端口和协议。本机地址以 `http://` 或 `https://` 开头时选择相应协议，数据库等非网页服务选 TCP。保存服务不会自动共享。
- **查找服务** 在「我的服务」里搜索名称、进程或端口。输入多个词时会同时匹配。标题旁的「全部」可切换到「已共享」「可启停」等筛选。点击列标题依次切换升序、降序和添加顺序。长列表随滚动分批显示，搜索会检查全部项目。
- **打开与复制** 点击「打开」访问本机网页。TCP 服务显示「复制」。点击端口也能复制本机地址。点击服务名查看进程、系统服务和远程地址。
- **启停** 对已关联系统服务的项目，点击「启动」或「停止」，核对名称后确认。「…」可重启、编辑或移除。手机上的启停入口也在「…」内。「仅监测」表示只查看端口，无法停止独立程序。状态来自系统服务管理器或端口监听信息，不能保证应用健康。
- **关联服务** 在「更多选项」里填写 Windows 服务名或 systemd 服务名，确认它确实控制目标应用。发现端口时若归属明确，会自动填入。也可以进入「发现服务 → 系统服务」直接管理系统中已注册的服务。
- **操作记录** 保留最近 200 条服务操作，解锁后另列最近 500 条工作台事件。浏览器保存配色、动效、视图和刷新间隔。

## 快速操作

- 在「添加服务」的名称或端口框粘贴 `http://localhost:3000/dashboard`，核对识别的协议、端口和打开路径。所有服务都使用 IPv4 回环地址。路径会存入配置，避免包含访问令牌。
- 右键服务行可复制本机地址、端口或现有共享地址。「…」里可以置顶、调整同组内顺序、查看占用端口的进程。排序和置顶保存在当前浏览器。
- Windows 默认端口下提供托盘菜单和全局快捷键。默认 Alt+Space，被占用时依次尝试 Ctrl+Alt+Space 和 Ctrl+Alt+O。可在托盘菜单临时切换或停用，启动参数 `-no-desktop` 关闭桌面集成。网页内按 Ctrl+K，输入名称或端口。回车打开网页或复制 TCP 地址，Shift+回车查看详情。输入框没有选中文字时，Ctrl+C 复制服务地址。
- 「工作场景」按列表顺序运行。已就绪的端口直接复用，只启动绑定的系统服务或托管程序。每项最多等待 30 秒，检测只确认 TCP 已接通。停止执行不会关闭已经启动的服务。浏览器可能阻止自动打开多个页面，结果行仍提供可点击的链接。
- 「设置 → 日夜配色、提醒与服务备份」可切换自动配色、页面内提醒和导入导出。提醒随页面刷新检测。备份包含图标、名称、端口、协议和路径，不含托管参数、权限、共享规则和工作场景。导入跳过已添加的端口。

## 托管程序

- 在已添加的服务中选择「… → 托管程序」。已关联系统服务的项目请先解除关联。输入可执行文件的绝对路径、参数和工作目录。Windows 使用 .exe，可将脚本路径作为解释器的参数。程序需要自行监听服务指定的端口。建议使用前台运行的程序，Linux 上脱离进程组的子进程可能无法跟随主程序停止。Windows 停止会终止整个任务中的进程，请先保存工作。
- 未启用登录密码时，首次配置、启停、变更托管服务共享或查看日志时需要同目录的 `operator.key`。只在本机面板中选择该文件。凭据保留在当前标签页会话中。启用了登录密码的实例使用已有登录授权。以最小权限运行，只托管自己信任的程序，避免把密码放入参数或日志。
- Orbit 只控制自己启动的程序。已有独立进程占用端口时拒绝接管。可选异常重试，连续短时崩溃会暂停。日志在内存中保留最近 300 行，支持暂停、过滤、复制。退出 Orbit 会停止其托管的进程，下次需手动启动。

## Tailscale 共享

在 Web 版的「Tailscale → 端口共享」（`#tailscale`）管理 Serve 规则。要查看同网设备、切换出口或调整 DNS 和子网路由，点[「管理网络」](tailscale.md)（`#tailnet`）。这些操作作用于运行 Orbit 的主机。

- 需要本机已安装并登录支持 Serve 的 Tailscale CLI。HTTP 后端用 HTTPS 反向代理，需在 Tailnet 启用 HTTPS。TCP 和本机 HTTPS 使用原始 TCP 转发，保留应用原协议和证书。远程端口默认与本机一致，可在「编辑服务 → 更多选项」里修改。
- **点击服务所在行的 Tailscale 开关会立即发布或撤销共享。** 发布前确认目标端口、应用身份验证和 Tailnet 访问策略，尤其是数据库、代理和管理 API。Orbit 只使用 Serve，未启用 Funnel。关闭面板、停止应用或重启机器不会自动清理持久共享。端口改作他用前务必先关闭共享。
- 开启共享后，点击开关旁的图标可打开远程网页或复制 TCP 地址。也可在「Tailscale」查看所有规则。只有 Orbit 记录且与当前节点、端口、协议、目标完全匹配的规则可以关闭。外部规则只读，隐藏本机代理路径。
- 不要同时通过 CLI 或其他面板编辑同一个端口。若命令超时或本机磁盘写入失败，请先核对 `tailscale serve status`。外部变更后可点击「需核对」检查失效关联。

### 验证和临时共享

- 新建规则后，Orbit 重新读取实际 Serve 配置，再通过本机 Tailscale IP、节点域名和有效证书访问已保存的网页路径。检查会移除查询参数与片段，不跟随跳转。点击「… → 检查共享」可以重测。共享页也可只读核验外部 HTTPS 入口，复杂映射只检查入口根路径。网页内容、JSON 数据、授权要求、跳转和不完整响应分开提示。本机检查无法代替其他设备的浏览器渲染、登录或访问策略验证。TCP 转发只确认规则，仍需用对应客户端验证。
- Magpie API 经隧道访问时需要启用「设置 → 网络与共享 → 高级 → 允许本机隧道接入」，并在客户端用网关密钥做 Bearer 认证。使用 `/v1/models` 核对模型列表。只读网关密钥可访问用量等数据，模型列表需要具备相应权限的密钥。不要把密钥写进服务网址。
- 若出现 `Invalid Host header`，优先在目标应用中允许这台节点的准确域名，不建议关闭 Host 验证。对支持 `daemon.hostnames` 的 Paseo 可核对该项。不要为管理类接口开放匿名访问。
- 「临时共享」支持 30 分钟、2 小时、1 天或长期。计时从保存起算，可续期。普通共享使用持久化 Serve 规则。退出 Orbit 不会自动删除普通规则，到期任务会在下次运行时补做。设备离线或 CLI 失败期间可能延迟，需核对 Serve 状态。
- HTTP 可选「仅本机所属的 Tailscale 账号可访问」。Orbit 使用独立回环端口，校验 [Tailscale Serve 的身份头](https://tailscale.com/docs/features/tailscale-serve)和目标域名，再转发到应用。此模式依赖 Orbit 运行，带标签节点或缺失用户身份的请求无法使用。只适用于可信本机，不能防止本机用户直接访问应用。正常退出时尝试移除此模式下的规则。异常断电、进程被强杀、CLI 无响应时，[持久化规则](https://tailscale.com/docs/reference/tailscale-cli/serve)可能残留。重启后请核对端口占用和入口状态。到期会拒绝新请求，已有长连接可能保留到规则清理完成。

## 工作台

在「工作台 → 设备」中选择同一 Tailscale 账号下的 Orbit 主机，查看服务和资源状态。具体条件见 [多设备管理](fleet.md)。在「工作台 → 诊断」中可以查看故障前后快照，并将恢复方案保存到[本机故障知识库](health.md)。

打开面板时先加载一份完整状态，随后通过同源事件流接收变化字段。切到后台后暂停，断线时自动轮询并重试。

在顶栏选择「工作台」。工具、插件、网络、设备、诊断与自动化按需加载。首屏不连接第三方工具。本机控制台没有登录密码时，部分功能会要求选择配置目录的 `operator.key`，验证只在当前标签页保留。

- [插件管理](plugins.md) 里可以启用或停用工具、导入和回退带检查规则的插件、维护网页入口、查看关联实例。可导入 [Ollama 模型库清单](https://github.com/TudouXiang/Orbit-Plugins/blob/main/overlay/examples/ollama.json) 试用。插件开关控制 Orbit 的集成功能，程序启停单独操作。
- [本机工具与启停](tools-runtime.md) 介绍程序包放置、实例登记、随 Orbit 启动和首次配置。[Windows 已有服务](local-bindings.md) 介绍如何复用本机的启动方式。可选部署见 [Healthchecks](https://github.com/TudouXiang/Orbit-Plugins/blob/main/overlay/deploy/healthchecks/README.md) 和 [Ollama](https://github.com/TudouXiang/Orbit-Plugins/blob/main/overlay/deploy/ollama/README.md)。
- [工具集成与故障诊断](integrations.md) 包含工具接入说明、服务监测、依赖、自愈、处理笔记和 AI 分析。按 Ctrl+K 输入「接入 Forgejo」或「6767 打不开」，也可从服务行的「…」发起诊断。
- [Tailscale](tailscale.md) 可连接或断开本机、复制设备地址和设置出口。通过 Tailscale 管理入口访问时，禁止断开本机连接和开启入站屏蔽。
- [Mihomo 控制台](mihomo.md) 支持在工作台查看实时流量、选择节点、管理连接和订阅，并核对和修改核心运行参数。
- [智能分流 SmartClash](smartclash.md) 支持合并多份订阅、混合地区组和按站点回退。可先离线预演，代理默认关闭。
- [网络质量](netcenter.md) 显示网卡吞吐、业务可用性、Mihomo 线路排行和 Tailscale 连接路径。外部检测与切换默认关闭。
- [设备控制](fleet.md) 支持局域网唤醒、定时唤醒、就绪检查、配对 Windows 主机和独立手机入口。需要可用的常在线控制端，默认不开放远程监听。
- [自动化](jobs.md) 管理定时任务、配置快照、差异预览和恢复保护。定时任务与监测需要 Orbit 保持运行。
- 「操作记录」可在解锁后按来源查看最近的服务操作及工作台事件。来源链接返回对应工作台。网络只合并状态变化及当前规则最近一次自动切换。工具操作保留最近 120 次手动提交的名称、时间和结果，省略消息正文与上游响应。
- 顶栏调色板可预览并应用原版、云岫、海角、松林、都会、星环、风旅或深蓝。每套风格支持日景、夜景与跟随山景。外观按浏览器保存。

工具与自动化连接已有部署。打开页面不会安装应用、创建账户、启动自愈、发送唤醒包或开放共享。配置目录下的 `.apps`、`.health`、`.activity`、`.fleet`、`.network` 及定时任务文件可能包含本机信息或凭据，未额外加密。请限制目录访问权限，勿公开分发。旧版服务配置继续使用。

## 液态玻璃与星图

- 默认使用液态玻璃和水滴点击效果。右上角设置可以切回经典深色，也可以把点击效果切换为星芒、光波、像素或关闭。灵动模式下才会显示粒子和跟随效果。部分浏览器不支持背景折射时会保留半透明和边缘高光。
- 点击搜索框右侧的行星按钮打开服务星图。中心行星代表本机，周围的节点代表筛选后的服务。绿点表示运行中，青色网络标记表示已挂载。连线动效用于呈现关联关系，不测量实际流量。手机和服务数量较多时支持翻页。
- 点击星图节点、服务图标或名称查看本机地址、系统服务和现有挂载。可以复制地址、打开 Web 页面或进入编辑。点击星图中心打开主机详情。
- 在灵动模式下打开点击特效，连续点三次左上角 Orbit 标志会出现流星雨。

## 山景和动态效果

点击右上角齿轮可以预览暮色、极光、晚霞和月夜，搭配萤火、落樱、飘雪或晴空。点保存后记住选择，取消或按 Esc 可还原。设置只在本浏览器生效。

- 灵动模式下，移动鼠标会带动山林视差。点击天空会出现流星，点击信号塔或刷新状态会触发光波。用 Tab 聚焦山景后按 Enter 或空格也能点亮流星。
- 轻量模式降低帧率并关闭视差、交互粒子等特效。静止模式关闭动效，服务状态仍按设置刷新。
- 系统开启“减少动态效果”时优先保持静止。切到后台或滚动到看不见横幅时，山景暂停绘制。

## 快捷键与资源趋势

- 单击右上角的 ⌘ 图标，或按 Ctrl+K / Cmd+K，输入服务名、端口、视图或主题名后，用上下键选择、回车打开。选择工作场景并按回车会执行该场景。
- 点横幅右上角的全屏按钮进入山景时钟，点关闭或按 Esc 返回。浏览器无全屏权限时采用页面内铺满。
- 点 CPU、内存、磁盘进入资源趋势，保留当前标签页最近 60 个真实样本。刷新页面后重新采集。手动刷新可立即增加样本。曲线上可拖动或按方向键查看不同时间点。
- 前端的折射、转场和动效代码均已内置，无需联网加载素材。设计和技术参考包括 [Apple 的液态玻璃演示](https://developer.apple.com/videos/play/wwdc2025/219/)、[Codrops 的玻璃折射案例](https://tympanus.net/codrops/2026/09/08/building-an-infinite-liquid-glass-grid-with-three-js-webgpu-and-tsl/)和 [MDN 的视图转场文档](https://developer.mozilla.org/en-US/docs/Web/API/ViewTransition)。

## 性能和刷新

状态查询共享 2 秒内的快照，系统服务列表最多复用 5 秒。手动刷新绕过已完成的快照。相同的并发请求仅采集一次。正常写入后会使旧快照失效，编辑时也会核对打开表单时的服务配置，避免覆盖其他标签页已经保存的更改。页脚显示实际采集时间。标签页处于后台时不自动刷新。

样式和脚本按内容生成版本标记，浏览器可缓存未变动的资源。配置和状态接口不允许浏览器缓存。山景在空闲时降低帧率，弹窗打开时暂停。普通点击按粒子所在区域绘制。

## 数据和构建

默认配置是 Windows 的 `%APPDATA%\Orbit\services.json` 或 Linux 的 `~/.config/Orbit/services.json`（遵循 XDG_CONFIG_HOME）。可用 `-config 路径` 指定其他文件。关闭程序后再备份或编辑配置，同一配置只运行一个实例。首次启动会从已识别的常见服务创建条目，其余可在服务发现添加。

使用 Go 1.26.1，密码处理依赖 `golang.org/x/crypto`。首次构建前执行 `python -B scripts/sync_sources.py` 和 `go mod download`。运行 `go test ./...` 和 `go vet ./...`，然后执行 `go build -trimpath -o Orbit.exe .`。交叉编译 ARM64 时设置 `CGO_ENABLED=0`、`GOOS=linux` 和 `GOARCH=arm64`，再执行 `go build -trimpath -o orbit-linux-arm64 .`。

自动化测试包含只读的真实监听和系统状态查询。Tailscale 写入采用模拟命令。Linux 集成测试使用临时目录里的替代命令验证启停与挂载流程。交叉编译验证目标平台的构建兼容性，实际设备的启动和共享需独立验证。

## 本地复测

以下命令均在 Orbit 仓库根目录运行。先按[源码同步](sources.md)组装锁定版本的插件、共享代码和测试脚本。

在已安装 Python Playwright 和 Chrome 的电脑上，进入项目目录执行以下命令。带 `--live` 的脚本需要本机端口 9780 正在运行 Orbit。浏览器交互和渲染测试拦截写请求。工作流测试会另起一个使用临时配置和端口的 Windows 实例，模拟共享和系统服务，实际保存、编辑和移除的只有临时测试条目。

```powershell
python tests/interactions.py --live
python tests/effects.py --live
python tests/directory.py --live
python tests/workflow.py --exe .\Orbit.exe
python tests/shortcuts.py --exe .\Orbit.exe
python tests/managed.py --exe .\Orbit.exe
python tests/scenes.py --exe .\Orbit.exe
python -B tests/apps.py --exe .\Orbit.exe
python -B tests/netcenter.py --exe .\Orbit.exe
python -B tests/fleet.py --exe .\Orbit.exe
python -B tests/diagnosis.py --exe .\Orbit.exe
python -B tests/jobs.py --exe .\Orbit.exe
python -B tests/workbench.py --exe .\Orbit.exe
python -B tests/plugins.py --exe .\Orbit.exe
python -B tests/sharing.py --exe .\Orbit.exe
python -B tests/wardrobe.py --name check
python tests/bench.py after.json --compare before.json
```

工作台用例在独立端口和临时配置下测试。工具操作、远程控制、手机共享、线路变更、定时提醒和 AI 分析使用本机样例接口、模拟设备或替代命令。通过这些测试不代表任意版本的外部服务已经可用。工作台跨风格用例覆盖八套外观与五档宽度。可给 `workbench.py` 添加 `--shots 截图目录` 输出示例主机截图。

对比前先在旧版运行 `python tests/bench.py before.json`。测试在同一台电脑上复用回环 HTTP 连接，分别预热后取 31 次连续读取和 11 次强制刷新耗时的中位数。Chrome 测试统计 15 轮搜索「windows」再清空到布局完成的中位时间，以及首次页面实际传输的脚本和样式体积。快照命中耗时只表示短时间重复读取的速度。服务启停、Tailscale 写入和全新采集仍由操作系统、命令行及网络决定。
