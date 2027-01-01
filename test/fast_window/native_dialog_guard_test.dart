import 'package:file_selector_platform_interface/file_selector_platform_interface.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/native_dialog_guard.dart';

class _StubFileSelector extends FileSelectorPlatform {
  bool shouldThrow = false;

  @override
  Future<XFile?> openFile({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    if (shouldThrow) throw StateError('dialog failed');
    return XFile('sample.txt');
  }

  @override
  Future<List<XFile>> openFiles({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    return [XFile('a.txt'), XFile('b.txt')];
  }

  @override
  // ignore: deprecated_member_use
  Future<String?> getSavePath({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? suggestedName,
    String? confirmButtonText,
  }) async {
    return '/tmp/save.txt';
  }

  @override
  Future<FileSaveLocation?> getSaveLocation({
    List<XTypeGroup>? acceptedTypeGroups,
    SaveDialogOptions options = const SaveDialogOptions(),
  }) async {
    return const FileSaveLocation('/tmp/save-loc.txt');
  }

  @override
  Future<String?> getDirectoryPath({
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    return '/tmp/picked';
  }

  @override
  Future<List<String>> getDirectoryPaths({
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    return ['/tmp/d1', '/tmp/d2'];
  }
}

void main() {
  test('GuardedFileSelectorPlatform wraps all 6 methods, handles exceptions and concurrency, and installs idempotently', () async {
    var guardDepth = 0;
    var maxObservedDepth = 0;
    var guardCalls = 0;
    final inner = _StubFileSelector();

    Future<T> guard<T>(Future<T> Function() action) async {
      guardCalls++;
      guardDepth++;
      if (guardDepth > maxObservedDepth) maxObservedDepth = guardDepth;
      try {
        return await action();
      } finally {
        guardDepth--;
      }
    }

    final wrapped = GuardedFileSelectorPlatform(inner: inner, guard: guard);
    expect((await wrapped.openFile())?.path, 'sample.txt');
    expect((await wrapped.openFiles()).length, 2);
    // ignore: deprecated_member_use
    expect(await wrapped.getSavePath(), '/tmp/save.txt');
    expect((await wrapped.getSaveLocation())?.path, '/tmp/save-loc.txt');
    expect(await wrapped.getDirectoryPath(), '/tmp/picked');
    expect(await wrapped.getDirectoryPaths(), ['/tmp/d1', '/tmp/d2']);
    expect(guardCalls, 6);
    expect(guardDepth, 0);

    // Concurrent calls maintain accurate depth and return to 0.
    await Future.wait([wrapped.openFile(), wrapped.getDirectoryPath()]);
    expect(maxObservedDepth, 2);
    expect(guardDepth, 0);

    // Exception inside inner dialog still unwinds guardDepth to 0.
    inner.shouldThrow = true;
    await expectLater(wrapped.openFile(), throwsStateError);
    expect(guardDepth, 0);

    // installNativeDialogGuard is idempotent and avoids double-wrapping.
    final prev = FileSelectorPlatform.instance;
    addTearDown(() => FileSelectorPlatform.instance = prev);
    FileSelectorPlatform.instance = inner;
    installNativeDialogGuard(guard);
    final firstInstalled = FileSelectorPlatform.instance;
    installNativeDialogGuard(guard);
    expect(identical(FileSelectorPlatform.instance, firstInstalled), isTrue);
  });
}
