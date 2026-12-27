# Orbit 插件

## 使用

在「设置 → 插件设置」中，已启用的每个插件都有一行。可查看对应实例、设置随 Orbit 启动、编辑连接及凭据。File Browser、ntfy 支持在实例停止时直接管理原生账号和权限，详见 [操作说明](plugin_accounts.md)。ntfy 推送连接既可填写令牌，也可填写 `用户名:密码`。

从 Orbit 打开本机 HTTP 工具时，浏览器在独立回环端口加载工具并应用当前配色、字体、材质和圆角。七个内置网页工具有专门的样式，其余已接入的本机网页使用通用样式。每个浏览器可按插件关闭「跟随 Orbit 外观」。重新从 Orbit 打开后生效。独立端口与工具原始端口的网页存储分开，首次打开可能需要重新登录原工具。

远程同步适用于 Orbit 的「仅本人」HTTP 共享。旧的直连共享保持原貌，可在插件设置中确认切换为仅本人。直接访问原端口、外部网站、第三方 HTTPS、TCP 及其他应用管理的共享不会被代理改写。网页原有的内容安全策略仍生效，限制加载样式的页面可能保留原配色。API、文件下载和事件流不做主题改写。

在工作台打开插件管理。内置插件可以单独启用或停用。通过 Tailscale 管理的账号、已经登录的操作者和通过本机密钥验证的操作者均可维护插件。预览访客只能看到当前启用的内置工具目录。

- **启用** 会让已有连接重新可用。尚未配置的插件仍需连接相应服务。推荐列表里的 Mihomo 直接使用「网络质量」专用界面。
- **停用** 会隐藏插件和对应的连接，拒绝新的检查、动作、故障通知和关联任务。连接、凭据、任务与监测配置会保留，重新启用后续计划可继续运行。已经发出的操作无法撤回，待进行中的请求结束后再停用。
- **Mihomo** 停用时暂停 Orbit 的节点查询、测速和自动切换，保留原有控制器配置和策略，不影响普通网卡、站点检测和 Tailscale 诊断。
- **自定义网页插件** 可随时添加、改名和调整图标、分类、默认端口及说明。默认端口仅供新增连接时填写，修改它不会迁移已保存的连接。删除前先移除其全部连接。内置插件只能停用。
- **服务启停** 由插件详情和「我的服务」共同管理。停用插件后，已运行的外部应用和系统服务仍继续运行。若需要结束程序，请在「我的服务」核对目标并停止。

已有工具使用和凭据说明见 [工具集成与故障诊断](INTEGRATIONS.md)。

## 持久化与兼容性

配置文件与本机服务配置保存在同一目录。以默认配置名为例。

- `services.json.plugins` 保存版本号、停用的 ID 和最多 64 个自定义网页插件。此处不含目标 URL、登录凭据或可执行脚本。
- `services.json.apps` 继续保存工具连接和凭据。Mihomo 仍使用 `services.json.network`。这些文件中可能含敏感信息，应限制访问权限。
- 旧版首次升级时保留既有连接，内置插件默认可用。启用插件本身不会创建账号、探测默认端口或执行远程命令。
- 如果插件文件无法读取或结构异常，所有插件会暂停，并保留原文件供排查。先备份并修复原文件，然后重启。直接移走此文件会使内置插件恢复默认启用状态，并隐藏原来的自定义插件。
- 自定义插件有稳定的随机 ID。请连同原始 ID 一并恢复备份。去掉某个编译期插件后，对应连接保持休眠。恢复同一个 ID 的原插件后才会重新可用。不要把已有 ID 分配给其他工具。

## 插件 API

客户端沿用 Orbit 的同源请求、`X-Orbit` 请求头及操作员验证。以下接口都需要操作员权限。POST 请求使用 JSON，拒绝额外字段。

| 方法和地址 | 请求内容 |
| --- | --- |
| `GET /api/plugins` | 无。返回 `plugins` 与 `readOnly`。 |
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

在 `orbit` 目录添加 `plugin_<id>.go`。Go 编译时将静态注册的插件一起打包。已有协议实现可参考 `plugin_gatus.go` 和 `plugin_ntfy.go`。一个只检查网页入口的插件可以这样写。

```go
package main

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

## 验证

下列测试使用临时配置、模拟响应和回环监听器。

```sh
go test -race -run 'Test(Plugin|App|Jobs|PrivatePreview|Network|Health)' .
go test -run '^$' -bench '^Benchmark(PluginPanel|PluginPublicPanel|PluginCatalog|AppRefresh|AppPanel)$' -benchmem -count=3 .
```
