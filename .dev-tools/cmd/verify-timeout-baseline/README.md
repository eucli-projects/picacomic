> 归属：[开发工具总索引](../../README.md)

# `verify-timeout-baseline`：Flutter/Dart、Go 与 JS/TS 防一刀切硬编码超时门禁原子

全仓扫描非测试 Dart（`lib/**/*.dart`）、Go 与 JS/TS 源码中的一刀切硬编码超时与延迟字面量（`AP-01`），发现违规即时失败退出 `1`（支持 `--json`）：

- **Dart 扫描规则**：先擦除单双引号、三引号、原始字符串（`r'...'` / `r"""..."""`）及 `//` / 嵌套 `/* ... */` 注释（保留 `${...}` 插值表达式与精确行号），再拦截单行与跨行的 `Timer(Duration(...))`、`Timer.periodic(Duration(...))`、`Future.delayed(Duration(...))`、`.timeout(Duration(...))`、Dio `connectTimeout`/`receiveTimeout`/`sendTimeout` 及 `HttpClient` `connectionTimeout`/`idleTimeout` 裸写 `Duration(...)`。`lib/fast_window/` 与全部新增 Dart 文件严格执行 0 容忍；上游外来存量文件按单调棘轮上限只允许缩减、禁止再新增。
- **结构化豁免**：对确属非网络 UI 防抖或动画定时器的合法场景，支持在同行或紧邻上一行声明带非空理由的 `// timeout-baseline: allow (<原因>)` 注释；空白理由或无理由注释不予豁免。
- **Go / JS/TS 覆盖**：同步拦截 Go 的 `http.Client.Timeout`、`context.WithTimeout` / `WithTimeoutCause` 与 JS/TS 的 `AbortSignal.timeout` 裸写字面量超时。
