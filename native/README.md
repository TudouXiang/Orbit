# Orbit Windows 桌面端

`Orbit.exe` 在本机默认端口 9780 启动原有 Go 后台和 Rust 原生桌面。自启动时只加载系统托盘，单击即可打开。再次启动同一配置的 Orbit 会唤醒已有的窗口。`Orbit.exe -open` 用于桌面快捷方式，从冷启动直接显示窗口。关闭窗口后会释放渲染器，保留后台与托盘。`-no-desktop` 可禁用桌面集成。

## 日常操作

- 在本机服务中点击名称修改端口、协议、启动关联和跳转路径。更多菜单可以重启、复制地址，或者查看托管程序日志。
- 端口发现可直接添加监听项。只有已关联的系统服务、本机程序和托管进程支持启停。
- 共享弹窗显示目标端口、有效期和访问范围。仅关闭 Orbit 能核验归属的共享。托管入口与外部规则可在完整共享管理中核对。
- 插件管理支持按用途和接入状态过滤、开关插件、启停已安装的单实例工具。智能分流读取本机 SmartClash 的组、节点评分与当前线路。分组编辑、工作台和高级设置可从桌面跳到浏览器。
- `Ctrl+K` 呼出快速启动器，`Ctrl+F` 搜索当前列表，`F5` 刷新。全局快捷键可在右键托盘菜单中调整。托盘关闭后重新启动 Orbit 可恢复。
- 如需从桌面打开 SmartClash，把 `SmartClash.exe` 和它的后台放在 Orbit 同一目录，或在当前 Orbit 配置目录中创建 UTF-8 的 `smartclash.path`，只写一行本地 `SmartClash.exe` 的完整路径。没有关联时会打开 Web 版。

## 构建和验证

在 64 位 Windows 安装 Git、Python 3.9 或更高版本、Go 1.26.1、Rust stable MSVC、Visual Studio C++ Build Tools 和 Windows SDK。构建脚本会核对源码摘要，缺少文件或版本变化时从 GitHub [同步源码](../docs/sources.md)。在仓库根目录运行

```powershell
.\native\build.ps1
python -B tests\orbit_native.py --exe .\dist\Orbit.exe --desktop .\native\Orbit-Desktop.exe
```

脚本运行 Rust 和 Go 桌面测试，将 Rust 客户端嵌入 `dist\Orbit.exe`。可传 `-Version v0.5.0` 设置版本号。附加集成测试需要图形桌面和 Python 3，使用临时端口与临时配置。仅使用 `go build .` 时不会嵌入桌面。

发布包在启动时校验 Rust 客户端的完整 SHA-256。优先复用匹配的 `Orbit-Desktop.exe`，否则在同目录按版本摘要原子创建 `Orbit-Desktop-<摘要>.exe`。不会覆盖已有文件。安装目录需位于可写的本地固定磁盘。无法启动原生客户端时保留原有托盘与 Web 入口。回退旧版本时复用与旧构建匹配的文件。

客户端使用 egui、Win32 和 DWM。后台经本机 HTTP 接口提供状态和执行操作，沿用原有登录、操作权限和配置存储。窗口关闭后暂停状态轮询，托盘事件与后台消息会按需唤醒线程。Linux 和 LubanCat 仍使用无头后台与 Web 页面。
