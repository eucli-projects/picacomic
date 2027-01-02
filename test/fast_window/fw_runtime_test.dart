import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/control_server.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/fw_runtime.dart';
import 'package:pica_comic/fast_window/launch_config.dart';
import 'package:pica_comic/fast_window/native_dialog_guard.dart';
import 'package:pica_comic/fast_window/portable_storage.dart';
import 'package:pica_comic/fast_window/single_instance.dart';
import 'package:pica_comic/fast_window/window_bounds.dart';

class _FakeWindowDriver implements FwWindowDriver {
  WindowBounds? bounds = const WindowBounds(
    x: 120,
    y: 100,
    width: 1120,
    height: 740,
  );
  List<MonitorRect> monitors = const [
    MonitorRect(x: 0, y: 0, width: 1920, height: 1080),
  ];
  bool visible = false;
  bool focused = false;
  bool minimized = false;
  bool maximized = false;
  bool? alwaysOnTop;
  bool? skipTaskbar;
  bool trayInstalled = false;
  bool destroyed = false;
  bool disposed = false;
  bool throwOnWriteStdout = false;
  bool throwOnRemoveTray = false;
  int removeTrayCalls = 0;
  int disposeCalls = 0;
  String? webview2UserDataFolder;
  Future<void> Function()? onGetMonitorRects;
  final List<String> stdoutLines = [];
  final List<WindowBounds> appliedBounds = [];
  final List<bool> showMaximizeCalls = [];

  @override
  Future<void> setWebView2UserDataFolder(String path) async {
    webview2UserDataFolder = path;
  }

  @override
  Future<WindowBounds?> getPhysicalBounds() async => bounds;

  @override
  Future<void> setPhysicalBounds(WindowBounds next) async {
    bounds = next;
    appliedBounds.add(next);
  }

  @override
  Future<List<MonitorRect>> getMonitorRects() async {
    final hook = onGetMonitorRects;
    if (hook != null) {
      await hook();
    }
    return monitors;
  }

  @override
  Future<void> hideOffscreenNoAnim() async {
    if (!maximized) {
      bounds = const WindowBounds(
        x: -10000,
        y: -10000,
        width: 1120,
        height: 740,
      );
    }
    visible = false;
    focused = false;
  }

  @override
  Future<void> showAndFocus({required bool maximize}) async {
    showMaximizeCalls.add(maximize);
    visible = true;
    focused = true;
    minimized = false;
    maximized = maximize;
  }

  @override
  Future<bool> isVisible() async => visible;

  @override
  Future<bool> isFocused() async => focused;

  @override
  Future<bool> isMinimized() async => minimized;

  @override
  Future<bool> isMaximized() async => maximized;

  @override
  Future<void> setAlwaysOnTop(bool value) async {
    alwaysOnTop = value;
  }

  @override
  Future<void> setSkipTaskbar(bool value) async {
    skipTaskbar = value;
  }

  @override
  Future<void> installTray({
    required String tooltip,
    required String showLabel,
    required String quitLabel,
  }) async {
    trayInstalled = true;
  }

  @override
  Future<void> removeTray() async {
    removeTrayCalls++;
    if (throwOnRemoveTray) {
      throw StateError('removeTray failed');
    }
    trayInstalled = false;
  }

  @override
  Future<void> destroyWindow() async {
    destroyed = true;
  }

  @override
  Future<void> writeStdoutLine(String line) async {
    if (throwOnWriteStdout) {
      throw const FileSystemException('stdout pipe broken');
    }
    stdoutLines.add(line);
  }

  @override
  Future<void> dispose() async {
    disposeCalls++;
    disposed = true;
  }
}

class _EarlyForwardSingleInstance extends SingleInstanceManager {
  _EarlyForwardSingleInstance({
    required super.appId,
    required super.desktopIdentifier,
    required super.stateFilePath,
    this.earlyActions = const [],
  });

  final List<(String, String?)> earlyActions;
  FwControlActionHandler? capturedOnAction;

