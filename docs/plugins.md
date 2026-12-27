# Orbit 插件

## 使用

在「设置 → 插件设置」中，已启用的每个插件都有一行。可查看对应实例、设置随 Orbit 启动、编辑连接及凭据。File Browser、ntfy 支持在实例停止时直接管理原生账号和权限，详见 [操作说明](plugin-accounts.md)。ntfy 推送连接既可填写令牌，也可填写 `用户名:密码`。

从 Orbit 打开本机 HTTP 工具时，浏览器在独立回环端口加载工具并应用当前配色、字体、材质和圆角。七个内置网页工具有专门的样式，其余已接入的本机网页使用通用样式。每个浏览器可按插件关闭「跟随 Orbit 外观」。重新从 Orbit 打开后生效。独立端口与工具原始端口的网页存储分开，首次打开可能需要重新登录原工具。

远程同步适用于 Orbit 的「仅本人」HTTP 共享。旧的直连共享保持原貌，可在插件设置中确认切换为仅本人。直接访问原端口、外部网站、第三方 HTTPS、TCP 及其他应用管理的共享不会被代理改写。网页原有的内容安全策略仍生效，限制加载样式的页面可能保留原配色。API、文件下载和事件流不做主题改写。

在工作台打开插件管理。内置插件可以单独启用或停用。通过 Tailscale 管理的账号、已经登录的操作者和通过本机密钥验证的操作者均可维护插件。预览访客只能看到当前启用的内置工具目录。

- **启用** 会让已有连接重新可用。尚未配置的插件仍需连接相应服务。推荐列表里的 Mihomo 使用[内置控制台](mihomo.md)，与「网络质量」共用控制器连接。
- **停用** 会隐藏插件和对应的连接，拒绝新的检查、动作、故障通知和关联任务。连接、凭据、任务与监测配置会保留，重新启用后续计划可继续运行。已经发出的操作无法撤回，待进行中的请求结束后再停用。
- [SmartClash 智能分流](smartclash.md) 自带分组与本机 HTTP / SOCKS5 网关。与同一用户的独立客户端共享状态。停用插件时其他运行中的入口可继续接管，最后一个入口退出时关闭监听和内核。
- **Mihomo** 停用时暂停 Orbit 的节点查询、测速和自动切换，保留原有控制器配置和策略，不影响普通网卡、站点检测和 Tailscale 诊断。
- **自定义网页插件** 可随时添加、改名和调整图标、分类、默认端口及说明。默认端口仅供新增连接时填写，修改它不会迁移已保存的连接。删除前先移除其全部连接。内置插件只能停用。
- **服务启停** 由插件详情和「我的服务」共同管理。停用插件后，已运行的外部应用和系统服务仍继续运行。若需要结束程序，请在「我的服务」核对目标并停止。

已有工具使用和凭据说明见 [工具集成与故障诊断](integrations.md)。

## 导入一个免编译插件

