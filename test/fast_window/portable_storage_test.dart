import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:path_provider_platform_interface/path_provider_platform_interface.dart';
import 'package:pica_comic/fast_window/portable_storage.dart';
import 'package:shared_preferences_platform_interface/types.dart';

void main() {
  group('PortablePathProviderPlatform', () {
    test('routes all paths inside user-data directory and creates them', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-portable-paths-');
      addTearDown(() => tmp.delete(recursive: true));

      final userDataDir = '${tmp.path}${Platform.pathSeparator}user-data';
      final provider = PortablePathProviderPlatform(userDataDir);

      final support = await provider.getApplicationSupportPath();
      final cache = await provider.getApplicationCachePath();
      final temp = await provider.getTemporaryPath();
      final docs = await provider.getApplicationDocumentsPath();
      final downloads = await provider.getDownloadsPath();

      expect(support, userDataDir);
      expect(cache, '$userDataDir${Platform.pathSeparator}cache');
      expect(temp, '$userDataDir${Platform.pathSeparator}temp');
      expect(docs, '$userDataDir${Platform.pathSeparator}documents');
      expect(downloads, '$userDataDir${Platform.pathSeparator}downloads');

      for (final dirPath in [support!, cache!, temp!, docs!, downloads!]) {
        expect(Directory(dirPath).existsSync(), isTrue);
      }
      expect(provider, isA<PathProviderPlatform>());
    });
  });

  group('PortableSharedPreferencesStore', () {
    test('persists typed values atomically in user-data/shared_preferences.json', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-portable-prefs-');
      addTearDown(() => tmp.delete(recursive: true));

      final userDataDir = '${tmp.path}${Platform.pathSeparator}user-data';
      final store = PortableSharedPreferencesStore(userDataDir);

      expect(await store.setValue('Bool', 'flutter.dark', true), isTrue);
      expect(await store.setValue('Int', 'flutter.count', 42), isTrue);
      expect(await store.setValue('Double', 'flutter.scale', 1.5), isTrue);
      expect(await store.setValue('String', 'flutter.name', 'pica'), isTrue);
      expect(
        await store.setValue('StringList', 'flutter.tags', ['a', 'b']),
        isTrue,
      );
      expect(await store.setValue('String', 'custom.other', 'keep'), isTrue);

      final prefsFile = File('$userDataDir${Platform.pathSeparator}shared_preferences.json');
      expect(prefsFile.existsSync(), isTrue);

      // Reload from disk in a brand-new store instance.
      final reloaded = PortableSharedPreferencesStore(userDataDir);
      final allFlutter = await reloaded.getAll();
      expect(allFlutter['flutter.dark'], isTrue);
      expect(allFlutter['flutter.count'], 42);
      expect(allFlutter['flutter.scale'], 1.5);
      expect(allFlutter['flutter.name'], 'pica');
      expect(allFlutter['flutter.tags'], isA<List<String>>());
      expect(allFlutter['flutter.tags'], ['a', 'b']);
      expect(allFlutter.containsKey('custom.other'), isFalse);

      // Filtered clear keeps non-matching keys.
      await reloaded.clearWithParameters(
        ClearParameters(
          filter: PreferencesFilter(prefix: 'flutter.', allowList: {'flutter.count'}),
        ),
      );
      final afterPartialClear = await reloaded.getAll();
      expect(afterPartialClear.containsKey('flutter.count'), isFalse);
      expect(afterPartialClear['flutter.name'], 'pica');

      await reloaded.remove('flutter.name');
      expect((await reloaded.getAll()).containsKey('flutter.name'), isFalse);
    });
  });
}
