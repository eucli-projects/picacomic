> 归属：[仓库总入口](../README.md) · [文档总索引](README.md)

# 开发、构建、验证与发布

本仓库基于 Flutter 桌面端（Windows）与自托管 Dart 服务端（`backend/`），开发治理底座对齐 `eucli-repo-base@0.1.0`、`eucli-test-base@0.10.1` 与 `v5-reference-app-flutter@0.2.0`。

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
| `verify-static` | Go 静态门禁 + Dart 严格分析（`lib/fast_window`/`test/fast_window` 严检及集成入口文件）+ Dart 格式检查（`atom-flutter-format`）+ 密钥三态扫描 + `edm` 文档门禁 + SSOT/Lint/超时/造数/构建缓存门禁 + 测试体系元自检（含 `ISO-04`/`CI-01~05`）+ 版本一致性检查 |
| `verify-unit-linux` | 跨平台 Flutter 单测（`--no-pub`）+ `verify-app-isolation` 守卫单测 |
| `verify-unit-windows` | Windows 打包脚本单测（`scripts/tests/*.test.mjs`） |
| `verify-unit` | 全量本机单测（Flutter + 打包脚本 + 实机隔离工具 + `.dev-tools` Go 底座） |
| `verify-fast` | 本机快速闭环（`verify-static` → `verify-unit`） |
| `package` | 编译 Windows Release、校验构建产物覆盖、装配扁平便携目录并生成商店基础包 ZIP |
| `verify-instances-local` | 本机实机验收：底座隔离/造数/可复现构建 + 真实 `pica_comic.exe` 沙箱隔离与控制协议自检 |
| `verify-all` | 默认经 `ci-route`（显式 `-R <owner/repo>`）路由至云端 CI 执行全量验收（`verify-all-local` 为本机兜底） |
| `log-archive` | 100 条 FIFO 滚动归档与 `ledger.json` 原子台账更新（默认写仓外目录） |
| `version-check` | 校验 `release.json`、`pubspec.yaml`、`lib/foundation/def.dart` 三处版本号一致 |

## 云端并行 CI、缓存互通与产物复用发布

- **文档门禁（`.github/workflows/doc-check.yml`）**：按 `**/*.md`、`docs/**` 与工作流自身路径过滤，固定 `edm_version: '0.4.0'` 秒级复用 `reusable-doc-check.yml`。
- **并行 Linux / Windows CI（`.github/workflows/ci.yml`）**：
  - `verify-linux`（`ubuntu-latest`，`timeout-minutes: 15`）：锁定 `golangci-lint v2.16.0`、`edm 0.4.0`、`gitleaks 8.30.1`，执行 `verify-static` → `verify-unit-linux`，并按 `.dev-tools/**` 变更条件运行 `atom-test-devtools`；
  - `package-and-verify-windows`（`windows-latest`，`timeout-minutes: 25`）：与 Linux 并行执行，完成 `verify-unit-windows` → `package` → `atom-verify-app-isolation`，并上传 `picacomic-windows` 产物。
- **三层同仓共享缓存（由 `verify-build-cache` 静态门禁强制校验，含 `CACHE-06` 防假命中守卫）**：日常 CI 与发版工作流共享完全一致的缓存键（不混入 job/workflow 名）：
  1. Flutter SDK 与 Pub 依赖缓存（`subosito/flutter-action@v2` + `restore-keys` 兜底）；
  2. Go 底座编译缓存（`GOCACHE`，按真实 Go 版本与 `.dev-tools/**/*.go`、`go.mod` 指纹）；
  3. Windows 原生 C++ 构建缓存（`build/windows/x64`、`windows/flutter/ephemeral/*` 排除 `.plugin_symlinks` 及 `.dart_tool/flutter_build`，按 Flutter 版本、`vswhere -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64` + `[version]` 排序的 MSVC 工具链指纹、`**/pubspec.lock` 与全部 Windows CMake 清单精确匹配）。
- **三层云端发布（`.github/workflows/release.yml`）**：仅手动触发 `workflow_dispatch`（默认 `dry_run: true`、`rebuild: false`）：
  - `resolve-ci-artifact`：优先查验并复用同提交 SHA 已通过的 `picacomic-windows` CI 产物（逐项校验文件名、ZIP 完整性与包内 `fw-app.json` 版本），跳过重复 Windows 构建；
  - `build`（`rebuild: true` 或无可复用 CI 产物时）：在 `windows-latest` 执行完整 `verify-static` → `verify-unit` → `package` → `atom-verify-app-isolation` 后上传 `fw-app-raw`；
  - `publish`：经 `workflow_call` 交由 `eucli-projects/fast-window-release-workflows/.github/workflows/release-fw-app.yml@main` 完成商店包封装、离线验收、GitHub Release 上传与 `catalog.json` 原子更新。
