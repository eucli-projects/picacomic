> 归属：[仓库总入口](../README.md)

# `.dev-tools`：开发工具与治理隔离区

本目录为独立的纯标准库 Go 模块（零第三方依赖），与产品源码及正式发版链路物理隔离。产品代码禁止导入本目录；同级 `cmd/*` 工具禁止互相导入，公共能力全部沉淀在 [common/](common/README.md)。

## 目录导航

| 模块 / 命令 | 干嘛的 | 什么时候用 |
| --- | --- | --- |
| [common/](common/README.md) | 零依赖公共底座（自隔离、进程树、造数引擎、CI 路由、动作调度与预览原语） | 新增或扩展验证原子与业务造数主题时 |
| [cmd/run-actions/](cmd/run-actions/README.md) | 跨平台读取 `eucli-run.json` 顺序或有界并行编排薄封装动作 | 本地或云端 CI 触发组合验证入口时 |
| [cmd/ci-route/](cmd/ci-route/README.md) | 基于 `origin` 显式 `-R <owner/repo>` 将重型验证路由至云端 CI 并提供 `status`/`watch` 查询及离线本地兜底 | 触发 `verify-all` / `verify-instances` / `ci-status` / `ci-watch` 时 |
| [cmd/log-archive/](cmd/log-archive/README.md) | 滚动 FIFO 日志归档器（默认保留 100 条 Markdown + 原子重建 `ledger.json`，默认拒绝污染源码工作树） | 将运行/任务记录归档至仓外日志目录时 |
| [cmd/eucli-testdata/](cmd/eucli-testdata/README.md) | **推荐日常开发与排障使用**：PicaComic FastWindow 测试数据即代码命令行工具（`list` / `generate` / `clean`） | 日常开发、联调、压测与复现缺陷外部目录注入隔离数据时 |
| [cmd/verify-doc-check/](cmd/verify-doc-check/README.md) | `edm` 严格一跳文档体检原子与双项负向反证 | 验证文档树零死链与一跳直达时 |
| [cmd/verify-secret-scan/](cmd/verify-secret-scan/README.md) | `gitleaks` 三模式脱敏密钥扫描原子与陷阱反证 | 验证工作区、暂存区与全历史零凭据泄露时 |
| [cmd/verify-static-lint/](cmd/verify-static-lint/README.md) | `gofmt` + `go vet` + `golangci-lint` 静态代码检查原子 | 验证 Go 开发底座编译、类型与广义 Lint 基线时 |
| [cmd/verify-ssot/](cmd/verify-ssot/README.md) | 跨清单版本与身份单一事实源门禁原子（`fw-app.json` / `pubspec.yaml` / `release.json`） | 校验多清单版本与包名身份一致时 |
| [cmd/verify-lint-baseline/](cmd/verify-lint-baseline/README.md) | 递归多栈（Dart/Rust/TS/Python）严格 Lint 配置门禁原子（`LINT-09~12`） | 核对 `analysis_options.yaml` 严格类型与安全规则基线时 |
| [cmd/verify-timeout-baseline/](cmd/verify-timeout-baseline/README.md) | 全仓 Dart、Go 与 JS/TS 防硬编码超时门禁原子（`AP-01`，`lib/fast_window/` 零容忍 + 存量单调棘轮） | 拦截裸写硬编码超时字面量时 |
| [cmd/verify-build-cache/](cmd/verify-build-cache/README.md) | 按作业粒度的云端构建缓存互通、`hashFiles` 追踪守卫（`CACHE-06`）与可选 Rust 缓存门禁原子 | 核对 Linux/Windows 并行 CI 与发版流缓存互通与工具链指纹时 |
| [cmd/verify-test-system/](cmd/verify-test-system/README.md) | 测试与治理体系合规元自检原子（含动态 `ISO-04`、`CI-01~05` 与 `SIZE-01`） | 校验仓库测试体系、工作流超时与工具版本锁定是否遵守硬规范时 |
| [cmd/verify-isolation/](cmd/verify-isolation/README.md) | 自隔离会话、并发、锁/端口冲突与进程树清零验收原子 | 校验隔离底座与零污染承诺时 |
| [cmd/verify-testdata/](cmd/verify-testdata/README.md) | PicaComic FastWindow 造数目录与确定性/增量/守卫/回收验收原子（含 `--static` 快检与 `--json`） | 校验测试数据生成器契约与状态样本时 |
| [cmd/verify-repro-build/](cmd/verify-repro-build/README.md) | 双目录独立缓存逐字节 SHA-256 可复现构建与确定性 Windows ZIP 验收原子 | 校验 Windows 打包可复现性与工作区零污染时 |
| [general-verification-tools/](general-verification-tools/README.md) | 面向真实桌面产物的应用级黑盒验证原子目录（含 `verify-app-isolation`） | 执行真实桌面双开隔离与控制协议验收时 |

## 自测

```text
go -C .dev-tools test -count=1 ./...
```
