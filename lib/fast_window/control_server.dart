import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

const int kControlProtocolVersion = 1;
const Duration kControlClientTimeout = Duration(seconds: 2);

class FwCommandDescriptor {
  const FwCommandDescriptor({required this.id, required this.title});

  final String id;
  final String title;

  Map<String, dynamic> toJson() => {'id': id, 'title': title};
}

class ControlEndpoint {
  const ControlEndpoint({required this.url, required this.addr, required this.token});

  final String url;
  final String addr;
  final String token;
}

class FwControlActionException implements Exception {
  const FwControlActionException(this.message);

  final String message;

  @override
  String toString() => message;
}

typedef FwControlActionHandler = Future<void> Function(String action, String? command);
typedef StdoutLineWriter = FutureOr<void> Function(String line);

String generateControlToken(String prefix) {
  final rng = Random.secure();
  final buf = StringBuffer('$prefix-');
  for (var i = 0; i < 32; i++) {
    buf.write(rng.nextInt(256).toRadixString(16).padLeft(2, '0'));
  }
  return buf.toString();
}

/// 本地回环 HTTP 控制服务（对齐 FastWindow v5 `POST /control` 协议）。
class FwControlServer {
  FwControlServer._({
    required HttpServer server,
    required this.endpoint,
    required this.appId,
    required this.serverId,
    required List<FwCommandDescriptor> availableCommands,
    required FwControlActionHandler onAction,
  })  : _server = server,
        _availableCommands = availableCommands,
        _onAction = onAction;

  final HttpServer _server;
  final ControlEndpoint endpoint;
  final String appId;
  final String serverId;
  final List<FwCommandDescriptor> _availableCommands;
  final FwControlActionHandler _onAction;

  static Future<FwControlServer> start({
    required String appId,
    required String serverId,
    required String tokenPrefix,
    required bool announceToStdout,
    required StdoutLineWriter stdoutWriter,
    required FwControlActionHandler onAction,
    List<FwCommandDescriptor> availableCommands = const [],
  }) async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final addr = '127.0.0.1:${server.port}';
    final endpoint = ControlEndpoint(
      url: 'http://$addr',
      addr: addr,
      token: generateControlToken(tokenPrefix),
    );
    final instance = FwControlServer._(
      server: server,
      endpoint: endpoint,
      appId: appId,
      serverId: serverId,
      availableCommands: availableCommands,
      onAction: onAction,
    );
    unawaited(instance._serveLoop());