  @override
  Future<void> startPrimary({
    required FwControlActionHandler onAction,
    List<FwCommandDescriptor> availableCommands = const [],
    FwCommandValidator? commandValidator,
  }) async {
    capturedOnAction = onAction;
    await super.startPrimary(
      onAction: onAction,
      availableCommands: availableCommands,
      commandValidator: commandValidator,
    );
    for (final (action, command) in earlyActions) {
      await onAction(action, command);
    }
  }
}

void main() {
  group('FwRuntimeCoordinator', () {
    late Directory tempDir;

    setUp(() {
      tempDir = Directory.systemTemp.createTempSync('fw_runtime_test_');
    });

    tearDown(() {
      if (tempDir.existsSync()) {
        tempDir.deleteSync(recursive: true);
      }
    });

    LaunchConfig makeConfig() => LaunchConfig.resolve(
          exeDir: tempDir.path,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: ['--data-dir', tempDir.path, '--instance', 'unit'],
        );

    test(
      'cold-start hide captures valid onscreen bounds before hiding and restores on show',
      () async {
        final driver = _FakeWindowDriver();
        final commands = <String>[];
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs(
            launched: true,
            action: 'hide',
            mode: 'default',
            command: 'open-settings',
          ),
          config: makeConfig(),
          driver: driver,
          availableCommands: const [
            FwCommandDescriptor(id: 'open-home', title: '打开主页'),
            FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
          ],
          onCommand: commands.add,
          focusHideDelay: const Duration(milliseconds: 20),
          boundsReportDelay: const Duration(milliseconds: 20),
        );
        addTearDown(coordinator.dispose);

        await coordinator.initializeWindowAndServers();

        expect(driver.skipTaskbar, isTrue);
        expect(driver.alwaysOnTop, isTrue);
        expect(driver.visible, isFalse);
        expect(commands, ['open-settings']);

        expect(driver.stdoutLines.length, greaterThanOrEqualTo(2));
        final first = jsonDecode(driver.stdoutLines[0]) as Map<String, dynamic>;
        final second =
            jsonDecode(driver.stdoutLines[1]) as Map<String, dynamic>;
        expect(first['type'], 'fw-app-control-ready');
        expect(second['type'], 'fw-app-commands');

        await coordinator.applyControlAction('show', 'open-home');
        expect(driver.visible, isTrue);
        expect(driver.bounds?.isValid, isTrue);
        expect(driver.bounds?.x, 120);
        expect(commands, ['open-settings', 'open-home']);

        await coordinator.applyControlAction('toggle', 'open-settings');
        expect(driver.visible, isTrue);
        expect(commands.last, 'open-settings');

        driver.minimized = true;
        await coordinator.applyControlAction('toggle', null);
        expect(driver.visible, isTrue);
        expect(driver.minimized, isFalse);

        await expectLater(
          coordinator.applyControlAction('show', 'no-such-cmd'),
          throwsA(isA<FwControlActionException>()),
        );
        await expectLater(
          coordinator.applyControlAction('bogus-action', null),
          throwsA(isA<FwControlActionException>()),
        );
      },
    );

    test(
      'host modes window/top/default, blur refocus cancel, and nested dialog guard unwinding',
      () async {
        final winDriver = _FakeWindowDriver();
        final winCoord = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs(launched: true, action: 'show', mode: 'window'),
          config: makeConfig(),
          driver: winDriver,
          focusHideDelay: const Duration(milliseconds: 15),
        );
        addTearDown(winCoord.dispose);
        await winCoord.initializeWindowAndServers();
        expect(winDriver.alwaysOnTop, isNull);
        expect(winCoord.autoHideOnBlur, isFalse);
        winDriver.focused = false;
        winCoord.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 35));
        expect(winDriver.visible, isTrue);

        final defDriver = _FakeWindowDriver();
        final defCoord = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs(launched: true, action: 'show', mode: 'default'),
          config: makeConfig(),
          driver: defDriver,
          focusHideDelay: const Duration(milliseconds: 25),
        );
        addTearDown(defCoord.dispose);
        await defCoord.initializeWindowAndServers();

        defDriver.focused = false;
        defCoord.handleWindowBlur();
        defDriver.focused = true;
        await Future<void>.delayed(const Duration(milliseconds: 45));
        expect(defDriver.visible, isTrue);

        await defCoord.runWithNativeDialogGuard(() async {
          expect(defCoord.hasActiveNativeDialog, isTrue);
          await expectLater(
            defCoord.runWithNativeDialogGuard<void>(
              () async => throw StateError('dialog error'),
            ),
            throwsStateError,
          );
          expect(defCoord.hasActiveNativeDialog, isTrue);
        });
        expect(defCoord.hasActiveNativeDialog, isFalse);

        expect(await runWithFwNativeDialogGuard(() async => 'ok'), 'ok');

        defDriver.focused = false;
        defCoord.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 45));
        expect(defDriver.visible, isFalse);
      },
    );

    test(
      'handles partial bounds, monitor fallback, debounce reporting, maximized hide->show, action=close, and init rollback',
      () async {
        final closeDriver = _FakeWindowDriver();
        final closeCoord = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs(launched: true, action: 'close', mode: 'default'),
          config: makeConfig(),
          driver: closeDriver,
        );
        await closeCoord.initializeWindowAndServers();
        expect(closeDriver.destroyed, isTrue);
        expect(closeDriver.stdoutLines, isEmpty);

        final driver = _FakeWindowDriver()..bounds = null;
        final coord = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs(launched: true, action: 'show', mode: 'top'),
          config: makeConfig(),
          driver: driver,
          boundsReportDelay: const Duration(milliseconds: 20),
        );
        addTearDown(coord.dispose);
        await coord.initializeWindowAndServers();
        expect(driver.alwaysOnTop, isTrue);
        expect(driver.bounds?.isValid, isTrue);

        driver.bounds = const WindowBounds(
          x: 200,
          y: 150,
          width: 900,
          height: 650,
        );
        await coord.handleWindowBoundsChanged();
        driver.bounds = const WindowBounds(
          x: 240,
          y: 160,
          width: 920,
          height: 660,
        );
        await coord.handleWindowBoundsChanged();
        await Future<void>.delayed(const Duration(milliseconds: 50));
        final boundsEvents = driver.stdoutLines
            .map((l) => jsonDecode(l) as Map<String, dynamic>)
            .where((e) => e['type'] == 'fw-app-window-bounds')
            .toList();
        expect(boundsEvents, hasLength(1));
        expect(
          (boundsEvents.first['windowBounds'] as Map<String, dynamic>)['x'],
          240,
        );

        driver.maximized = true;
        await coord.handleWindowBoundsChanged();
        final appliedBeforeShow = driver.appliedBounds.length;
        await coord.applyControlAction('hide', null);
        await coord.applyControlAction('show', null);
        expect(driver.showMaximizeCalls.last, isTrue);
        expect(driver.appliedBounds.length, appliedBeforeShow);

        await coord.handleWindowCloseRequested();
        expect(driver.destroyed, isTrue);

        final failDriver = _FakeWindowDriver()..throwOnWriteStdout = true;
        final failCoord = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs.defaults(),
          config: makeConfig(),
          driver: failDriver,
        );
        await expectLater(
          failCoord.initializeWindowAndServers(),
          throwsA(isA<FileSystemException>()),
        );
        expect(failDriver.trayInstalled, isFalse);
        expect(failDriver.disposed, isTrue);
      },
    );

    test(
      'standalone mode installs tray, hides to tray on close, and suppresses stdout bounds events',
      () async {
        final driver = _FakeWindowDriver();
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs.defaults(),
          config: makeConfig(),
          driver: driver,
          boundsReportDelay: const Duration(milliseconds: 15),
        );
        addTearDown(coordinator.dispose);

        await coordinator.initializeWindowAndServers();
        expect(driver.skipTaskbar, isFalse);
        expect(driver.alwaysOnTop, isFalse);
        expect(driver.trayInstalled, isTrue);
        expect(driver.visible, isTrue);

        driver.bounds = const WindowBounds(
          x: 300,
          y: 200,
          width: 1000,
          height: 700,
        );
        await coordinator.handleWindowBoundsChanged();
        await Future<void>.delayed(const Duration(milliseconds: 40));
        expect(
          driver.stdoutLines.where((l) => l.contains('fw-app-window-bounds')),
          isEmpty,
        );

        await coordinator.handleWindowCloseRequested();
        expect(driver.visible, isFalse);
        expect(driver.destroyed, isFalse);

        await coordinator.showFromTray();
        expect(driver.visible, isTrue);

        await coordinator.requestShutdown();
        expect(driver.destroyed, isTrue);
        expect(driver.trayInstalled, isFalse);
      },
    );

    test(
      'dispose is idempotent and fault-isolated so lock release and server shutdown always run',
      () async {
        final driver = _FakeWindowDriver()..throwOnRemoveTray = true;
        final cfg = makeConfig();
        var disposeHookCalls = 0;
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs.defaults(),
          config: cfg,
          driver: driver,
          onDisposeHook: () async {
            disposeHookCalls++;
            throw StateError('disposeHook failed');
          },
        );

        await coordinator.initializeWindowAndServers();

        final stateFile = File(
          cfg.singleInstanceStatePath(
            desktopIdentifier: coordinator.desktopIdentifier,
          ),
        );
        expect(stateFile.existsSync(), isTrue);

        final readyEvent =
            jsonDecode(driver.stdoutLines.first) as Map<String, dynamic>;
        final control = readyEvent['control'] as Map<String, dynamic>;
        final addr = Uri.parse(control['url'] as String).authority;
        final token = control['token'] as String;

        await coordinator.dispose();
        await coordinator.dispose();

        expect(disposeHookCalls, 1);
        expect(driver.removeTrayCalls, 1);
        expect(driver.disposeCalls, 1);
        expect(stateFile.existsSync(), isFalse);
        expect(
          await postControlRequestDetailed(
            addr: addr,
            token: token,
            action: 'describeCapabilities',
            expectedAppId: 'picacomic',
            expectedServerId: 'fw-control',
          ),
          ControlPostOutcome.unreachable,
        );
      },
    );

    test(
      'shutting down ignores late applyControlAction and showFromTray signals',
      () async {
        final driver = _FakeWindowDriver();
        final receivedCommands = <String>[];
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs.defaults(),
          config: makeConfig(),
          driver: driver,
          availableCommands: const [
            FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
          ],
          onCommand: receivedCommands.add,
        );
        addTearDown(coordinator.dispose);

        await coordinator.initializeWindowAndServers();
        await coordinator.handleWindowCloseRequested();
        expect(driver.visible, isFalse);

        await coordinator.requestShutdown();
        expect(driver.destroyed, isTrue);

        final showCountAfterShutdown = driver.showMaximizeCalls.length;
        await coordinator.applyControlAction('show', 'open-settings');
        await coordinator.applyControlAction('toggle', null);
        await coordinator.showFromTray();

        expect(driver.visible, isFalse);
        expect(driver.showMaximizeCalls.length, showCountAfterShutdown);
        expect(receivedCommands, isEmpty);
      },
    );

    test(
      'concurrent dispose callers both await full teardown while cleanup runs once',
      () async {
        final driver = _FakeWindowDriver();
        final hookGate = Completer<void>();
        var hookCalls = 0;
        var hookFinished = false;
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs.defaults(),
          config: makeConfig(),
          driver: driver,
          onDisposeHook: () async {
            hookCalls++;
            await hookGate.future;
            hookFinished = true;
          },
        );
        await coordinator.initializeWindowAndServers();

        var secondCallerDone = false;
        final firstDispose = coordinator.dispose();
        final secondDispose = coordinator.dispose().then((_) {
          secondCallerDone = true;
        });

        await Future<void>.delayed(const Duration(milliseconds: 20));
        expect(secondCallerDone, isFalse);
        expect(hookFinished, isFalse);

        hookGate.complete();
        await Future.wait([firstDispose, secondDispose]);

        expect(secondCallerDone, isTrue);
        expect(hookFinished, isTrue);
        expect(hookCalls, 1);
        expect(driver.disposeCalls, 1);
      },
    );

    test(
      'sets portable WebView2 user data dir inside user-data/webview2 during initialization',
      () async {
        final driver = _FakeWindowDriver();
        final cfg = makeConfig();
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: const FwArgs.defaults(),
          config: cfg,
          driver: driver,
        );
        addTearDown(coordinator.dispose);

        await coordinator.initializeWindowAndServers();

        expect(
          driver.webview2UserDataFolder,
          resolveWebView2UserDataDir(Directory(cfg.userDataDir)).path,
        );
      },
    );
  });

  group('FwDesktopRuntime lifecycle & concurrency hardening', () {
    late Directory tempDir;

    setUp(() {
      tempDir = Directory.systemTemp.createTempSync('fw_desktop_rt_test_');
      FwDesktopRuntime.setCurrentForTesting(null);
    });

    tearDown(() async {
      await FwDesktopRuntime.current?.disposeAll();
      FwDesktopRuntime.setCurrentForTesting(null);
      if (tempDir.existsSync()) {
        tempDir.deleteSync(recursive: true);
      }
    });

    test(
      'bootstrapDesktop configures WEBVIEW2_USER_DATA_FOLDER inside user-data/webview2 before returning and concurrent double-launch does NOT throw LateInitializationError',
      () async {
        final configuredWebView2Paths = <String>[];
        final shouldContinue = await FwDesktopRuntime.bootstrapDesktop(
          ['--data-dir', tempDir.path, '--instance', 'race'],
          isWindowsOverride: true,
          storageInstaller: (_) {},
          webView2Configurer: (path) async {
            configuredWebView2Paths.add(path);
          },
          singleInstanceFactory: ({
            required String appId,
            required String desktopIdentifier,
            required String stateFilePath,
          }) =>
              _EarlyForwardSingleInstance(
            appId: appId,
            desktopIdentifier: desktopIdentifier,
            stateFilePath: stateFilePath,
            earlyActions: const [('show', 'open-settings')],
          ),
        );

        expect(shouldContinue, isTrue);
        final runtime = FwDesktopRuntime.current;
        expect(runtime, isNotNull);

        final expectedWebView2Path = resolveWebView2UserDataDir(
          Directory(runtime!.config.userDataDir),
        ).path;
        expect(configuredWebView2Paths, [expectedWebView2Path]);
        expect(runtime.webviewDataDir, expectedWebView2Path);

        final driver = _FakeWindowDriver();
        final receivedCommands = <String>[];
        await runtime.attachWithDriver(
          driver: driver,
          availableCommands: const [
            FwCommandDescriptor(id: 'open-home', title: '打开主页'),
            FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
          ],
          onCommand: receivedCommands.add,
        );

        expect(receivedCommands, ['open-settings']);
        expect(driver.visible, isTrue);
      },
    );

    test(
      'mid-initialization show stays queued past hideOffscreenNoAnim and mid-initialization close leaks zero control servers',
      () async {
        _EarlyForwardSingleInstance? showSingle;
        final showDir = Directory.systemTemp.createTempSync('fw_midinit_show_');
        addTearDown(() {
          if (showDir.existsSync()) showDir.deleteSync(recursive: true);
        });
        expect(
          await FwDesktopRuntime.bootstrapDesktop(
            [
              '--fw-launched',
              '--fw-action',
              'hide',
              '--data-dir',
              showDir.path,
              '--instance',
              'mid-show',
            ],
            isWindowsOverride: true,
            storageInstaller: (_) {},
            webView2Configurer: (_) async {},
            singleInstanceFactory: ({
              required String appId,
              required String desktopIdentifier,
              required String stateFilePath,
            }) {
              showSingle = _EarlyForwardSingleInstance(
                appId: appId,
                desktopIdentifier: desktopIdentifier,
                stateFilePath: stateFilePath,
              );
              return showSingle!;
            },
          ),
          isTrue,
        );
        final showRuntime = FwDesktopRuntime.current!;
        final showDriver = _FakeWindowDriver()
          ..onGetMonitorRects = () async {
            await showSingle!.capturedOnAction!('show', 'open-settings');
          };
        final showCommands = <String>[];
        await showRuntime.attachWithDriver(
          driver: showDriver,
          availableCommands: const [
            FwCommandDescriptor(id: 'open-home', title: '打开主页'),
            FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
          ],
          onCommand: showCommands.add,
        );
        expect(showDriver.visible, isTrue);
        expect(showCommands, ['open-settings']);
        await showRuntime.disposeAll();

        _EarlyForwardSingleInstance? closeSingle;
        final closeDir = Directory.systemTemp.createTempSync(
          'fw_midinit_close_',
        );
        addTearDown(() {
          if (closeDir.existsSync()) closeDir.deleteSync(recursive: true);
        });
        expect(
          await FwDesktopRuntime.bootstrapDesktop(
            [
              '--fw-launched',
              '--fw-action',
              'hide',
              '--data-dir',
              closeDir.path,
              '--instance',
              'mid-close',
            ],
            isWindowsOverride: true,
            storageInstaller: (_) {},
            webView2Configurer: (_) async {},
            singleInstanceFactory: ({
              required String appId,
              required String desktopIdentifier,
              required String stateFilePath,
            }) {
              closeSingle = _EarlyForwardSingleInstance(
                appId: appId,
                desktopIdentifier: desktopIdentifier,
                stateFilePath: stateFilePath,
              );
              return closeSingle!;
            },
          ),
          isTrue,
        );
        final closeRuntime = FwDesktopRuntime.current!;
        final closeDriver = _FakeWindowDriver()
          ..onGetMonitorRects = () async {
            await closeSingle!.capturedOnAction!('close', null);
          };
        await closeRuntime.attachWithDriver(driver: closeDriver);

        expect(closeDriver.destroyed, isTrue);
        expect(closeRuntime.coordinator!.isShuttingDown, isTrue);
        final stateFile = File(
          closeRuntime.config.singleInstanceStatePath(
            desktopIdentifier: closeRuntime.coordinator!.desktopIdentifier,
          ),
        );
        expect(stateFile.existsSync(), isFalse);

        final readyEvent =
            jsonDecode(closeDriver.stdoutLines.first) as Map<String, dynamic>;
        final control = readyEvent['control'] as Map<String, dynamic>;
        final addr = Uri.parse(control['url'] as String).authority;
        final token = control['token'] as String;
        expect(
          await postControlRequestDetailed(
            addr: addr,
            token: token,
            action: 'describeCapabilities',
            expectedAppId: 'picacomic',
            expectedServerId: 'fw-control',
          ),
          ControlPostOutcome.unreachable,
        );
      },
    );

    test(
      'invalid queued command during startup is logged and ignored without crashing attachWithDriver or dropping valid actions',
      () async {
        final shouldContinue = await FwDesktopRuntime.bootstrapDesktop(
          ['--data-dir', tempDir.path, '--instance', 'bad-queued'],
          isWindowsOverride: true,
          storageInstaller: (_) {},
          webView2Configurer: (_) async {},
          singleInstanceFactory: ({
            required String appId,
            required String desktopIdentifier,
            required String stateFilePath,
          }) =>
              _EarlyForwardSingleInstance(
            appId: appId,
            desktopIdentifier: desktopIdentifier,
            stateFilePath: stateFilePath,
            earlyActions: const [
              ('show', 'non-existent-cmd'),
              ('show', 'open-settings'),
            ],
          ),
        );
        expect(shouldContinue, isTrue);

        final runtime = FwDesktopRuntime.current!;
        final driver = _FakeWindowDriver();
        final received = <String>[];
        await runtime.attachWithDriver(
          driver: driver,
          availableCommands: const [
            FwCommandDescriptor(id: 'open-home', title: '打开主页'),
            FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
          ],
          onCommand: received.add,
        );

        expect(FwDesktopRuntime.current, same(runtime));
        expect(runtime.coordinator, isNotNull);
        expect(runtime.coordinator!.isShuttingDown, isFalse);
        expect(driver.disposed, isFalse);
        expect(driver.visible, isTrue);
        expect(received, ['open-settings']);
      },
    );

    test(
      'cold-start --fw-command executes callback EXACTLY ONCE across dispatchInitialCommand + attachWithDriver',
      () async {
        const commands = [
          FwCommandDescriptor(id: 'open-home', title: '打开主页'),
          FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
        ];
        final cfg = LaunchConfig.resolve(
          exeDir: tempDir.path,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: ['--data-dir', tempDir.path, '--instance', 'cold-once'],
        );

        final preDispatchCount = <String>[];
        final runtimeWithPreDispatch = FwDesktopRuntime.forTesting(
          args: const FwArgs(
            launched: true,
            action: 'hide',
            mode: 'default',
            command: 'open-settings',
          ),
          config: cfg,
        );
        addTearDown(runtimeWithPreDispatch.disposeAll);

        expect(
          await runtimeWithPreDispatch.dispatchInitialCommand(
            preDispatchCount.add,
            availableCommands: commands,
          ),
          isTrue,
        );
        expect(
          await runtimeWithPreDispatch.dispatchInitialCommand(
            preDispatchCount.add,
            availableCommands: commands,
          ),
          isFalse,
        );

        await runtimeWithPreDispatch.attachWithDriver(
          driver: _FakeWindowDriver(),
          availableCommands: commands,
          onCommand: preDispatchCount.add,
        );
        expect(preDispatchCount, ['open-settings']);
        expect(preDispatchCount, hasLength(1));

        final directCount = <String>[];
        final directDir = Directory.systemTemp.createTempSync(
          'fw_cold_direct_',
        );
        addTearDown(() {
          if (directDir.existsSync()) directDir.deleteSync(recursive: true);
        });
        final directCfg = LaunchConfig.resolve(
          exeDir: directDir.path,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: ['--data-dir', directDir.path, '--instance', 'cold-direct'],
        );
        final runtimeDirect = FwDesktopRuntime.forTesting(
          args: const FwArgs(
            launched: true,
            action: 'hide',
            mode: 'default',
            command: 'open-home',
          ),
          config: directCfg,
        );
        addTearDown(runtimeDirect.disposeAll);

        await runtimeDirect.attachWithDriver(
          driver: _FakeWindowDriver(),
          availableCommands: commands,
          onCommand: directCount.add,
        );
        expect(directCount, ['open-home']);
        expect(directCount, hasLength(1));

        final unknownCount = <String>[];
        final unknownRuntime = FwDesktopRuntime.forTesting(
          args: const FwArgs(
            launched: true,
            action: 'hide',
            mode: 'default',
            command: 'non-existent-cmd',
          ),
          config: directCfg,
        );
        expect(
          await unknownRuntime.dispatchInitialCommand(
            unknownCount.add,
            availableCommands: commands,
          ),
          isFalse,
        );
        expect(unknownCount, isEmpty);
      },
    );

    test(
      'first launch clamps oversized initial Win32 bounds to monitor width so restart has zero drift',
      () async {
        final cfg = LaunchConfig.resolve(
          exeDir: tempDir.path,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: ['--data-dir', tempDir.path, '--instance', 'small-monitor'],
        );
        final driver = _FakeWindowDriver()
          ..monitors = const [MonitorRect(x: 0, y: 0, width: 1024, height: 768)]
          ..bounds = const WindowBounds(x: 10, y: 10, width: 1280, height: 740);
        final runtime = FwDesktopRuntime.forTesting(
          args: const FwArgs(launched: true, action: 'hide', mode: 'default'),
          config: cfg,
        );
        addTearDown(runtime.disposeAll);

        await runtime.attachWithDriver(
          driver: driver,
          availableCommands: const [],
        );
        await runtime.coordinator!.applyControlAction('show', null);
        await runtime.coordinator!.applyControlAction('hide', null);

        final saved = loadPersistedBoundsSync(cfg.windowBoundsPath);
        expect(saved, isNotNull);
        expect(saved!.width, 1024);
        expect(saved.height, 740);
      },
    );
  });
}
