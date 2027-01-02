import 'dart:io';

import 'package:pica_comic/base.dart';
import 'package:pica_comic/network/app_dio.dart';

String? _updateInfo;

/// 是否允许启用上游 GitHub Release 自动更新检查。
///
/// Windows FastWindow 便携版通过 FastWindow 渠道分发，严禁由上游安装包覆盖便携目录；
/// 移动端与其他平台保持上游更新检查行为不变。
bool isUpstreamAutoUpdateEnabled({bool? isWindowsOverride}) =>
    !(isWindowsOverride ?? Platform.isWindows);

Future<String> getLatestVersion() async {
  final dio = logDio();
  final res = await dio.get<Map<String, dynamic>>(
    "https://api.github.com/repos/Pacalini/PicaComic/releases/latest",
  );
  final data = res.data;
  if (data == null) {
    throw const FormatException('Empty GitHub release response');
  }
  final Object? rawBody = data["body"];
  _updateInfo = rawBody is String ? rawBody : null;
  final tagName = data["tag_name"];
  if (tagName is! String) {
    throw const FormatException('Missing release tag_name');
  }
  return tagName.replaceFirst("v", "");
}

Future<bool?> checkUpdate({bool? isWindowsOverride}) async {
  if (!isUpstreamAutoUpdateEnabled(isWindowsOverride: isWindowsOverride)) {
    return false;
  }
  try {
    var version = appVersion;
    var res = await getLatestVersion();
    return compareSemVer(res, version);
  } catch (e) {
    return null;
  }
}

bool compareSemVer(String ver1, String ver2) {
  ver1 = ver1.replaceFirst("-", ".");
  ver2 = ver2.replaceFirst("-", ".");
  List<String> v1 = ver1.split('.');
  List<String> v2 = ver2.split('.');

  for (int i = 0; i < 3; i++) {
    int num1 = int.parse(v1[i]);
    int num2 = int.parse(v2[i]);

    if (num1 > num2) {
      return true;
    } else if (num1 < num2) {
      return false;
    }
  }

  var v14 = v1.elementAtOrNull(3);
  var v24 = v2.elementAtOrNull(3);

  if (v14 != v24) {
    if (v14 == null && v24 != "hotfix") {
      return true;
    } else if (v14 == null) {
      return false;
    }
    if (v24 == null) {
      if (v14 == "hotfix") {
        return true;
      }
      return false;
    }
    return v14.compareTo(v24) > 0;
  }

  return false;
}

Future<String?> getUpdatesInfo() async {
  if(_updateInfo == null)  return null;
  _updateInfo!.replaceAll('\r\n', '\n');
  var lines = _updateInfo!.split("\n");
  if(lines.length > 5) {
    lines.add("...");
    return lines.sublist(5).join("\n");
  }
  return _updateInfo;
}

Future<String> getDownloadUrl() async {
  return "https://github.com/Pacalini/PicaComic/releases/latest";
}
