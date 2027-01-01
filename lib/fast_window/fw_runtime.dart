import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:ui' show Size;

import 'package:window_manager/window_manager.dart';

import 'control_server.dart';
import 'fw_args.dart';
import 'fw_shell_channel.dart';
import 'launch_config.dart';
import 'native_dialog_guard.dart';
import 'portable_storage.dart';
import 'single_instance.dart';
import 'window_bounds.dart';

const Duration kDefaultFocusHideDelay = Duration(milliseconds: 120);
const Duration kDefaultBoundsReportDelay = Duration(milliseconds: 350);

/// 抽象桌面窗口操作，确保全部双模策略可在纯 Dart 单测中完整验证。
abstract class FwWindowDriver {
  Future<WindowBounds?> getPhysicalBounds();
  Future<void> setPhysicalBounds(WindowBounds next);
  Future<List<MonitorRect>> getMonitorRects();
  Future<void> hideOffscreenNoAnim();
  Future<void> showAndFocus({required bool maximize});
  Future<bool> isVisible();
  Future<bool> isFocused();
  Future<bool> isMinimized();
  Future<bool> isMaximized();
  Future<void> setAlwaysOnTop(bool value);
  Future<void> setSkipTaskbar(bool value);
  Future<void> installTray({
    required String tooltip,
    required String showLabel,
    required String quitLabel,
  });
  Future<void> removeTray();
  Future<void> destroyWindow();
  Future<void> writeStdoutLine(String line);
}

/// FastWindow 桌面壳运行时总协调器。
class FwRuntimeCoordinator with WindowListener {
  FwRuntimeCoordinator({
    required this.appId,
    required this.appName,
    required this.baseDesktopIdentifier,
    required this.args,
    required this.config,
    required this.driver,
    this.availableCommands = const [],
    this.focusHideDelay = kDefaultFocusHideDelay,
    this.boundsReportDelay = kDefaultBoundsReportDelay,
  });

  final String appId;
  final String appName;
  final String baseDesktopIdentifier;
  final FwArgs args;
  final LaunchConfig config;
  final FwWindowDriver driver;
  final List<FwCommandDescriptor> availableCommands;
  final Duration focusHideDelay;
  final Duration boundsReportDelay;

  WindowBounds? _lastWindowBounds;
  PersistedWindowBounds? _lastPersistedBounds;
  bool _isMaximized = false;
  bool _pendingRestoreMaximized = false;
  bool _shuttingDown = false;
  int _activeNativeDialogs = 0;
  int _boundsReportSeq = 0;
  Timer? _boundsTimer;
  Timer? _blurHideTimer;

  FwControlServer? _controlServer;
  SingleInstanceManager? _singleInstance;

  String get desktopIdentifier => config.desktopIdentifier(baseDesktopIdentifier);
  bool get hasActiveNativeDialog => _activeNativeDialogs > 0;
  bool get autoHideOnBlur => args.launched && args.mode == 'default';

  Future<T> runWithNativeDialogGuard<T>(Future<T> Function() action) async {
    _activeNativeDialogs++;
    try {
      return await action();
    } finally {
      _activeNativeDialogs = _activeNativeDialogs > 0 ? _activeNativeDialogs - 1 : 0;
    }
  }

  Future<void> initializeWindowAndServers() async {
    if (args.action == 'close') {
      await requestShutdown();
      return;
    }

    if (args.launched) {
      await driver.setSkipTaskbar(true);
      if (args.mode == 'default' || args.mode == 'top') {
        await driver.setAlwaysOnTop(true);
      }
    } else {
      await driver.setSkipTaskbar(false);
      await driver.setAlwaysOnTop(false);
      final inst = config.instance;
      await driver.installTray(
        tooltip: inst == null ? appName : '$appName ($inst)',
        showLabel: inst == null ? '显示窗口' : '显示窗口 ($inst)',
        quitLabel: inst == null ? '退出' : '退出 ($inst)',
      );
    }

    final persisted = loadPersistedBoundsSync(config.windowBoundsPath);
    _lastPersistedBounds = persisted;
    final monitors = await driver.getMonitorRects();
    final plan = resolveStartupBounds(args: args, persisted: persisted, monitors: monitors);
    final plannedBounds = plan.completeBounds;
    if (plannedBounds != null) {
      await driver.setPhysicalBounds(plannedBounds);
      _rememberBounds(plannedBounds);
    } else if (plan.hasPartialBounds) {
      final current = await driver.getPhysicalBounds();
      if (current != null) {
        final merged = WindowBounds(
          x: plan.x ?? current.x,
          y: plan.y ?? current.y,
          width: plan.width ?? current.width,
          height: plan.height ?? current.height,
        );
        if (merged.isValid) {
          await driver.setPhysicalBounds(merged);
          _rememberBounds(merged);
        }
      }
    }
    if (_lastWindowBounds == null) {
      // 在冷启动 hide 移出屏幕前，先在内存中记下初始屏内矩形（不落盘也不提前上报），
      // 防止首次 show 时因无坐标可恢复而停留在 (-10000, -10000) 屏外。
      await _rememberBoundsFromWindow();
      if (_lastWindowBounds == null && monitors.isNotEmpty) {
        final primary = monitors.first;
        final w = primary.width < 1280 ? primary.width : 1280;
        final h = primary.height < 800 ? primary.height : 800;
        final fallback = WindowBounds(
          x: primary.x + (primary.width > w ? (primary.width - w) ~/ 2 : 0),
          y: primary.y + (primary.height > h ? (primary.height - h) ~/ 2 : 0),
          width: w,
          height: h,
        );
        if (fallback.isValid) {
          _rememberBounds(fallback);
        }
      }
    }
    _pendingRestoreMaximized = plan.maximize;
    _isMaximized = plan.maximize;

    // 先拉起控制服务与单实例服务并输出 fw-app-control-ready，再执行初始显隐，避免 bounds 抢跑在 ready 之前。
    _controlServer = await FwControlServer.start(
      appId: appId,
      serverId: 'fw-control',
      tokenPrefix: '$appId-control',
      announceToStdout: true,
      stdoutWriter: driver.writeStdoutLine,
      availableCommands: availableCommands,
      onAction: applyControlAction,
    );

    _singleInstance = SingleInstanceManager(
      appId: appId,
      desktopIdentifier: desktopIdentifier,
      stateFilePath: config.singleInstanceStatePath(desktopIdentifier: desktopIdentifier),
    );
    await _singleInstance!.startPrimary(onAction: applyControlAction);

    await driver.writeStdoutLine(jsonEncode({
      'type': 'fw-app-commands',
      'commands': availableCommands.map((c) => c.toJson()).toList(),
    }));

    switch (args.action) {
      case 'hide':
        await driver.hideOffscreenNoAnim();
      default:
        await _showAndFocus();
        if (_lastWindowBounds == null) {
          await _rememberBoundsFromWindow();
        }
    }
  }

