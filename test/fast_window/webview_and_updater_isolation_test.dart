import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_inappwebview/flutter_inappwebview.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/fs_atomic.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/fw_runtime.dart';
import 'package:pica_comic/fast_window/launch_config.dart';
import 'package:pica_comic/fast_window/portable_storage.dart';
import 'package:pica_comic/network/update.dart';
import 'package:pica_comic/pages/webview.dart';

class _FakeWebViewEnvironment extends Fake implements WebViewEnvironment {
  _FakeWebViewEnvironment(this.userDataFolder);

  final String userDataFolder;
}

class _FakeCookieManager extends Fake implements CookieManager {
  _FakeCookieManager(this.boundEnvironment);

  final WebViewEnvironment? boundEnvironment;
}

void main() {
  group('Windows WebView2 & CookieManager isolation', () {
    late Directory tempDir;

    setUp(() {
      tempDir = Directory.systemTemp.createTempSync('pica_wv2_iso_');
      FwDesktopRuntime.setCurrentForTesting(null);
      IsolatedWindowsWebViewEnvironment.resetForTesting();
    });

    tearDown(() {
      IsolatedWindowsWebViewEnvironment.resetForTesting();
      FwDesktopRuntime.setCurrentForTesting(null);
      if (tempDir.existsSync()) {
        tempDir.deleteSync(recursive: true);
      }
    });

    LaunchConfig makeIsolatedConfig() => LaunchConfig.resolve(
          exeDir: tempDir.path,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: ['--data-dir', tempDir.path, '--instance', 'wv2-test'],
        );

    test(
      'resolveWindowsWebView2UserDataDir resolves strictly inside user-data/webview2 (never sibling webview2/) and fails fast when uninitialized',
      () {
        expect(
          () => resolveWindowsWebView2UserDataDir(),
          throwsA(isA<StateError>()),
        );
        expect(
          () => resolveWindowsWebView2UserDataDir(fallbackUserDataDir: '   '),
          throwsA(isA<StateError>()),
        );

        final cfg = makeIsolatedConfig();
        final runtime = FwDesktopRuntime.forTesting(
          args: const FwArgs.defaults(),
          config: cfg,
        );
        FwDesktopRuntime.setCurrentForTesting(runtime);

        final resolved = resolveWindowsWebView2UserDataDir();
        final expected = resolveWebView2UserDataDir(
          Directory(cfg.userDataDir),
        ).path;
        final forbiddenSibling = joinPath(cfg.instanceRoot, 'webview2');

        expect(resolved, expected);
        expect(resolved, startsWith(cfg.userDataDir));
        expect(resolved, isNot(forbiddenSibling));
      },
    );

    test(
      'IsolatedWindowsWebViewEnvironment binds CookieManager strictly to isolated WebViewEnvironment on Windows and never falls back to null on failure',
      () async {
        final cfg = makeIsolatedConfig();
        FwDesktopRuntime.setCurrentForTesting(
          FwDesktopRuntime.forTesting(
            args: const FwArgs.defaults(),
            config: cfg,
          ),
        );

        // 1. Failure during WebViewEnvironment.create fails fast and clears cache (no silent fallback)
        var attempts = 0;
        await expectLater(
          IsolatedWindowsWebViewEnvironment.cookieManager(
            isWindowsOverride: true,
            factory: (folder) async {
              attempts++;
              throw StateError('WebView2 runtime missing');
            },
            managerFactory: (env) => _FakeCookieManager(env),
          ),
          throwsStateError,
        );
        expect(attempts, 1);

        // 2. Subsequent attempt retries cleanly, creates user-data/webview2, and binds CookieManager to that env
        final createdFolders = <String>[];
        final manager = await IsolatedWindowsWebViewEnvironment.cookieManager(
          isWindowsOverride: true,
          factory: (folder) async {
            createdFolders.add(folder);
            return _FakeWebViewEnvironment(folder);
          },
          managerFactory: (env) => _FakeCookieManager(env),
        );
        final expectedFolder = resolveWebView2UserDataDir(
          Directory(cfg.userDataDir),
        ).path;
        expect(createdFolders, [expectedFolder]);
        expect(Directory(expectedFolder).existsSync(), isTrue);
        expect(Directory(joinPath(cfg.instanceRoot, 'webview2')).existsSync(),
            isFalse);

        final fakeManager = manager as _FakeCookieManager;
        expect(fakeManager.boundEnvironment, isA<_FakeWebViewEnvironment>());
        expect(
          (fakeManager.boundEnvironment! as _FakeWebViewEnvironment)
              .userDataFolder,
          expectedFolder,
        );

        // 3. Reuses cached isolated environment on subsequent cookieManager calls
        final secondManager =
            await IsolatedWindowsWebViewEnvironment.cookieManager(
          isWindowsOverride: true,
          factory: (folder) async {
            createdFolders.add(folder);
            return _FakeWebViewEnvironment(folder);
          },
          managerFactory: (env) => _FakeCookieManager(env),
        );
        expect(createdFolders, hasLength(1));
        expect(
          (secondManager as _FakeCookieManager).boundEnvironment,
          same(fakeManager.boundEnvironment),
        );

        // 4. Mobile / non-Windows passes null to CookieManager.instance without touching Windows env
        final mobileManager =
            await IsolatedWindowsWebViewEnvironment.cookieManager(
          isWindowsOverride: false,
          managerFactory: (env) => _FakeCookieManager(env),
        );
        expect((mobileManager as _FakeCookieManager).boundEnvironment, isNull);
      },
    );

    testWidgets(
      'AppWebview surfaces error UI and refuses to mount unisolated InAppWebView when isolated WebViewEnvironment fails',
      (tester) async {
        final cfg = makeIsolatedConfig();
        FwDesktopRuntime.setCurrentForTesting(
          FwDesktopRuntime.forTesting(
            args: const FwArgs.defaults(),
            config: cfg,
          ),
        );
        IsolatedWindowsWebViewEnvironment.isWindowsOverrideForTesting = true;
        var createCalls = 0;
        IsolatedWindowsWebViewEnvironment.environmentFactoryForTesting =
            (folder) async {
          createCalls++;
          throw StateError('isolated env failed #$createCalls');
        };

        await tester.pumpWidget(
          const MaterialApp(
            home: AppWebview(
              initialUrl: 'https://example.com',
              singlePage: true,
            ),
          ),
        );
        await tester.pumpAndSettle();

        expect(
            find.byKey(const Key('webview2-isolation-error')), findsOneWidget);
        expect(find.textContaining('isolated env failed #1'), findsOneWidget);
        expect(find.byType(InAppWebView), findsNothing);

        // Tapping Retry invokes environment creation again (proving failed Future was not stuck in cache)
        await tester.tap(find.byKey(const Key('webview2-isolation-retry')));
        await tester.pumpAndSettle();
        expect(createCalls, 2);
        expect(find.textContaining('isolated env failed #2'), findsOneWidget);
        expect(find.byType(InAppWebView), findsNothing);
      },
    );
  });

  group('Windows upstream auto-updater gating', () {
    test(
      'disables upstream auto-updater on Windows without network calls while preserving non-Windows behavior',
      () async {
        expect(isUpstreamAutoUpdateEnabled(isWindowsOverride: true), isFalse);
        expect(isUpstreamAutoUpdateEnabled(isWindowsOverride: false), isTrue);

        // Must short-circuit immediately on Windows without performing any HTTP request
        expect(await checkUpdate(isWindowsOverride: true), isFalse);

        // Semver comparison remains intact for mobile platforms
        expect(compareSemVer('4.2.12', '4.2.11'), isTrue);
        expect(compareSemVer('4.2.11', '4.2.11'), isFalse);
        expect(compareSemVer('4.2.10', '4.2.11'), isFalse);
        expect(compareSemVer('4.2.11-hotfix', '4.2.11'), isTrue);
      },
    );
  });
}
