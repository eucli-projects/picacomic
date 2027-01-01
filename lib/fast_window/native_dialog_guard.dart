import 'package:file_selector_platform_interface/file_selector_platform_interface.dart';

import 'fw_runtime.dart';

typedef NativeDialogRunner = Future<T> Function<T>(Future<T> Function() action);

/// 在原生系统弹窗（如 Windows Hello 生物验证、文件选择器）期间抑制宿主失焦自动隐藏。
Future<T> runWithFwNativeDialogGuard<T>(Future<T> Function() action) {
  final coordinator = FwDesktopRuntime.current?.coordinator;
  if (coordinator == null) return action();
  return coordinator.runWithNativeDialogGuard(action);
}

/// 透明包装 `FileSelectorPlatform`，在原生文件/目录选择弹窗期间抑制宿主模式失焦自动隐藏。
class GuardedFileSelectorPlatform extends FileSelectorPlatform {
  GuardedFileSelectorPlatform({
    required FileSelectorPlatform inner,
    required NativeDialogRunner guard,
  })  : _inner = inner,
        _guard = guard;

  final FileSelectorPlatform _inner;
  final NativeDialogRunner _guard;

  @override
  Future<XFile?> openFile({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? confirmButtonText,
  }) {
    return _guard(
      () => _inner.openFile(
        acceptedTypeGroups: acceptedTypeGroups,
        initialDirectory: initialDirectory,
        confirmButtonText: confirmButtonText,
      ),
    );
  }

  @override
  Future<List<XFile>> openFiles({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? confirmButtonText,
  }) {
    return _guard(
      () => _inner.openFiles(
        acceptedTypeGroups: acceptedTypeGroups,
        initialDirectory: initialDirectory,
        confirmButtonText: confirmButtonText,
      ),
    );
  }

  @override
  // ignore: deprecated_member_use
  Future<String?> getSavePath({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? suggestedName,
    String? confirmButtonText,
  }) {
    return _guard(
      // ignore: deprecated_member_use
      () => _inner.getSavePath(
        acceptedTypeGroups: acceptedTypeGroups,
        initialDirectory: initialDirectory,
        suggestedName: suggestedName,
        confirmButtonText: confirmButtonText,
      ),
    );
  }

  @override
  Future<FileSaveLocation?> getSaveLocation({
    List<XTypeGroup>? acceptedTypeGroups,
    SaveDialogOptions options = const SaveDialogOptions(),
  }) {
    return _guard(
      () => _inner.getSaveLocation(
        acceptedTypeGroups: acceptedTypeGroups,
        options: options,
      ),
    );
  }

  @override
  Future<String?> getDirectoryPath({
    String? initialDirectory,
    String? confirmButtonText,
  }) {
    return _guard(
      () => _inner.getDirectoryPath(
        initialDirectory: initialDirectory,
        confirmButtonText: confirmButtonText,
      ),
    );
  }

  @override
  Future<List<String>> getDirectoryPaths({
    String? initialDirectory,
    String? confirmButtonText,
  }) {
    return _guard(
      () => _inner.getDirectoryPaths(
        initialDirectory: initialDirectory,
        confirmButtonText: confirmButtonText,
      ),
    );
  }
}

void installNativeDialogGuard(NativeDialogRunner guard) {
  final current = FileSelectorPlatform.instance;
  if (current is GuardedFileSelectorPlatform) return;
  FileSelectorPlatform.instance = GuardedFileSelectorPlatform(
    inner: current,
    guard: guard,
  );
}
