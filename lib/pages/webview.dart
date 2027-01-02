import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:desktop_webview_window/desktop_webview_window.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_inappwebview/flutter_inappwebview.dart';
import 'package:pica_comic/components/components.dart';
import 'package:pica_comic/fast_window/fw_runtime.dart';
import 'package:pica_comic/fast_window/portable_storage.dart';
import 'package:pica_comic/foundation/app.dart';
import 'package:pica_comic/foundation/log.dart';
import 'package:pica_comic/foundation/ui_mode.dart';
import 'package:pica_comic/network/http_client.dart';
import 'package:pica_comic/tools/extensions.dart';
import 'package:pica_comic/tools/translations.dart';
import 'package:url_launcher/url_launcher_string.dart';

export 'package:flutter_inappwebview/flutter_inappwebview.dart'
    show WebUri, URLRequest;

/// 解析 Windows 便携 WebView2 用户数据目录（严格收口在 `<user-data>/webview2`）。
///
/// 严禁在未初始化或解析失败时静默返回 `null`（否则 WebView2 会越界写入宿主机 `%LOCALAPPDATA%`）。
String resolveWindowsWebView2UserDataDir({
  FwDesktopRuntime? runtime,
  String? fallbackUserDataDir,
}) {
  final activeRuntime = runtime ?? FwDesktopRuntime.current;
  final rawUserDataDir = activeRuntime?.config.userDataDir ?? fallbackUserDataDir;
  if (rawUserDataDir == null || rawUserDataDir.trim().isEmpty) {
    throw StateError('无法解析隔离 WebView2 用户数据目录：便携 user-data 目录未初始化');
  }
  return resolveWebView2UserDataDir(Directory(rawUserDataDir)).path;
}

typedef WindowsWebViewEnvironmentFactory =
    Future<WebViewEnvironment> Function(String userDataFolder);
typedef WindowsCookieManagerFactory =
    CookieManager Function(WebViewEnvironment? webViewEnvironment);

/// Windows 隔离 WebView2 环境与 `CookieManager` 单一事实源管理器。
///
/// 1. 强制将 WebView2 用户数据目录收口于 `user-data/webview2`；
/// 2. 将 `CookieManager` 绑定至同一个隔离 `WebViewEnvironment`；
/// 3. 创建失败时清理失败缓存并快速抛错，绝不静默回退到 `null`（宿主机 `%LOCALAPPDATA%`）。
class IsolatedWindowsWebViewEnvironment {
  static Future<WebViewEnvironment>? _cachedFuture;
  static WebViewEnvironment? _resolvedEnv;

  @visibleForTesting
  static bool? isWindowsOverrideForTesting;

  @visibleForTesting
  static WindowsWebViewEnvironmentFactory? environmentFactoryForTesting;

  @visibleForTesting
  static WindowsCookieManagerFactory? cookieManagerFactoryForTesting;

  static bool get isWindows => isWindowsOverrideForTesting ?? App.isWindows;

  static Future<WebViewEnvironment> ensureCreated({
    WindowsWebViewEnvironmentFactory? factory,
    FwDesktopRuntime? runtime,
    String? fallbackUserDataDir,
  }) {
    final existing = _cachedFuture;
    if (existing != null) return existing;

    final future = Future<WebViewEnvironment>.sync(() async {
      final userDataFolder = resolveWindowsWebView2UserDataDir(
        runtime: runtime,
        fallbackUserDataDir: fallbackUserDataDir,
      );
      Directory(userDataFolder).createSync(recursive: true);

      final WindowsWebViewEnvironmentFactory create = factory ??
          environmentFactoryForTesting ??
          (String folder) => WebViewEnvironment.create(
                settings: WebViewEnvironmentSettings(userDataFolder: folder),
              );
      final env = await create(userDataFolder);
      _resolvedEnv = env;
      return env;
    }).catchError((Object error, StackTrace stackTrace) {
      _cachedFuture = null;
      _resolvedEnv = null;
      Error.throwWithStackTrace(error, stackTrace);
    });

    _cachedFuture = future;
    return future;
  }

