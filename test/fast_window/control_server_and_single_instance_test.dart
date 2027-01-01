import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/control_server.dart';
import 'package:pica_comic/fast_window/fw_args.dart';
import 'package:pica_comic/fast_window/single_instance.dart';

void main() {
  group('FwControlServer', () {
    test('announces ready line, validates method/path/token, and dispatches actions', () async {
      final announced = <String>[];
      final received = <(String, String?)>[];

      final server = await FwControlServer.start(
        appId: 'picacomic',
        serverId: 'fw-control',
        tokenPrefix: 'pica-control',
        announceToStdout: true,
        stdoutWriter: announced.add,
        availableCommands: const [
          FwCommandDescriptor(id: 'open', title: '打开 PicaComic'),
        ],
        onAction: (action, command) async {
          if (action == 'bad') {
            throw const FwControlActionException('未知窗口指令: bad');
          }
          received.add((action, command));
        },
      );
      addTearDown(server.close);

      expect(announced.length, 1);
      final readyJson = jsonDecode(announced.single) as Map<String, dynamic>;
      expect(readyJson['type'], 'fw-app-control-ready');
      final control = readyJson['control'] as Map<String, dynamic>;
      expect(control['mode'], 'http');
      expect(control['url'], server.endpoint.url);
      expect(control['token'], server.endpoint.token);
      expect(control['appId'], 'picacomic');
      expect(control['serverId'], 'fw-control');
      expect(control['protocolVersion'], 1);

      final client = HttpClient();
      addTearDown(() => client.close(force: true));

      // 404 on wrong path
      final notFoundReq = await client.postUrl(Uri.parse('${server.endpoint.url}/other'));
      final notFoundRes = await notFoundReq.close();
      expect(notFoundRes.statusCode, 404);
      await notFoundRes.drain<void>();

      // 405 on GET /control
      final getReq = await client.getUrl(Uri.parse('${server.endpoint.url}/control'));
      final getRes = await getReq.close();
      expect(getRes.statusCode, 405);
      await getRes.drain<void>();

      // 401 on wrong token
      final unauthReq = await client.postUrl(Uri.parse('${server.endpoint.url}/control'));
      unauthReq.headers.set('X-FW-Control-Token', 'wrong-token');
      unauthReq.write(jsonEncode({'action': 'show'}));
      final unauthRes = await unauthReq.close();
      expect(unauthRes.statusCode, 401);
      await unauthRes.drain<void>();

      // 200 on describeCapabilities & describeHostShortcuts
      final capReq = await client.postUrl(Uri.parse('${server.endpoint.url}/control'));
      capReq.headers.set('X-FW-Control-Token', server.endpoint.token);
      capReq.write(jsonEncode({'action': 'describeCapabilities'}));
      final capRes = await capReq.close();
      expect(capRes.statusCode, 200);
      final capBody = jsonDecode(await utf8.decodeStream(capRes)) as Map<String, dynamic>;
      expect(capBody['ok'], isTrue);
      expect(capBody['capabilities'], isEmpty);

      final scReq = await client.postUrl(Uri.parse('${server.endpoint.url}/control'));
      scReq.headers.set('X-FW-Control-Token', server.endpoint.token);
      scReq.write(jsonEncode({'action': 'describeHostShortcuts'}));
      final scRes = await scReq.close();
      expect(scRes.statusCode, 200);
      final scBody = jsonDecode(await utf8.decodeStream(scRes)) as Map<String, dynamic>;
      expect((scBody['hostShortcuts'] as List).length, 1);

      // 200 on show with command
      final ok = await postControlRequest(
        addr: server.endpoint.addr,
        token: server.endpoint.token,
        action: 'show',
        command: 'open',
        expectedAppId: 'picacomic',
        expectedServerId: 'fw-control',
      );
      expect(ok, isTrue);
      expect(received, [('show', 'open')]);

      // 400 on unknown action
      final badReq = await client.postUrl(Uri.parse('${server.endpoint.url}/control'));
      badReq.headers.set('X-FW-Control-Token', server.endpoint.token);
      badReq.write(jsonEncode({'action': 'bad'}));
      final badRes = await badReq.close();
      expect(badRes.statusCode, 400);
      await badRes.drain<void>();
    });
  });

  group('SingleInstanceManager', () {
    test('forwards second launch to live instance and cleans stale state files', () async {
      final tmp = await Directory.systemTemp.createTemp('pica-single-inst-');
      addTearDown(() => tmp.delete(recursive: true));

      final statePath = '${tmp.path}${Platform.pathSeparator}single-instance.json';
      const desktopId = 'com.fastwindow.picacomic.iso-a';
      final received = <(String, String?)>[];

      final manager = SingleInstanceManager(
        appId: 'picacomic',
        desktopIdentifier: desktopId,
        stateFilePath: statePath,
      );

      // No existing instance yet.
      expect(await manager.forwardToExisting(const FwArgs.defaults()), isFalse);

      // Start primary instance.
      await manager.startPrimary(
        onAction: (action, command) async => received.add((action, command)),
      );
      expect(File(statePath).existsSync(), isTrue);

      // Second instance forwards to primary and gets true.
      final second = SingleInstanceManager(
        appId: 'picacomic',
        desktopIdentifier: desktopId,
        stateFilePath: statePath,
      );
      final forwarded = await second.forwardToExisting(
        const FwArgs(launched: false, action: 'toggle', mode: 'default', command: 'open'),
      );
      expect(forwarded, isTrue);
      expect(received, [('show', 'open')]);

      // Shutdown cleans state file.
      await manager.dispose();
      expect(File(statePath).existsSync(), isFalse);

      // Stale state pointing to closed port is auto-cleaned and returns false.
      File(statePath).writeAsStringSync(jsonEncode({
        'appId': 'picacomic',
        'desktopIdentifier': desktopId,
        'serverId': 'single-instance',
        'addr': '127.0.0.1:1',
        'token': 'dead',
        'pid': 99999,
        'updatedAt': DateTime.now().millisecondsSinceEpoch,
      }));
      expect(await second.forwardToExisting(const FwArgs.defaults()), isFalse);
      expect(File(statePath).existsSync(), isFalse);
    });
  });
}
