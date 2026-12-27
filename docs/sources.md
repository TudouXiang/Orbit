# 组装 Orbit 源码

[Orbit](https://github.com/TudouXiang/Orbit) 维护主程序、插件接口、工作台和 Windows 桌面客户端。[Orbit-Plugins](https://github.com/TudouXiang/Orbit-Plugins) 的 `overlay/` 提供内置插件、Mihomo 控制台、工具运行时及相关测试。[SmartClash](https://github.com/TudouXiang/SmartClash) 维护智能分流内核、Web 界面和独立桌面应用。安装发行包时无需 Git 或 Python。

## 首次构建与更新

安装 Git、Python 3.9 及以上和 go.mod 指定的 Go。以下命令在 Orbit 根目录执行。Linux 可以用 `python3`。默认通过 HTTPS 读取两个公开仓库，按 [锁定文件](../scripts/sources.lock.json) 的完整提交号取回源码，逐文件验证 SHA-256。切换分支或更新 Orbit 后，也请先运行同步。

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

脚本将 [`overlay/internal/orbit/`](https://github.com/TudouXiang/Orbit-Plugins/tree/main/overlay/internal/orbit) 的插件代码同步到宿主 `internal/orbit/`，与服务后台一起编译。`overlay/` 下的网页、测试和部署脚本也沿用宿主目录结构。SmartClash 只同步 `smartclash/`、网页脚本、样式和标记。同步时将 Go 导入前缀换为 `orbit/smartclash/`，将 `web/mark.svg` 映射为 `web/sc-mark.svg`。各仓库独立版本控制，应用的后台共享方式见[智能分流说明](smartclash.md)。

## 升级依赖

在对应的独立仓库中修改、测试、提交并推送。检查两个本地仓库的 HEAD 都是准备采用的版本后，执行以下命令。

```sh
python -B scripts/sync_sources.py --update-lock --plugins ../Orbit-Plugins --smartclash ../SmartClash
git diff -- scripts/sources.lock.json .gitignore
python -B scripts/sync_sources.py --check
go test -count=1 ./...
go vet ./...
```

在 Orbit 提交锁定文件、忽略清单与宿主变更。同步生成的文件由 `.gitignore` 排除，直接在这些文件中编辑不会出现在宿主的 `git diff` 中。`.orbit-sources.json` 记录上次安装的摘要。从旧目录结构升级时，脚本只自动迁移根目录下未被修改、在 `internal/orbit/` 有同名目标且仅包名从 `main` 变为 `orbit` 的插件 Go 文件。若本地文件存在改动或有其他旧文件需要移除，脚本会列出冲突路径并停止。先把改动保存在对应的源仓库，确认后移走冲突文件再同步。不要强制把生成的副本加入 Orbit。

## 离线构建与持续集成

离线时使用上面的两个本地仓库路径，确保本地包含锁定的提交和需要的 Go、Rust 依赖。原生构建脚本使用 `--if-needed` 校验已安装的源码，全部匹配时直接复用。

GitHub Actions 与本地默认构建使用相同的同步命令。无须配置跨仓库令牌。任一仓库无法读取或文件摘要不匹配时，构建会停止。
