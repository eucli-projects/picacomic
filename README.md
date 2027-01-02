# PicaComic（FastWindow 维护版）

基于开源多源漫画阅读器 `Pacalini/PicaComic`（MIT License）持续维护的桌面端与自托管服务端版本：完整接入 **FastWindow v5 桌面宿主协议**、`user-data/` 扁平便携自隔离、自研私有漫画服务器全家桶，并对齐 `eucli-templates.json` 所声明的测试治理底座与三层云端发布体系。

**职责边界**
- 负责：提供内置多漫画源与私有服务器联动能力的 Windows 扁平便携桌面客户端、独立自托管 Dart 服务端（`backend/`）、FastWindow 宿主窗口/托盘/单实例控制协议与仓库级自动化测试打包链路。
- 不负责：仓内自建云端发版引擎或持有远端索引凭据（发布经手动 `.github/workflows/release.yml` 委托给 `eucli-projects/fast-window-release-workflows`）。

## 场景速查

- **快速本地自检**：`go -C .dev-tools run ./cmd/run-actions --root .. verify-fast`（静态检查、文档一跳门禁、密钥扫描、版本一致、Flutter 单测与打包脚本自测）。
- **同步云端日志档案**：`go -C .dev-tools run ./cmd/ci-logs --root ..`（或动作 `ci-logs-sync`，增量拉取最近 100 次云端测试与发版完整日志及耗时索引；多分支开发空间落外层 `runtime/ci-logs/`，单仓落 `.ci-logs/`，自带局部 `.gitignore` 绝不入库）。
- **编译并打出 Windows 扁平便携商店基础包**：`go -C .dev-tools run ./cmd/run-actions --root .. package`。
- **实机隔离自检**：`go -C .dev-tools run ./cmd/run-actions --root .. atom-verify-app-isolation`（拉起真实 `pica_comic.exe` 隔离实例，验证 `stdout` 控制就绪、HTTP 鉴权、`user-data/` 落盘与优雅退出）。
- **手动触发云端发布**：`gh workflow run release.yml -f dry_run=true`（预演）或 `gh workflow run release.yml -f dry_run=false`（正式发布）。

## 完整总目录

### 一、专题文档、自研服务端与上游业务手册（[文档总索引](docs/README.md)）

| 章节 | 干嘛的 | 什么时候翻阅 |
| --- | --- | --- |
| [开发、构建、验证与发布](docs/development.md) | 扁平便携 `user-data/` 布局、常用 `eucli-run` 动作、Windows CI 与三层云端发布流 | 本地开发、构建打包、跑验证或手动发版时 |
| [本 Fork 相对上游改动说明](docs/fork-changes.md) | 说明相对 `Pacalini/PicaComic` 的 FastWindow 接入、自研服务端及沿用上游范围 | 核对改动边界、协议合规或挑拣合并上游更新时 |
| [自托管私有服务端 (`backend/`)](backend/README.md) | Pica Server 环境变量、加密登录态、漫画库、收藏、订阅自动追更与 API 文档 | 部署或调试私有漫画后端服务时 |
| [启动配置 (`launch/`)](launch/README.md) | 多实例自隔离参数（`CLI > Env > launch.local.json > 默认值`）与覆写可见性 | 多实例并行调试或隔离测试时 |
| [开发输出配置 (`dev/`)](dev/README.md) | 本机 Windows 装配与 ZIP 输出目录覆盖配置 | 需要自定义本地打包输出目录时 |
| [自定义漫画源指南](doc/comic-source.md) | 上游 JS 漫画源编写与扩展接口参考 | 编写或排查自定义漫画源脚本时 |
| [内置 Hosts 配置参考](doc/hosts.md) | 上游网络代理与 Hosts 映射说明 | 排查网络分流或域名映射时 |

### 二、纯 Go 测试与治理支撑底座（[开发工具总索引](.dev-tools/README.md)）

| 工具 / 模块 | 干嘛的 | 什么时候翻阅 |
| --- | --- | --- |
| [共享支撑底座 (`common/`)](.dev-tools/common/README.md) | 零依赖公共支撑：自隔离会话、进程树回收、哨兵目录、零污染守卫、造数引擎、CI 路由与日志归档 | 维护或扩展仓库级验证原子时 |
| [跨平台动作执行器 (`run-actions`)](.dev-tools/cmd/run-actions/README.md) | 读取 `eucli-run.json` 顺序或有界并行编排动作并透传退出码 | 维护分层验证入口时 |
| [云端 CI 路由器 (`ci-route`)](.dev-tools/cmd/ci-route/README.md) | 将 `verify-all` / `verify-instances` 默认路由云端 CI（跑完自动归档日志）并保留 `*-local` 本机兜底 | 排查云端验证路由或离线兜底时 |
| [云端日志滚动档案 (`ci-logs`)](.dev-tools/cmd/ci-logs/README.md) | 增量拉取最近 100 次云端测试与发版完整日志、作业耗时与汇总索引，自适应单仓/多分支空间落点并自带局部忽略 | 定期复盘云端耗时瓶颈、偶发抖动与历史失败根因时 |
| [测试数据生成器 (`eucli-testdata`)](.dev-tools/cmd/eucli-testdata/README.md) | 确定性外部目录测试数据生成器（`list` / `generate` / `clean`） | 准备隔离测试数据时 |
| [应用验证工具总目录 (`general-verification-tools/`)](.dev-tools/general-verification-tools/README.md) | 面向真实桌面产物的应用级黑盒验证原子集合 | 扩展或查阅实机验收工具时 |
| [真实双开隔离自检 (`verify-app-isolation`)](.dev-tools/general-verification-tools/verify-app-isolation/README.md) | 拉起真实 `pica_comic.exe` 双实例验收 `user-data/`、单实例转发、优先级与控制协议 | 本地或 Windows CI 执行真机隔离验收时 |

