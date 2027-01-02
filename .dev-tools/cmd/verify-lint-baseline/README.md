> 归属：[开发工具总索引](../../README.md)

# `verify-lint-baseline`：Flutter/Dart 与多栈严格 Lint 配置门禁原子

递归扫描并按段落结构核对仓库内 Flutter/Dart（`analysis_options.yaml`，`LINT-12`）与 Rust（`Cargo.toml`，`LINT-09`）、TypeScript（`tsconfig.json` / ESLint，`LINT-10`）、Python（`pyproject.toml`，`LINT-11`）的严格 Lint 配置基线（Go 静态基线由同级 `verify-static-lint` 承担），发现配置缺失、位置错放或通配豁免即时失败退出 `1`（支持 `--json`）：

- **Flutter/Dart（`LINT-12`）**：按缩进与父段落语义解析 `analysis_options.yaml`，强校验 `strict-casts`、`strict-inference`、`strict-raw-types` 必须准确落于 `analyzer.language` 下并设为 `true`，拦截 `analyzer.exclude` 对 `lib/**`、`test/**`、`**/*.dart`、`**`、`*.dart` 等核心源码的大范围屏蔽，禁止在 `analyzer.errors` 中将关键规则降级为 `ignore`，并校验 `linter.rules` 启用 `empty_catches`、`unawaited_futures`、`avoid_print`、`cancel_subscriptions`、`close_sinks`。
- **多栈兼容（`LINT-09` / `LINT-10` / `LINT-11`）**：若下游仓额外包含 Rust、TypeScript 或 Python 子模块，同样自动纳入对应严格基线校验，不含对应语言的目录自动跳过。
