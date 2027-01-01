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
        const WindowBounds(x: -9000, y: 100, width: 1200, height: 800).isValid,
        isFalse,
      );
      expect(
        const WindowBounds(x: 100, y: 100, width: 200, height: 800).isValid,
        isFalse,
      );
      expect(
        const WindowBounds(x: 100, y: 100, width: 1200, height: 219).isValid,
        isFalse,
      );
      expect(
        const WindowBounds(x: 100, y: 100, width: 1200, height: 800).isValid,
        isTrue,
      );
    });

    test('PersistedWindowBounds.tryFromJson rejects invalid shapes and out-of-bounds values', () {
      expect(PersistedWindowBounds.tryFromJson('not-a-map'), isNull);
      expect(PersistedWindowBounds.tryFromJson({'x': 10, 'y': 20}), isNull);
      expect(
        PersistedWindowBounds.tryFromJson({
          'x': -10000,
          'y': 100,
          'width': 1000,
          'height': 700,
          'maximized': false,
        }),
        isNull,
      );
      expect(
        PersistedWindowBounds.tryFromJson({
          'x': 10,
          'y': 20,
          'width': 100,
          'height': 700,
          'maximized': false,
        }),
        isNull,
      );
      final parsed = PersistedWindowBounds.tryFromJson({
        'x': 10,
        'y': 20,
        'width': 1000,
        'height': 700,
      });
      expect(parsed, isNotNull);
      expect(parsed!.maximized, isFalse);
    });

    test('resolves startup bounds: explicit host args win, partial args merge cleanly', () {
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

      // Partial host args (size only) merge with persisted position and clear maximize.
      final partialSizePlan = resolveStartupBounds(
        args: const FwArgs(
          launched: true,
          action: 'show',
          mode: 'default',
          width: 1100,
          height: 750,
        ),
        persisted: const PersistedWindowBounds(
          x: 60,
          y: 80,
          width: 900,
          height: 600,
          maximized: true,
        ),
        monitors: monitors,
      );
      expect(partialSizePlan.x, 60);
      expect(partialSizePlan.y, 80);
      expect(partialSizePlan.width, 1100);
      expect(partialSizePlan.height, 750);
      expect(partialSizePlan.maximize, isFalse);

      // Partial host args without persisted bounds expose partial size for runtime merge.
      final partialOnly = resolveStartupBounds(
        args: const FwArgs(
          launched: true,
          action: 'show',
          mode: 'default',
          width: 1100,
          height: 750,
        ),
        persisted: null,
        monitors: monitors,
      );
      expect(partialOnly.completeBounds, isNull);
      expect(partialOnly.width, 1100);
      expect(partialOnly.height, 750);
    });

    test('multi-monitor selection, negative-coord left monitor, and unplugged fallback', () {
      const dualMonitors = [
        MonitorRect(x: 0, y: 0, width: 1920, height: 1080),
        MonitorRect(x: -1920, y: 0, width: 1920, height: 1080),
      ];

      // Window mostly on negative-coordinate left monitor stays on left monitor.
      final onLeft = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: -1500,
          y: 120,
          width: 1000,
          height: 700,
          maximized: false,
        ),
        monitors: dualMonitors,
      );
      expect(onLeft.x, -1500);
      expect(onLeft.y, 120);
      expect(onLeft.width, 1000);
      expect(onLeft.height, 700);

      // Straddling two monitors picks the monitor with larger overlap area.
      final straddling = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: -200,
          y: -30,
          width: 1000,
          height: 700,
          maximized: false,
        ),
        monitors: dualMonitors,
      );
      // 800px overlap on primary (x:0) vs 200px on left -> primary selected, y clamped to 0.
      expect(straddling.x, -200);
      expect(straddling.y, 0);

      // After left monitor is unplugged, window recenters onto primary monitor.
      final unplugged = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: -1500,
          y: 120,
          width: 1000,
          height: 700,
          maximized: false,
        ),
        monitors: const [MonitorRect(x: 0, y: 0, width: 1920, height: 1080)],
      );
      expect(unplugged.x, 460);
      expect(unplugged.y, 190);

      // Empty monitor list keeps persisted bounds unchanged (clamping only minimum size).
      final noMonitors = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: 200,
          y: 100,
          width: 1000,
          height: 700,
          maximized: true,
        ),
        monitors: const [],
      );
      expect(noMonitors.x, 200);
      expect(noMonitors.y, 100);
      expect(noMonitors.maximize, isTrue);
    });

    test('clamps x when oversized overhanging window shrinks to smaller monitor', () {
      const smallMonitor = [MonitorRect(x: 0, y: 0, width: 1366, height: 768)];

      // Regression: x=-2000, width=2500 overlaps [0, 500] on smallMonitor; after shrinking
      // width to 1366, x MUST be clamped so at least kMinVisibleOverlapWidth stays visible.
      final shrunk = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: -2000,
          y: 100,
          width: 2500,
          height: 700,
          maximized: false,
        ),
        monitors: smallMonitor,
      );
      expect(shrunk.width, 1366);
      expect(shrunk.height, 700);
      expect(shrunk.x! + shrunk.width!, greaterThanOrEqualTo(kMinVisibleOverlapWidth));
      expect(shrunk.x!, lessThanOrEqualTo(1366 - kMinVisibleOverlapWidth));

      // Overlap below kMinVisibleOverlapWidth (79px) falls back to recentering on primary.
      final barelyOff = resolveStartupBounds(
        args: const FwArgs.defaults(),
        persisted: const PersistedWindowBounds(
          x: 1366 - 79,
          y: 100,
          width: 800,
          height: 600,
          maximized: false,
        ),
        monitors: smallMonitor,
      );
      expect(barelyOff.x, (1366 - 800) ~/ 2);
      expect(barelyOff.y, (768 - 600) ~/ 2);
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
