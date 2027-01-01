import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/control_server.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/fw_runtime.dart';
import 'package:pica_comic/fast_window/launch_config.dart';
import 'package:pica_comic/fast_window/window_bounds.dart';

class _FakeWindowDriver implements FwWindowDriver {
  bool visible = false;
  bool focused = false;
  bool minimized = false;
  bool maximized = false;
  bool alwaysOnTop = false;
  bool skipTaskbar = false;
  bool destroyed = false;
  bool trayInstalled = false;
  String? trayTooltip;
  int showCalls = 0;
  bool? lastShowMaximize;
  WindowBounds bounds = const WindowBounds(x: 100, y: 100, width: 1200, height: 800);
  final List<String> stdoutLines = [];

  @override
  Future<WindowBounds?> getPhysicalBounds() async => bounds;

  @override
  Future<void> setPhysicalBounds(WindowBounds next) async {
    bounds = next;
  }

  @override
  Future<List<MonitorRect>> getMonitorRects() async => const [
        MonitorRect(x: 0, y: 0, width: 1920, height: 1080),
      ];

  @override
  Future<void> hideOffscreenNoAnim() async {
    visible = false;
    focused = false;
    if (!maximized) {
      bounds = WindowBounds(x: -10000, y: -10000, width: bounds.width, height: bounds.height);
    }
  }

  @override
  Future<void> showAndFocus({required bool maximize}) async {
    showCalls++;
    lastShowMaximize = maximize;
    minimized = false;
    visible = true;
    focused = true;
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
  Future<void> setAlwaysOnTop(bool value) async => alwaysOnTop = value;

  @override
  Future<void> setSkipTaskbar(bool value) async => skipTaskbar = value;

  @override
  Future<void> installTray({
    required String tooltip,
    required String showLabel,
    required String quitLabel,
  }) async {
    trayInstalled = true;
    trayTooltip = tooltip;
  }

  @override
  Future<void> removeTray() async {
    trayInstalled = false;
  }

  @override
  Future<void> destroyWindow() async {
    destroyed = true;
  }

  @override
  Future<void> writeStdoutLine(String line) async {
    stdoutLines.add(line);
  }
}

Future<void> _waitUntil(
  bool Function() predicate, {
  Duration timeout = const Duration(seconds: 2),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (!predicate()) {
    if (DateTime.now().isAfter(deadline)) {
      fail('Timed out waiting for condition after ${timeout.inMilliseconds}ms');
    }
    await Future<void>.delayed(const Duration(milliseconds: 10));
  }
}

void main() {
  group('FwRuntimeCoordinator dual-mode policy', () {
    test('standalone mode shows window, ignores blur hide, installs tray, and hides on close', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-rt-standalone-');
      addTearDown(() => tmp.delete(recursive: true));

      final config = LaunchConfig.resolve(
        exeDir: tmp.path,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: ['--instance=dev-1', '--data-dir=${tmp.path}'],
      );
      final driver = _FakeWindowDriver();
      final rt = FwRuntimeCoordinator(
        appId: 'picacomic',
        appName: 'Pica Comic',
        baseDesktopIdentifier: 'com.fastwindow.picacomic',
        args: const FwArgs.defaults(),
        config: config,
        driver: driver,
        focusHideDelay: const Duration(milliseconds: 30),
        boundsReportDelay: const Duration(milliseconds: 30),
      );
      addTearDown(rt.dispose);

      await rt.initializeWindowAndServers();

      expect(driver.skipTaskbar, isFalse);
      expect(driver.alwaysOnTop, isFalse);
      expect(driver.trayInstalled, isTrue);
      expect(driver.trayTooltip, 'Pica Comic (dev-1)');
      expect(driver.visible, isTrue);

      // Standalone never auto-hides on blur.
      driver.focused = false;
      await rt.handleWindowBlur();
      await Future<void>.delayed(const Duration(milliseconds: 80));
      expect(driver.visible, isTrue);

      // Closing in standalone hides to tray without destroying.
      await rt.handleWindowCloseRequested();
      expect(driver.visible, isFalse);
      expect(driver.destroyed, isFalse);

      // Tray restore brings window back.
      await rt.showFromTray();
      expect(driver.visible, isTrue);

      // Explicit quit from tray destroys window and cleans up tray & single-instance.
      await rt.requestShutdown();
      expect(driver.destroyed, isTrue);
      expect(driver.trayInstalled, isFalse);
    });

    test('host default mode emits ready before hide, supports refocus cancel, dialog guard, and control actions', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-rt-host-');
      addTearDown(() => tmp.delete(recursive: true));

      final config = LaunchConfig.resolve(
        exeDir: tmp.path,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: ['--data-dir=${tmp.path}'],
      );
      final driver = _FakeWindowDriver();
      final rt = FwRuntimeCoordinator(
        appId: 'picacomic',
        appName: 'Pica Comic',
        baseDesktopIdentifier: 'com.fastwindow.picacomic',
        args: const FwArgs(launched: true, action: 'hide', mode: 'default'),
        config: config,
        driver: driver,
        focusHideDelay: const Duration(milliseconds: 40),
        boundsReportDelay: const Duration(milliseconds: 30),
      );
      addTearDown(rt.dispose);

      await rt.initializeWindowAndServers();

      expect(driver.skipTaskbar, isTrue);
      expect(driver.alwaysOnTop, isTrue);
      expect(driver.trayInstalled, isFalse);
      expect(driver.visible, isFalse);

      // Cold-start hide emits control-ready first and MUST NOT emit premature unconfirmed bounds.
      final types = driver.stdoutLines
          .map((l) => (jsonDecode(l) as Map<String, dynamic>)['type'] as String)
          .toList();
      expect(types.first, 'fw-app-control-ready');
      expect(types, contains('fw-app-commands'));
      expect(types, isNot(contains('fw-app-window-bounds')));

      // Toggle from hidden -> visible -> hidden must restore real on-screen bounds (never stuck at -10000).
      await rt.applyControlAction('toggle', null);
      expect(driver.visible, isTrue);
      expect(driver.bounds.isValid, isTrue);
      await rt.applyControlAction('toggle', null);
      expect(driver.visible, isFalse);
      final afterFirstToggleBounds = driver.stdoutLines
          .map((l) => jsonDecode(l) as Map<String, dynamic>)
          .where((m) => m['type'] == 'fw-app-window-bounds')
          .toList();
      expect(afterFirstToggleBounds, isNotEmpty);
      expect((afterFirstToggleBounds.last['windowBounds'] as Map)['x'], 100);
      await rt.applyControlAction('show', null);
      expect(driver.visible, isTrue);
      expect(driver.bounds.isValid, isTrue);
      await expectLater(
        rt.applyControlAction('invalid-action', null),
        throwsA(isA<FwControlActionException>()),
      );

      // Refocusing within focusHideDelay cancels auto-hide.
      driver.focused = false;
      await rt.handleWindowBlur();
      driver.focused = true;
      await Future<void>.delayed(const Duration(milliseconds: 90));
      expect(driver.visible, isTrue);

      // Native dialog guard suppresses blur auto-hide.
      driver.focused = false;
      await rt.runWithNativeDialogGuard(() async {
        await rt.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 90));
        expect(driver.visible, isTrue);
      });

      // Without dialog guard, blur hides window and reports exact bounds payload to stdout.
      driver.bounds = const WindowBounds(x: 240, y: 160, width: 1120, height: 760);
      await rt.handleWindowBlur();
      await _waitUntil(() => !driver.visible);

      final boundsEvents = driver.stdoutLines
          .map((l) => jsonDecode(l) as Map<String, dynamic>)
          .where((m) => m['type'] == 'fw-app-window-bounds')
          .toList();
      expect(boundsEvents, isNotEmpty);
      expect(boundsEvents.last['windowBounds'], {
        'x': 240,
        'y': 160,
        'width': 1120,
        'height': 760,
      });

      // Closing in host mode shuts down completely.
      await rt.applyControlAction('close', null);
      expect(driver.destroyed, isTrue);
    });

