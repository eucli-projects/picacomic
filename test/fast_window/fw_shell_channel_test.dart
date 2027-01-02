import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/fw_shell_channel.dart';
import 'package:pica_comic/fast_window/window_bounds.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('WindowsFwWindowDriver method channel codec', () {
    test(
      'marshals all 16 outbound calls, static WebView2 channel helper, filters invalid monitor rects, handles tray callbacks, and cleans up on dispose',
      () async {
        expect(
          WindowsFwWindowDriver.channelName,
          'com.fastwindow.picacomic/shell',
        );

        const channel = MethodChannel('com.fastwindow.picacomic.test/shell');
        final log = <MethodCall>[];
        var trayShowCount = 0;
        var trayQuitCount = 0;

        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(channel, (call) async {
          log.add(call);
          return switch (call.method) {
            'getPhysicalBounds' => {
                'x': 10,
                'y': 20,
                'width': 800,
                'height': 600,
              },
            'getMonitorRects' => [
                {'x': 0, 'y': 0, 'width': 1920, 'height': 1040},
                {'x': 0, 'y': 0, 'width': 0, 'height': 1080},
                'invalid-entry',
              ],
            'isVisible' => true,
            'isFocused' => null,
            'isMinimized' => false,
            'isMaximized' => true,
            _ => null,
          };
        });
        addTearDown(() {
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
              .setMockMethodCallHandler(channel, null);
        });

        await WindowsFwWindowDriver.setWebView2UserDataFolderOnChannel(
          r'D:\iso\user-data\webview2',
          channel: channel,
        );
        expect(log.last.method, 'setWebView2UserDataFolder');
        expect(log.last.arguments, {'path': r'D:\iso\user-data\webview2'});

        final driver = WindowsFwWindowDriver(
          channel: channel,
          onTrayShow: () async => trayShowCount++,
          onTrayQuit: () async => trayQuitCount++,
        );

        await driver.setWebView2UserDataFolder(r'D:\iso\user-data\webview2');
        expect(
          await driver.getPhysicalBounds(),
          const WindowBounds(x: 10, y: 20, width: 800, height: 600),
        );
        await driver.setPhysicalBounds(
          const WindowBounds(x: 5, y: 6, width: 700, height: 500),
        );
        final monitors = await driver.getMonitorRects();
        expect(monitors, hasLength(1));
        expect(monitors.first.width, 1920);
        expect(monitors.first.height, 1040);
        await driver.hideOffscreenNoAnim();
        await driver.showAndFocus(maximize: true);
        expect(await driver.isVisible(), isTrue);
        expect(await driver.isFocused(), isFalse);
        expect(await driver.isMinimized(), isFalse);
        expect(await driver.isMaximized(), isTrue);
        await driver.setAlwaysOnTop(true);
        await driver.setSkipTaskbar(true);
        await driver.installTray(
          tooltip: 'Pica Comic',
          showLabel: '显示窗口',
          quitLabel: '退出',
        );
        await driver.removeTray();
        await driver.writeStdoutLine('{"type":"ping"}');
        await driver.destroyWindow();

        expect(
          log.map((c) => c.method),
          containsAll([
            'setWebView2UserDataFolder',
            'getPhysicalBounds',
            'setPhysicalBounds',
            'getMonitorRects',
            'hideOffscreenNoAnim',
            'showAndFocus',
            'isVisible',
            'isFocused',
            'isMinimized',
            'isMaximized',
            'setAlwaysOnTop',
            'setSkipTaskbar',
            'installTray',
            'removeTray',
            'writeStdoutLine',
            'destroyWindow',
          ]),
        );

        const codec = StandardMethodCodec();
        await TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .handlePlatformMessage(
          channel.name,
          codec.encodeMethodCall(const MethodCall('onTrayShow')),
          (_) {},
        );
        await TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .handlePlatformMessage(
          channel.name,
          codec.encodeMethodCall(const MethodCall('onTrayQuit')),
          (_) {},
        );
        expect(trayShowCount, 1);
        expect(trayQuitCount, 1);

        await driver.dispose();
      },
    );
  });
}
