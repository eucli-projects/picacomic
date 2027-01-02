import 'dart:async';
import 'dart:io';

import 'package:file_selector_platform_interface/file_selector_platform_interface.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/fw_runtime.dart';
import 'package:pica_comic/fast_window/launch_config.dart';
import 'package:pica_comic/fast_window/native_dialog_guard.dart';
import 'package:pica_comic/fast_window/window_bounds.dart';

class _BlurTestDriver implements FwWindowDriver {
  WindowBounds? bounds = const WindowBounds(
    x: 120,
    y: 100,
    width: 1120,
    height: 740,
  );
  bool visible = true;
  bool focused = true;
  bool minimized = false;
  bool maximized = false;

  @override
  Future<void> setWebView2UserDataFolder(String path) async {}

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
  Future<void> setAlwaysOnTop(bool value) async {}

  @override
  Future<void> setSkipTaskbar(bool value) async {}

  @override
  Future<void> installTray({
    required String tooltip,
    required String showLabel,
    required String quitLabel,
  }) async {}

  @override
  Future<void> removeTray() async {}

  @override
  Future<void> destroyWindow() async {}

  @override
  Future<void> writeStdoutLine(String line) async {}

  @override
  Future<void> dispose() async {}
}

class _FakeFilePickerAdapter with FwNativeDialogGuardMixin {
  Future<String> pickFile(Future<String> Function() nativeCall) =>
      guardNativeDialog(nativeCall);
}

class _StubFileSelector extends FileSelectorPlatform {
  bool shouldThrow = false;

