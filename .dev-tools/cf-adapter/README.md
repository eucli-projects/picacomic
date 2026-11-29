# cf-adapter（picacomic 最小侵入契约 3 适配器）

面向第三方 Flutter Fork 仓库的最小侵入接入：不改动上游业务源码，复用本空间 `PUB_CACHE` 与既有 Windows 构建及脚本校验。

## 一、`index.mjs` 子命令（由 `eucli-cf` 以当前分支环境变量调用）

| 子命令 | 用途 | 输出契约 |
|---|---|---|
| `deps` | 准备 Flutter/Dart 依赖（空间级 pub 快照命中时秒级恢复） | `{"status":"ok"}` |
| `build` | dev 基线构建并对齐 `verify` 的 `Debug` 产物 | `{"status":"ok","data":{...}}` |
| `start` / `health` / `stop` / `seed` | 无常驻服务与基线数据，直接声明不适用 | `{"status":"not-applicable"}` |
| `test` | 版本检查 + `scripts/tests/*.test.mjs` 正式回归 | `{"status":"ok"}` |
| `package` | **真实 Release 正式打包**：`stage-app.mjs --profile release` 装配后在当前分支运行区 `build/release-out/` 产出原始 ZIP | **单行业务 JSON**（见下） |
| `test-app` | 在临时分支内执行 `flutter test` | 无 stdout 噪音，退出码即结果 |

### `package` 的隔离边界

- 全部中间产物只落在当前分支运行区 `EUCLI_CF_BUILD_DIR` 内，且与 `verify` 的 dev 基线彻底分路径：
  `release-flutter-build/`（Release 的 `build/` 重定向目标）、`release-stage/`（装配容器）、`release-out/`（原始 ZIP）。
- 结束时拆除 `worktree/build` junction、清理 `dist-app`/`.tmp`/`plugins/rhttp/rhttp/rust/target`，恢复自动生成文件，并删除 `release-stage/` 与 `release-flutter-build/`；仅保留 `release-out/<zipName>` 供上层发布流程读取（随临时分支退役一并销毁）。
- 成功时 stdout **只有一行紧凑 JSON**（日志全部走 stderr），不包裹 `{"status":"ok"}`：
  `{"appId":"...","version":"x.y.z","zipName":"...","zipPath":"<绝对路径>","sha256":"<64位小写hex>","sizeBytes":12345,"stageDir":"<绝对路径>"}`。

### `test-app` 说明

读取 `EUCLI_CF_WORKTREE`、`EUCLI_CF_DEPS_STORE`，用与构建一致的 `PUB_CACHE` 执行 `flutter test`（Windows 下走 `flutter.bat`），只以退出码表达结果。

## 二、`run-ephemeral.mjs`（供 `eucli-run.json` 调用的极薄隔离调度）

仅使用 Node 内置模块，不写任何磁盘文件；所有真实编译与测试都在 `eucli-cf` 开出的临时分支内执行，对主源码树与 C 盘零写入。

```text
node .dev-tools/cf-adapter/run-ephemeral.mjs package
node .dev-tools/cf-adapter/run-ephemeral.mjs package-cleanup [branch]
node .dev-tools/cf-adapter/run-ephemeral.mjs test
node .dev-tools/cf-adapter/run-ephemeral.mjs test-app
```

| 子命令 | 行为 |
|---|---|
| `package` | 开 `000-ephemeral/pkg-<ts>-<pid>` 临时分支 → `eucli-cf exec` 运行 `index.mjs package` → 成功时把 `branch` 合并进单行 JSON 输出到 stdout 且**暂不退役**；失败时立即退役临时分支并以退出码 `1` 退出 |
| `package-cleanup [branch]` | 传入 `branch` 时校验 `000-ephemeral/pkg-` 前缀后退役；未传时扫描 `eucli-cf status` 中全部 `000-ephemeral/pkg-*` 分支逐一退役；输出 `{"status":"ok","retired":[...]}` |
| `test` | 开 `000-ephemeral/test-<ts>-<pid>` 临时分支，执行 `node --test scripts/tests/*.test.mjs`（排好序、实时日志），`finally` 无条件退役并按测试退出码退出 |
| `test-app` | 同上开临时分支，执行 `index.mjs test-app`（`flutter test`），`finally` 无条件退役并按测试退出码退出 |

`package` 成功输出的单行 JSON 就是 `eucli-run.json` 中 `package` 动作的 `artifact` 来源（`zipPath` / `zipName` / `sha256` / `branch`）；发布侧完成商店封装与上传后，无论成败都以该 `branch` 调用 `package-cleanup` 收尾。

## 三、`eucli-run.json` 动作清单

仓库根目录的 `eucli-run.json` 只登记经临时分支隔离的动作：`package`、`package-cleanup`、`test`、`test-app`、`version-check`、`version-dry`。
其中不含任何裸编译/装配（`build`、`stage` 等）与直接改源码升版本（`version-patch/minor/major`）动作——发布链路只允许通过 `fw-release-protocol publish --app picacomic --build` 生成正式 Release 包。
