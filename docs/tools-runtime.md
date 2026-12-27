# 本机工具托管

打开「工作台 → 插件管理」（`/#plugins`）。已有服务可从「详情 → 接入已有服务」填写实际地址。需要 Orbit 负责启停时，使用下方的本机模板。插件开关控制功能是否可用，实例旁的「启动」「停止」控制程序运行。

## 登记和管理本机实例

1. 如出现「解锁插件管理」，点开后选择本机配置目录的 `operator.key`。已通过面板密码或 Tailscale 本人管理入口验证时，可直接操作。只读预览不提供插件管理。
2. 在「推荐」或「全部」里选择已启用的插件。点「重新检测」查找新安装的程序。「可外接」表示暂时未检测到匹配的本机程序，仍可连接已有服务。
3. 点「添加到本机」，核对可执行文件和空闲端口（1024 至 65535），确认「添加到我的服务」。需要第二个实例时，可在「详情」选择「添加本机实例」，另选端口。登记只创建独立配置和启停关联，初始为停止状态，不会开放共享、发送推送或创建备份。
4. 在「本机」筛选中启动或停止实例。多个实例可点「管理实例」按端口选择。点击名称或「详情」可查看日志、重启正在运行的程序、打开网页、接入工具或移除已停止的实例。「我的服务」中也可管理这些实例。
5. 需要读取工具状态或调用动作时，点实例旁的「接入」，补齐连接所需的凭据和参数，再「保存并检查」。程序已运行只表明进程已启动，首次初始化和接口授权仍需在对应工具完成。

## 随 Orbit 启动

在「详情」里按端口选择「随 Orbit 启动」并确认。设置按实例保存，下次 Orbit 启动时生效，不改变当前进程状态，也不会把 Orbit 添加到操作系统的登录启动项。端口被占用、配置变化或程序校验失败时不会接管其他进程，可查看操作记录和托管日志。

停用插件会暂停关联检查、动作和自动化，保留连接与启动设置。已经运行的实例可继续运行或手动停止，停用期间跳过随 Orbit 启动。重新启用插件后可手动启动，或等待下次 Orbit 启动。想长期取消自动启动时，点「取消随 Orbit 启动」。仅手动停止某个实例会保留其启动设置。

退出 Orbit 时会结束由它托管的程序。原有登录启动项和 [Windows 本机程序绑定](local-bindings.md) 不使用这套启动设置。

## 准备工具

优先使用操作系统和 CPU 架构匹配、来源与校验和已确认的官方发行包。Windows 使用 `.exe`，Linux 使用有执行权限的二进制文件。将主程序及其配套文件放到 `services.json` 同级的 `tools/bin/<插件 ID>/` 中。Windows 默认配置目录是 `%APPDATA%\Orbit`。举例而言，Windows 上的 ntfy 主程序放在 `%APPDATA%\Orbit\tools\bin\ntfy\ntfy.exe`。

检测优先检查以上位置，再检查 Windows 的 Program Files 和当前用户 Programs 目录，或 Linux 的 `/usr/local/bin`、`/usr/bin`、`/opt/<插件 ID>`，最后检查 PATH 中前 64 个不同的绝对目录。只匹配固定名称的常规文件，不运行探测命令、不连接示例端口、不读取用户凭据。可用清单缓存 30 秒。手动重新检测会更新结果，登记时再次检查程序路径。

## Windows x64 离线包

本次构建另附 `Orbit-tools-windows-x64.zip`，包含 ntfy、Gatus、OliveTin、Backrest 及其 restic、Syncthing、Beszel Hub 与 File Browser。主程序 `Orbit.exe` 中包含插件界面、接口适配器和启动模板，独立工具可以按需安装和更新。压缩包不含现有服务数据、连接信息和密钥。

