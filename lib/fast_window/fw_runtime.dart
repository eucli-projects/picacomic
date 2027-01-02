import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:ui' show Size;

import 'package:flutter/foundation.dart' show visibleForTesting;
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
const Size kDefaultDesktopMinLogicalSize = Size(500, 600);
const int kDefaultFallbackPhysicalWidth = 1280;
const int kDefaultFallbackPhysicalHeight = 800;

typedef FwCommandHandler = FutureOr<void> Function(String command);
typedef WebView2UserDataConfigurer = Future<void> Function(String path);
typedef SingleInstanceFactory = SingleInstanceManager Function({
  required String appId,
  required String desktopIdentifier,
  required String stateFilePath,
});

/// 抽象桌面窗口操作，确保全部双模策略与命令分发可在纯 Dart 单测中完整验证。
abstract class FwWindowDriver {
  Future<void> setWebView2UserDataFolder(String path) async {}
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
  Future<void> dispose() async {}
}

/// FastWindow 桌面壳运行时总协调器（纯 Dart，不耦合 `window_manager` 插件）。
class FwRuntimeCoordinator {
  FwRuntimeCoordinator({
    required this.appId,
    required this.appName,
    required this.baseDesktopIdentifier,
    required this.args,
    required this.config,
    required this.driver,
    this.availableCommands = const [],
    this.onCommand,
    this.focusHideDelay = kDefaultFocusHideDelay,
    this.boundsReportDelay = kDefaultBoundsReportDelay,
    bool initialCommandDispatched = false,
    SingleInstanceManager? existingSingleInstance,
    Future<void> Function()? onDisposeHook,
  })  : _initialCommandDispatched = initialCommandDispatched,
        _singleInstance = existingSingleInstance,
        _onDisposeHook = onDisposeHook;

  final String appId;
  final String appName;
  final String baseDesktopIdentifier;
  final FwArgs args;
  final LaunchConfig config;
  final FwWindowDriver driver;
  final List<FwCommandDescriptor> availableCommands;
  final FwCommandHandler? onCommand;
  final Duration focusHideDelay;
  final Duration boundsReportDelay;
  final Future<void> Function()? _onDisposeHook;

  WindowBounds? _lastWindowBounds;
  PersistedWindowBounds? _lastPersistedBounds;
  bool _isMaximized = false;
  bool _pendingRestoreMaximized = false;
  bool _shuttingDown = false;
  bool _disposed = false;
  Future<void>? _disposeFuture;
  bool _initialCommandDispatched;
  bool _controlActionReceived = false;
  int _activeNativeDialogs = 0;
  int _boundsReportSeq = 0;
  Timer? _boundsTimer;
  Timer? _blurHideTimer;

  FwControlServer? _controlServer;
  SingleInstanceManager? _singleInstance;

  String get desktopIdentifier =>
      config.desktopIdentifier(baseDesktopIdentifier);
  bool get hasActiveNativeDialog => _activeNativeDialogs > 0;
  bool get autoHideOnBlur => args.launched && args.mode == 'default';
  bool get isShuttingDown => _shuttingDown;

  Future<T> runWithNativeDialogGuard<T>(Future<T> Function() action) async {
    _activeNativeDialogs++;
    try {
      return await action();
    } finally {
      _activeNativeDialogs =
          _activeNativeDialogs > 0 ? _activeNativeDialogs - 1 : 0;
    }
  }

