> 归属：[仓库总入口](../README.md) · [文档总索引](README.md)

# 本 Fork 相对上游改动说明

本仓库衍生自开源项目 `Pacalini/PicaComic`（原 `wgh136/PicaComic`），遵循并原样保留其 **MIT License**（`LICENSE`）与完整 Git 提交历史。

## 一、本仓相对上游的新增与定制内容

1. **FastWindow v5 桌面端接入与 `user-data/` 便携隔离（`lib/fast_window/`、`windows/runner/fw_shell.*`）**
   - 实现双模启动（独立启动带原生 Win32 托盘、关闭缩回托盘；宿主 `--fw-launched` 启动隐藏任务栏、支持置顶与失焦自动隐藏、原生文件对话框防误隐藏、关闭彻底退出）；
   - 实现本地回环 HTTP 控制服务（`POST /control` + 32 字节随机令牌）、标准 `stdout` 管道就绪/边界汇报、多显示器物理像素窗口记忆与单实例转发；
   - 实现多实例参数化自隔离（`CLI > Env > launch.local.json > 默认值`，非法覆写快速失败、顶栏显式展示覆写徽章）；
   - 统一拦截 `path_provider` 与 `shared_preferences` 平台接口，将全部应用数据与偏好设置收口于程序同级 `user-data/`（避开 Flutter 引擎占用的 `data/` 目录），WebView2 数据收口于 `webview2/`。
2. **自研私有服务器全家桶（`backend/`、`docker-compose.yml` 及客户端服务器页面）**
   - 提供独立 Dart HTTP 服务端与容器部署，支持服务器漫画库、源信息与资源收藏、加密登录态同步、服务端并发下载、漫画订阅自动追更及本地文件夹批量上传。
3. **客户端体验增强**
   - 主页布局重构、页面切换保活与滚动位置记忆、详情页预览与标签组合搜索、登录态同步修复。
4. **工程治理、自动化测试底座与云端三层发布流**
   - 叠加 `eucli-repo-base` 与 `eucli-test-base` 纯 Go 测试治理底座（版本见根目录 `eucli-templates.json`），补齐扁平自包含 Windows 打包脚本、声明式随包中文字体（取代旧版构建期改写 `pubspec.yaml` 的 `windows/build_windows.py` 与 Inno Setup 安装包脚本）、三处版本号一致校验、一跳文档门禁与 `fast-window-release-workflows` 三层发布流。

## 二、继续沿用上游的部分

- 多漫画源客户端框架、阅读器核心、本地收藏/历史/下载/WebDAV 同步、跨平台移动端构建结构及内置多漫画源实现（按需挑拣合并上游修复，当前已对齐至上游 `v4.2.11` 与后续修复）。
