import 'dart:convert';
import 'dart:io';

import 'package:path_provider_platform_interface/path_provider_platform_interface.dart';
import 'package:shared_preferences_platform_interface/shared_preferences_platform_interface.dart';
import 'package:shared_preferences_platform_interface/types.dart';

/// 将 `path_provider` 全部桌面存储路径统一收口至便携 `user-data/` 目录内。
class PortablePathProviderPlatform extends PathProviderPlatform {
  PortablePathProviderPlatform(String userDataDir)
      : _userDataDir = _normalizeDir(userDataDir);

  final String _userDataDir;

  String _ensureDir(String path) {
    Directory(path).createSync(recursive: true);
    return path;
  }

  String _child(String name) => '$_userDataDir${Platform.pathSeparator}$name';

  @override
  Future<String?> getApplicationSupportPath() async => _ensureDir(_userDataDir);

  @override
  Future<String?> getApplicationCachePath() async => _ensureDir(_child('cache'));

  @override
  Future<String?> getTemporaryPath() async => _ensureDir(_child('temp'));

  @override
  Future<String?> getApplicationDocumentsPath() async => _ensureDir(_child('documents'));

  @override
  Future<String?> getDownloadsPath() async => _ensureDir(_child('downloads'));

  @override
  Future<String?> getLibraryPath() async => _ensureDir(_child('library'));
}

/// 将 `SharedPreferences` 原子落盘至 `<userDataDir>/shared_preferences.json`，彻底避免写 `%APPDATA%`。
class PortableSharedPreferencesStore extends SharedPreferencesStorePlatform {
  PortableSharedPreferencesStore(String userDataDir)
      : _file = File('${_normalizeDir(userDataDir)}${Platform.pathSeparator}shared_preferences.json');

  static const String _defaultPrefix = 'flutter.';

  final File _file;
  Map<String, Object>? _cache;

  Map<String, Object> _load() {
    if (_cache != null) return _cache!;
    final loaded = <String, Object>{};
    if (_file.existsSync()) {
      final raw = _file.readAsStringSync().trim();
      if (raw.isNotEmpty) {
        final decoded = jsonDecode(raw);
        if (decoded is Map<String, dynamic>) {
          for (final entry in decoded.entries) {
            final value = entry.value;
            if (value is bool || value is int || value is double || value is String) {
              loaded[entry.key] = value as Object;
            } else if (value is List) {
              loaded[entry.key] = value.map((e) => e.toString()).toList(growable: false);
            }
          }
        }
      }
    }
    _cache = loaded;
    return loaded;
  }

  void _flush(Map<String, Object> data) {
    _file.parent.createSync(recursive: true);
    final encoded = '${const JsonEncoder.withIndent('  ').convert(data)}\n';
    final tmp = File('${_file.path}.$pid.tmp');
    tmp.writeAsStringSync(encoded, flush: true);
    tmp.renameSync(_file.path);
  }

  @override
  Future<bool> remove(String key) async {
    final data = _load();
    data.remove(key);
    _flush(data);
    return true;
  }

  @override
  Future<bool> setValue(String valueType, String key, Object value) async {
    final data = _load();
    if (valueType == 'StringList' && value is List) {
      data[key] = value.map((e) => e.toString()).toList(growable: false);
    } else {
      data[key] = value;
    }
    _flush(data);
    return true;
  }

  @override
  Future<bool> clear() => clearWithParameters(
        ClearParameters(filter: PreferencesFilter(prefix: _defaultPrefix)),
      );

  @override
  // ignore: deprecated_member_use
  Future<bool> clearWithPrefix(String prefix) => clearWithParameters(
        ClearParameters(filter: PreferencesFilter(prefix: prefix)),
      );

  @override
  Future<bool> clearWithParameters(ClearParameters parameters) async {
    final data = _load();
    final filter = parameters.filter;
    data.removeWhere((key, _) {
      if (!key.startsWith(filter.prefix)) return false;
      if (filter.allowList != null && !filter.allowList!.contains(key)) return false;
      return true;
    });
    _flush(data);
    return true;
  }

  @override
  Future<Map<String, Object>> getAll() => getAllWithParameters(
        GetAllParameters(filter: PreferencesFilter(prefix: _defaultPrefix)),
      );

  @override
  // ignore: deprecated_member_use
  Future<Map<String, Object>> getAllWithPrefix(String prefix) => getAllWithParameters(
        GetAllParameters(filter: PreferencesFilter(prefix: prefix)),
      );

  @override
  Future<Map<String, Object>> getAllWithParameters(GetAllParameters parameters) async {
    final data = _load();
    final filter = parameters.filter;
    final out = <String, Object>{};
    for (final entry in data.entries) {
      if (!entry.key.startsWith(filter.prefix)) continue;
      if (filter.allowList != null && !filter.allowList!.contains(entry.key)) continue;
      final value = entry.value;
      out[entry.key] = value is List<String> ? List<String>.from(value) : value;
    }
    return out;
  }
}

/// 在桌面端业务初始化前注册便携存储实现，确保全仓所有存储零越界落入 `user-data/`。
void installPortableStorage(String userDataDir) {
  Directory(userDataDir).createSync(recursive: true);
  PathProviderPlatform.instance = PortablePathProviderPlatform(userDataDir);
  SharedPreferencesStorePlatform.instance = PortableSharedPreferencesStore(userDataDir);
}

String _normalizeDir(String raw) {
  var out = raw.trim();
  while (out.length > 3 && (out.endsWith(r'\') || out.endsWith('/'))) {
    out = out.substring(0, out.length - 1);
  }
  return out;
}
