import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/window_bounds.dart';

void main() {
  group('WindowBounds', () {
    test('rejects offscreen hidden positions and undersized dimensions', () {
      expect(
        const WindowBounds(x: -10000, y: -10000, width: 1200, height: 800).isValid,
        isFalse,
      );
      expect(
        const WindowBounds(x: 100, y: 100, width: 200, height: 800).isValid,
        isFalse,
      );
      expect(
        const WindowBounds(x: 100, y: 100, width: 1200, height: 800).isValid,
        isTrue,
      );
    });

    test('resolves startup bounds: explicit host args win, otherwise sanitizes persisted bounds', () {
      const monitors = [
        MonitorRect(x: 0, y: 0, width: 1920, height: 1080),
      ];

      final hostPlan = resolveStartupBounds(
        args: const FwArgs(
          launched: true,
          action: 'show',
          mode: 'default',
          x: 200,
          y: 120,
          width: 1000,
          height: 700,
        ),
        persisted: const PersistedWindowBounds(
          x: 50,
          y: 50,
          width: 900,
          height: 600,
          maximized: true,
        ),
        monitors: monitors,
      );
      expect(hostPlan.x, 200);
      expect(hostPlan.y, 120);
      expect(hostPlan.width, 1000);
      expect(hostPlan.height, 700);
      expect(hostPlan.maximize, isFalse);

      // Off-monitor persisted bounds are recentered onto primary monitor.
      final recentered = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: 4000,
          y: 3000,
          width: 1000,
          height: 600,
          maximized: false,
        ),
        monitors: monitors,
      );
      expect(recentered.x, 460);
      expect(recentered.y, 240);
      expect(recentered.width, 1000);
      expect(recentered.height, 600);
      expect(recentered.maximize, isFalse);

      // Valid persisted bounds keep maximize flag and clamp top edge inside monitor.
      final clamped = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: 100,
          y: -40,
          width: 1000,
          height: 700,
          maximized: true,
        ),
        monitors: monitors,
      );
      expect(clamped.x, 100);
      expect(clamped.y, 0);
      expect(clamped.maximize, isTrue);
    });

    test('saves and loads persisted bounds atomically and ignores corrupt files', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-bounds-');
      addTearDown(() => tmp.delete(recursive: true));

      final path = '${tmp.path}${Platform.pathSeparator}window-bounds.json';
      const sample = PersistedWindowBounds(
        x: 120,
        y: 80,
        width: 1280,
        height: 820,
        maximized: false,
      );

      savePersistedBoundsSync(path, sample);
      expect(loadPersistedBoundsSync(path), sample);

      File(path).writeAsStringSync('{not-valid-json');
      expect(loadPersistedBoundsSync(path), isNull);
    });
  });
}
