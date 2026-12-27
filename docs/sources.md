# 组装 Orbit 源码

[Orbit](https://github.com/TudouXiang/Orbit) 维护主程序、插件接口、工作台和 Windows 桌面客户端。[Orbit-Plugins](https://github.com/TudouXiang/Orbit-Plugins) 的 `overlay/` 提供内置插件、Mihomo 控制台、工具运行时及相关测试。[SmartClash](https://github.com/TudouXiang/SmartClash) 维护智能分流内核、Web 界面和独立桌面应用。安装发行包时无需 Git 或 Python。

## 首次构建与更新

安装 Git、Python 3.9 及以上和 go.mod 指定的 Go。以下命令在 Orbit 根目录执行。Linux 可以用 `python3`。默认通过 Git 已有的身份读取两个私有仓库，按 [锁定文件](../scripts/sources.lock.json) 的完整提交号取回源码，逐文件验证 SHA-256。切换分支或更新 Orbit 后，也请先运行同步。

```sh
python -B scripts/sync_sources.py
go mod download
go test -count=1 ./...
go build .
```

已检出两个仓库时，可指定本地路径。脚本读取锁定提交，忽略未提交的改动。加 `--check` 只核对文件，不写入工作目录。

```sh
python -B scripts/sync_sources.py --plugins ../Orbit-Plugins --smartclash ../SmartClash
python -B scripts/sync_sources.py --plugins ../Orbit-Plugins --smartclash ../SmartClash --check
```

插件文件沿用宿主的相对路径，编译进同一个 Go 程序。SmartClash 只同步 `smartclash/`、网页脚本、样式和标记。同步时将 Go 导入前缀换为 `orbit/smartclash/`，将 `web/mark.svg` 映射为 `web/sc-mark.svg`。各仓库独立版本控制，应用的后台共享方式见[智能分流说明](../SMARTCLASH.md)。

## 升级依赖

在对应的独立仓库中修改、测试、提交并推送。检查两个本地仓库的 HEAD 都是准备采用的版本后，执行以下命令。

```sh
python -B scripts/sync_sources.py --update-lock --plugins ../Orbit-Plugins --smartclash ../SmartClash
git diff -- scripts/sources.lock.json .gitignore
python -B scripts/sync_sources.py --check
go test -count=1 ./...
go vet ./...
```

在 Orbit 提交锁定文件、忽略清单与宿主变更。同步生成的文件由 `.gitignore` 排除，直接在这些文件中编辑不会出现在宿主的 `git diff` 中。`.orbit-sources.json` 记录上次安装的摘要。若文件被本地改过，或有旧文件需要移除，脚本会列出路径并停止。先把改动保存在对应的源仓库，确认后移走冲突文件再同步。不要强制把生成的副本加入 Orbit。

## 离线构建与持续集成

首版分仓时，原提交 `6940fcd` 的所有构建输入与锁定的两个版本逐字节一致。完整克隆可执行 `python -B scripts/sync_sources.py --from-history` 直接使用该快照。该模式仍会核对所有摘要。浅克隆缺少此提交时，使用默认同步或指定本地仓库。

当前 GitHub Actions 无需额外凭据即可从该历史快照构建。首次升级使源码内容变化前，应为 Orbit 配置仅可读取这两个源仓库内容的 Actions 密钥 `ORBIT_SOURCES_READ_TOKEN`。主分支和标签可用它拉取锁定版本。其他分支与拉取请求不接触该密钥，使用历史快照。若锁定内容已变化，快照校验会失败，需为这些工作流准备新版可信构建输入。