  Future<void> applyControlAction(String action, String? command) async {
    switch (action) {
      case 'show':
        await _showAndFocus();
      case 'hide':
        await _hideWithoutAnimation();
      case 'toggle':
        if (await driver.isVisible()) {
          await _hideWithoutAnimation();
        } else {
          await _showAndFocus();
        }
      case 'close':
        await requestShutdown();
      default:
        throw FwControlActionException('未知窗口指令: $action');
    }
  }

  Future<void> showFromTray() => _showAndFocus();

  Future<void> handleWindowBlur() async {
    if (!autoHideOnBlur || hasActiveNativeDialog) return;
    _blurHideTimer?.cancel();
    _blurHideTimer = Timer(focusHideDelay, () {
      unawaited(_hideIfStillUnfocused());
    });
  }

  Future<void> _hideIfStillUnfocused() async {
    if (!await driver.isVisible() || hasActiveNativeDialog || await driver.isFocused()) {
      return;
    }
    await _hideWithoutAnimation();
  }

  Future<void> handleWindowBoundsChanged() async {
    await _rememberBoundsFromWindow();
    final seq = ++_boundsReportSeq;
    _boundsTimer?.cancel();
    _boundsTimer = Timer(boundsReportDelay, () {
      unawaited(_flushBoundsChange(seq));
    });
  }

  Future<void> _flushBoundsChange(int seq) async {
    if (seq != _boundsReportSeq || _shuttingDown) return;
    await _rememberBoundsFromWindow();
    _persistRememberedBounds();
    if (args.launched) {
      await _reportRememberedBounds();
    }
  }

  Future<void> handleWindowCloseRequested() async {
    if (_shuttingDown) return;
    if (args.isStandalone) {
      await _hideToTray();
      return;
    }
    await requestShutdown();
  }

  Future<void> requestShutdown() async {
    if (_shuttingDown) return;
    _shuttingDown = true;
    if (await driver.isVisible()) {
      await _rememberBoundsFromWindow();
    }
    _persistRememberedBounds();
    if (args.launched) {
      await _reportRememberedBounds();
    }
    await dispose();
    await driver.destroyWindow();
  }

  Future<void> dispose() async {
    _boundsTimer?.cancel();
    _blurHideTimer?.cancel();
    await driver.removeTray();
    await _singleInstance?.dispose();
    _singleInstance = null;
    await _controlServer?.close();
    _controlServer = null;
  }

  Future<void> _hideToTray() async {
    _blurHideTimer?.cancel();
    await _rememberBoundsFromWindow();
    if (_isMaximized) {
      _pendingRestoreMaximized = true;
    }
    _persistRememberedBounds();
    await driver.hideOffscreenNoAnim();
  }

  Future<void> _hideWithoutAnimation() async {
    _blurHideTimer?.cancel();
    await _rememberBoundsFromWindow();
    if (_isMaximized) {
      _pendingRestoreMaximized = true;
    }
    _persistRememberedBounds();
    if (args.launched) {
      await _reportRememberedBounds();
    }
    await driver.hideOffscreenNoAnim();
  }

  Future<void> _showAndFocus() async {
    _blurHideTimer?.cancel();
    final bounds = _lastWindowBounds;
    final shouldMaximize = _pendingRestoreMaximized;
    _pendingRestoreMaximized = false;
    if (bounds != null) {
      await driver.setPhysicalBounds(bounds);
    }
    await driver.showAndFocus(maximize: shouldMaximize);
  }