  @override
  Future<XFile?> openFile({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    if (shouldThrow) throw StateError('dialog failed');
    return XFile('sample.txt');
  }

  @override
  Future<List<XFile>> openFiles({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    return [XFile('a.txt'), XFile('b.txt')];
  }

  @override
  // ignore: deprecated_member_use
  Future<String?> getSavePath({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? suggestedName,
    String? confirmButtonText,
  }) async {
    return '/tmp/save.txt';
  }

  @override
  Future<FileSaveLocation?> getSaveLocation({
    List<XTypeGroup>? acceptedTypeGroups,
    SaveDialogOptions options = const SaveDialogOptions(),
  }) async {
    return const FileSaveLocation('/tmp/save-loc.txt');
  }

  @override
  Future<String?> getDirectoryPath({
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    return '/tmp/picked';
  }

  @override
  Future<List<String>> getDirectoryPaths({
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    return ['/tmp/d1', '/tmp/d2'];
  }
}

void main() {
  group('runWithFwNativeDialogGuard & FwNativeDialogGuard', () {
    late Directory tempDir;

    setUp(() {
      tempDir = Directory.systemTemp.createTempSync('fw_dialog_guard_test_');
    });

    tearDown(() {
      FwDesktopRuntime.setCurrentForTesting(null);
      if (tempDir.existsSync()) {
        tempDir.deleteSync(recursive: true);
      }
    });

    LaunchConfig makeConfig() => LaunchConfig.resolve(
          exeDir: tempDir.path,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: ['--data-dir', tempDir.path, '--instance', 'guard'],
        );

    test(
      'suppresses blur-hide during active dialog and restores on normal return and thrown error',
      () async {
        final driver = _BlurTestDriver();
        final cfg = makeConfig();
        const args = FwArgs(launched: true, action: 'show', mode: 'default');
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: args,
          config: cfg,
          driver: driver,
          focusHideDelay: const Duration(milliseconds: 20),
        );
        addTearDown(coordinator.dispose);

        await coordinator.initializeWindowAndServers();
        expect(driver.visible, isTrue);

        FwDesktopRuntime.setCurrentForTesting(
          FwDesktopRuntime.forTesting(
            args: args,
            config: cfg,
            coordinator: coordinator,
          ),
        );

        final dialogDone = Completer<String>();
        final guardedResult = runWithFwNativeDialogGuard(
          () => dialogDone.future,
        );
        expect(coordinator.hasActiveNativeDialog, isTrue);

        driver.focused = false;
        coordinator.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 50));
        expect(driver.visible, isTrue);

        dialogDone.complete('selected-file.txt');
        expect(await guardedResult, 'selected-file.txt');
        expect(coordinator.hasActiveNativeDialog, isFalse);

        driver.focused = false;
        coordinator.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 50));
        expect(driver.visible, isFalse);

        await coordinator.applyControlAction('show', null);
        expect(driver.visible, isTrue);

        final throwingDialog = Completer<void>();
        final failingFuture = runWithFwNativeDialogGuard<void>(
          () => throwingDialog.future,
        );
        expect(coordinator.hasActiveNativeDialog, isTrue);

        driver.focused = false;
        coordinator.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 50));
        expect(driver.visible, isTrue);

        throwingDialog.completeError(StateError('native dialog cancelled'));
        await expectLater(failingFuture, throwsStateError);
        expect(coordinator.hasActiveNativeDialog, isFalse);

        driver.focused = false;
        coordinator.handleWindowBlur();
        await Future<void>.delayed(const Duration(milliseconds: 50));
        expect(driver.visible, isFalse);
      },
    );

    test(
      'FwNativeDialogGuardMixin delegates through active coordinator and passes through when detached',
      () async {
        final adapter = _FakeFilePickerAdapter();

        expect(
          await adapter.pickFile(() async => 'mobile-path'),
          'mobile-path',
        );

        final driver = _BlurTestDriver();
        final cfg = makeConfig();
        const args = FwArgs(launched: true, action: 'show', mode: 'default');
        final coordinator = FwRuntimeCoordinator(
          appId: 'picacomic',
          appName: 'Pica Comic',
          baseDesktopIdentifier: 'com.fastwindow.picacomic',
          args: args,
          config: cfg,
          driver: driver,
          focusHideDelay: const Duration(milliseconds: 20),
        );
        addTearDown(coordinator.dispose);
        await coordinator.initializeWindowAndServers();

        FwDesktopRuntime.setCurrentForTesting(
          FwDesktopRuntime.forTesting(
            args: args,
            config: cfg,
            coordinator: coordinator,
          ),
        );

        final picked = await adapter.pickFile(() async {
          expect(coordinator.hasActiveNativeDialog, isTrue);
          return 'desktop-path';
        });
        expect(picked, 'desktop-path');
        expect(coordinator.hasActiveNativeDialog, isFalse);
      },
    );

    test(
      'GuardedFileSelectorPlatform wraps all 6 methods, handles exceptions and concurrency, and installs idempotently',
      () async {
        var guardDepth = 0;
        var maxObservedDepth = 0;
        var guardCalls = 0;
        final inner = _StubFileSelector();

        Future<T> guard<T>(Future<T> Function() action) async {
          guardCalls++;
          guardDepth++;
          if (guardDepth > maxObservedDepth) maxObservedDepth = guardDepth;
          try {
            return await action();
          } finally {
            guardDepth--;
          }
        }

        final wrapped = GuardedFileSelectorPlatform(inner: inner, guard: guard);
        expect((await wrapped.openFile())?.path, 'sample.txt');
        expect((await wrapped.openFiles()).length, 2);
        // ignore: deprecated_member_use
        expect(await wrapped.getSavePath(), '/tmp/save.txt');
        expect((await wrapped.getSaveLocation())?.path, '/tmp/save-loc.txt');
        expect(await wrapped.getDirectoryPath(), '/tmp/picked');
        expect(await wrapped.getDirectoryPaths(), ['/tmp/d1', '/tmp/d2']);
        expect(guardCalls, 6);
        expect(guardDepth, 0);

        await Future.wait<Object?>([
          wrapped.openFile(),
          wrapped.getDirectoryPath(),
        ]);
        expect(maxObservedDepth, 2);
        expect(guardDepth, 0);

        inner.shouldThrow = true;
        await expectLater(wrapped.openFile(), throwsStateError);
        expect(guardDepth, 0);

        final prev = FileSelectorPlatform.instance;
        addTearDown(() => FileSelectorPlatform.instance = prev);
        FileSelectorPlatform.instance = inner;
        installNativeDialogGuard(guard);
        final firstInstalled = FileSelectorPlatform.instance;
        installNativeDialogGuard(guard);
        expect(
            identical(FileSelectorPlatform.instance, firstInstalled), isTrue);
      },
    );
  });
}