  Future<void> initializeWindowAndServers() async {
    try {
      if (args.action == 'close') {
        await requestShutdown();
        return;
      }

      await driver.setWebView2UserDataFolder(
        resolveWebView2UserDataDir(Directory(config.userDataDir)).path,
      );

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
      final plan = resolveStartupBounds(
        args: args,
        persisted: persisted,
        monitors: monitors,
      );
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
        // 并立即按当前显示器可见区域裁齐（防止小分辨率屏首次启动保存超宽尺寸，重启后发生几何漂移）。
        await _rememberBoundsFromWindow();
        if (_lastWindowBounds != null && monitors.isNotEmpty) {
          final clamped = clampWindowBoundsToMonitors(
            _lastWindowBounds!,
            monitors,
          );
          if (clamped.isValid && clamped != _lastWindowBounds) {
            await driver.setPhysicalBounds(clamped);
            _rememberBounds(clamped);
          }
        }
        if (_lastWindowBounds == null && monitors.isNotEmpty) {
          final primary = monitors.first;
          final w = primary.width < kDefaultFallbackPhysicalWidth
              ? primary.width
              : kDefaultFallbackPhysicalWidth;
          final h = primary.height < kDefaultFallbackPhysicalHeight
              ? primary.height
              : kDefaultFallbackPhysicalHeight;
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

      // 冷启动 hide 先于 fw-app-control-ready 执行（不发 bounds），防止宿主收到 ready 后立刻 show 被滞后 hide 覆盖。
      if (args.action == 'hide') {
        await driver.hideOffscreenNoAnim();
      }

      if (_shuttingDown || _disposed) {
        return;
      }

      // 确保单实例服务在宣告 fw-app-control-ready 之前已就绪，消除早到 close 导致的状态文件残留。
      if (_singleInstance == null) {
        final single = SingleInstanceManager(
          appId: appId,
          desktopIdentifier: desktopIdentifier,
          stateFilePath: config.singleInstanceStatePath(
            desktopIdentifier: desktopIdentifier,
          ),
        );
        await single.startPrimary(
          availableCommands: availableCommands,
          onAction: applyControlAction,
        );
        if (_shuttingDown || _disposed) {
          await single.dispose();
          return;
        }
        _singleInstance = single;
      }

      final controlServer = await FwControlServer.start(
        appId: appId,
        serverId: 'fw-control',
        tokenPrefix: '$appId-control',
        announceToStdout: true,
        stdoutWriter: driver.writeStdoutLine,
        availableCommands: availableCommands,
        onAction: applyControlAction,
      );
      if (_shuttingDown || _disposed) {
        await controlServer.close();
        return;
      }
      _controlServer = controlServer;

      await driver.writeStdoutLine(
        jsonEncode({
          'type': 'fw-app-commands',
          'commands': availableCommands.map((c) => c.toJson()).toList(),
        }),
      );

      final initialCommand = args.command?.trim();
      if (!_initialCommandDispatched &&
          initialCommand != null &&
          initialCommand.isNotEmpty &&
          isKnownCommand(initialCommand)) {
        _initialCommandDispatched = true;
        await onCommand?.call(initialCommand);
      }

      if (args.action != 'hide' && !_shuttingDown && !_controlActionReceived) {
        await _showAndFocus();
        if (_lastWindowBounds == null) {
          await _rememberBoundsFromWindow();
        }
      }
    } on Object {
      await dispose();
      rethrow;
    }
  }

  Future<void> applyControlAction(String action, String? command) async {
    if (_shuttingDown) return;
    _controlActionReceived = true;
    final trimmedCommand = command?.trim();
    final hasCommand = trimmedCommand != null && trimmedCommand.isNotEmpty;
    if (hasCommand && !isKnownCommand(trimmedCommand)) {
      throw FwControlActionException('未知应用命令: $trimmedCommand');
    }

    switch (action) {
      case 'show':
        if (hasCommand) {
          await onCommand?.call(trimmedCommand);
        }
        await _showAndFocus();
      case 'hide':
        await _hideWithoutAnimation();
      case 'toggle':
        if (hasCommand) {
          await onCommand?.call(trimmedCommand);
          await _showAndFocus();
        } else if (await driver.isVisible() && !await driver.isMinimized()) {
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

  bool isKnownCommand(String commandId) {
    if (availableCommands.isEmpty) return true;
    return availableCommands.any((item) => item.id == commandId);
  }

  Future<void> showFromTray() async {
    if (_shuttingDown) return;
    await _showAndFocus();
  }

  void handleWindowBlur() {
    if (!autoHideOnBlur || hasActiveNativeDialog || _shuttingDown) return;
    _blurHideTimer?.cancel();
    _blurHideTimer = Timer(focusHideDelay, () {
      unawaited(_hideIfStillUnfocused());
    });
  }

  Future<void> _hideIfStillUnfocused() async {
    if (_shuttingDown || hasActiveNativeDialog) return;
    if (!await driver.isVisible() || _shuttingDown) return;
    if (await driver.isFocused() || _shuttingDown || hasActiveNativeDialog) {
      return;
    }
    await _hideWithoutAnimation();
  }

  Future<void> handleWindowBoundsChanged() async {
    if (_shuttingDown) return;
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
    try {
      if (await driver.isVisible()) {
        await _rememberBoundsFromWindow();
      }
      _persistRememberedBounds();
      if (args.launched) {
        await _reportRememberedBounds();
      }
    } on Object catch (error) {
      stderr.writeln('[fw-runtime] 关机前保存窗口边界异常: $error');
    }
    await dispose();
    await _runCleanupStep('destroyWindow', driver.destroyWindow);
  }

  Future<void> dispose() => _disposeFuture ??= _disposeImpl();

  Future<void> _disposeImpl() async {
    _disposed = true;
    _boundsTimer?.cancel();
    _blurHideTimer?.cancel();
    await _runCleanupStep('disposeHook', _onDisposeHook);
    await _runCleanupStep('removeTray', driver.removeTray);
    final single = _singleInstance;
    _singleInstance = null;
    if (single != null) {
      await _runCleanupStep('singleInstance', single.dispose);
    }
    final server = _controlServer;
    _controlServer = null;
    if (server != null) {
      await _runCleanupStep('controlServer', server.close);
    }
    await _runCleanupStep('driver', driver.dispose);
  }

  Future<void> _runCleanupStep(
    String label,
    Future<void> Function()? step,
  ) async {
    if (step == null) return;
    try {
      await step();
    } on Object catch (error) {
      stderr.writeln('[fw-runtime] 清理步骤 $label 异常: $error');
    }
  }

  Future<void> _hideToTray() async {
    if (_shuttingDown) return;
    _blurHideTimer?.cancel();
    await _rememberBoundsFromWindow();
    if (_shuttingDown) return;
    if (_isMaximized) {
      _pendingRestoreMaximized = true;
    }
    _persistRememberedBounds();
    await driver.hideOffscreenNoAnim();
  }

  Future<void> _hideWithoutAnimation() async {
    if (_shuttingDown) return;
    _blurHideTimer?.cancel();
    await _rememberBoundsFromWindow();
    if (_shuttingDown) return;
    if (_isMaximized) {
      _pendingRestoreMaximized = true;
    }
    _persistRememberedBounds();
    if (args.launched) {
      await _reportRememberedBounds();
      if (_shuttingDown) return;
    }
    await driver.hideOffscreenNoAnim();
  }

  Future<void> _showAndFocus() async {
    if (_shuttingDown) return;
    _blurHideTimer?.cancel();
    final bounds = _lastWindowBounds;
    final shouldMaximize = _pendingRestoreMaximized;
    _pendingRestoreMaximized = false;
    final alreadyMaximized = await driver.isMaximized();
    if (_shuttingDown) return;
    if (bounds != null && !(shouldMaximize && alreadyMaximized)) {
      await driver.setPhysicalBounds(bounds);
      if (_shuttingDown) return;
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
    } on FileSystemException catch (error) {
      stderr.writeln('[fw-runtime] 写入窗口边界失败: ${error.message}');
    }
  }

  Future<void> _reportRememberedBounds() async {
    final bounds = _lastWindowBounds;
    if (bounds == null || !bounds.isValid) return;
    await driver.writeStdoutLine(
      jsonEncode({
        'type': 'fw-app-window-bounds',
        'windowBounds': bounds.toJson(),
      }),
    );
  }
}

class _WindowManagerBridge with WindowListener {
  _WindowManagerBridge(this._coordinator);

  final FwRuntimeCoordinator _coordinator;

  @override
  void onWindowBlur() => _coordinator.handleWindowBlur();

  @override
  void onWindowMove() => unawaited(_coordinator.handleWindowBoundsChanged());

  @override
  void onWindowResize() => unawaited(_coordinator.handleWindowBoundsChanged());

  @override
  void onWindowMaximize() =>
      unawaited(_coordinator.handleWindowBoundsChanged());

  @override
  void onWindowUnmaximize() =>
      unawaited(_coordinator.handleWindowBoundsChanged());

  @override
  void onWindowClose() => unawaited(_coordinator.handleWindowCloseRequested());
}

/// Windows 桌面端全局 FastWindow 运行时单例入口（移动端完全跳过，保持原生行为）。
class FwDesktopRuntime {
  static const String defaultAppId = 'picacomic';
  static const String defaultAppName = 'Pica Comic';
  static const String defaultBaseDesktopIdentifier = 'com.fastwindow.picacomic';

  static FwDesktopRuntime? _instance;
  static FwDesktopRuntime? get current => _instance;

  @visibleForTesting
  static void setCurrentForTesting(FwDesktopRuntime? runtime) {
    _instance = runtime;
  }

  @visibleForTesting
  factory FwDesktopRuntime.forTesting({
    String appId = defaultAppId,
    String appName = defaultAppName,
    String baseDesktopIdentifier = defaultBaseDesktopIdentifier,
    required FwArgs args,
    required LaunchConfig config,
    FwRuntimeCoordinator? coordinator,
    SingleInstanceManager? earlySingleInstance,
    List<(String, String?)>? pendingForwardedActions,
  }) {
    final runtime = FwDesktopRuntime._(
      appId: appId,
      appName: appName,
      baseDesktopIdentifier: baseDesktopIdentifier,
      args: args,
      config: config,
      earlySingleInstance: earlySingleInstance,
      pendingForwardedActions: pendingForwardedActions ?? <(String, String?)>[],
    );
    runtime._coordinator = coordinator;
    return runtime;
  }

  FwDesktopRuntime._({
    required this.appId,
    required this.appName,
    required this.baseDesktopIdentifier,
    required this.args,
    required this.config,
    required SingleInstanceManager? earlySingleInstance,
    required List<(String, String?)> pendingForwardedActions,
  })  : _earlySingleInstance = earlySingleInstance,
        _pendingForwardedActions = pendingForwardedActions;

  final String appId;
  final String appName;
  final String baseDesktopIdentifier;
  final FwArgs args;
  final LaunchConfig config;
  SingleInstanceManager? _earlySingleInstance;
  final List<(String, String?)> _pendingForwardedActions;
  FwRuntimeCoordinator? _coordinator;
  bool _coordinatorReady = false;
  bool _initialCommandDispatched = false;

  FwRuntimeCoordinator? get coordinator => _coordinator;
  bool get initialCommandDispatched => _initialCommandDispatched;

  /// Windows WebView2 用户数据目录（严格收口在 `<instanceRoot>/user-data/webview2`）。
  String get webviewDataDir => config.webview2Dir;

  /// 在首帧挂载前或窗口附着前最多分发一次冷启动 `--fw-command`，
  /// 由单一事实源保证整个启动生命周期内同一冷启动命令绝不重复执行。
  Future<bool> dispatchInitialCommand(
    FwCommandHandler onCommand, {
    List<FwCommandDescriptor> availableCommands = const [],
  }) async {
    if (_initialCommandDispatched) return false;
    final initialCommand = args.command?.trim();
    if (initialCommand == null || initialCommand.isEmpty) {
      return false;
    }
    if (availableCommands.isNotEmpty &&
        !availableCommands.any((item) => item.id == initialCommand)) {
      return false;
    }
    _initialCommandDispatched = true;
    await onCommand(initialCommand);
    return true;
  }

  /// Windows 桌面端启动前准备：
  /// 1. 解析 `--fw-*` 与 `CLI > Env > launch.local.json > 默认值`（非法即退出，绝不静默回退）；
  /// 2. 立即探测并转发至已运行单实例，或尽早占位单实例服务以收窄并发双开窗口；
  /// 3. 将全仓 `path_provider`、WebView2 环境变量与经典/异步 `SharedPreferences`
  ///    统一收口至 `<instanceRoot>/user-data/`（早于业务初始化与 `runApp()`）。
  static Future<bool> bootstrapDesktop(
    List<String> cliArgs, {
    String appId = defaultAppId,
    String appName = defaultAppName,
    String baseDesktopIdentifier = defaultBaseDesktopIdentifier,
    @visibleForTesting bool? isWindowsOverride,
    @visibleForTesting SingleInstanceFactory? singleInstanceFactory,
    @visibleForTesting void Function(String userDataDir)? storageInstaller,
    @visibleForTesting WebView2UserDataConfigurer? webView2Configurer,
  }) async {
    if (!(isWindowsOverride ?? Platform.isWindows)) return true;

    final fwArgs = FwArgs.parse(cliArgs);
    final launchConfig = LaunchConfig.loadFromRuntime(cliArgs);
    final desktopId = launchConfig.desktopIdentifier(baseDesktopIdentifier);
    final createSingleInstance =
        singleInstanceFactory ?? SingleInstanceManager.new;
    final single = createSingleInstance(
      appId: appId,
      desktopIdentifier: desktopId,
      stateFilePath: launchConfig.singleInstanceStatePath(
        desktopIdentifier: desktopId,
      ),
    );
    if (await single.forwardToExisting(fwArgs)) {
      return false;
    }
    if (fwArgs.action == 'close') {
      return false;
    }

    (storageInstaller ?? installPortableStorage)(launchConfig.userDataDir);
    await (webView2Configurer ??
        WindowsFwWindowDriver.setWebView2UserDataFolderOnChannel)(
      resolveWebView2UserDataDir(Directory(launchConfig.userDataDir)).path,
    );

    final pending = <(String, String?)>[];
    FwDesktopRuntime? runtime;
    await single.startPrimary(
      commandValidator: (command) =>
          runtime?._coordinator?.isKnownCommand(command) ?? true,
      onAction: (action, command) async {
        final currentRuntime = runtime;
        if (currentRuntime != null && currentRuntime._coordinatorReady) {
          final coord = currentRuntime._coordinator;
          if (coord != null) {
            await coord.applyControlAction(action, command);
            return;
          }
        }
        pending.add((action, command));
      },
    );

    runtime = FwDesktopRuntime._(
      appId: appId,
      appName: appName,
      baseDesktopIdentifier: baseDesktopIdentifier,
      args: fwArgs,
      config: launchConfig,
      earlySingleInstance: single,
      pendingForwardedActions: pending,
    );
    _instance = runtime;
    return true;
  }

  Future<void> attachWindow({
    List<FwCommandDescriptor> availableCommands = const [],
    FwCommandHandler? onCommand,
  }) async {
    if (!Platform.isWindows) return;
    await windowManager.ensureInitialized();
    await windowManager.setPreventClose(true);
    await windowManager.setTitleBarStyle(
      TitleBarStyle.hidden,
      windowButtonVisibility: false,
    );
    await windowManager.setMinimumSize(kDefaultDesktopMinLogicalSize);

    FwRuntimeCoordinator? holder;
    _WindowManagerBridge? bridge;
    final driver = WindowsFwWindowDriver(
      onTrayShow: () async => holder?.showFromTray(),
      onTrayQuit: () async => holder?.requestShutdown(),
    );

    await attachWithDriver(
      driver: driver,
      availableCommands: availableCommands,
      onCommand: onCommand,
      onCoordinatorCreated: (coordinator) {
        holder = coordinator;
        installNativeDialogGuard(
          <T>(Future<T> Function() action) =>
              runWithFwNativeDialogGuard<T>(action),
        );
        bridge = _WindowManagerBridge(coordinator);
        windowManager.addListener(bridge!);
      },
      onDisposeHook: () async {
        final attached = bridge;
        if (attached != null) {
          bridge = null;
          windowManager.removeListener(attached);
        }
      },
    );
  }

  /// 使用指定 [FwWindowDriver] 附着协调器并排空启动窗口期缓存的二次转发指令。
  @visibleForTesting
  Future<void> attachWithDriver({
    required FwWindowDriver driver,
    List<FwCommandDescriptor> availableCommands = const [],
    FwCommandHandler? onCommand,
    void Function(FwRuntimeCoordinator coordinator)? onCoordinatorCreated,
    Future<void> Function()? onDisposeHook,
  }) async {
    final earlySingle = _earlySingleInstance;
    _earlySingleInstance = null;
    final coordinator = FwRuntimeCoordinator(
      appId: appId,
      appName: appName,
      baseDesktopIdentifier: baseDesktopIdentifier,
      args: args,
      config: config,
      driver: driver,
      availableCommands: availableCommands,
      onCommand: onCommand,
      initialCommandDispatched: _initialCommandDispatched,
      existingSingleInstance: earlySingle,
      onDisposeHook: onDisposeHook,
    );
    _coordinator = coordinator;
    _coordinatorReady = false;
    onCoordinatorCreated?.call(coordinator);

    try {
      await coordinator.initializeWindowAndServers();
      _initialCommandDispatched = true;
      while (_pendingForwardedActions.isNotEmpty) {
        if (coordinator.isShuttingDown) {
          _pendingForwardedActions.clear();
          break;
        }
        final queued = List<(String, String?)>.from(_pendingForwardedActions);
        _pendingForwardedActions.clear();
        for (final (action, command) in queued) {
          if (coordinator.isShuttingDown) {
            _pendingForwardedActions.clear();
            break;
          }
          try {
            await coordinator.applyControlAction(action, command);
          } on FwControlActionException catch (error) {
            stderr.writeln(
              '[fw-runtime] 忽略启动期间排队到达的无效转发指令 ($action, $command): ${error.message}',
            );
          }
        }
      }
      if (!coordinator.isShuttingDown) {
        _coordinatorReady = true;
      }
    } on Object {
      await disposeAll();
      rethrow;
    }
  }

  Future<void> disposeAll() async {
    _coordinatorReady = false;
    final coord = _coordinator;
    _coordinator = null;
    if (coord != null) {
      await coord.dispose();
    }
    final early = _earlySingleInstance;
    _earlySingleInstance = null;
    if (early != null) {
      try {
        await early.dispose();
      } on Object catch (error) {
        stderr.writeln('[fw-runtime] 清理步骤 earlySingleInstance 异常: $error');
      }
    }
    if (_instance == this) {
      _instance = null;
    }
  }
}
