import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/fs_atomic.dart';
import 'package:pica_comic/fast_window/launch_config.dart';

String _platformAbs(String relativeSegments) {
  if (Platform.isWindows) {
    return 'D:\\${relativeSegments.replaceAll('/', '\\')}';
  }
  return '/tmp/fw-$relativeSegments';
}

void main() {
  group('fs_atomic helpers', () {
    test('normalizeDirPath preserves Windows drive roots and POSIX root', () {
      expect(normalizeDirPath(r'C:\'), r'C:\');
      expect(normalizeDirPath('C:/'), 'C:/');
      expect(normalizeDirPath('/'), '/');
      expect(normalizeDirPath('/a/'), '/a');
      expect(normalizeDirPath(r'D:\Apps\Test\\'), r'D:\Apps\Test');
      expect(joinPath(r'C:\', 'user-data'), r'C:\user-data');
      expect(
        joinPath('/a/', 'user-data'),
        '/a${Platform.pathSeparator}user-data',
      );
    });
  });

  group('LaunchConfig', () {
    test(
        'defaults to flat portable layout anchored to exeDir with webview2 inside user-data',
        () {
      final exeDir = _platformAbs('Apps/picacomic');
      final config = LaunchConfig.resolve(
        exeDir: exeDir,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: const [],
      );
      expect(config.hasOverrides, isFalse);
      expect(config.instance, isNull);
      expect(config.dataDirOverride, isNull);
      expect(config.defaultInstanceRoot, exeDir);
      expect(config.userDataDir, '$exeDir${Platform.pathSeparator}user-data');
      expect(config.defaultUserDataDir, config.userDataDir);
      expect(
        config.webview2Dir,
        '${config.userDataDir}${Platform.pathSeparator}webview2',
      );
      expect(
        config.desktopIdentifier('com.fastwindow.picacomic'),
        'com.fastwindow.picacomic',
      );
    });

    test('applies strict precedence CLI > Env > launch.local.json', () {
      final exeDir = _platformAbs('App');
      final fileRoot = _platformAbs('file-root');
      final envRoot = _platformAbs('env-root');
      final cliRoot = _platformAbs('cli-root');

      final fileCfg = LaunchConfig.parseJson(
        '\uFEFF${jsonEncode({'instance': 'from-file', 'dataDir': fileRoot})}',
      );
      final envWins = LaunchConfig.resolve(
        exeDir: exeDir,
        fileConfig: fileCfg,
        env: {
          LaunchConfig.envInstance: 'from-env',
          LaunchConfig.envDataDir: envRoot,
        },
        cliArgs: const [],
      );
      expect(envWins.instance, 'from-env');
      expect(envWins.dataDirOverride, envRoot);
      expect(envWins.dataDirOverrideSource, LaunchOverrideSource.env);

      final cliWins = LaunchConfig.resolve(
        exeDir: exeDir,
        fileConfig: fileCfg,
        env: {
          LaunchConfig.envInstance: 'from-env',
          LaunchConfig.envDataDir: envRoot,
        },
        cliArgs: [
          '--instance',
          'from-cli',
          '--data-dir=$cliRoot${Platform.pathSeparator}',
        ],
      );
      expect(cliWins.instance, 'from-cli');
      expect(cliWins.dataDirOverride, cliRoot);
      expect(cliWins.dataDirOverrideSource, LaunchOverrideSource.cli);
      expect(cliWins.activeOverrides, hasLength(2));
      expect(
        cliWins.desktopIdentifier('com.fastwindow.picacomic'),
        'com.fastwindow.picacomic.from-cli',
      );
    });

    test(
      'loadFileFromDir handles missing file, valid BOM file, and rejects corrupt files',
      () {
        final tempDir = Directory.systemTemp.createTempSync('fw_launch_file_');
        addTearDown(() => tempDir.deleteSync(recursive: true));

        expect(
          LaunchConfig.loadFileFromDir(tempDir.path).hasOverrides,
          isFalse,
        );

        final qaDir = _platformAbs('qa-dir');
        final cfgFile = File(
          joinPath(tempDir.path, LaunchConfig.launchConfigFileName),
        );
        cfgFile.writeAsStringSync(
          '\uFEFF${jsonEncode({'instance': 'qa-1', 'dataDir': qaDir})}',
        );
        final loaded = LaunchConfig.loadFileFromDir(tempDir.path);
        expect(loaded.instance, 'qa-1');
        expect(loaded.dataDirOverride, qaDir);

        cfgFile.writeAsStringSync('[1,2,3]');
        expect(
          () => LaunchConfig.loadFileFromDir(tempDir.path),
          throwsFormatException,
        );

        cfgFile.writeAsStringSync('{"instance":123}');
        expect(
          () => LaunchConfig.loadFileFromDir(tempDir.path),
          throwsFormatException,
        );

        cfgFile.writeAsStringSync('{"dataDir":false}');
        expect(
          () => LaunchConfig.loadFileFromDir(tempDir.path),
          throwsFormatException,
        );
      },
    );

    test(
      'singleInstanceStatePath isolates under dataDirOverride and falls back cleanly on Windows and POSIX',
      () {
        final exeDir = _platformAbs('App');
        final isolatedRoot = _platformAbs('isolated-root');
        final isolated = LaunchConfig.resolve(
          exeDir: exeDir,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: ['--data-dir', isolatedRoot, '--instance', 'qa'],
        );
        expect(
          isolated.singleInstanceStatePath(
            desktopIdentifier: 'com.fastwindow.picacomic.qa',
            env: const {'LOCALAPPDATA': r'C:\Users\Test\AppData\Local'},
          ),
          '$isolatedRoot${Platform.pathSeparator}single-instance.json',
        );

        final normal = LaunchConfig.resolve(
          exeDir: exeDir,
          fileConfig: const LaunchConfig.empty(),
          env: const {},
          cliArgs: const [],
        );

        final winLocalAppDataPath = normal.singleInstanceStatePath(
          desktopIdentifier: 'com.fastwindow/bad:id',
          env: const {'LOCALAPPDATA': r'D:\LocalAppData'},
          isWindows: true,
        );
        expect(winLocalAppDataPath, contains('FastWindow'));
        expect(winLocalAppDataPath, contains('com.fastwindow_bad_id'));

        final hostPath = normal.singleInstanceStatePath(
          desktopIdentifier: 'com.fastwindow/bad:id',
          env: const {'LOCALAPPDATA': r'D:\LocalAppData'},
        );
        expect(hostPath, contains('com.fastwindow_bad_id'));
        if (Platform.isWindows) {
          expect(hostPath, contains('FastWindow'));
        } else {
          expect(hostPath, contains('fast-window-registered-apps'));
        }

        final xdgPath = normal.singleInstanceStatePath(
          desktopIdentifier: 'com.fastwindow.picacomic',
          env: const {'XDG_RUNTIME_DIR': '/run/user/1000'},
          isWindows: false,
        );
        expect(xdgPath, contains('registered-apps'));

        final tempFallbackPath = normal.singleInstanceStatePath(
          desktopIdentifier: 'com.fastwindow.picacomic',
          env: const {},
          isWindows: false,
        );
        expect(tempFallbackPath, contains('fast-window-registered-apps'));
      },
    );

    test(
      'isAbsolutePathForPlatform validates Windows drive, UNC, and POSIX paths on any host OS',
      () {
        expect(
          LaunchConfig.isAbsolutePathForPlatform(r'C:\data', isWindows: true),
          isTrue,
        );
        expect(
          LaunchConfig.isAbsolutePathForPlatform(
            r'\\server\share',
            isWindows: true,
          ),
          isTrue,
        );
        expect(
          LaunchConfig.isAbsolutePathForPlatform('/unix/path', isWindows: true),
          isFalse,
        );
        expect(
          LaunchConfig.isAbsolutePathForPlatform(
            '/unix/path',
            isWindows: false,
          ),
          isTrue,
        );
        expect(
          LaunchConfig.isAbsolutePathForPlatform(r'C:\data', isWindows: false),
          isFalse,
        );
        expect(
          LaunchConfig.isAbsolutePathForPlatform(
            'relative/dir',
            isWindows: false,
          ),
          isFalse,
        );
      },
    );

    test(
      'fails fast on unknown JSON fields, missing CLI values, bad env vars, or relative dataDir',
      () {
        final exeDir = _platformAbs('App');
        expect(
          () => LaunchConfig.parseJson('{"unknown":1}'),
          throwsFormatException,
        );
        expect(() => LaunchConfig.parseJson('{broken'), throwsFormatException);
        expect(
          () => LaunchConfig.resolve(
            exeDir: exeDir,
            fileConfig: const LaunchConfig.empty(),
            env: const {},
            cliArgs: const ['--instance'],
          ),
          throwsFormatException,
        );
        expect(
          () => LaunchConfig.resolve(
            exeDir: exeDir,
            fileConfig: const LaunchConfig.empty(),
            env: const {},
            cliArgs: const ['--data-dir'],
          ),
          throwsFormatException,
        );
        expect(
          () => LaunchConfig.resolve(
            exeDir: exeDir,
            fileConfig: const LaunchConfig.empty(),
            env: const {LaunchConfig.envInstance: '../escape'},
            cliArgs: const [],
          ),
          throwsFormatException,
        );
        expect(
          () => LaunchConfig.resolve(
            exeDir: exeDir,
            fileConfig: const LaunchConfig.empty(),
            env: const {LaunchConfig.envDataDir: 'relative/path'},
            cliArgs: const [],
          ),
          throwsFormatException,
        );
      },
    );

    test(
      'actual launch/launch.example.json has zero illegal keys and parses cleanly through LaunchConfig',
      () {
        final exampleFile = File('launch/launch.example.json');
        expect(exampleFile.existsSync(), isTrue);

        final raw = exampleFile.readAsStringSync();
        final decoded = jsonDecode(raw) as Map<String, dynamic>;
        expect(decoded.containsKey(r'$comment'), isFalse);

        final parsed = LaunchConfig.parseJson(raw, isWindows: true);
        expect(parsed.hasOverrides, isTrue);
        expect(parsed.instance, isNotEmpty);
        expect(parsed.dataDirOverride, isNotEmpty);
        expect(
          parsed.webview2Dir,
          '${parsed.userDataDir}${Platform.pathSeparator}webview2',
        );
      },
    );
  });
}
