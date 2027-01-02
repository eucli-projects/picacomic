> 归属：[开发工具总索引](../../README.md)

# `verify-test-system`：测试与治理体系合规元自检原子

专门检查仓库自身的测试与治理体系是否遵守全部确定性硬规范，防止底座在下游演进或改造中退化走样。

## 覆盖维度

- 导入与物理隔离（`ISO-01/02/03` 产品禁引工具、同级子目录禁互引、工具禁引宿主内部包、编排器禁直引原子包，以及 `ISO-04` 动态校验 `lib/fast_window/` 零反向导入同级 `lib/*` 或 `lib/main.dart`）；
- 原子独立性、自测存在性、密钥脱敏、`edm` 三级定位与 `eucli-run.json` 分层路由；
- `.golangci.yml` v2（守护 Go `.dev-tools` 与仓内 Go 模块）、`.gitleaks.toml`、`.gitattributes`、`eucli-templates.json` 模板版本印记与 `.github/workflows/*.yml` 合规性（`CI-01` 并发组区分 `github.event_name`、`CI-02` 禁止功能分支双触发、`CI-03` 强制作业 `timeout-minutes`、`CI-04` 锁定 `golangci-lint` 版本、`CI-05` 锁定 `edm` 版本）；
- 跨语言单文件行数上限门禁 `SIZE-01`（生产代码 `<= 1000` 行、测试代码 `<= 1500` 行，外来存量大文件单调棘轮只允许缩减、禁止再膨胀，自动跳过生成文件与构建缓存目录）；
- 文档一跳直达与命名隔离、零 AI 污染文件、零硬编码宿主机路径、零已提交数据库夹具与造数确定性约束。

## 调用方式

完整参数见 `go -C .dev-tools run ./cmd/verify-test-system --help`；每条规则均配有隔离临时目录负向反证单测。
