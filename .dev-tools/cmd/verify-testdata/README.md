> 归属：[开发工具总索引](../../README.md)

# `verify-testdata`：Flutter FastWindow 测试数据生成器验收原子

对 `eucli-testdata` 的 Flutter FastWindow 状态造数注册表与黑盒契约执行定型门禁校验（支持 `--json` 结构化输出）：

- **快速只读模式（`--static`，接入 `verify-static`）**：零子进程、零磁盘写入核验造数注册表预设与主题完整性，并强制确认 `corrupt-shared-prefs`、`legacy-window-bounds`、`override-launch-config`、`multi-instance-state` 四项 Flutter FastWindow 状态主题均已注册。
- **完整黑盒模式（默认，接入 `verify-instances-local`）**：在系统临时沙箱中编译并黑盒驱动 `eucli-testdata`，核验同种子双次生成逐字节 SHA-256 确定性、防重增量追加不破坏旧批次、四类 Flutter FastWindow 状态样本落盘完整、非法与受保护目标路径拒绝且零落盘、`clean` 标记守卫安全回收及源码树零污染。

## 调用方式

完整参数见 `go -C .dev-tools run ./cmd/verify-testdata --help`。
