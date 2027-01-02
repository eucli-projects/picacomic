> 归属：[应用级黑盒验证插件目录](../README.md)

# `verify-app-isolation`：真实桌面双开隔离与零污染自检

通过独立复制装配目录并注入哨兵环境变量与毒化 `WEBVIEW2_USER_DATA_FOLDER`，同机并发拉起真实 `pica_comic.exe` 验证 FastWindow v5 桌面契约、真实运行态持久化、静默隐藏零可见窗、`user-data/` 扁平便携隔离、单实例转发、独立托盘与冷启动退出、参数覆盖优先级、端口与进程树清零及仓库工作区零污染。

## 用法

```powershell
node .dev-tools/general-verification-tools/verify-app-isolation/run.mjs [--app-dir <dir>] [--build-if-missing] [--help]
```

## 覆盖的真实硬断言

1. **非法覆写快速失败**：校验非法 `--data-dir`、`--instance`、`PICACOMIC_DATA_DIR`、`PICACOMIC_INSTANCE` 与损坏/含未知键的 `launch.local.json` 均非零退出、输出明确诊断且不创建 `user-data/`、`webview2/`，不污染哨兵目录或毒化 `WEBVIEW2_USER_DATA_FOLDER`。
2. **双实例并发自隔离与静默隐藏启动（0 可见窗口）**：同机并发以 `--fw-action hide` 拉起 `iso-alpha` 与 `iso-beta` 两份真实 `pica_comic.exe`，经 Win32 `EnumWindows` 探针断言双方隐藏启动期顶层可见宿主窗口数为 **0**；断言控制服务端口与令牌互不碰撞、跨实例/缺令牌 `401`、未知动作 `400`、`describeCapabilities` 与 `describeHostShortcuts` 均合法响应。
3. **真实运行态持久化与重启保留**：不预先手写伪造配置键；断言运行中的真实应用自行在隔离目录内创建 `user-data/`、`single-instance.json` 及屏内有效 `window-bounds.json`，且二次冷重启同一 `--data-dir` 后正确重载并保持该真实窗口几何状态，优雅退出后自动清理 `single-instance.json`。
4. **独立托盘、冷启动关闭与默认便携布局**：实机验证独立模式原生托盘启停、冷启动 `--fw-action close` 零落盘退出，以及非覆写默认便携模式（`user-data/` 锚定程序同级）。
5. **严格哨兵目录与毒化 `WEBVIEW2_USER_DATA_FOLDER` 零泄漏**：递归扫描 `APPDATA`、`LOCALAPPDATA`、`HOME` 与 `XDG_*`（绝不整棵忽略 `LOCALAPPDATA`）——`--data-dir` 隔离模式下全部哨兵目录必须零文件零目录；非覆写默认便携模式仅精确豁免 `LOCALAPPDATA/FastWindow/RegisteredApps/<desktopIdentifier>` 三个空父目录，任何落盘文件（含残留 `single-instance.json`、WebView2 缓存或应用配置）与其他子目录一律判失败；同时注入空临时目录作为毒化 `WEBVIEW2_USER_DATA_FOLDER`，断言其内部新增 0 文件 0 子目录。
6. **单实例二次启动转发、三层覆写优先级与资源清零**：验证二次转发退出 `0` 且不自启控制服务、三层优先级（`CLI > Env > launch.local.json`）及被覆盖目录零创建；每次优雅退出及全套结束后实测全部控制 TCP 端口（`fw-control` 与 `single-instance`）已关闭、残留进程数为 **0**，且 `git status --porcelain=v1` 与仓根运行期目录相比运行前零变化。
