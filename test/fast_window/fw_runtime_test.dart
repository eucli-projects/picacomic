import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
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
  }

  @override
  Future<void> showAndFocus({required bool maximize}) async {
    minimized = false;
    visible = true;
    focused = true;
    if (maximize) maximized = true;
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
  void writeStdoutLine(String line) {
    stdoutLines.add(line);
  }
}

void main() {
  group('FwRuntimeCoordinator dual-mode policy', () {
    test('standalone mode shows window, installs tray with instance suffix, and hides on close', () async {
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
        focusHideDelay: const Duration(milliseconds: 20),
        boundsReportDelay: const Duration(milliseconds: 20),
      );
      addTearDown(rt.dispose);

      await rt.initializeWindowAndServers();

      expect(driver.skipTaskbar, isFalse);
      expect(driver.alwaysOnTop, isFalse);
      expect(driver.trayInstalled, isTrue);
      expect(driver.trayTooltip, 'Pica Comic (dev-1)');
      expect(driver.visible, isTrue);

      // Closing in standalone hides to tray without destroying.
      await rt.handleWindowCloseRequested();
      expect(driver.visible, isFalse);
      expect(driver.destroyed, isFalse);

      // Explicit quit from tray destroys window and cleans up tray & single-instance.
      await rt.requestShutdown();
      expect(driver.destroyed, isTrue);
      expect(driver.trayInstalled, isFalse);
    });

    test('host default mode skips taskbar, stays on top, hides on blur (unless dialog active), and quits on close', () async {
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
        focusHideDelay: const Duration(milliseconds: 20),
        boundsReportDelay: const Duration(milliseconds: 20),
      );
      addTearDown(rt.dispose);

      await rt.initializeWindowAndServers();

      expect(driver.skipTaskbar, isTrue);
      expect(driver.alwaysOnTop, isTrue);
      expect(driver.trayInstalled, isFalse);
      expect(driver.visible, isFalse);
      expect(
        driver.stdoutLines.any((l) => (jsonDecode(l) as Map)['type'] == 'fw-app-control-ready'),
        isTrue,
      );

      // Show via host control action.
      await rt.applyControlAction('show', null);
      expect(driver.visible, isTrue);

      // Native dialog guard suppresses blur auto-hide.
      driver.focused = false;
      await rt.runWithNativeDialogGuard(() async {
        await rt.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 40));
        expect(driver.visible, isTrue);
      });

      // Without dialog guard, blur hides window and reports bounds to stdout.
      await rt.handleWindowBlur();
      await Future<void>.delayed(const Duration(milliseconds: 40));
      expect(driver.visible, isFalse);
      expect(
        driver.stdoutLines.any((l) => (jsonDecode(l) as Map)['type'] == 'fw-app-window-bounds'),
        isTrue,
      );

      // Closing in host mode shuts down completely.
      await rt.handleWindowCloseRequested();
      expect(driver.destroyed, isTrue);
    });
  });
}
