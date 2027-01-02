> 归属：[开发工具总索引](../../README.md)

# `verify-ssot`：Flutter 清单版本与身份单一事实源门禁原子

对仓库内核心清单执行版本与身份一致性硬校验（支持 `--json`），任何畸形清单、版本漂移、身份错配或受管清单不足均即时失败退出 `1`：

- **跨清单版本一致性（`SSOT-01` / `SSOT-02`）**：核对 `release.json`、`pubspec.yaml`、`eucli-templates.json`（含 `self.version` 时）及可选 `fw-app.json` 与其他根清单的版本号一致。
- **最少受管清单门禁（`SSOT-03`）**：强制要求至少检出 2 份受管版本清单（`checked >= 2`），绝不在清单缺失时静默放行；同时核验 `fw-app.json` 声明的 `versionSource` 真实存在且 Flutter 项目未缺失 `pubspec.yaml`。
- **跨清单应用身份一致性（`SSOT-04`）**：核对 `fw-app.json` 的 `id` 与 `eucli-templates.json` 的 `self.name` 一致，并核对 `fw-app.json` 的 `package.windowsExecutable`（或 `id`）与 `pubspec.yaml` 的 `name` 一致。