  static Future<CookieManager> cookieManager({
    WindowsWebViewEnvironmentFactory? factory,
    WindowsCookieManagerFactory? managerFactory,
    FwDesktopRuntime? runtime,
    String? fallbackUserDataDir,
    bool? isWindowsOverride,
  }) async {
    final WindowsCookieManagerFactory createManager = managerFactory ??
        cookieManagerFactoryForTesting ??
        (WebViewEnvironment? env) =>
            CookieManager.instance(webViewEnvironment: env);
    if (!(isWindowsOverride ?? isWindows)) {
      return createManager(null);
    }
    final env = _resolvedEnv ??
        await ensureCreated(
          factory: factory,
          runtime: runtime,
          fallbackUserDataDir: fallbackUserDataDir,
        );
    return createManager(env);
  }

  @visibleForTesting
  static void resetForTesting() {
    _cachedFuture = null;
    _resolvedEnv = null;
    isWindowsOverrideForTesting = null;
    environmentFactoryForTesting = null;
    cookieManagerFactoryForTesting = null;
  }
}

extension WebviewExtension on InAppWebViewController{
  Future<Map<String, String>?> getCookies(String url) async{
    if(url.contains("https://")){
      url.replaceAll("https://", "");
    }
    if(url[url.length-1] == '/'){
      url = url.substring(0, url.length-1);
    }
    final cookieManager = await IsolatedWindowsWebViewEnvironment.cookieManager();
    final cookies = await cookieManager.getCookies(url: WebUri(url));
    final Map<String, String> res = {};
    for (final cookie in cookies) {
      res[cookie.name] = cookie.value?.toString() ?? '';
    }
    return res;
  }

  Future<String?> getUA() async{
    var res = await evaluateJavascript(source: "navigator.userAgent");
    if(res is String){
      if(res[0] == "'" || res[0] == "\"") {
        res = res.substring(1, res.length-1);
      }
    }
    return res is String ? res : null;
  }
}

class AppWebview extends StatefulWidget {
  const AppWebview({required this.initialUrl, this.onTitleChange,
    this.onNavigation, this.singlePage = false, this.onStarted, super.key});

  final String initialUrl;

  final void Function(String title, InAppWebViewController controller)? onTitleChange;

  final bool Function(String url)? onNavigation;

  final void Function(InAppWebViewController controller)? onStarted;

  final bool singlePage;

  @override
  State<AppWebview> createState() => _AppWebviewState();
}

class _AppWebviewState extends State<AppWebview> {
  InAppWebViewController? controller;

  String title = "Webview";

  double _progress = 0;

  WebViewEnvironment? _windowsEnv;

  Object? _windowsEnvError;

  bool _loadingWindowsEnv = false;

  void _initWindowsEnvironment() {
    _windowsEnv = null;
    _windowsEnvError = null;
    _loadingWindowsEnv = true;
    unawaited(
      IsolatedWindowsWebViewEnvironment.ensureCreated().then(
        (env) {
          if (!mounted) return;
          setState(() {
            _windowsEnv = env;
            _windowsEnvError = null;
            _loadingWindowsEnv = false;
          });
        },
        onError: (Object error, StackTrace stackTrace) {
          LogManager.addLog(
            LogLevel.error,
            'WebView2',
            '隔离 WebView2 环境初始化失败，已拒绝回退宿主机目录: $error',
          );
          if (!mounted) return;
          setState(() {
            _windowsEnv = null;
            _windowsEnvError = error;
            _loadingWindowsEnv = false;
          });
        },
      ),
    );
  }

  @override
  void initState() {
    super.initState();
    if (IsolatedWindowsWebViewEnvironment.isWindows) {
      _initWindowsEnvironment();
    }
  }

