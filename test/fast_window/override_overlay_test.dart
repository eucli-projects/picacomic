import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/fw_runtime.dart';
import 'package:pica_comic/fast_window/launch_config.dart';
import 'package:pica_comic/fast_window/override_overlay.dart';

String _platformAbs(String relativeSegments) {
  if (Platform.isWindows) {
    return 'D:\\${relativeSegments.replaceAll('/', '\\')}';
  }
  return '/tmp/fw-$relativeSegments';
}

LaunchConfig _makeOverrideConfig({String? instance, String? dataDir}) {
  final cliArgs = <String>[
    if (instance != null) ...['--instance', instance],
    if (dataDir != null) ...['--data-dir', dataDir],
  ];
  return LaunchConfig.resolve(
    exeDir: _platformAbs('Prod/PicaComic'),
    fileConfig: const LaunchConfig.empty(),
    env: const {},
    cliArgs: cliArgs,
  );
}

void main() {
  group(
      'FwOverrideOverlay inside MaterialApp.builder (above Navigator/Overlay)',
      () {
    testWidgets('returns child untouched when no overrides are active', (
      tester,
    ) async {
      final defaultConfig = _makeOverrideConfig();
      await tester.pumpWidget(
        MaterialApp(
          builder: (context, child) => FwOverrideOverlay(
            configOverride: defaultConfig,
            child: child ?? const SizedBox.shrink(),
          ),
          home: const Scaffold(body: Text('home-content')),
        ),
      );

      expect(find.text('home-content'), findsOneWidget);
      expect(find.byKey(const Key('fw-override-badge')), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets(
      'opens popover above Navigator/Overlay with zero exceptions and supports scrim, Escape, close button, and open-state disposal',
      (tester) async {
        final overrideConfig = _makeOverrideConfig(
          instance: 'qa-overlay',
          dataDir: _platformAbs('Scratch/qa-overlay'),
        );

        await tester.pumpWidget(
          MaterialApp(
            theme: ThemeData.light(useMaterial3: true),
            darkTheme: ThemeData.dark(useMaterial3: true),
            themeMode: ThemeMode.dark,
            builder: (context, child) => FwOverrideOverlay(
              configOverride: overrideConfig,
              child: child ?? const SizedBox.shrink(),
            ),
            home: const Scaffold(
              body: Column(
                children: [
                  Text('app-home'),
                  TextField(key: Key('background-input')),
                ],
              ),
            ),
          ),
        );

        await tester.tap(find.byKey(const Key('background-input')));
        await tester.pumpAndSettle();

        expect(find.byKey(const Key('fw-override-badge')), findsOneWidget);
        expect(find.text('隔离实例: qa-overlay'), findsOneWidget);

        // 1. Tap badge -> opens detail popover above Navigator/Overlay with zero exceptions
        await tester.tap(find.byKey(const Key('fw-override-badge')));
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
        expect(find.byKey(const Key('fw-override-dialog')), findsOneWidget);
        expect(find.text('当前生效的非默认启动覆写'), findsOneWidget);
        expect(find.text('qa-overlay'), findsOneWidget);
        expect(find.text(overrideConfig.userDataDir), findsOneWidget);
        expect(find.text(overrideConfig.defaultUserDataDir), findsOneWidget);

        // Tapping inside dialog card MUST NOT dismiss it
        await tester.tap(find.text('当前生效的非默认启动覆写'));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('fw-override-dialog')), findsOneWidget);

        // 2. Clicking scrim dismisses popover cleanly
        await tester.tapAt(const Offset(8, 8));
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
        expect(find.byKey(const Key('fw-override-dialog')), findsNothing);

        // 3. Re-focus background TextField, reopen overlay, and press Escape -> dismisses cleanly
        await tester.tap(find.byKey(const Key('background-input')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const Key('fw-override-badge')));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('fw-override-dialog')), findsOneWidget);
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
        expect(find.byKey(const Key('fw-override-dialog')), findsNothing);

        // 4. Reopen and tap close button -> dismisses popover cleanly
        await tester.tap(find.byKey(const Key('fw-override-badge')));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('fw-override-dialog')), findsOneWidget);
        await tester.tap(find.byKey(const Key('fw-override-dialog-close')));
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
        expect(find.byKey(const Key('fw-override-dialog')), findsNothing);

        // 5. Reopen and dispose entire widget tree WHILE popover is STILL OPEN ->
        //    ZERO OverlayEntry removal/dispose assertion errors!
        await tester.tap(find.byKey(const Key('fw-override-badge')));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('fw-override-dialog')), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
      },
    );

    testWidgets(
      'reads FwDesktopRuntime.current config when configOverride is omitted and formats dataDir-only label',
      (tester) async {
        final dataDirOnly = _makeOverrideConfig(
          dataDir: _platformAbs('Scratch/custom'),
        );
        final runtime = FwDesktopRuntime.forTesting(
          args: const FwArgs.defaults(),
          config: dataDirOnly,
        );
        FwDesktopRuntime.setCurrentForTesting(runtime);
        addTearDown(() => FwDesktopRuntime.setCurrentForTesting(null));

        await tester.pumpWidget(
          MaterialApp(
            builder: (context, child) =>
                FwOverrideOverlay(child: child ?? const SizedBox.shrink()),
            home: const Scaffold(body: Text('home')),
          ),
        );

        expect(find.byKey(const Key('fw-override-badge')), findsOneWidget);
        expect(find.text('自定义数据目录'), findsOneWidget);
        expect(tester.takeException(), isNull);
      },
    );
  });
}
