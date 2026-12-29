# 网络质量

在「工作台」里打开「网络质量」，也可以直接访问 `/#network`。首次只读取本机网卡和已有记录。业务检测、Tailscale 诊断、控制器连接与自动切换都需要本机操作员授权。首次验证请使用 Orbit 登录凭据或配置目录内的 `operator.key`。

## 网卡流量

点击网卡名称查看该接口最近一分钟的接收和发送速率。「全部网卡」可展开虚拟网卡与断开的接口。接口累计值来自操作系统，网卡重新连接、重置或主机重启后可能改变。

Windows 使用 [GetIfTable2](https://learn.microsoft.com/en-us/windows/win32/api/netioapi/nf-netioapi-getiftable2) 返回的 [MIB_IF_ROW2](https://learn.microsoft.com/en-us/windows/win32/api/netioapi/ns-netioapi-mib_if_row2) 字节计数。Linux 读取 [内核网卡统计](https://docs.kernel.org/networking/statistics.html) 和 sysfs。Tailscale 使用用户态网络时，系统可能没有独立接口。虚拟接口与物理接口会重复统计同一流量，因此页面按接口分别展示。

页面可见时默认每两秒取样，按实际间隔计算速率。多标签页在一秒内共享一次采样。首个样本、计数器重置或长时间离开页面后，需要再一次取样才能显示速率。离开或隐藏页面会暂停采样。

## 远程省流

手机通过 Tailscale 打开 Orbit 时，可在「设置」里开启「远程省流」。开关保存在当前浏览器，同源标签页会同步。主页自动刷新的最短间隔为 30 秒，手动刷新保持原样。网络质量和 Mihomo 每 10 秒取样，工作台设备页每 60 秒刷新。关闭后恢复原来的刷新偏好。

这个选项只调整页面请求。它不会替你关闭业务检测或改变主机的选线策略。要减少自动测速，请另行打开[智能分流的低带宽模式](smartclash.md)。

## 业务检测与每日简报

「检测一次」通过本机网络分别访问 OpenAI 和 Claude 的模型列表、GitHub API 首页及 Docker Hub 注册表。程序不携带业务凭据、浏览器 Cookie 或代理环境设置，也不跟随重定向。操作系统的路由、VPN 或透明代理仍可能影响结果。

延迟覆盖 DNS、TCP、TLS 和等待响应头的时间，单次超时为六秒。HTTP 2xx 表示接口已响应。需要认证的接口返回 401 时会标注需认证。403、429 和连接错误计入探测失败。失败率反映这些请求的结果，无法据此判断链路丢包或账号能否正常使用。

开启「定时检测」后，即使关闭页面，Orbit 运行期间也会每 30 分钟检查一次。每日简报按浏览器本地日期分组，延迟中位数只计成功样本。业务记录最多保存 1,344 个样本。

## Mihomo 线路

Windows 检测到 Clash Verge 的控制管道时，可用「使用 Clash Verge 本机管道」连接。Orbit 检查管道所属进程，无需另开端口。取消勾选即可手动填写本机 External Controller 的端口与密钥。手动连接仅支持 `127.0.0.1`。密钥保存在 Orbit 配置文件旁的 `.network` 文件中，按操作系统用户权限保护，未另行加密。接口不会回传密钥。更换端口需重新输入密钥。「断开连接并删除配置」会移除控制密钥、节点历史与自动规则，Mihomo 会保留当前线路。

选择手动策略组和目标业务，勾选最多八个叶节点。根据 [Mihomo 官方 API](https://wiki.metacubex.one/api/)，策略组的整体测速可能清除固定选择。Orbit 只对各节点调用 `GET /proxies/{name}/delay`，最多四个并发请求，跳过嵌套策略组、DIRECT 和 REJECT。返回值由 Mihomo 测得，与本机检测走的路径和计时方式可能不同。排行在同一策略组及目标业务内先比较失败率，再比较成功请求的延迟中位数，最多保留 1,536 个样本。业务与节点记录均按最近七天滚动更新。

自动切换默认关闭。启用时必须勾选当前节点和至少一个备选，并确认授权。每十分钟检测一次。连续两轮都由同一备选胜出，且两轮中当前线路均失败或备选均快至少 20% 和 50 毫秒，才会切换。切换后冷却 30 分钟。若其他客户端更改了当前选择，下一次自动检测会退出自动模式。在 Orbit 手动切换也会关闭自动模式。切换会影响使用该策略组的所有应用。

## Tailscale 诊断

点击「读取设备」，选择一台在线设备再点击「诊断连接」。后端重新确认设备属于当前网络，随后执行两次 [Tailscale ping](https://tailscale.com/docs/reference/tailscale-cli#ping)。界面展示收到响应的平均耗时与最后一次路径。路径可能由 DERP 中继转为直连。无法识别的结果会标记为未知。

## 隔离验证

在 Orbit 目录中执行 `go test -race -run '^TestNetwork' ./internal/orbit`，以及 `go test -run '^$' -bench '^BenchmarkNetworkTraffic$' -benchmem ./internal/orbit`。基准使用 24 张模拟网卡，重复请求测量一秒缓存窗口内的采样开销。

安装 Python Playwright 和 Chrome 后，执行 `python tests/netcenter.py --exe ./Orbit.exe`。浏览器测试使用临时配置和仅监听回环地址的模拟控制器，拦截业务检测、网卡数据及 Tailscale 诊断请求。Go 测试通过注入传输层和命令返回值检查失败处理、冷却和切换条件。
