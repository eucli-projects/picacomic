import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/control_server.dart';
import 'package:pica_comic/fast_window/fs_atomic.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/single_instance.dart';

Future<(int, Map<String, dynamic>)> _sendRaw(
  HttpClient client,
  String method,
  Uri uri, {
  String? token,
  String? body,
}) async {
  final req = await client.openUrl(method, uri);
  req.headers.contentType = ContentType.json;
  if (token != null) {
    req.headers.set('X-FW-Control-Token', token);
  }
  if (body != null) {
    req.write(body);
  }
  final res = await req.close();
  final text = await utf8.decoder.bind(res).join();
  return (res.statusCode, jsonDecode(text) as Map<String, dynamic>);
}

void main() {
  group('FwControlServer', () {
    test(
      'enforces HTTP method, path, auth, payload limits/types, capabilities, shortcuts, and async HTTP 200 close',
      () async {
        final tokenA = generateControlToken('pfx');
        final tokenB = generateControlToken('pfx');
        expect(tokenA, matches(RegExp(r'^pfx-[0-9a-f]{64}$')));
        expect(tokenA, isNot(tokenB));

        final announced = <String>[];
        final received = <(String, String?)>[];
        final closeTriggered = Completer<void>();
        FwControlServer? server;
        server = await FwControlServer.start(
          appId: 'picacomic',
          serverId: 'fw-control',
          tokenPrefix: 'test-token',
          announceToStdout: true,
          stdoutWriter: announced.add,
          availableCommands: const [
            FwCommandDescriptor(id: 'open-home', title: '打开主页'),
            FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
          ],
          onAction: (action, command) async {
            received.add((action, command));
            if (action == 'bad-action') {
              throw const FwControlActionException('未知动作');
            }
            if (action == 'boom') {
              throw StateError('internal failure');
            }
            if (action == 'close') {
              await server?.close();
              if (!closeTriggered.isCompleted) closeTriggered.complete();
            }
          },
        );
        addTearDown(() async => server?.close());

        expect(announced, hasLength(1));
        final ready = jsonDecode(announced.first) as Map<String, dynamic>;
        expect(ready['type'], 'fw-app-control-ready');

        final client = HttpClient();
        addTearDown(() => client.close(force: true));
        final controlUri = Uri.parse('${server.endpoint.url}/control');

        // 404 wrong path, 405 GET, 401 missing/wrong token
        expect(
          (await _sendRaw(
            client,
            'POST',
            Uri.parse('${server.endpoint.url}/other'),
          ))
              .$1,
          HttpStatus.notFound,
        );
        expect(
          (await _sendRaw(client, 'GET', controlUri)).$1,
          HttpStatus.methodNotAllowed,
        );
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            body: '{"action":"show"}',
          ))
              .$1,
          HttpStatus.unauthorized,
        );
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: 'wrong',
            body: '{"action":"show"}',
          ))
              .$1,
          HttpStatus.unauthorized,
        );

        // 400 malformed JSON, non-object JSON, non-string fields, FwControlActionException
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '{bad',
          ))
              .$1,
          HttpStatus.badRequest,
        );
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '[1,2]',
          ))
              .$1,
          HttpStatus.badRequest,
        );
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '{"action":123}',
          ))
              .$1,
          HttpStatus.badRequest,
        );
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '{"action":"show","command":99}',
          ))
              .$1,
          HttpStatus.badRequest,
        );
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '{"action":"bad-action"}',
          ))
              .$1,
          HttpStatus.badRequest,
        );

        // 413 oversized payload (> 64 KiB)
        final huge =
            '{"action":"show","pad":"${'x' * (kMaxControlBodyBytes + 128)}"}';
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: huge,
          ))
              .$1,
          HttpStatus.requestEntityTooLarge,
        );

        // 500 unexpected handler error
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '{"action":"boom"}',
          ))
              .$1,
          HttpStatus.internalServerError,
        );

        // Empty body defaults to show
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '',
          ))
              .$1,
          HttpStatus.ok,
        );
        expect(received.last, ('show', null));

        // describeCapabilities & describeHostShortcuts
        final caps = await _sendRaw(
          client,
          'POST',
          controlUri,
          token: server.endpoint.token,
          body: '{"action":"describeCapabilities"}',
        );
        expect(caps.$1, HttpStatus.ok);
        expect(caps.$2['capabilities'], isEmpty);

        final shortcuts = await _sendRaw(
          client,
          'POST',
          controlUri,
          token: server.endpoint.token,
          body: '{"action":"describeHostShortcuts"}',
        );
        expect(shortcuts.$1, HttpStatus.ok);
        expect(shortcuts.$2['hostShortcuts'] as List<dynamic>, hasLength(2));

        // postControlRequestDetailed detects appId / serverId mismatch & rejectedByPrimary
        expect(
          await postControlRequestDetailed(
            addr: server.endpoint.addr,
            token: server.endpoint.token,
            action: 'show',
            expectedAppId: 'wrong-app',
            expectedServerId: 'fw-control',
          ),
          ControlPostOutcome.unreachable,
        );
        expect(
          await postControlRequestDetailed(
            addr: server.endpoint.addr,
            token: server.endpoint.token,
            action: 'bad-action',
            expectedAppId: 'picacomic',
            expectedServerId: 'fw-control',
          ),
          ControlPostOutcome.rejectedByPrimary,
        );

        // Invalid command on close MUST return HTTP 400 and NOT trigger close
        final badClose = await _sendRaw(
          client,
          'POST',
          controlUri,
          token: server.endpoint.token,
          body: '{"action":"close","command":"unknown-cmd"}',
        );
        expect(badClose.$1, HttpStatus.badRequest);
        expect(badClose.$2['ok'], isFalse);
        expect(closeTriggered.isCompleted, isFalse);
        expect(received.where((entry) => entry.$1 == 'close'), isEmpty);
        expect(
          (await _sendRaw(
            client,
            'POST',
            controlUri,
            token: server.endpoint.token,
            body: '{"action":"describeCapabilities"}',
          ))
              .$1,
          HttpStatus.ok,
        );

        // Valid command on close flushes HTTP 200 BEFORE teardown
        final closeOk = await postControlRequest(
          addr: server.endpoint.addr,
          token: server.endpoint.token,
          action: 'close',
          command: 'open-settings',
          expectedAppId: 'picacomic',
          expectedServerId: 'fw-control',
        );
        expect(closeOk, isTrue);
        await closeTriggered.future.timeout(const Duration(seconds: 2));
        expect(received.last, ('close', 'open-settings'));
      },
    );

    test(
      'rejects chunked oversized body (>64KB), enforces body read timeout (HTTP 408), and handles non-JSON peer responses',
      () async {
        final server = await FwControlServer.start(
          appId: 'picacomic',
          serverId: 'fw-control',
          tokenPrefix: 'limit-token',
          announceToStdout: false,
          stdoutWriter: (_) {},
          bodyReadTimeout: const Duration(milliseconds: 120),
          availableCommands: const [
            FwCommandDescriptor(id: 'open-settings', title: '打开设置页'),
          ],
          onAction: (_, __) async {},
        );
        addTearDown(server.close);

        final client = HttpClient();
        addTearDown(() => client.close(force: true));
        final controlUri = Uri.parse('${server.endpoint.url}/control');

        // 1. Chunked transfer without Content-Length exceeding 64 KiB -> HTTP 413
        final chunkedReq = await client.postUrl(controlUri);
        chunkedReq.headers.set('X-FW-Control-Token', server.endpoint.token);
        chunkedReq.headers.contentType = ContentType.json;
        chunkedReq.headers.chunkedTransferEncoding = true;
        chunkedReq.write('{"action":"show","pad":"');
        chunkedReq.write('a' * (kMaxControlBodyBytes + 256));
        chunkedReq.write('"}');
        final chunkedRes = await chunkedReq.close();
        final chunkedText = await utf8.decoder.bind(chunkedRes).join();
        expect(chunkedRes.statusCode, HttpStatus.requestEntityTooLarge);
        expect(
          (jsonDecode(chunkedText) as Map<String, dynamic>)['ok'],
          isFalse,
        );

        // 2. Stalled client body exceeding bodyReadTimeout -> HTTP 408
        final port = Uri.parse(server.endpoint.url).port;
        final rawSocket = await Socket.connect(
          InternetAddress.loopbackIPv4,
          port,
        );
        addTearDown(rawSocket.destroy);
        rawSocket.write(
          'POST /control HTTP/1.1\r\n'
          'Host: 127.0.0.1:$port\r\n'
          'X-FW-Control-Token: ${server.endpoint.token}\r\n'
          'Content-Type: application/json\r\n'
          'Content-Length: 32\r\n'
          '\r\n'
          '{"action":',
        );
        await rawSocket.flush();
        final rawResponse = await utf8.decoder
            .bind(rawSocket)
            .join()
            .timeout(const Duration(seconds: 2));
        expect(rawResponse, contains('408'));

        // 2b. Stalled oversized Content-Length (>64 KiB) returns HTTP 413 (not 408)
        final oversizedSocket = await Socket.connect(
          InternetAddress.loopbackIPv4,
          port,
        );
        addTearDown(oversizedSocket.destroy);
        oversizedSocket.write(
          'POST /control HTTP/1.1\r\n'
          'Host: 127.0.0.1:$port\r\n'
          'X-FW-Control-Token: ${server.endpoint.token}\r\n'
          'Content-Type: application/json\r\n'
          'Content-Length: ${kMaxControlBodyBytes + 1024}\r\n'
          '\r\n'
          '{"action":"show"}',
        );
        await oversizedSocket.flush();
        final oversizedResponse = await utf8.decoder
            .bind(oversizedSocket)
            .join()
            .timeout(const Duration(seconds: 2));
        expect(oversizedResponse, contains('413'));

        // 3. postControlRequestDetailed cleanly handles non-JSON peer response
        final nonJsonServer = await HttpServer.bind(
          InternetAddress.loopbackIPv4,
          0,
        );
        addTearDown(() => nonJsonServer.close(force: true));
        unawaited(() async {
          await for (final req in nonJsonServer) {
            req.response
              ..statusCode = HttpStatus.ok
              ..write('not-valid-json');
            await req.response.close();
          }
        }());
        expect(
          await postControlRequestDetailed(
            addr: '127.0.0.1:${nonJsonServer.port}',
            token: 'any',
            action: 'show',
            expectedAppId: 'picacomic',
            expectedServerId: 'fw-control',
          ),
          ControlPostOutcome.unreachable,
        );
      },
    );
  });

  group('SingleInstanceManager security & recovery', () {
    test(
      'forwards show/hide/close/standalone actions and protects live primary on HTTP 400',
      () async {
        final tempDir = Directory.systemTemp.createTempSync('fw_single_inst_');
        addTearDown(() => tempDir.deleteSync(recursive: true));

        final stateFile = joinPath(tempDir.path, 'single-instance.json');
        final received = <(String, String?)>[];

        final primary = SingleInstanceManager(
          appId: 'picacomic',
          desktopIdentifier: 'com.fastwindow.picacomic.qa',
          stateFilePath: stateFile,
        );
        await primary.startPrimary(
          onAction: (action, command) async {
            if (command == 'unknown-cmd') {
              throw const FwControlActionException('未知应用命令');
            }
            received.add((action, command));
          },
        );
        addTearDown(primary.dispose);

        final secondary = SingleInstanceManager(
          appId: 'picacomic',
          desktopIdentifier: 'com.fastwindow.picacomic.qa',
          stateFilePath: stateFile,
        );

        expect(
          await secondary.forwardToExisting(
            const FwArgs(
              launched: true,
              action: 'show',
              mode: 'default',
              command: 'open-settings',
            ),
          ),
          isTrue,
        );
        expect(
          await secondary.forwardToExisting(
            const FwArgs(launched: true, action: 'hide', mode: 'default'),
          ),
          isTrue,
        );
        expect(
          await secondary.forwardToExisting(
            const FwArgs(launched: true, action: 'close', mode: 'default'),
          ),
          isTrue,
        );
        expect(
          await secondary.forwardToExisting(
            const FwArgs(launched: false, action: 'close', mode: 'default'),
          ),
          isTrue,
        );
        expect(received, [
          ('show', 'open-settings'),
          ('hide', null),
          ('close', null),
          ('show', null),
        ]);

        // HTTP 400 rejected command MUST NOT delete live primary's state file or spawn a duplicate
        expect(
          await secondary.forwardToExisting(
            const FwArgs(
              launched: true,
              action: 'show',
              mode: 'default',
              command: 'unknown-cmd',
            ),
          ),
          isTrue,
        );
        expect(File(stateFile).existsSync(), isTrue);

        await primary.dispose();
        expect(File(stateFile).existsSync(), isFalse);
      },
    );

    test(
      'rejects tampered non-loopback, corrupt, mismatched, and dead-port state files and cleans them',
      () async {
        final tempDir = Directory.systemTemp.createTempSync('fw_single_sec_');
        addTearDown(() => tempDir.deleteSync(recursive: true));

        final stateFile = joinPath(tempDir.path, 'single-instance.json');
        final mgr = SingleInstanceManager(
          appId: 'picacomic',
          desktopIdentifier: 'com.fastwindow.picacomic.qa',
          stateFilePath: stateFile,
        );

        expect(await mgr.forwardToExisting(const FwArgs.defaults()), isFalse);

        final closedServer = await HttpServer.bind(
          InternetAddress.loopbackIPv4,
          0,
        );
        final deadPort = closedServer.port;
        await closedServer.close(force: true);

        final invalidPayloads = <String>[
          '{corrupt-json',
          '[]',
          jsonEncode({
            'appId': 'wrong',
            'desktopIdentifier': 'com.fastwindow.picacomic.qa',
            'serverId': kSingleInstanceServerId,
            'addr': '127.0.0.1:$deadPort',
            'token': 'tok',
            'pid': 123,
            'updatedAt': 1,
          }),
          jsonEncode({
            'appId': 'picacomic',
            'desktopIdentifier': 'com.fastwindow.picacomic.qa',
            'serverId': kSingleInstanceServerId,
            'addr': '192.168.1.50:8080',
            'token': 'tok',
            'pid': 123,
            'updatedAt': 1,
          }),
          jsonEncode({
            'appId': 'picacomic',
            'desktopIdentifier': 'com.fastwindow.picacomic.qa',
            'serverId': kSingleInstanceServerId,
            'addr': '0.0.0.0:8080',
            'token': 'tok',
            'pid': 123,
            'updatedAt': 1,
          }),
          jsonEncode({
            'appId': 'picacomic',
            'desktopIdentifier': 'com.fastwindow.picacomic.qa',
            'serverId': kSingleInstanceServerId,
            'addr': '127.0.0.1:70000',
            'token': 'tok',
            'pid': 123,
            'updatedAt': 1,
          }),
          jsonEncode({
            'appId': 'picacomic',
            'desktopIdentifier': 'com.fastwindow.picacomic.qa',
            'serverId': kSingleInstanceServerId,
            'addr': '127.0.0.1:$deadPort',
            'token': 'tok',
            'pid': 123,
            'updatedAt': 1,
          }),
        ];

        for (final payload in invalidPayloads) {
          File(stateFile).writeAsStringSync(payload);
          expect(await mgr.forwardToExisting(const FwArgs.defaults()), isFalse);
          expect(File(stateFile).existsSync(), isFalse);
        }

        await mgr.startPrimary(onAction: (_, __) async {});
        expect(File(stateFile).existsSync(), isTrue);

        // Overwriting state file with another token prevents old dispose() from deleting new owner's file
        final foreignPayload = jsonEncode({
          'appId': 'picacomic',
          'desktopIdentifier': 'com.fastwindow.picacomic.qa',
          'serverId': kSingleInstanceServerId,
          'addr': '127.0.0.1:12345',
          'token': 'another-owner-token',
          'pid': pid + 99999,
          'updatedAt': DateTime.now().millisecondsSinceEpoch,
        });
        File(stateFile).writeAsStringSync(foreignPayload);
        await mgr.dispose();
        expect(File(stateFile).existsSync(), isTrue);
      },
    );
  });
}
