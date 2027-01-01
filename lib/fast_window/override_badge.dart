import 'package:flutter/material.dart';

import 'fw_runtime.dart';
import 'launch_config.dart';

/// 非默认启动覆写可见性徽章（遵循「唯一正式本体与可配置调试范式」规则 4）。
///
/// 正常默认启动时不渲染任何元素；存在 `--instance` / `--data-dir` 等覆写时在顶栏显著标示，
/// 点击后展示全部生效覆写值、来源与真实默认 `user-data/` 目录。
class FwOverrideBadge extends StatelessWidget {
  const FwOverrideBadge({super.key, this.configOverride});

  final LaunchConfig? configOverride;

  @override
  Widget build(BuildContext context) {
    final config = configOverride ?? FwDesktopRuntime.current?.config;
    if (config == null || !config.hasOverrides) {
      return const SizedBox.shrink();
    }
    final inst = config.instance;
    final label = inst != null ? '隔离实例: $inst' : '自定义数据目录';
    final scheme = Theme.of(context).colorScheme;

    return Padding(
      padding: const EdgeInsets.only(right: 6),
      child: InkWell(
        key: const Key('fw-override-badge'),
        borderRadius: BorderRadius.circular(10),
        onTap: () => _showOverrideDialog(context, config),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
          decoration: BoxDecoration(
            color: scheme.tertiaryContainer,
            borderRadius: BorderRadius.circular(10),
          ),
          child: Text(
            label,
            style: TextStyle(
              fontSize: 11,
              fontWeight: FontWeight.w600,
              color: scheme.onTertiaryContainer,
            ),
          ),
        ),
      ),
    );
  }

  void _showOverrideDialog(BuildContext context, LaunchConfig config) {
    showDialog<void>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: Row(
          children: [
            const Expanded(child: Text('当前生效的非默认启动覆写')),
            IconButton(
              key: const Key('fw-override-dialog-close'),
              tooltip: '关闭',
              icon: const Icon(Icons.close, size: 20),
              onPressed: () => Navigator.of(dialogContext).pop(),
            ),
          ],
        ),
        content: SizedBox(
          width: 480,
          child: SingleChildScrollView(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                for (final item in config.activeOverrides)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          '${item.label}（来源：${item.source.displayLabel}）',
                          style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                        ),
                        const SizedBox(height: 2),
                        SelectableText(item.value, style: const TextStyle(fontSize: 12)),
                      ],
                    ),
                  ),
                const SizedBox(height: 8),
                const Text(
                  '当前生效用户数据目录',
                  style: TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                ),
                const SizedBox(height: 2),
                SelectableText(config.userDataDir, style: const TextStyle(fontSize: 12)),
                const SizedBox(height: 8),
                const Text(
                  '默认便携用户数据目录',
                  style: TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                ),
                const SizedBox(height: 2),
                SelectableText(config.defaultUserDataDir, style: const TextStyle(fontSize: 12)),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