  @override
  Widget build(BuildContext context) {
    bool useCustomAppBar = !UiMode.m1(context) && !widget.singlePage;

    final actions = [
      Tooltip(
        message: "More",
        child: IconButton(
          icon: const Icon(Icons.more_horiz),
          onPressed: (){
            showMenu<void>(context: context, position: RelativeRect.fromLTRB(
                MediaQuery.of(context).size.width,
                0,
                MediaQuery.of(context).size.width,
                0
            ), items: [
              PopupMenuItem<void>(
                child: Text("在浏览器中打开".tl),
                onTap: () async => launchUrlString((await controller?.getUrl())!.path),
              ),
              PopupMenuItem<void>(
                child: Text("复制链接".tl),
                onTap: () async => Clipboard.setData(ClipboardData(text: (await controller?.getUrl())!.path)),
              ),
              PopupMenuItem<void>(
                child: Text("重新加载".tl),
                onTap: () => controller?.reload(),
              ),
            ]);
          },
        ),
      )
    ];

    Widget buildInAppWebView(WebViewEnvironment? webViewEnvironment) => InAppWebView(
      webViewEnvironment: webViewEnvironment,
      initialUrlRequest: URLRequest(url: WebUri(widget.initialUrl)),
      onTitleChanged: (c, t){
        if(mounted){
          setState(() {
            title = t ?? "Webview";
          });
        }
        widget.onTitleChange?.call(title, controller!);
      },
      shouldOverrideUrlLoading: (c, r) async {
        var res = widget.onNavigation?.call(r.request.url?.toString() ?? "") ?? false;
        if(res) {
          return NavigationActionPolicy.CANCEL;
        } else {
          return NavigationActionPolicy.ALLOW;
        }
      },
      onWebViewCreated: (c){
        controller = c;
        widget.onStarted?.call(c);
      },
      onProgressChanged: (c, p){
        if(mounted){
          setState(() {
            _progress = p / 100;
          });
        }
      },
    );

    Widget body;
    if (!IsolatedWindowsWebViewEnvironment.isWindows) {
      body = buildInAppWebView(null);
    } else if (_loadingWindowsEnv) {
      body = const Center(child: CircularProgressIndicator());
    } else if (_windowsEnvError != null || _windowsEnv == null) {
      final errText = _windowsEnvError?.toString() ?? '隔离 WebView2 环境为空';
      body = Center(
        key: const Key('webview2-isolation-error'),
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              const Icon(Icons.error_outline, size: 40),
              const SizedBox(height: 12),
              const Text(
                '隔离 WebView2 环境初始化失败（已阻止写入宿主机目录）',
                textAlign: TextAlign.center,
              ),
              const SizedBox(height: 8),
              SelectableText(
                errText,
                textAlign: TextAlign.center,
              ),
              const SizedBox(height: 12),
              FilledButton(
                key: const Key('webview2-isolation-retry'),
                onPressed: () {
                  setState(_initWindowsEnvironment);
                },
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      );
    } else {
      body = buildInAppWebView(_windowsEnv);
    }

    body = Stack(
      children: [
        Positioned.fill(child: body),
        if (controller != null && _progress < 1.0)
          const Positioned.fill(
              child: Center(child: CircularProgressIndicator()))
      ],
    );

    if(useCustomAppBar){
      body = Column(
        children: [
          Appbar(
            title: Text(title, maxLines: 1, overflow: TextOverflow.ellipsis,),
            actions: actions,
          ),
          Expanded(child: body)
        ],
      );
    }

    return Scaffold(
      appBar: !useCustomAppBar ? AppBar(
        title: Text(title, maxLines: 1, overflow: TextOverflow.ellipsis,),
        actions: actions,
      ) : null,
      body: body
    );
  }
}

class DesktopWebview {
  static Future<bool> isAvailable() => WebviewWindow.isWebviewAvailable();

  final String initialUrl;

