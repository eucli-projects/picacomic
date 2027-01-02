import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'fw_runtime.dart';
import 'launch_config.dart';

/// 桌面壳独立覆写浮标布局令牌（保持 `lib/fast_window/` 与业务主题层单向解耦）。
abstract final class _FwOverrideOverlayTokens {
  static const double edgeInset = 12;
  static const double badgeHorizontalPadding = 12;
  static const double badgeVerticalPadding = 4;
  static const double badgeRadius = 10;
  static const double badgeMaxWidth = 240;
  static const double dialogMargin = 20;
  static const double dialogPadding = 20;
  static const double dialogRadius = 14;
  static const double dialogMaxWidth = 480;
  static const double dialogMaxHeightFactor = 0.75;
  static const double sectionGap = 12;
  static const double itemGap = 4;
  static const double scrimAlpha = 0.45;
}

/// 非默认启动覆写可见性浮标（遵循「唯一正式本体与可配置调试范式」规则 4）。
///
/// 正常默认启动时直接原样返回 [child]，零额外节点；存在 `--instance` / `--data-dir`
/// 或 `launch.local.json` 等覆写时在界面右下角展示醒目可点击徽章，可直接挂载在
/// `MaterialApp.builder`（`Navigator` 与 `Overlay` 之上）。
class FwOverrideOverlay extends StatefulWidget {
  const FwOverrideOverlay({
    super.key,
    required this.child,
    this.configOverride,
  });

  final Widget child;
  final LaunchConfig? configOverride;

  @override
  State<FwOverrideOverlay> createState() => _FwOverrideOverlayState();
}

class _FwOverrideOverlayState extends State<FwOverrideOverlay> {
  bool _dialogOpen = false;

  LaunchConfig? get _activeConfig =>
      widget.configOverride ?? FwDesktopRuntime.current?.config;

  void _openDialog() {
    if (_dialogOpen) return;
    setState(() => _dialogOpen = true);
  }

  void _closeDialog() {
    if (!_dialogOpen) return;
    setState(() => _dialogOpen = false);
  }

