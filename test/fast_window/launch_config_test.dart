import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/launch_config.dart';

void main() {
  final sampleBase = Platform.isWindows ? r'C:\dev-data' : '/dev-data';
  String absPath(String leaf) => '$sampleBase${Platform.pathSeparator}$leaf';

  group('LaunchConfig', () {
    test('uses flat portable exe dir and user-data/ by default even if exe dir is named package', () {
      final exeDir = absPath('app${Platform.pathSeparator}package');
      final config = LaunchConfig.resolve(
        exeDir: exeDir,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: const [],
      );

      expect(config.instance, isNull);
      expect(config.dataDirOverride, isNull);
      expect(config.activeOverrides, isEmpty);
      expect(config.instanceRoot, exeDir);
      expect(
        config.userDataDir,
        '$exeDir${Platform.pathSeparator}${LaunchConfig.userDataDirName}',
      );
      expect(
        config.cacheDir,
        '$exeDir${Platform.pathSeparator}${LaunchConfig.userDataDirName}${Platform.pathSeparator}cache',
      );
      expect(
        config.webviewDataDir,
        '$exeDir${Platform.pathSeparator}${LaunchConfig.webviewDirName}',
      );
      expect(
        config.windowBoundsPath,
        '$exeDir${Platform.pathSeparator}${LaunchConfig.windowBoundsFileName}',
      );
      expect(config.desktopIdentifier('com.fastwindow.picacomic'), 'com.fastwindow.picacomic');
    });

    test('enforces strict CLI > Env > launch.local.json > default precedence and tracks sources', () {
      final exeDir = absPath('app');
      final fileDir = absPath('from-file');
      final envDir = absPath('from-env');
      final cliDir = absPath('from-cli');

      final fileCfg = LaunchConfig.parseJson(
        '{"instance":"file-inst","dataDir":${_jsonStr(fileDir)}}',
      );

      final envWins = LaunchConfig.resolve(
        exeDir: exeDir,
        fileConfig: fileCfg,
        env: {
          LaunchConfig.envInstance: 'env-inst',
          LaunchConfig.envDataDir: envDir,
        },
        cliArgs: const [],
      );
      expect(envWins.instance, 'env-inst');
      expect(envWins.dataDirOverride, envDir);
      expect(envWins.activeOverrides.map((e) => e.source).toList(), [
        LaunchOverrideSource.env,
        LaunchOverrideSource.env,
      ]);

      final cliWins = LaunchConfig.resolve(
        exeDir: exeDir,
        fileConfig: fileCfg,
        env: {
          LaunchConfig.envInstance: 'env-inst',
          LaunchConfig.envDataDir: envDir,
        },
        cliArgs: [
          '--fw-launched',
          '--fw-action',
          'hide',
          '--instance',
          'cli-inst',
          '--data-dir=$cliDir',
        ],
      );
      expect(cliWins.instance, 'cli-inst');
      expect(cliWins.dataDirOverride, cliDir);
      expect(cliWins.instanceRoot, cliDir);
      expect(
        cliWins.userDataDir,
        '$cliDir${Platform.pathSeparator}${LaunchConfig.userDataDirName}',
      );
      expect(
        cliWins.desktopIdentifier('com.fastwindow.picacomic'),
        'com.fastwindow.picacomic.cli-inst',
      );
      expect(cliWins.activeOverrides.length, 2);
      expect(cliWins.activeOverrides[0].source, LaunchOverrideSource.cli);
      expect(cliWins.activeOverrides[1].source, LaunchOverrideSource.cli);
    });

    test('fails fast on invalid CLI, Env, or launch.local.json overrides without silent fallback', () {
      final exeDir = absPath('app');

      expect(() => LaunchConfig.parseJson('{"instance":""}'), throwsFormatException);
      expect(() => LaunchConfig.parseJson('{"instance":"../prod"}'), throwsFormatException);
      expect(() => LaunchConfig.parseJson('{"dataDir":"relative/path"}'), throwsFormatException);
      expect(() => LaunchConfig.parseJson('{"unknownField":1}'), throwsFormatException);
      expect(() => LaunchConfig.parseJson('not-json'), throwsFormatException);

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
          cliArgs: const ['--data-dir=relative/path'],
        ),
        throwsFormatException,
      );
      expect(
        () => LaunchConfig.resolve(
          exeDir: exeDir,
          fileConfig: const LaunchConfig.empty(),
          env: {LaunchConfig.envInstance: 'bad/name'},
          cliArgs: const [],
        ),
        throwsFormatException,
      );
    });

    test('keeps single-instance state inside isolated instance root when dataDir is overridden', () {
      final exeDir = absPath('app');
      final isoDir = absPath('iso-a');
      final config = LaunchConfig.resolve(
        exeDir: exeDir,
        fileConfig: const LaunchConfig.empty(),
        env: const {},
        cliArgs: ['--instance=iso-a', '--data-dir', isoDir],
      );

      expect(
        config.singleInstanceStatePath(
          desktopIdentifier: 'com.fastwindow.picacomic.iso-a',
          env: const {'LOCALAPPDATA': r'C:\Users\fake\AppData\Local'},
        ),
        '$isoDir${Platform.pathSeparator}${LaunchConfig.singleInstanceFileName}',
      );
    });
  });
}

String _jsonStr(String raw) => '"${raw.replaceAll(r'\', r'\\')}"';
