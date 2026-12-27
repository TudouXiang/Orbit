# 开发与验证

## 代码导航

Orbit 使用单个 Go 模块和内嵌的原生 HTML、CSS、JavaScript。首次检出后按[源码同步](docs/sources.md)组装锁定版本的插件，再用 Go 1.26.1 下载 go.mod 中的依赖并构建。

- [`main.go`](main.go) 是命令行入口，向 [`internal/orbit/run.go`](internal/orbit/run.go) 传入版本号和可选的 Windows 桌面程序校验值。`Run` 负责启动服务、调度后台任务和退出。
- [`internal/orbit/`](internal/orbit/) 包含服务管理逻辑。`routes.go` 处理 HTTP 请求和权限，`state.go` 汇总快照，`actions.go` 串行处理写操作，`config.go` 负责配置与原子写入。
- `host_windows.go` 和 `host_linux.go` 分别采集主机信息。[`internal/procnet/tcp.go`](internal/procnet/tcp.go) 解析 Linux 监听表，可在任意平台用模拟数据测试。
- [`web/`](web/) 包含页面和静态资源服务，按文件内容生成版本标识，首次请求 gzip 时压缩并缓存结果。[独立手机入口](web/fleet-mobile.html) 由设备控制服务提供。
- `web/app.js` 管理页面和快照索引，`web/list.js` 只替换内容有变的行。修改缓存时请同时覆盖状态切换、筛选、置顶和焦点保留。
- 插件、系统服务与共享分别参阅 [插件说明](docs/plugins.md)、[托管工具](docs/tools-runtime.md) 和 [LubanCat 部署](deploy/lubancat/README.md)。

Go 单元测试和基准测试与所属包放在一起。`go test ./...` 覆盖全部 Go 包，`go test ./internal/orbit` 只测服务后台，`go test ./internal/procnet` 只测监听表解析，`go test ./web` 只测静态资源服务。浏览器和端到端脚本集中在 [`tests/`](tests/)。

## 本地检查

```sh
python -B scripts/sync_sources.py
go mod verify
go test -count=1 ./...
go vet ./...
go test -race -run 'TestStatic|TestProcSocketSelection' ./internal/... ./web
```

竞态检测需要支持的本机 Go 工具链与 C 编译器。Windows 上的真实插件测试从环境变量 `ORBIT_TEST_TOOL_BIN` 读取工具安装目录，在独立的临时数据目录执行。请勿把运行中的服务数据复制进源码目录。

安装 Python Playwright 和 Chrome 后可运行以下界面测试。首页用例使用 500 个模拟服务，在本地加载静态资源。共享和工作流测试另起临时实例，传入本次构建的可执行文件路径。

```powershell
python -B tests/home_render.py --report before.json
python -B tests/directory.py
python -B tests/sharing.py --exe .\Orbit.exe
python -B tests/workflow.py --exe .\Orbit.exe
```

## 性能对比

在变更前后用相同的机器、浏览器和测试数据重复运行。首页脚本会先预热，再记录单行更新与搜索的样本。将 `before.json` 留在本机。

```sh
python -B tests/home_render.py --report after.json --compare before.json
go test -run '^$' -bench 'BenchmarkStatic|BenchmarkProcTCP' -benchmem -count=5 ./internal/... ./web
```

`BenchmarkStaticColdIndex` 包含构造静态文件索引与首次压缩 HTML，脚本和样式在收到请求时才压缩。它不计浏览器下载全部资源的耗时。`BenchmarkProcTCP` 使用合成的连接表，仅测监听记录解析，不计读取 /proc 的时间。

## 提交前

仅提交源码、文档和可复用的测试。保留部署脚本的 LF 换行符。用 `git diff --cached --check` 检查暂存内容，排除数据库、日志、备份、面板配置、域名绑定和密钥。
