# Windows 本机程序绑定

在「我的服务」点击服务名，查看「启停方式」。显示「本机程序 · 独立控制」时，Orbit 按原启动配置管理应用。显示「由 Orbit 托管」的工具实例请参见 [本机工具托管](tools-runtime.md)。「未关联」仅监测端口。显示具体 Windows 服务名时，启停操作由系统服务管理器处理。

### 原有程序的启停关联

Orbit 识别 `D:\WorkSoftware\LocalServices` 下现有的四个程序。已关联的服务可在列表中直接点「启动」或「停止」，也可从「…」中重启。需要核对关联时，打开「编辑服务 → 更多选项 → Windows 服务名」，确认下列固定标识与本机端口匹配。更换电脑、安装路径、端口或启动参数后，请先取消旧关联，再核对新配置。Linux 不运行这四项适配器。

- `orbit-local:harbor` 管理 8420 的 Harbor，使用 Node.js 运行 `Harbor\server.cjs`。
- `orbit-local:metacubexd` 管理 9098 的面板，使用 Node.js 运行 `panel.cjs`。它与代理核心独立。
- `orbit-local:magpie` 对应 3425 的 Magpie API。它与 3430 的 Web 界面由同一程序提供，停止和重启会同时影响两者。
- `orbit-local:paseo` 管理 6767 的 Paseo。停止和重启会断开正在使用的网页和客户端。先保存工作，确认可以断开后再操作。停止时使用已安装 CLI 的 `daemon stop --keep-terminals`，正常关闭失败时不强制结束，也不承诺任务或客户端会自动恢复。

### 启动与停止

编辑或操作这些绑定需要 Orbit 操作权限。本机未设置面板密码时按提示选择 `operator.key`，Tailscale 本人管理入口可直接操作。停止或重启 Paseo 和 Clash Verge 服务前，还需勾选「我已保存工作，确认可能中断当前连接」。故障诊断可监测这些服务，但不允许自动恢复这两项，避免中断远程连接。

原有登录启动项和 `Start-LocalServices.ps1` 保持原样。Orbit 只匹配脚本中已知的启动项和必要环境设置，逐一启动所选程序。不会运行整份启动脚本。Paseo 使用原来的数据目录、监听地址和 Web 设置。Magpie 沿用现有 `Magpie.url` 的密钥，仅在启动前读取并交给子进程，Orbit 不保存它。请保护原快捷方式和安装目录。

Orbit 不接管原进程的标准输出，新启动的程序也不向 Orbit 写入标准输出。应用本身的日志仍由应用维护。退出 Orbit 不主动停止这些程序。「插件管理 → 随 Orbit 启动」只影响使用插件模板登记的实例。若有其他工具在管理同一程序，请避免同时操作。

状态读取检查本机 IPv4 回环监听和可执行文件，短时间内多个页面和任务共用一次结果，最长缓存 250 毫秒。状态不能替代业务健康检查。监听冲突或进程身份不明时请检查原始配置，不要重复启动。

停止前再次读取实际监听，使用 Windows 进程句柄、创建时间、可执行文件和完整参数核对目标。Paseo 还须匹配实际父进程和本机 PID 锁。Harbor、MetaCubeXD 和 Magpie 没有在此适配器中使用独立的优雅退出接口，确认停止时会直接结束已核验的目标进程，请先保存正在处理的内容。重启前先核对启动配置，确认旧进程退出、端口释放后再启动。身份核对依赖 Windows PowerShell 和 CIM 查询。安装路径或命令不再匹配时，Orbit 拒绝操作。

### Windows 系统服务的单次授权

若普通账户缺少启停权限，服务详情会提示「需要在 Windows 主机上授权启停」。已登记的 `MySQL84`、`clash_verge_service`、`MSSQLSERVER`、`hasplms` 和 `NahimicService` 可单次申请启动或停止。请从「我的服务」选择具体服务，核对影响后点「在主机请求授权」。即使已通过 Tailscale 账号验证，仍需在 Windows 主机桌面确认这一次系统授权。取消授权不会执行操作。

停止数据库会影响使用它的应用。Clash Verge 的操作目标是 Windows 服务 `clash_verge_service`。停止它可能中断整台电脑的代理，重新启动服务后还需由 Clash Verge 加载代理核心。MetaCubeXD 仅提供面板，重启它不会重启代理核心。

单次授权只运行系统目录中的 `sc.exe`，使用固定服务名和单个动作。Orbit 本身不提升权限，不保存凭据，不在自动恢复中调用这个入口。返回后还需核实服务状态。若需重启，请分别确认停止和启动。

### 开发验证

`go test -run '^TestLocalBinding' ./internal/orbit` 仅对临时回环测试进程执行启停，验证重复启动、错误参数、冲突端口与结果隔离。`go test -run '^$' -bench '^BenchmarkLocalBinding' -benchmem ./internal/orbit` 对比读取原生状态和连续读取快照。需要核对原安装时，在四个服务都正常运行的 Windows 主机上以 `ORBIT_LOCAL_BINDING_CHECK=1` 执行 `go test -count=1 -run '^TestLocalBindingLiveReadOnly$' ./internal/orbit`。该检查只读取原脚本、监听信息、进程标识与 Paseo 的 PID 记录，不启动、停止或重启任何实际服务，也不读取 Magpie 的密钥。
