import 'package:flutter_test/flutter_test.dart';
import 'package:pica_comic/fast_window/fw_args.dart';

void main() {
  group('FwArgs.parse', () {
    test('uses standalone defaults when no --fw-* args are given', () {
      final args = FwArgs.parse(const []);
      expect(args.launched, isFalse);
      expect(args.action, 'toggle');
      expect(args.mode, 'default');
      expect(args.command, isNull);
      expect(args.x, isNull);
      expect(args.y, isNull);
      expect(args.width, isNull);
      expect(args.height, isNull);
    });

    test('parses full host launch arguments accurately', () {
      final args = FwArgs.parse(const [
        '--instance',
        'dev-a',
        '--fw-launched',
        '--fw-action',
        'hide',
        '--fw-mode',
        'top',
        '--fw-command',
        'open-home',
        '--fw-x',
        '-120',
        '--fw-y',
        '64',
        '--fw-width',
        '1280',
        '--fw-height',
        '800',
      ]);
      expect(args.launched, isTrue);
      expect(args.action, 'hide');
      expect(args.mode, 'top');
      expect(args.command, 'open-home');
      expect(args.x, -120);
      expect(args.y, 64);
      expect(args.width, 1280);
      expect(args.height, 800);
    });

    test('ignores invalid action/mode/non-positive dimensions and flag-like commands', () {
      final args = FwArgs.parse(const [
        '--fw-action',
        'weird',
        '--fw-mode',
        'invalid',
        '--fw-command',
        '--fw-launched',
        '--fw-width',
        '0',
        '--fw-height',
        '-10',
      ]);
      expect(args.launched, isTrue);
      expect(args.action, 'toggle');
      expect(args.mode, 'default');
      expect(args.command, isNull);
      expect(args.width, isNull);
      expect(args.height, isNull);
    });
  });
}