    if (announceToStdout) {
      await stdoutWriter(jsonEncode({
        'type': 'fw-app-control-ready',
        'control': {
          'mode': 'http',
          'url': endpoint.url,
          'token': endpoint.token,
          'appId': appId,
          'serverId': serverId,
          'protocolVersion': kControlProtocolVersion,
        },
      }));
    }
    return instance;
  }

  Future<void> _serveLoop() async {
    await for (final req in _server) {
      unawaited(_handleRequest(req));
    }
  }

  Future<void> _handleRequest(HttpRequest req) async {
    try {
      if (req.uri.path != '/control') {
        await _writeJson(req.response, HttpStatus.notFound, {'ok': false, 'error': '控制入口不存在'});
        return;
      }
      if (req.method != 'POST') {
        await _writeJson(
          req.response,
          HttpStatus.methodNotAllowed,
          {'ok': false, 'error': '控制入口只接受 POST'},
        );
        return;
      }
      final providedToken = req.headers.value('x-fw-control-token') ?? '';
      if (providedToken != endpoint.token) {
        await _writeJson(
          req.response,
          HttpStatus.unauthorized,
          {'ok': false, 'error': '控制令牌无效'},
        );
        return;
      }

      final rawBody = await utf8.decoder.bind(req).join();
      Map<String, dynamic> payload = const {};
      if (rawBody.trim().isNotEmpty) {
        final decoded = jsonDecode(rawBody);
        if (decoded is Map<String, dynamic>) {
          payload = decoded;
        }
      }

      final action = payload['action'] is String ? payload['action'] as String : 'show';
      final command = payload['command'] is String ? payload['command'] as String : null;

      if (action == 'describeCapabilities') {
        await _writeJson(req.response, HttpStatus.ok, {
          'ok': true,
          'appId': appId,
          'serverId': serverId,
          'protocolVersion': kControlProtocolVersion,
          'capabilities': const <Object>[],
        });
        return;
      }
      if (action == 'describeHostShortcuts') {
        await _writeJson(req.response, HttpStatus.ok, {
          'ok': true,
          'appId': appId,
          'serverId': serverId,
          'protocolVersion': kControlProtocolVersion,
          'hostShortcuts': _availableCommands.map((c) => c.toJson()).toList(),
        });
        return;
      }

      if (action == 'close') {
        // 先将 200 响应刷出并关闭连接，再异步触发关机，避免提前撕毁监听套接字造成调用方 ECONNRESET。
        await _writeJson(req.response, HttpStatus.ok, {
          'ok': true,
          'appId': appId,
          'serverId': serverId,
          'protocolVersion': kControlProtocolVersion,
        });
        Timer.run(() {
          unawaited(_onAction(action, command));
        });
        return;
      }

      await _onAction(action, command);
      await _writeJson(req.response, HttpStatus.ok, {
        'ok': true,
        'appId': appId,
        'serverId': serverId,
        'protocolVersion': kControlProtocolVersion,
      });
    } on FwControlActionException catch (error) {
      await _writeJson(
        req.response,
        HttpStatus.badRequest,
        {'ok': false, 'error': error.message},
      );
    } on FormatException catch (error) {
      await _writeJson(
        req.response,
        HttpStatus.badRequest,
        {'ok': false, 'error': '控制请求体无效: ${error.message}'},
      );
    } catch (error) {
      await _writeJson(
        req.response,
        HttpStatus.internalServerError,
        {'ok': false, 'error': '处理控制请求失败: $error'},
      );
    }
  }

  Future<void> _writeJson(HttpResponse res, int status, Map<String, dynamic> body) async {
    final encoded = utf8.encode(jsonEncode(body));
    res.statusCode = status;
    res.headers.contentType = ContentType.json;
    res.headers.contentLength = encoded.length;
    res.headers.set(HttpHeaders.connectionHeader, 'close');
    res.add(encoded);
    await res.close();
  }

  Future<void> close() async {
    await _server.close(force: true);
  }
}

Future<bool> postControlRequest({
  required String addr,
  required String token,
  required String action,
  required String expectedAppId,
  required String expectedServerId,
  String? command,
}) async {
  final client = HttpClient()..connectionTimeout = kControlClientTimeout;
  try {
    final req = await client.postUrl(Uri.parse('http://$addr/control')).timeout(kControlClientTimeout);
    req.headers.contentType = ContentType.json;
    req.headers.set('X-FW-Control-Token', token);
    final body = <String, dynamic>{'action': action};
    final trimmedCommand = command?.trim();
    if (trimmedCommand != null && trimmedCommand.isNotEmpty) {
      body['command'] = trimmedCommand;
    }
    req.write(jsonEncode(body));
    final res = await req.close().timeout(kControlClientTimeout);
    if (res.statusCode != HttpStatus.ok) {
      await res.drain<void>();
      return false;
    }
    final text = await utf8.decoder.bind(res).join().timeout(kControlClientTimeout);
    final decoded = jsonDecode(text);
    if (decoded is! Map<String, dynamic>) return false;
    return decoded['ok'] == true &&
        decoded['protocolVersion'] == kControlProtocolVersion &&
        decoded['appId'] == expectedAppId &&
        decoded['serverId'] == expectedServerId;
  } catch (_) {
    return false;
  } finally {
    client.close(force: true);
  }
}