  @override
  void didUpdateWidget(covariant FwOverrideOverlay oldWidget) {
    super.didUpdateWidget(oldWidget);
    final config = _activeConfig;
    if (_dialogOpen && (config == null || !config.hasOverrides)) {
      _dialogOpen = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    final config = _activeConfig;
    if (config == null || !config.hasOverrides) {
      return widget.child;
    }

    final inst = config.instance;
    final label = inst != null ? '隔离实例: $inst' : '自定义数据目录';
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final badgeBorderRadius = BorderRadius.circular(
      _FwOverrideOverlayTokens.badgeRadius,
    );
    final maxDialogHeight = MediaQuery.sizeOf(context).height *
        _FwOverrideOverlayTokens.dialogMaxHeightFactor;

    return Stack(
      children: [
        widget.child,
        PositionedDirectional(
          end: _FwOverrideOverlayTokens.edgeInset,
          bottom: _FwOverrideOverlayTokens.edgeInset,
          child: Semantics(
            button: true,
            label: '查看当前生效的非默认启动覆写：$label',
            child: Material(
              color: scheme.tertiaryContainer,
              shape: RoundedRectangleBorder(
                borderRadius: badgeBorderRadius,
                side: BorderSide(color: scheme.outlineVariant),
              ),
              clipBehavior: Clip.antiAlias,
              child: InkWell(
                key: const Key('fw-override-badge'),
                borderRadius: badgeBorderRadius,
                onTap: _openDialog,
                child: ConstrainedBox(
                  constraints: const BoxConstraints(
                    maxWidth: _FwOverrideOverlayTokens.badgeMaxWidth,
                  ),
                  child: Padding(
                    padding: const EdgeInsetsDirectional.symmetric(
                      horizontal:
                          _FwOverrideOverlayTokens.badgeHorizontalPadding,
                      vertical: _FwOverrideOverlayTokens.badgeVerticalPadding,
                    ),
                    child: Text(
                      label,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: theme.textTheme.labelMedium?.copyWith(
                        fontWeight: FontWeight.w600,
                        color: scheme.onTertiaryContainer,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
        if (_dialogOpen)
          Positioned.fill(
            child: _LocalOverlayHost(
              child: _ModalEscapeScope(
                onEscape: _closeDialog,
                child: Stack(
                  children: [
                    Positioned.fill(
                      child: GestureDetector(
                        key: const Key('fw-override-scrim'),
                        behavior: HitTestBehavior.opaque,
                        onTap: _closeDialog,
                        child: ColoredBox(
                          color: scheme.scrim.withValues(
                            alpha: _FwOverrideOverlayTokens.scrimAlpha,
                          ),
                        ),
                      ),
                    ),
                    Center(
                      child: Padding(
                        padding: const EdgeInsets.all(
                          _FwOverrideOverlayTokens.dialogMargin,
                        ),
                        child: ConstrainedBox(
                          constraints: BoxConstraints(
                            maxWidth: _FwOverrideOverlayTokens.dialogMaxWidth,
                            maxHeight: maxDialogHeight,
                          ),
                          child: Material(
                            key: const Key('fw-override-dialog'),
                            color: scheme.surfaceContainerHigh,
                            borderRadius: BorderRadius.circular(
                              _FwOverrideOverlayTokens.dialogRadius,
                            ),
                            clipBehavior: Clip.antiAlias,
                            child: Padding(
                              padding: const EdgeInsets.all(
                                _FwOverrideOverlayTokens.dialogPadding,
                              ),
                              child: Column(
                                mainAxisSize: MainAxisSize.min,
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Row(
                                    children: [
                                      Expanded(
                                        child: Text(
                                          '当前生效的非默认启动覆写',
                                          style: theme.textTheme.titleMedium
                                              ?.copyWith(
                                            fontWeight: FontWeight.w600,
                                            color: scheme.onSurface,
                                          ),
                                        ),
                                      ),
                                      IconButton(
                                        key: const Key(
                                          'fw-override-dialog-close',
                                        ),
                                        tooltip: '关闭',
                                        icon: const Icon(Icons.close),
                                        onPressed: _closeDialog,
                                      ),
                                    ],
                                  ),
                                  const SizedBox(
                                    height: _FwOverrideOverlayTokens.sectionGap,
                                  ),
                                  Flexible(
                                    child: SingleChildScrollView(
                                      child: Column(
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        mainAxisSize: MainAxisSize.min,
                                        children: [
                                          for (final item
                                              in config.activeOverrides)
                                            Padding(
                                              padding: const EdgeInsets.only(
                                                bottom: _FwOverrideOverlayTokens
                                                    .sectionGap,
                                              ),
                                              child: _OverrideDetailItem(
                                                title:
                                                    '${item.label}（来源：${item.source.displayLabel}）',
                                                value: item.value,
                                              ),
                                            ),
                                          _OverrideDetailItem(
                                            title: '当前生效用户数据目录',
                                            value: config.userDataDir,
                                          ),
                                          const SizedBox(
                                            height: _FwOverrideOverlayTokens
                                                .sectionGap,
                                          ),
                                          _OverrideDetailItem(
                                            title: '默认便携用户数据目录',
                                            value: config.defaultUserDataDir,
                                          ),
                                        ],
                                      ),
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
      ],
    );
  }
}

/// 为挂载在 `MaterialApp.builder`（`Navigator` 之上）的弹窗提供独立 `Overlay` 宿主，
/// 确保 `Tooltip` 与 `SelectableText` 永远有合法 `Overlay`，并在销毁时先移出再释放。
class _LocalOverlayHost extends StatefulWidget {
  const _LocalOverlayHost({required this.child});

  final Widget child;

  @override
  State<_LocalOverlayHost> createState() => _LocalOverlayHostState();
}

class _LocalOverlayHostState extends State<_LocalOverlayHost> {
  late final OverlayEntry _entry;

  @override
  void initState() {
    super.initState();
    _entry = OverlayEntry(builder: (_) => widget.child);
  }

  @override
  void didUpdateWidget(covariant _LocalOverlayHost oldWidget) {
    super.didUpdateWidget(oldWidget);
    _entry.markNeedsBuild();
  }

  @override
  void dispose() {
    _entry
      ..remove()
      ..dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Overlay(initialEntries: <OverlayEntry>[_entry]);
  }
}

/// 模态弹窗独立焦点域：挂载后主动接管键盘焦点，确保即使底层页面已有焦点控件，
/// 按下 `Escape` 也能稳定关闭弹窗而不漏传到底层。
class _ModalEscapeScope extends StatefulWidget {
  const _ModalEscapeScope({required this.onEscape, required this.child});

  final VoidCallback onEscape;
  final Widget child;

  @override
  State<_ModalEscapeScope> createState() => _ModalEscapeScopeState();
}

class _ModalEscapeScopeState extends State<_ModalEscapeScope> {
  final FocusScopeNode _scopeNode = FocusScopeNode(
    debugLabel: 'fw-override-dialog-scope',
  );
  final FocusNode _focusNode = FocusNode(debugLabel: 'fw-override-dialog');

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && !_scopeNode.hasFocus) {
        _scopeNode.requestFocus(_focusNode);
      }
    });
  }

  @override
  void dispose() {
    _focusNode.dispose();
    _scopeNode.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return FocusScope(
      node: _scopeNode,
      autofocus: true,
      child: Focus(
        focusNode: _focusNode,
        autofocus: true,
        onKeyEvent: (node, event) {
          if (event is KeyDownEvent &&
              event.logicalKey == LogicalKeyboardKey.escape) {
            widget.onEscape();
            return KeyEventResult.handled;
          }
          return KeyEventResult.ignored;
        },
        child: widget.child,
      ),
    );
  }
}

class _OverrideDetailItem extends StatelessWidget {
  const _OverrideDetailItem({required this.title, required this.value});

  final String title;
  final String value;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          title,
          style: theme.textTheme.labelLarge?.copyWith(color: scheme.onSurface),
        ),
        const SizedBox(height: _FwOverrideOverlayTokens.itemGap),
        SelectableText(
          value,
          style: theme.textTheme.bodySmall?.copyWith(
            color: scheme.onSurfaceVariant,
          ),
        ),
      ],
    );
  }
}
