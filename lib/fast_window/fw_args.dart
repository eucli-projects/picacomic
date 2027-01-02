/// FastWindow 宿主启动参数解析结果。
///
/// 由宿主拉起时携带 `--fw-launched` 及窗口动作、模式与初始几何参数；
/// 独立启动时 `launched == false`。
class FwArgs {
  const FwArgs({
    required this.launched,
    required this.action,
    required this.mode,
    this.command,
    this.x,
    this.y,
    this.width,
    this.height,
  });

  const FwArgs.defaults()
      : launched = false,
        action = 'toggle',
        mode = 'default',
        command = null,
        x = null,
        y = null,
        width = null,
        height = null;

  static const Set<String> _validActions = {'toggle', 'show', 'hide', 'close'};
  static const Set<String> _validModes = {'default', 'window', 'top'};
  static const String _launchedFlag = '--fw-launched';
  static const String _fwFlagPrefix = '--fw-';
  static const Set<String> _valuedFlags = {
    '--fw-action',
    '--fw-mode',
    '--fw-command',
    '--fw-x',
    '--fw-y',
    '--fw-width',
    '--fw-height',
    '--instance',
    '--data-dir',
  };

  final bool launched;
  final String action;
  final String mode;
  final String? command;
  final int? x;
  final int? y;
  final int? width;
  final int? height;

  bool get isStandalone => !launched;

  static FwArgs parse(List<String> args) {
    var launched = false;
    var action = 'toggle';
    var mode = 'default';
    String? command;
    int? x;
    int? y;
    int? width;
    int? height;

    var i = 0;
    while (i < args.length) {
      final token = args[i];
      if (token == '--') {
        break;
      }

      final eqIdx = token.indexOf('=');
      final flagName = eqIdx >= 0 ? token.substring(0, eqIdx) : token;
      final inlineValue = eqIdx >= 0 ? token.substring(eqIdx + 1) : null;

      String? peekValue() {
        if (inlineValue != null) return inlineValue;
        return i + 1 < args.length ? args[i + 1] : null;
      }

      void consumeSeparateValue() {
        if (inlineValue == null) {
          i++;
        }
      }

      switch (flagName) {
        case _launchedFlag:
          if (inlineValue == null ||
              inlineValue == 'true' ||
              inlineValue == '1') {
            launched = true;
          } else if (inlineValue == 'false' || inlineValue == '0') {
            launched = false;
          }
        case '--fw-action':
          final raw = peekValue();
          if (raw != null && _validActions.contains(raw)) {
            action = raw;
            consumeSeparateValue();
          }
        case '--fw-mode':
          final raw = peekValue();
          if (raw != null && _validModes.contains(raw)) {
            mode = raw;
            consumeSeparateValue();
          }
        case '--fw-command':
          final raw = peekValue()?.trim();
          if (raw != null && raw.isNotEmpty && !raw.startsWith('--')) {
            command = raw;
            consumeSeparateValue();
          }
        case '--fw-x':
          final raw = peekValue();
          final parsed = raw == null ? null : int.tryParse(raw);
          if (parsed != null) {
            x = parsed;
            consumeSeparateValue();
          }
        case '--fw-y':
          final raw = peekValue();
          final parsed = raw == null ? null : int.tryParse(raw);
          if (parsed != null) {
            y = parsed;
            consumeSeparateValue();
          }
        case '--fw-width':
          final raw = peekValue();
          final parsed = raw == null ? null : int.tryParse(raw);
          if (parsed != null && parsed > 0) {
            width = parsed;
            consumeSeparateValue();
          }
        case '--fw-height':
          final raw = peekValue();
          final parsed = raw == null ? null : int.tryParse(raw);
          if (parsed != null && parsed > 0) {
            height = parsed;
            consumeSeparateValue();
          }
      }
      i++;
    }

    return FwArgs(
      launched: launched,
      action: action,
      mode: mode,
      command: command,
      x: x,
      y: y,
      width: width,
      height: height,
    );
  }
}

/// 剥离全部 FastWindow 宿主（`--fw-*`）与多实例隔离参数（`--instance` / `--data-dir`），
/// 同时支持 `--flag value` 与 `--flag=value` 两种形式，完整保留其余应用原生业务参数。
List<String> stripFastWindowArgs(List<String> args) {
  final out = <String>[];
  var i = 0;
  while (i < args.length) {
    final token = args[i];
    if (token == '--') {
      out.addAll(args.sublist(i));
      break;
    }

    final eqIdx = token.indexOf('=');
    if (eqIdx > 0) {
      final flagName = token.substring(0, eqIdx);
      if (flagName.startsWith(FwArgs._fwFlagPrefix) ||
          FwArgs._valuedFlags.contains(flagName)) {
        i++;
        continue;
      }
      out.add(token);
      i++;
      continue;
    }

    if (token == FwArgs._launchedFlag) {
      i++;
      continue;
    }

    if (FwArgs._valuedFlags.contains(token)) {
      i += (i + 1 < args.length && !args[i + 1].startsWith('--')) ? 2 : 1;
      continue;
    }

    if (token.startsWith(FwArgs._fwFlagPrefix)) {
      i++;
      continue;
    }

    out.add(token);
    i++;
  }
  return out;
}
