> 归属：[开发工具总索引](../../README.md)

# `eucli-testdata`：Flutter FastWindow 确定性测试数据生成器

按「必备便携基底 + 主题原子 + 场景预设 + 冻结故障样本」生成与 `lib/fast_window/` 运行时契约完全一致的可逐字节复现 Flutter FastWindow 状态测试数据，支持全新铺底、防重增量追加、重置与安全清理。

## 内置 Flutter FastWindow 状态样本

- `minimal` / `showcase` / `stress`：最小可启动 `user-data/shared_preferences.json` 与实例根 `window-bounds.json` 基底、高危边缘语料及受控随机批次。
- `corrupt-shared-prefs`：冻结独立的截断损坏 `user-data/shared_preferences.json` 故障恢复样本。
- `legacy-window-bounds`：实例根屏外/超小尺寸 `window-bounds.json`（严格五字段 `{x, y, width, height, maximized}`）边界纠偏样本。
- `override-launch-config`：实例根 `launch.local.json`（严格仅含 `LaunchConfig` 允许的 `instance` 与 Windows 绝对路径 `dataDir`）覆写配置样本。
- `multi-instance-state`：实例根活跃 `single-instance.json` 单实例控制端口与令牌元数据样本。

## 定位与禁区

- **负责**：仅向 `--out` 显式指定的外部目录写入数据；默认使用固定随机种子与固定基准时钟保证跨机逐字节复现；通过 `.eucli-testdata.json` 标记清单守护重置与清理边界。
- **绝不负责**：向当前工作目录、源码仓库内部、盘符根目录、系统目录、用户主目录或无合法标记的非空目录写入或删除任何文件。

## 调用方式

完整子命令与参数见 `go -C .dev-tools run ./cmd/eucli-testdata --help`；列出内置预设与主题：

```text
go -C .dev-tools run ./cmd/eucli-testdata list
```