在「工作台 → 插件 → 导入」点「填入 Ollama 示例」或选择 [Ollama 模型库](https://github.com/TudouXiang/Orbit-Plugins/blob/main/overlay/examples/ollama.json)，也可粘贴 JSON。预览会显示版本、只读路径和检查规则。安装后在「自定义」里点「接入」，例如填入本机已有服务的地址 `http://127.0.0.1:11434`。检查只统计模型，不会触发推理。网页入口仍使用连接中的基础地址。

- 每份清单用 `schema: 1` 和稳定的小写分段标识，例如 `com.ollama.models`。每段以字母开头，可包含小写字母、数字及连字符。版本用三段非负整数，各不超过六位。更新时只改版本与需要变更的字段。
- 名称、分类、图标和端口沿用网页插件的校验。检查路径相对于本机保存的连接前缀，必须以单个斜杠开始，不接受其他主机、查询、编码转义或目录跳转。清单不能传入账号、脚本、启动命令或请求头。
- `http` 检查 2xx。使用 `json-count` 时，`field` 指定数组路径。使用 `json-equals` 时，`field` 指定字符串、数值或布尔字段，并提供 `equals` 字符串，例如 `{"adapter":"json-equals","path":"/ready","field":"server.healthy","equals":"true"}`。字段以点分隔，最多八层。JSON 响应限制为 256 KiB，状态仅返回比较结果或数量。
- 详情可导出当前清单，升级时会对比新旧规则。保留一份可回退清单，回退后可重新导入较高版本。已有连接、启用标记与实例不会被重建。多个标签同时修改时需重新确认当前版本。正在检查的插件不能更新或删除。记录仅保留最近 50 条变更，不记录服务响应或凭据。
- 手工新建的网页入口使用随机 ID。清单安装的 ID 根据分段标识稳定生成。相同标识代表同一插件，导入前请核对来源、版本及规则。切勿将现有标识改作其他用途。

## 持久化与兼容性

配置文件与本机服务配置保存在同一目录。以默认配置名为例。

- `services.json.plugins` 保存版本号、停用的 ID 和最多 64 个自定义插件及最近的变更记录。此处不含目标 URL、登录凭据或可执行脚本。旧版 Orbit 不识别新增的清单和记录字段。回退到旧发行版前请备份该文件，如发生插件暂停，需恢复旧版配置副本或切回新版本。
- `services.json.apps` 继续保存工具连接和凭据。Mihomo 仍使用 `services.json.network`。这些文件中可能含敏感信息，应限制访问权限。
- 旧版首次升级时保留既有连接，内置插件默认可用。启用插件本身不会创建账号、探测默认端口或执行远程命令。
- 如果插件文件无法读取或结构异常，所有插件会暂停，并保留原文件供排查。先备份并修复原文件，然后重启。直接移走此文件会使内置插件恢复默认启用状态，并隐藏原来的自定义插件。
- 自定义插件有稳定的本机 ID。请连同原始 ID 一并恢复备份。去掉某个编译期插件后，对应连接保持休眠。恢复同一个 ID 的原插件后才会重新可用。不要把已有 ID 分配给其他工具。

## 插件 API

客户端沿用 Orbit 的同源请求、`X-Orbit` 请求头及操作员验证。以下接口都需要操作员权限。POST 请求使用 JSON，拒绝额外字段。

| 方法和地址 | 请求内容 |
| --- | --- |
| `GET /api/plugins` | 无。返回 `plugins` 与 `readOnly`。 |
| `POST /api/plugins/preview` | 整份插件清单。校验并返回规范化内容，不写盘。 |
| `POST /api/plugins/install` | `package` 传清单对象，`expected` 传现有版本（首次安装传空字符串），`confirm` 传 true。 |
| `POST /api/plugins/rollback` | `id` 传本机插件 ID，`expected` 传当前版本，`confirm` 传 true。 |
| `POST /api/plugins/toggle` | `{"id":"gatus","enabled":false}` |
| `POST /api/plugins/manifest` | `{"name":"项目文档","port":8000,"mark":"code","group":"开发","help":"本地文档站"}`，编辑时传入原有 `id`。 |
| `POST /api/plugins/delete` | `{"id":"已有的自定义插件 ID","confirm":true}` |

成功修改后返回新列表和目标 `id`。条目沿用 `appType` 的展示字段，并提供 `enabled`、`recommended`、`native`、`custom` 和 `connections`。连接数包含停用时保留的连接。工具清单接口 `GET /api/apps` 只返回已启用的通用连接插件。未通过验证时隐藏用户连接和自定义插件内容。

### 本机实例接口

- `GET /api/tool-services` 查询启动模板、可执行程序位置、关联端口和各实例的随 Orbit 启动设置。传入 `?fresh=1` 可重新检测。
- `POST /api/tool-services` 提交模板的 `id`、原样返回的 `executable`、空闲的 `port` 和 `confirm: true`。服务端再次检查程序和端口，创建尚未启动的实例。
- `POST /api/tool-services/startup` 接收实例的 `port`、`managed` 和布尔值 `enabled`，控制下次启动。不会改变当前运行状态。关闭的插件在启动时跳过。
- 单个实例的启动、停止、重启和移除复用原有 `/api/action`。插件实例的本机端口、协议和启动模板固定。需要改变端口时，先在插件管理添加独立实例，新实例使用新数据目录。旧连接和数据不会自动迁移。

## 开发一个内置插件

在 [Orbit-Plugins 的 `overlay/internal/orbit/` 目录](https://github.com/TudouXiang/Orbit-Plugins/tree/main/overlay/internal/orbit) 添加 `plugin_<id>.go`，提交后在 Orbit [更新源码锁定版本](sources.md)。Go 编译时将静态注册的插件一起打包。已有协议实现可参考 `plugin_gatus.go` 和 `plugin_ntfy.go`。一个只检查网页入口的插件可以这样写。

```go
package orbit

func init() {
    registerPlugin(appPlugin{
        appType: appType{
            ID: "projectdocs", Name: "项目文档", Group: "开发",
            Port: 8000, Mark: "code", Help: "检查本地文档站点。",
        },
        order: 310,
    })
}
```

- 使用唯一且稳定的小写 ID，保留 `web-` 前缀给用户创建的插件。`order` 控制目录排序，`recommended` 将插件标记为推荐。
- 读取接口时指定 `Read` 相对路径和 `summarize` 回调。只返回可展示的汇总值，避免记录服务原文、访问令牌或私人信息。
- 参数名 `Param` 和参数验证函数 `validate` 成对提供。通过 `Auth` 声明 `bearer`、`basic`、`raw` 或 `key`。敏感操作可设置 `sensitive`。
- 可操作插件需同时提供 `Action` 和 `build`。后者返回相对路径及 JSON 数据，空载荷表示 GET。使用通用连接层的 URL、权限、证书、跳转、体积和超时检查。新增操作需提供明确的界面确认及可重复运行的本机模拟测试。
- 专用界面可以选择 `native`。后台任务也必须检查插件状态。独立外发路径应通过 `pinPlugin` 获得执行许可，结束时 `defer unpinPlugin`。常规工具使用 `hub.find`、`hub.invoke` 即可。
- 网页自定义插件只有入口检查和打开链接两项能力。运行时不支持上传或解释 Go、脚本或动态链接库。

### 接入托管进程和账号

启动模板直接写在本插件的 `appPlugin.local` 中。通用运行时按同一份注册信息派生插件列表、实例发现、参数校验、启动、日志、设置与账号入口。只做网页连接可以不填。

- `toolSpec` 声明程序名、默认端口、说明和可选的 `args`、`env`、`seed`、`dirs`、`helper`。启动时按同一模板复算参数和程序摘要。模板有改动时测试旧版服务能否继续使用。不要把外部输入直接当作命令。
- `inputs.Body` 可以为 `text` 或 `url`，`Example` 配置参数示例，`HTTPS` 指定默认协议。必填项从 `validate("")` 推导。开关、日志和随 Orbit 启动会从托管声明生成。文件权限和主题权限通过 `accountKind` 选择表单，并由 `accounts` 回调负责原生账号操作。其他权限模型需要新增表单和校验。
- 新增插件时检查 `GET /api/plugins` 的 `capabilities`，用回环模拟服务测试成功、错误响应、停用、空凭据和缓存失效。在单独测试配置中验证启动、停止、重新加载和数据保留。

## 验证

可用 `Orbit.exe -check-plugin examples/ollama.json` 离线检查清单，不启动面板或访问网络。

下列测试使用临时配置、模拟响应和回环监听器。

```sh
go test -race -run 'Test(Plugin|Extension|NestedItem|App|Jobs|PrivatePreview|Network|Health)' ./internal/orbit
go test -run '^$' -bench '^Benchmark(ExtensionCount|PluginPanel|PluginPublicPanel|PluginCatalog|AppRefresh|AppPanel)$' -benchmem -count=3 ./internal/orbit
```