  Future<void> _rememberBoundsFromWindow() async {
    if (await driver.isMinimized()) return;
    final maximized = await driver.isMaximized();
    _isMaximized = maximized;
    if (maximized) return;
    final current = await driver.getPhysicalBounds();
    if (current != null) {
      _rememberBounds(current);
    }
  }

  void _rememberBounds(WindowBounds bounds) {
    if (!bounds.isValid) return;
    _lastWindowBounds = bounds;
  }

  void _persistRememberedBounds() {
    final bounds = _lastWindowBounds;
    if (bounds == null || !bounds.isValid) return;
    final snapshot = PersistedWindowBounds(
      x: bounds.x,
      y: bounds.y,
      width: bounds.width,
      height: bounds.height,
      maximized: _isMaximized,
    );
    if (_lastPersistedBounds == snapshot) return;
    try {
      savePersistedBoundsSync(config.windowBoundsPath, snapshot);
      _lastPersistedBounds = snapshot;
    } catch (_) {
      // Avoid breaking window operations if disk temporarily rejects bounds persistence.
    }
  }

  Future<void> _reportRememberedBounds() async {
    final bounds = _lastWindowBounds;
    if (bounds == null || !bounds.isValid) return;
    await driver.writeStdoutLine(jsonEncode({
      'type': 'fw-app-window-bounds',
      'windowBounds': bounds.toJson(),
    }));
  }

  @override
  void onWindowBlur() {
    unawaited(handleWindowBlur());
  }

  @override
  void onWindowMove() {
    unawaited(handleWindowBoundsChanged());
  }

  @override
  void onWindowResize() {
    unawaited(handleWindowBoundsChanged());
  }

  @override
  void onWindowMaximize() {
    unawaited(handleWindowBoundsChanged());
  }

  @override
  void onWindowUnmaximize() {
    unawaited(handleWindowBoundsChanged());
  }

  @override
  void onWindowClose() {
    unawaited(handleWindowCloseRequested());
  }
}

/// PicaComic 桌面端全局 FastWindow 运行时单例入口。
class FwDesktopRuntime {
  static const String appId = 'picacomic';
  static const String appName = 'Pica Comic';
  static const String baseDesktopIdentifier = 'com.fastwindow.picacomic';

  static FwDesktopRuntime? _instance;
  static FwDesktopRuntime? get current => _instance;

  FwDesktopRuntime._({
    required this.args,
    required this.config,
  });

  final FwArgs args;
  final LaunchConfig config;
  FwRuntimeCoordinator? _coordinator;

  FwRuntimeCoordinator? get coordinator => _coordinator;
  String get webviewDataDir => config.webviewDataDir;

  /// Windows 桌面端启动前准备：
  /// 1. 解析 `--fw-*` 与 `CLI > Env > launch.local.json > 默认值`（非法即退出，绝不静默回退）；
  /// 2. 探测并转发至已运行单实例（若转发成功返回 `false` 示意调用方立即退出）；
  /// 3. 将全仓 `path_provider` 与 `SharedPreferences` 统一收口至 `<instanceRoot>/user-data/`。
  static Future<bool> bootstrapDesktop(List<String> cliArgs) async {
    if (!Platform.isWindows) return true;

    final fwArgs = FwArgs.parse(cliArgs);
    final launchConfig = LaunchConfig.loadFromRuntime(cliArgs);
    final desktopId = launchConfig.desktopIdentifier(baseDesktopIdentifier);
    final single = SingleInstanceManager(
      appId: appId,
      desktopIdentifier: desktopId,
      stateFilePath: launchConfig.singleInstanceStatePath(desktopIdentifier: desktopId),
    );
    if (await single.forwardToExisting(fwArgs)) {
      return false;
    }

    installPortableStorage(launchConfig.userDataDir);
    Directory(launchConfig.webviewDataDir).createSync(recursive: true);

    _instance = FwDesktopRuntime._(args: fwArgs, config: launchConfig);
    return true;
  }

  Future<void> attachWindow() async {
    if (!Platform.isWindows) return;
    await windowManager.ensureInitialized();
    await windowManager.setPreventClose(true);
    await windowManager.setTitleBarStyle(
      TitleBarStyle.hidden,
      windowButtonVisibility: false,
    );
    await windowManager.setMinimumSize(const Size(500, 600));

    late final FwRuntimeCoordinator coordinator;
    final driver = WindowsFwWindowDriver(
      onTrayShow: () => coordinator.showFromTray(),
      onTrayQuit: () => coordinator.requestShutdown(),
    );
    coordinator = FwRuntimeCoordinator(
      appId: appId,
      appName: appName,
      baseDesktopIdentifier: baseDesktopIdentifier,
      args: args,
      config: config,
      driver: driver,
    );
    _coordinator = coordinator;
    installNativeDialogGuard(<T>(action) => coordinator.runWithNativeDialogGuard(action));
    windowManager.addListener(coordinator);
    await coordinator.initializeWindowAndServers();
  }
}
