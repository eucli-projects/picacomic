> 归属：[开发工具总索引](../README.md)

# 应用验证工具（`general-verification-tools/`）

存放面向 `picacomic` 真实打包产物的黑盒实机验证原子（受 `.dev-tools/cmd/verify-test-system` 元自检纳管，与纯 Go 底座 `.dev-tools/cmd/*` 互补）。

## 工具目录

| 验证原子 | 干嘛的 | 什么时候用 |
| --- | --- | --- |
| [verify-app-isolation](verify-app-isolation/README.md) | 拉起真实 `pica_comic.exe` 双实例校验自隔离、`user-data/`、单实例转发、覆写优先级与控制协议 | 本地或 Windows CI 执行实机隔离验收时 |
