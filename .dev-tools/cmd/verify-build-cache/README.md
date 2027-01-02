> 归属：[开发工具总索引](../../README.md)

# `verify-build-cache`：云端构建缓存配置与同仓互通门禁

按作业（Job）粒度静态校验 `.github/workflows/ci.yml`、`.github/workflows/release.yml` 及同目录全部工作流的云端构建缓存策略：

- `CACHE-01`：日常 CI 与发版流的 Windows 构建作业必须共享完全一致的 Flutter 版本、Flutter SDK/Pub 缓存配置、Go 构建缓存键/路径/回退键与 Windows 原生构建缓存键/路径顺序；同工作流多作业间工具链版本不得漂移；
- `CACHE-02`：缓存键严禁混入 `github.job` / `github.workflow` 导致跨流脱靶；
- `CACHE-03`：Go 缓存键必须绑定 `steps.setup-go.outputs.go-version`；Windows 原生构建缓存键必须覆盖 Flutter 版本、MSVC 工具链指纹、`**/pubspec.lock` 与全部 Windows CMake 清单，且 `path` 必须采用 `windows/flutter/ephemeral/*` 配合 `!windows/flutter/ephemeral/.plugin_symlinks`；
- `CACHE-04`：全目录工作流禁止旧版 `actions/cache@v1~v4`（含 `restore`/`save`）、顶层/job 级 `runner.*` env 与未加引号的尾部冒号 `cache-key`/`pub-cache-key`；
- `CACHE-05`：禁止在 `subosito/flutter-action` 内置缓存外额外覆写 `PUB_CACHE` 造成双轨失配；
- `CACHE-06`（防假命中守卫）：校验缓存键 `hashFiles(...)` 中所有字面量路径均已纳入 Git 追踪且未被 `.gitignore` 忽略（除非显式通过 `# cache-generated-before-restore: <path>` 标明缓存恢复前生成）；
- `CACHE-07`（Rust 可选校验）：当仓库存在 `Cargo.toml` / `Cargo.lock` 时，校验 Windows 构建作业配置了绑定 `Cargo.lock` 与 Rust/MSVC 指纹的 Cargo/target 缓存（或 `Swatinem/rust-cache@v2`）且与发版流互通。

## 怎么跑

```powershell
go -C .dev-tools run ./cmd/verify-build-cache --root ..
```
