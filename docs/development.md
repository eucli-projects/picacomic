> 归属：[仓库总入口](../README.md) · [文档总索引](README.md)

# 开发、构建、验证与发布

本仓库基于 Flutter 桌面端（Windows）与自托管 Dart 服务端（`backend/`），开发治理底座版本以根目录 `eucli-templates.json` 为单一事实源。

## 扁平便携布局与 `user-data/` 隔离

Windows 打包产物采用 FastWindow 扁平自包含便携包布局，应用本体与运行数据同层共存：

- `data/`：Flutter Windows 引擎硬编码只读运行资产目录（`icudtl.dat`、`flutter_assets` 等），已在 `fw-app.json` 中经 `reservedNameExemptions` 显式声明豁免。
- `user-data/`：应用全部便携用户数据目录（设置、数据库、收藏、下载、缓存与 `shared_preferences.json` 全部通过平台存储层统一收口于此，绝不写系统盘用户目录）。
- `webview2/`：内嵌 WebView2 独立运行目录。
- `window-bounds.json`：实例级窗口位置与尺寸记忆。

多实例参数化隔离与非默认覆写可见性见 [启动配置](../launch/README.md)。

## 常用动作（`eucli-run.json`）

统一经纯标准库 Go 动作执行器 `go -C .dev-tools run ./cmd/run-actions --root .. <动作名>`（或 `eucli-run`）驱动：

| 动作 | 用途 |
| --- | --- |
| `verify-static` | Go 静态门禁 + Dart 分析（`lib/fast_window`/`test/fast_window` 严检及集成入口文件）+ 密钥三态扫描 + `edm` 文档门禁 + 通用基线原子 + 云端构建缓存互通门禁（`verify-build-cache`）+ 测试体系元自检 + 三处版本一致性检查 |
| `verify-unit` | 全量 Flutter/Dart 单测 + 打包脚本单测 + 实机隔离工具单测 + `.dev-tools` Go 底座单测 |
| `verify-fast` | 本机快速闭环（`verify-static` → `verify-unit`） |
| `package` | 编译 Windows Release、校验构建产物覆盖、装配扁平便携目录并生成商店基础包 ZIP |
| `verify-instances-local` | 本机实机验收：底座隔离/造数/可复现/基准 + 真实 `pica_comic.exe` 沙箱隔离与控制协议自检 + 定制占位提示 |
| `verify-all` | 默认经 `ci-route` 路由至云端 CI 执行全量验收并在结束后自动归档当次日志（`verify-all-local` 为本机兜底） |
| `ci-logs-sync` | 增量拉取最近 100 次云端测试与发版完整日志、步骤耗时与汇总索引（开发空间落外层 `runtime/ci-logs/`，单仓落 `.ci-logs/`） |
| `version-check` | 校验 `release.json`、`pubspec.yaml`、`lib/foundation/def.dart` 三处版本号一致 |

## 云端 CI、三层缓存互通与三层自包含发布

- **文档门禁（`.github/workflows/doc-check.yml`）**：秒级复用 `reusable-doc-check.yml`。
- **Windows CI（`.github/workflows/ci.yml`）**：在 `windows-latest` 执行 `verify-static` → `verify-unit` → `package` → `verify-instances-local`（纯 `**/*.md` 改动自动跳过）。
- **三层同仓共享缓存（由 `verify-build-cache` 静态门禁强制校验）**：日常 CI 与发版工作流共享完全一致的三层缓存键（不混入 job/workflow 名）：
  1. Flutter SDK 与 Pub 依赖缓存（由 `subosito/flutter-action@v2` 统一维护）；
  2. Go 底座编译缓存（`GOCACHE`，按真实 Go 版本与 `.dev-tools/**/*.go`、`go.mod` 指纹）；
  3. Windows 原生 C++ 构建缓存（`build/windows/x64`、`windows/flutter/ephemeral/*` 排除 `.plugin_symlinks` 及 `.dart_tool/flutter_build`，按 Flutter 版本、MSVC 工具链指纹、`**/pubspec.lock` 与全部 Windows CMake 清单精确匹配；未改动原生插件与工具链时直接跳过 13 颗原生插件编译）。
- **三层云端发布（`.github/workflows/release.yml`）**：仅手动触发 `workflow_dispatch`（默认 `dry_run: true`），复用上述全部共享缓存构建 `fw-app-raw` 原始包后经 `workflow_call` 交由 `eucli-projects/fast-window-release-workflows/.github/workflows/release-fw-app.yml@main` 完成商店包封装、离线验收、GitHub Release 上传与 `catalog.json` 原子更新。
