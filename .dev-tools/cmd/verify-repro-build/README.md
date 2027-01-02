> 归属：[开发工具总索引](../../README.md)

# `verify-repro-build`：构建与打包可复现性验收原子

在两处独立临时输出目录与独立缓存下双次执行构建/打包并核验产物 SHA-256 逐字节一致及源码树零污染（不再在缺省状态下盲目重复编译 `.dev-tools/cmd/run-actions`）：

- **Flutter Windows 确定性打包默认模式**：在含 `fw-app.json` 与 `scripts/package-app.mjs` 的仓库中直接调用时，核验 Windows Release 产物就绪后双次执行 `node scripts/package-app.mjs --no-build --out-dir <隔离目录> --stage-dir <隔离装配目录>`，对产出的 `<id>-<version>-windows.zip` 强制断言整包逐字节 SHA-256 一致且归档结构合法；Release 输入缺失时立即报错退出，绝不静默回退编译内部工具。
- **通用命令模式（`--build-cmd` + `--output`）**：通过 `--out-dir-env`（默认 `EUCLI_REPRO_OUT_DIR`）向任意语言构建命令注入两处隔离输出目录，默认强制校验常规文件或 `.zip`/`.tar.gz` 整包 SHA-256 逐字节一致并在漂移时报告逐项内容/元数据/顺序差异；仅在显式传入 `--zip-entries-only` 时忽略外层 ZIP 容器时间戳差异（仍严格校验条目顺序、大小与逐项内容 SHA-256）。
- **显式 Go 二进制模式（`--module-dir` + `--pkg`）**：仅在调用方同时显式指定 `--module-dir` 与 `--pkg` 时，以 `CGO_ENABLED=0 -trimpath -buildvcs=false -ldflags="-s -w -buildid="` 双次编译目标 Go 二进制并校验 SHA-256 逐字节一致与健康探针。

## 调用方式

完整参数见 `go -C .dev-tools run ./cmd/verify-repro-build --help`。
