> 归属：[开发工具总索引](../../README.md)

# `ci-route`：重型验证默认云端 CI 路由器

基于当前仓库 `origin` 远端解析出的 `owner/repo` 标识（自动向所有 `gh` 命令显式注入 `-R <owner/repo>`，避免 Fork 仓误打上游仓库），将 `verify-all` / `verify-instances` 等高耗时重型验证默认路由至 GitHub Actions 云端 CI，并承接 `ci-status` / `ci-watch` 状态查询与盯盘。

## 定位与禁区

- **负责**：`origin` URL 解析（HTTPS / SSH / `ssh://`）与全链路 `-R <owner/repo>` 绑定、云端递归拦截、工作区洁净与分支远端提交一致校验、防重复派发短等、同提交已完成结果复用、`--rerun` 排除旧任务集触发新跑、低频轮询、失败日志尾部输出及 `status`/`watch` 查询。
- **绝不负责**：自动提交、自动推送草稿代码或静默回退至本机运行。

## 调用方式

完整参数见 `go -C .dev-tools run ./cmd/ci-route --help`。