    test('host window and top modes respect alwaysOnTop and disable blur auto-hide', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-rt-modes-');
      addTearDown(() => tmp.delete(recursive: true));

      final config = LaunchConfig.resolve(
        exeDir: tmp.path,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: ['--data-dir=${tmp.path}'],
      );

      final windowDriver = _FakeWindowDriver();
      final windowRt = FwRuntimeCoordinator(
        appId: 'picacomic',
        appName: 'Pica Comic',
        baseDesktopIdentifier: 'com.fastwindow.picacomic',
        args: const FwArgs(launched: true, action: 'show', mode: 'window'),
        config: config,
        driver: windowDriver,
        focusHideDelay: const Duration(milliseconds: 30),
        boundsReportDelay: const Duration(milliseconds: 30),
      );
      addTearDown(windowRt.dispose);
      await windowRt.initializeWindowAndServers();
      expect(windowDriver.skipTaskbar, isTrue);
      expect(windowDriver.alwaysOnTop, isFalse);
      windowDriver.focused = false;
      await windowRt.handleWindowBlur();
      await Future<void>.delayed(const Duration(milliseconds: 80));
      expect(windowDriver.visible, isTrue);
      await windowRt.dispose();

      final topDriver = _FakeWindowDriver();
      final topRt = FwRuntimeCoordinator(
        appId: 'picacomic',
        appName: 'Pica Comic',
        baseDesktopIdentifier: 'com.fastwindow.picacomic',
        args: const FwArgs(launched: true, action: 'show', mode: 'top'),
        config: config,
        driver: topDriver,
        focusHideDelay: const Duration(milliseconds: 30),
        boundsReportDelay: const Duration(milliseconds: 30),
      );
      addTearDown(topRt.dispose);
      await topRt.initializeWindowAndServers();
      expect(topDriver.skipTaskbar, isTrue);
      expect(topDriver.alwaysOnTop, isTrue);
      topDriver.focused = false;
      await topRt.handleWindowBlur();
      await Future<void>.delayed(const Duration(milliseconds: 80));
      expect(topDriver.visible, isTrue);
    });

    test('persists window-bounds.json, preserves maximized across hide/show/restart, ignores minimized, and applies partial host args', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-rt-bounds-');
      addTearDown(() => tmp.delete(recursive: true));

      final config = LaunchConfig.resolve(
        exeDir: tmp.path,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: ['--data-dir=${tmp.path}'],
      );

      // Partial host size-only startup merges with current driver position.
      final firstDriver = _FakeWindowDriver()
        ..bounds = const WindowBounds(x: 150, y: 90, width: 1280, height: 800);
      final firstRt = FwRuntimeCoordinator(
        appId: 'picacomic',
        appName: 'Pica Comic',
        baseDesktopIdentifier: 'com.fastwindow.picacomic',
        args: const FwArgs(launched: true, action: 'show', mode: 'window', width: 960, height: 640),
        config: config,
        driver: firstDriver,
        boundsReportDelay: const Duration(milliseconds: 30),
      );
      addTearDown(firstRt.dispose);
      await firstRt.initializeWindowAndServers();
      expect(firstDriver.bounds, const WindowBounds(x: 150, y: 90, width: 960, height: 640));

      // Debounced bounds move persists normal rect.
      firstDriver.bounds = const WindowBounds(x: 300, y: 180, width: 1040, height: 720);
      await firstRt.handleWindowBoundsChanged();
      await _waitUntil(() => File(config.windowBoundsPath).existsSync());

      // Minimized state must not pollute remembered normal bounds.
      firstDriver.minimized = true;
      firstDriver.bounds = const WindowBounds(x: -32000, y: -32000, width: 160, height: 28);
      await firstRt.handleWindowBoundsChanged();
      await Future<void>.delayed(const Duration(milliseconds: 70));
      firstDriver.minimized = false;

      // Maximizing keeps normal bounds intact and restores maximized across hide -> show.
      firstDriver.maximized = true;
      firstDriver.bounds = const WindowBounds(x: 0, y: 0, width: 1920, height: 1080);
      await firstRt.applyControlAction('hide', null);
      expect(firstDriver.visible, isFalse);

      await firstRt.applyControlAction('show', null);
      expect(firstDriver.visible, isTrue);
      expect(firstDriver.lastShowMaximize, isTrue);
      expect(firstDriver.maximized, isTrue);

      await firstRt.requestShutdown();

      // Second launch restores normal bounds + maximized flag from window-bounds.json.
      final persisted = loadPersistedBoundsSync(config.windowBoundsPath);
      expect(persisted, const PersistedWindowBounds(
        x: 300,
        y: 180,
        width: 1040,
        height: 720,
        maximized: true,
      ));

      final secondDriver = _FakeWindowDriver();
      final secondRt = FwRuntimeCoordinator(
        appId: 'picacomic',
        appName: 'Pica Comic',
        baseDesktopIdentifier: 'com.fastwindow.picacomic',
        args: const FwArgs.defaults(),
        config: config,
        driver: secondDriver,
      );
      addTearDown(secondRt.dispose);
      await secondRt.initializeWindowAndServers();
      expect(secondDriver.bounds, const WindowBounds(x: 300, y: 180, width: 1040, height: 720));
      expect(secondDriver.lastShowMaximize, isTrue);
    });

    test('cold-start args.action == close shuts down immediately without showing window', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-rt-close-');
      addTearDown(() => tmp.delete(recursive: true));

      final config = LaunchConfig.resolve(
        exeDir: tmp.path,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: ['--data-dir=${tmp.path}'],
      );
      final driver = _FakeWindowDriver();
      final rt = FwRuntimeCoordinator(
        appId: 'picacomic',
        appName: 'Pica Comic',
        baseDesktopIdentifier: 'com.fastwindow.picacomic',
        args: const FwArgs(launched: true, action: 'close', mode: 'default'),
        config: config,
        driver: driver,
      );
      addTearDown(rt.dispose);

      await rt.initializeWindowAndServers();
      expect(driver.destroyed, isTrue);
      expect(driver.visible, isFalse);
      expect(driver.showCalls, 0);
    });
  });
}
