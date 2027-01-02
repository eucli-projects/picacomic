> 归属：[开发工具总索引](../../README.md)

# `log-archive`：滚动 FIFO 日志归档器

纯标准库 Go 命令行工具，将运行记录或任务归档原子落盘为带 YAML Frontmatter 的 Markdown 条目，按 FIFO 滚动窗口（默认最多 100 条）淘汰最旧日志，并原子重建结构化机器可读台账 `ledger.json`（按时间倒序记录留存条目与指标，且绝不生成会被 `edm` 拦截的 `INDEX.md`）。

## 定位与禁区

- **负责**：规范化命名 `<UTC YYYYMMDDTHHMMSSZ>-<3位序号>-<slug>.md`（同秒自动递增序号并经排他锁防并发覆盖）、合法键名校验的 JSON 元数据指标写入、智能识别主仓与 `worktrees/<branch>` 默认仓外日志目录、排除并绝不淘汰 `README.md` 与 `ledger.json`/`INDEX.md` 等非日志条目、超出保留上限时按时间顺序淘汰最旧条目并原子更新 `ledger.json`。
- **绝不负责**：在未显式传入 `--allow-in-repo` 时向 Git 仓库工作树内写入日志，杜绝运行态日志污染公开源码仓。

## 调用方式

完整参数见 `go -C .dev-tools run ./cmd/log-archive --help`。
