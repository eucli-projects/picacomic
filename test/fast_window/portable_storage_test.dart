import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:path_provider_platform_interface/path_provider_platform_interface.dart';
import 'package:pica_comic/fast_window/portable_storage.dart';
import 'package:shared_preferences_platform_interface/shared_preferences_platform_interface.dart';
import 'package:shared_preferences_platform_interface/types.dart';

void main() {
  group('PortablePathProviderPlatform', () {
    test('routes all paths including library inside user-data directory and creates them', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-portable-paths-');
      addTearDown(() => tmp.delete(recursive: true));

      final userDataDir = '${tmp.path}${Platform.pathSeparator}user-data';
      final provider = PortablePathProviderPlatform(userDataDir);

      final support = await provider.getApplicationSupportPath();
      final cache = await provider.getApplicationCachePath();
      final temp = await provider.getTemporaryPath();
      final docs = await provider.getApplicationDocumentsPath();
      final downloads = await provider.getDownloadsPath();
      final library = await provider.getLibraryPath();

      expect(support, userDataDir);
      expect(cache, '$userDataDir${Platform.pathSeparator}cache');
      expect(temp, '$userDataDir${Platform.pathSeparator}temp');
      expect(docs, '$userDataDir${Platform.pathSeparator}documents');
      expect(downloads, '$userDataDir${Platform.pathSeparator}downloads');
      expect(library, '$userDataDir${Platform.pathSeparator}library');

      for (final dirPath in [support!, cache!, temp!, docs!, downloads!, library!]) {
        expect(Directory(dirPath).existsSync(), isTrue);
      }
      expect(provider, isA<PathProviderPlatform>());
    });

    test('installPortableStorage binds both platform singletons into target user-data dir', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-install-storage-');
      final prevPathProvider = PathProviderPlatform.instance;
      final prevPrefsStore = SharedPreferencesStorePlatform.instance;
      addTearDown(() async {
        PathProviderPlatform.instance = prevPathProvider;
        SharedPreferencesStorePlatform.instance = prevPrefsStore;
        await tmp.delete(recursive: true);
      });

      final userDataDir = '${tmp.path}${Platform.pathSeparator}user-data';
      installPortableStorage(userDataDir);
      expect(PathProviderPlatform.instance, isA<PortablePathProviderPlatform>());
      expect(SharedPreferencesStorePlatform.instance, isA<PortableSharedPreferencesStore>());
      expect(await PathProviderPlatform.instance.getApplicationSupportPath(), userDataDir);
    });
  });

  group('PortableSharedPreferencesStore', () {
    test('persists typed values, clears only flutter. prefix on clear(), and fails fast on corrupt JSON', () async {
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

      // clear() only removes flutter.* keys and leaves custom.* intact.
      await reloaded.clear();
      expect(await reloaded.getAll(), isEmpty);
      final customOnly = await reloaded.getAllWithParameters(
        GetAllParameters(filter: PreferencesFilter(prefix: 'custom.')),
      );
      expect(customOnly['custom.other'], 'keep');

      // Corrupt shared_preferences.json fails fast rather than silently swallowing corruption.
      prefsFile.writeAsStringSync('{corrupt-json');
      final corruptStore = PortableSharedPreferencesStore(userDataDir);
      await expectLater(corruptStore.getAll(), throwsFormatException);
    });
  });
}
