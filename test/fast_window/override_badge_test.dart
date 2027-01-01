import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/launch_config.dart';
import 'package:pica_comic/fast_window/override_badge.dart';

void main() {
  final sampleBase = Platform.isWindows ? r'C:\dev-data' : '/dev-data';
  String absPath(String leaf) => '$sampleBase${Platform.pathSeparator}$leaf';

  testWidgets('FwOverrideBadge renders nothing when no overrides are active', (tester) async {
    final defaultConfig = LaunchConfig.resolve(
      exeDir: absPath('app'),
      fileConfig: const LaunchConfig.empty(),
      env: const {},
      cliArgs: const [],
    );

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: FwOverrideBadge(configOverride: defaultConfig),
        ),
      ),
    );

    expect(find.byKey(const Key('fw-override-badge')), findsNothing);
  });

  testWidgets('FwOverrideBadge displays active override label and opens/closes detail dialog', (tester) async {
    final exeDir = absPath('app');
    final isoDir = absPath('iso-ui');
    final overridden = LaunchConfig.resolve(
      exeDir: exeDir,
      fileConfig: const LaunchConfig.empty(),
      env: const {},
      cliArgs: ['--instance=ui-1', '--data-dir=$isoDir'],
    );

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: FwOverrideBadge(configOverride: overridden),
        ),
      ),
    );

    expect(find.text('隔离实例: ui-1'), findsOneWidget);
    await tester.tap(find.byKey(const Key('fw-override-badge')));
    await tester.pumpAndSettle();

    expect(find.text('当前生效的非默认启动覆写'), findsOneWidget);
    expect(find.text('ui-1'), findsOneWidget);
    expect(find.text(overridden.userDataDir), findsOneWidget);
    expect(find.text(overridden.defaultUserDataDir), findsOneWidget);

    await tester.tap(find.byKey(const Key('fw-override-dialog-close')));
    await tester.pumpAndSettle();
    expect(find.text('当前生效的非默认启动覆写'), findsNothing);
  });
}