在新主机上，先用同目录 `SHA256SUMS` 核对压缩包。解压至空目录，按 `manifest.json` 核对文件，将所需的 `bin/<插件 ID>` 子目录复制到 `%APPDATA%\Orbit\tools\bin\` 下。保留子目录和配套运行文件，遇到同名安装时请先备份。进入工作台的「插件管理」，点击「重新检测」即可登记。不要将 Windows 程序包用于 ARM64 Linux。

需要调整已登记工具端口时，请在插件详情添加新实例，再更新所需连接。每个实例数据独立。若原工具已有数据，迁移前应先备份并按工具说明操作。

## 各工具的首次配置

登记的工具使用独立目录 `tools/data/<插件 ID>/<端口>/`。下表为模板默认端口，端口已被占用时可以另选空闲端口。启动后优先从主机的浏览器打开，配置登录和访问权限后再决定是否共享。连接配置需要的 API 密钥、计划 ID、主题名等参见 [工具集成](integrations.md)。

| 插件 ID | 主程序 | 默认端口 | 首次启动后 |
| --- | --- | --- | --- |
| ntfy | [ntfy](https://docs.ntfy.sh/install/) | 18081 | 使用 [serve 配置](https://docs.ntfy.sh/config/) 绑定回环地址。设置访问权限并订阅主题后再测试手机通知。 |
| gatus | [gatus](https://github.com/TwiN/gatus) | 18080 | 初始每分钟检查 Orbit 的本机 TCP 端口。在 `config/config.yaml` 添加应用健康检查。若官方无对应平台的二进制包，可从官方源码构建或连接已有服务器。 |
| olivetin | [OliveTin](https://docs.olivetin.app/config.html) | 1337 | 保留发行包的 `webui`。额外内部接口使用本机 1338、1340 和 1341。动作库初始为空，按需编辑 `config.yaml` 并配置访问控制。 |
| backrest | [backrest](https://github.com/garethgeorge/backrest) | 9898 | 优先使用同目录的可信 `restic`。未提供时 Backrest 可能自动下载安装。初始化管理员、仓库和备份计划后，再关联计划 ID。 |
| syncthing | [syncthing](https://docs.syncthing.net/users/syncthing.html) | 8384 | 独立设备身份。初始仅回环监听，不共享目录，不启用发现、中继或端口映射。按需在 [配置](https://docs.syncthing.net/users/config.html) 中设置设备地址、同步监听、认证和共享目录。 |
| beszel | [beszel](https://beszel.dev/guide/hub-installation) | 8090 | 使用 Hub 主程序。创建管理员，按需安装 Agent 并配对。 |
| filebrowser | [filebrowser](https://github.com/filebrowser/filebrowser) | 18082 | 仅提供独立的 `files` 子目录。当前版本的首次管理员密码在托管日志中，登录后立即更换。 |
| ai | [ollama](https://docs.ollama.com/cli) | 11434 | 参见 [可选安装与模型接入](https://github.com/TudouXiang/Orbit-Plugins/blob/main/overlay/deploy/ollama/README.md)。Linux ARM64 独立包保留 `ai/bin/ollama` 与 `ai/lib/ollama`。填写模型名和含 `/v1` 的基础地址，模板不会下载模型。 |
| mihomo | 已有控制器 | 以实际控制端口为准 | 在「网络质量」连接当前 Mihomo 控制器，由 Clash Verge 等原有程序负责核心启停，避免重复占用代理端口。 |
| healthchecks | 独立服务 | 以部署地址为准 | 在工具连接中配置 [Healthchecks](https://healthchecks.io/docs/) API 地址与只读凭据。心跳地址在「自动化」中单独设置。 |

## 维护

- 初始配置只在新目录中创建。重复登记不会覆盖已有数据。移除服务后数据仍保留，手动卸载前请检查备份。
- 启动时会核对工具的路径、参数、独立目录和主程序 SHA-256。Backrest 同目录的 restic 一并核验。登记只记录当时的程序内容，请事先验证发行包来源。独立配置目录中的文件可包含访问凭据，请限制本机权限。
- 更新工具前停止服务并备份数据与配置。可先用新端口登记新版本，在独立目录验证，再按工具官方迁移说明导入原数据。程序内容变化时旧登记会拒绝启动，保留旧程序可以回退。不要直接将旧版本的 `.orbit-tool-v1` 校验文件拷到新目录。
- 通过 Orbit 停止 Windows 托管进程会关闭整个作业。备份、同步或文件写入期间，请等待任务结束再停止程序。已使用系统服务、自启动、容器等方式管理的实例，优先保留原有启停方式并接入已有地址。

## 验证模板

执行 `go test -run '^TestToolRuntime' ./internal/orbit` 检查参数、目录隔离、缓存、并发和替换保护。Windows 可将 `ORBIT_TEST_TOOL_BIN` 设置为已核验的独立 `tools/bin` 绝对目录，再运行 `go test -run '^TestToolRuntimeReal$' -count=1 -v ./internal/orbit`。后者会复制其中的工具，用临时目录和端口验证启动、回环 TCP 监听、HTTP 响应、停止和端口释放。未提供的主程序会跳过，测试不会接管现有实例。
