import 'package:file_selector_platform_interface/file_selector_platform_interface.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/native_dialog_guard.dart';

class _StubFileSelector extends FileSelectorPlatform {
  bool opened = false;

  @override
  Future<XFile?> openFile({
    List<XTypeGroup>? acceptedTypeGroups,
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    opened = true;
    return XFile('sample.txt');
  }

  @override
  Future<String?> getDirectoryPath({
    String? initialDirectory,
    String? confirmButtonText,
  }) async {
    return '/tmp/picked';
  }
}

void main() {
  test('GuardedFileSelectorPlatform wraps native file dialogs inside guard scope', () async {
    var guardDepth = 0;
    var observedDepthInside = 0;
    final inner = _StubFileSelector();

    Future<T> guard<T>(Future<T> Function() action) async {
      guardDepth++;
      observedDepthInside = guardDepth;
      try {
        return await action();
      } finally {
        guardDepth--;
      }
    }

    final wrapped = GuardedFileSelectorPlatform(inner: inner, guard: guard);
    final file = await wrapped.openFile();
    expect(file?.path, 'sample.txt');
    expect(inner.opened, isTrue);
    expect(observedDepthInside, 1);
    expect(guardDepth, 0);

    final dir = await wrapped.getDirectoryPath();
    expect(dir, '/tmp/picked');
    expect(guardDepth, 0);
  });
}