  final void Function(String title, DesktopWebview controller)? onTitleChange;

  final void Function(String url, DesktopWebview webview)? onNavigation;

  final void Function(DesktopWebview controller)? onStarted;

  final void Function()? onClose;

  DesktopWebview({
    required this.initialUrl,
    this.onTitleChange,
    this.onNavigation,
    this.onStarted,
    this.onClose
  });

  Webview? _webview;

  String? _ua;

  String? title;

  void onMessage(String message) {
    final Object? json = jsonDecode(message);
    if (json is Map<Object?, Object?>) {
      if (json["id"] == "document_created") {
        final Object? data = json["data"];
        if (data is Map<Object?, Object?>) {
          final Object? rawTitle = data["title"];
          final Object? rawUa = data["ua"];
          if (rawTitle is String) {
            title = rawTitle;
          }
          if (rawUa is String) {
            _ua = rawUa;
          }
          if (title != null) {
            onTitleChange?.call(title!, this);
          }
        }
      }
    }
  }

  String? get userAgent => _ua;

  Timer? timer;

  void _runTimer() {
    timer ??= Timer.periodic(const Duration(seconds: 2), (t) async {
      const js = '''
        function collect() {
          if(document.readyState === 'loading') {
            return '';
          }
          let data = {
            id: "document_created",
            data: {
              title: document.title,
              url: location.href,
              ua: navigator.userAgent
            }
          };
          return data;
        }
        collect();
      ''';
      if(_webview != null) {
        onMessage(await evaluateJavascript(js) ?? '');
      }
    });
  }

  void open() async {
    final windowsUserDataFolder = App.isWindows
        ? resolveWindowsWebView2UserDataDir()
        : null;
    if (windowsUserDataFolder != null) {
      Directory(windowsUserDataFolder).createSync(recursive: true);
    }
    _webview = await WebviewWindow.create(configuration: CreateConfiguration(
      useWindowPositionAndSize: true,
      userDataFolderWindows: windowsUserDataFolder ?? 'webview_window_WebView2',
      title: "webview",
      proxy: proxyHttpOverrides?.proxyStr,
    ));
    _webview!.addOnWebMessageReceivedCallback(onMessage);
    _webview!.setOnNavigation((s) => onNavigation?.call(s, this));
    _webview!.launch(initialUrl, triggerOnUrlRequestEvent: false);
    _runTimer();
    _webview!.onClose.then((value) {
      _webview = null;
      timer?.cancel();
      timer = null;
      onClose?.call();
    });
    Future.delayed(const Duration(milliseconds: 200), () {
      onStarted?.call(this);
    });
  }

  Future<String?> evaluateJavascript(String source) {
    return _webview!.evaluateJavaScript(source);
  }

  Future<Map<String, String>> getCookies(String url) async{
    var allCookies = await _webview!.getAllCookies();
    var res = <String, String>{};
    for(var c in allCookies) {
      if(_cookieMatch(url, c.domain)){
        res[_removeCode0(c.name)] = _removeCode0(c.value);
      }
    }
    return res;
  }

  String _removeCode0(String s) {
    var codeUints = List<int>.from(s.codeUnits);
    codeUints.removeWhere((e) => e == 0);
    return String.fromCharCodes(codeUints);
  }

  bool _cookieMatch(String url, String domain) {
    domain = _removeCode0(domain);
    var host = Uri.parse(url).host;
    var acceptedHost = _getAcceptedDomains(host);
    return acceptedHost.contains(domain.removeAllBlank);
  }

  List<String> _getAcceptedDomains(String host) {
    var acceptedDomains = <String>[host];
    var hostParts = host.split(".");
    for (var i = 0; i < hostParts.length - 1; i++) {
      acceptedDomains.add(".${hostParts.sublist(i).join(".")}");
    }
    return acceptedDomains;
  }

  void close() {
    _webview?.close();
    _webview = null;
  }
}