### 三、基础底座验证原子（`eucli-test-base`，版本见 `eucli-templates.json`）

| 验证原子 | 干嘛的 | 覆盖边界 |
| --- | --- | --- |
| [verify-static-lint](.dev-tools/cmd/verify-static-lint/README.md) | Go 静态门禁原子 | `.dev-tools` 的 `gofmt`、`go build`、`go vet`、`golangci-lint` |
| [verify-secret-scan](.dev-tools/cmd/verify-secret-scan/README.md) | 静态密钥扫描原子 | 工作区、暂存区与全量历史 `gitleaks` 脱敏扫描与负向反证 |
| [verify-doc-check](.dev-tools/cmd/verify-doc-check/README.md) | 静态文档体检原子 | `edm` 严格模式死链、野文档与根 `README.md` 一跳门禁 |
| [verify-ssot](.dev-tools/cmd/verify-ssot/README.md) | 单一事实源基线原子 | 自动校验根版本清单一致性并提示跨边界单一事实源核查 |
| [verify-lint-baseline](.dev-tools/cmd/verify-lint-baseline/README.md) | 多栈严格 Lint 配置基线原子 | 扫描仓内多语言 Lint 配置基线并提示 Flutter/Dart 扩展检查 |
| [verify-timeout-baseline](.dev-tools/cmd/verify-timeout-baseline/README.md) | 防硬编码超时反模式基线原子 | 扫描非测试 Go 与 JS/TS 源码中裸写硬编码超时字面量（`AP-01`） |
| [verify-test-system](.dev-tools/cmd/verify-test-system/README.md) | 测试体系合规元自检原子 | 隔离、`SIZE-01`（含外来存量单调棘轮）、`TPL-01`、`CI-01/02`、`DOC-08/09`、`ACT-01` |
| [verify-isolation](.dev-tools/cmd/verify-isolation/README.md) | 底座自隔离与进程树自检原子 | 并发隔离、锁/端口冲突拒绝、参数优先级与孙进程清零 |
| [verify-testdata](.dev-tools/cmd/verify-testdata/README.md) | 造数契约自检原子 | 确定性指纹、追加防重、路径守卫与安全回收 |
| [verify-repro-build](.dev-tools/cmd/verify-repro-build/README.md) | 可复现构建验收原子 | 双独立缓存下构建产物逐字节 SHA-256 一致核验 |
| [verify-benchmark](.dev-tools/cmd/verify-benchmark/README.md) | 性能基准验收原子 | 预热 + 多轮采样中位数/P95 性能门禁 |
| [verify-build-cache](.dev-tools/cmd/verify-build-cache/README.md) | 云端构建缓存互通门禁原子 | 校验 CI 与发版工作流 Flutter/Pub/Go/Windows 原生构建缓存键一致且合规 |

### 四、按仓定制占位入口（`verify-placeholders`）

| 占位入口 | 对应场景 | 什么时候翻阅 |
| --- | --- | --- |
| [verify-functional](.dev-tools/cmd/verify-functional/README.md) | 功能正确性与业务回归验证 | 扩展业务契约与属性测试时 |
| [verify-service-auth](.dev-tools/cmd/verify-service-auth/README.md) | 服务端启动与鉴权访问隔离 | 扩展 `backend/` HTTP API 鉴权验收时 |
| [verify-data-migration](.dev-tools/cmd/verify-data-migration/README.md) | 数据迁移与故障恢复安全 | 引入多版本存储迁移与回滚测试时 |
| [verify-extension-install](.dev-tools/cmd/verify-extension-install/README.md) | 扩展安装与破包拦截 | 强化自定义 JS 漫画源导入校验时 |
| [verify-subprocess-safety](.dev-tools/cmd/verify-subprocess-safety/README.md) | 子进程限流与进程树安全终止 | 业务派生外部子进程需防洪与清扫时 |
| [verify-security-policy](.dev-tools/cmd/verify-security-policy/README.md) | 安全策略判定验证 | 扩展路径守卫与输入过滤规则时 |
| [verify-path-centralization](.dev-tools/cmd/verify-path-centralization/README.md) | 路径与文件名函数化归口 | 持续收口业务存储路径派生时 |
| [verify-visual-tokens](.dev-tools/cmd/verify-visual-tokens/README.md) | 视觉色号与间距设计令牌化 | 收敛主题色与间距令牌时 |
