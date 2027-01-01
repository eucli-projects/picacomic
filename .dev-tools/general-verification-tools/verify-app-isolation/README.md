> 归属：[应用验证工具](../README.md)

# verify-app-isolation：真实桌面端双开自隔离与宿主控制协议验收原子

通过独立复制装配目录并注入哨兵环境变量，同机并发拉起真实 `pica_comic.exe` 验证 FastWindow v5 桌面契约、`user-data/` 扁平便携隔离、单实例转发、参数覆盖优先级与进程树零泄漏。

## 怎么跑

```powershell
node .dev-tools/general-verification-tools/verify-app-isolation/run.mjs
# 或经由仓根统一动作清单：
go -C .dev-tools run ./cmd/run-actions --root .. atom-verify-app-isolation
```

可选参数：`--app-dir <dir>`、`--build-if-missing`（Windows 默认开启）、`-h`/`--help`。

## 校验的硬事实

1. **非法覆写快速失败**：校验非法 `--data-dir`、`--instance`、`PICACOMIC_DATA_DIR` 与损坏 `launch.local.json` 均非零退出、输出明确诊断且零目录污染。
2. **双实例并发自隔离**：同时拉起 `iso-alpha` 与 `iso-beta` 两份真实 `pica_comic.exe`，断言独立端口与令牌、跨实例/缺令牌 `401`、未知动作 `400`、`describeCapabilities`/`describeHostShortcuts` `200`、`<isoRoot>/user-data/` 与 `webview2/` 及 `single-instance.json` 独立落盘、毒化 `WEBVIEW2_USER_DATA_FOLDER` 零创建、哨兵 `APPDATA`/`LOCALAPPDATA`/`HOME`/`XDG_*` 全空。
3. **显隐控制与边界回报**：验证 `show`/`hide`/`toggle` 与 `stdout` `fw-app-window-bounds` 事件回报。
4. **单实例二次启动转发**：向运行中 `iso-alpha` 同参数再拉起第二进程，断言秒退 `0` 且原实例保持健康。
5. **覆盖优先级 `CLI > Env > launch.local.json`**：验证高优先级生效且低优先级目录不被创建。
6. **优雅停机与进程树清零**：验证 `POST /control {"action":"close"}` 先返回 HTTP 200 再优雅退出 `0` 并清理 `single-instance.json`，异常兜底按进程树清扫。
