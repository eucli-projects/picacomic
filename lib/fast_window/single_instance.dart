import 'dart:convert';
import 'dart:ffi' as ffi;
import 'dart:io';

import 'control_server.dart';
import 'fw_args.dart';

typedef _AllowSetForegroundWindowNative = ffi.Int32 Function(ffi.Uint32 dwProcessId);
typedef _AllowSetForegroundWindowDart = int Function(int dwProcessId);

void _allowWindowsForegroundActivation(int targetPid) {
  if (!Platform.isWindows || targetPid <= 0) return;
  try {
    final user32 = ffi.DynamicLibrary.open('user32.dll');
    final allowFn = user32.lookupFunction<_AllowSetForegroundWindowNative,
        _AllowSetForegroundWindowDart>('AllowSetForegroundWindow');
    allowFn(targetPid);
  } catch (_) {
    // Best-effort Windows foreground grant; forwarding continues regardless.
  }
}

const String kSingleInstanceServerId = 'single-instance';
const int kSingleInstanceMaxAgeMs = 12 * 60 * 60 * 1000;

class _InstanceState {
  const _InstanceState({
    required this.appId,
    required this.desktopIdentifier,
    required this.serverId,
    required this.addr,
    required this.token,
    required this.pidValue,
    required this.updatedAt,
  });

  final String appId;
  final String desktopIdentifier;
  final String serverId;
  final String addr;
  final String token;
  final int pidValue;
  final int updatedAt;

  Map<String, dynamic> toJson() => {
        'appId': appId,
        'desktopIdentifier': desktopIdentifier,
        'serverId': serverId,
        'addr': addr,
        'token': token,
        'pid': pidValue,
        'updatedAt': updatedAt,
      };

  static _InstanceState? tryParse(String raw) {
    try {
      final decoded = jsonDecode(raw);
      if (decoded is! Map<String, dynamic>) return null;
      final appId = decoded['appId'];
      final desktopIdentifier = decoded['desktopIdentifier'];
      final serverId = decoded['serverId'];
      final addr = decoded['addr'];
      final token = decoded['token'];
      final pidValue = decoded['pid'];
      final updatedAt = decoded['updatedAt'];
      if (appId is! String ||
          desktopIdentifier is! String ||
          serverId is! String ||
          addr is! String ||
          token is! String ||
          pidValue is! int ||
          updatedAt is! int) {
        return null;
      }
      return _InstanceState(
        appId: appId,
        desktopIdentifier: desktopIdentifier,
        serverId: serverId,
        addr: addr,
        token: token,
        pidValue: pidValue,
        updatedAt: updatedAt,
      );
    } catch (_) {
      return null;
    }
  }
}

/// 按 `desktopIdentifier` 隔离的单实例保护与二次启动转发器。
class SingleInstanceManager {
  SingleInstanceManager({
    required this.appId,
    required this.desktopIdentifier,
    required this.stateFilePath,
  });

  final String appId;
  final String desktopIdentifier;
  final String stateFilePath;
  FwControlServer? _server;

  Future<bool> forwardToExisting(FwArgs args) async {
    final file = File(stateFilePath);
    if (!file.existsSync()) return false;
    final String raw;
    try {
      raw = file.readAsStringSync();
    } on FileSystemException {
      return false;
    }
    final state = _InstanceState.tryParse(raw);
    if (state == null || !_isValidState(state)) {
      _removeStateFile();
      return false;
    }
    final action = _forwardedAction(args);
    if (action == 'show') {
      _allowWindowsForegroundActivation(state.pidValue);
    }
    final ok = await postControlRequest(
      addr: state.addr,
      token: state.token,
      action: action,
      command: args.command,
      expectedAppId: appId,
      expectedServerId: kSingleInstanceServerId,
    );
    if (!ok) {
      _removeStateFile();
    }
    return ok;
  }

  Future<void> startPrimary({required FwControlActionHandler onAction}) async {
    final server = await FwControlServer.start(
      appId: appId,
      serverId: kSingleInstanceServerId,
      tokenPrefix: '$appId-single',
      announceToStdout: false,
      stdoutWriter: (_) {},
      onAction: onAction,
    );
    _server = server;
    _writeStateFile(server.endpoint);
  }

  Future<void> dispose() async {
    _removeStateFile();
    final server = _server;
    _server = null;
    if (server != null) {
      await server.close();
    }
  }

  String _forwardedAction(FwArgs args) {
    return switch (args.action) {
      'hide' => 'hide',
      'close' when args.launched => 'close',
      _ => 'show',
    };
  }

  bool _isValidState(_InstanceState state) {
    final nowMs = DateTime.now().millisecondsSinceEpoch;
    final ageMs = nowMs - state.updatedAt;
    if (state.appId != appId ||
        state.desktopIdentifier != desktopIdentifier ||
        state.serverId != kSingleInstanceServerId ||
        state.token.trim().isEmpty ||
        state.pidValue <= 0 ||
        state.updatedAt <= 0 ||
        ageMs > kSingleInstanceMaxAgeMs) {
      return false;
    }
    return _isLoopbackAddr(state.addr);
  }

  bool _isLoopbackAddr(String addr) {
    final parts = addr.split(':');
    if (parts.length != 2) return false;
    final host = InternetAddress.tryParse(parts[0]);
    final port = int.tryParse(parts[1]);
    return host != null && host.isLoopback && port != null && port > 0 && port <= 65535;
  }

  void _writeStateFile(ControlEndpoint endpoint) {
    final file = File(stateFilePath);
    file.parent.createSync(recursive: true);
    final state = _InstanceState(
      appId: appId,
      desktopIdentifier: desktopIdentifier,
      serverId: kSingleInstanceServerId,
      addr: endpoint.addr,
      token: endpoint.token,
      pidValue: pid,
      updatedAt: DateTime.now().millisecondsSinceEpoch,
    );
    final payload = '${const JsonEncoder.withIndent('  ').convert(state.toJson())}\n';
    final tmp = File('${file.path}.$pid.tmp');
    tmp.writeAsStringSync(payload, flush: true);
    tmp.renameSync(file.path);
  }

  void _removeStateFile() {
    final file = File(stateFilePath);
    if (file.existsSync()) {
      try {
        file.deleteSync();
      } catch (_) {
        // Ignore cleanup races during teardown.
      }
    }
  }
}
