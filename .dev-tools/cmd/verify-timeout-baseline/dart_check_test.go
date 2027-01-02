package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDartTimeoutAntiPatternDetection(t *testing.T) {
	writeDart := func(t *testing.T, root, rel, code string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("allows named constants configurable fields and Duration.zero", func(t *testing.T) {
		root := t.TempDir()
		writeDart(t, root, "lib/net.dart", `import 'dart:async';
import 'dart:io';

const kReqTimeout = Duration(seconds: 2);

class Worker {
  Worker(this.focusHideDelay);
  final Duration focusHideDelay;

  Future<void> run(Future<void> f) async {
    final client = HttpClient()
      ..connectionTimeout = kReqTimeout
      ..idleTimeout = kReqTimeout;
    client.close();
    Timer(focusHideDelay, () {});
    Timer.run(() {});
    await f.timeout(kReqTimeout);
    await Future<void>.delayed(Duration.zero);
  }
}
`)
		stats, findings := auditRepoTimeoutBaseline(root)
		if stats.DartFiles != 1 || len(findings) != 0 {
			t.Fatalf("expected 1 dart file & 0 findings, got stats=%+v findings=%+v", stats, findings)
		}
	})

	t.Run("rejects all hardcoded Dart timeout and delay anti-patterns", func(t *testing.T) {
		badCases := []struct {
			name     string
			code     string
			wantLine int
		}{
			{
				name:     "inline timeout literal",
				code:     "Future<void> run(Future<void> f) => f.timeout(const Duration(seconds: 5));\n",
				wantLine: 1,
			},
			{
				name: "multiline timeout literal",
				code: `Future<void> run(Future<void> f) {
  return f.timeout(
    const Duration(seconds: 5),
  );
}
`,
				wantLine: 2,
			},
			{
				name:     "Timer with inline Duration",
				code:     "void f() {\n  Timer(const Duration(milliseconds: 250), () {});\n}\n",
				wantLine: 2,
			},
			{
				name:     "Timer.periodic with inline Duration",
				code:     "void f() {\n  Timer.periodic(\n    const Duration(seconds: 10),\n    (_) {},\n  );\n}\n",
				wantLine: 2,
			},
			{
				name:     "Future.delayed with inline Duration",
				code:     "Future<void> f() => Future.delayed(Duration(milliseconds: 300));\n",
				wantLine: 1,
			},
			{
				name:     "Future with nested generic type arguments delayed",
				code:     "Future<Map<String, int>> f() => Future<Map<String, int>>.delayed(const Duration(seconds: 2), () => {});\n",
				wantLine: 1,
			},
			{
				name: "Future with deeply nested generic type arguments multiline delayed",
				code: `Future<List<Map<String, Object?>>> f() {
  return Future<List<Map<String, Object?>>>.delayed(
    const Duration(milliseconds: 200),
    () => const [],
  );
}
`,
				wantLine: 2,
			},
			{
				name: "Dio connectTimeout named arg",
				code: `BaseOptions build() => BaseOptions(
  connectTimeout: const Duration(seconds: 10),
);
`,
				wantLine: 2,
			},
			{
				name: "Dio receiveTimeout named arg multiline",
				code: `BaseOptions build() => BaseOptions(
  receiveTimeout:
      Duration(seconds: 15),
);
`,
				wantLine: 2,
			},
			{
				name:     "Dio sendTimeout assignment",
				code:     "void cfg(dynamic opts) {\n  opts.sendTimeout = const Duration(seconds: 8);\n}\n",
				wantLine: 2,
			},
			{
				name:     "HttpClient connectionTimeout cascade",
				code:     "HttpClient mk() => HttpClient()..connectionTimeout = const Duration(seconds: 5);\n",
				wantLine: 1,
			},
			{
				name:     "HttpClient idleTimeout assignment",
				code:     "void cfg(HttpClient c) {\n  c.idleTimeout = Duration(seconds: 30);\n}\n",
				wantLine: 2,
			},
			{
				name:     "real timeout inside non-raw string interpolation",
				code:     "Future<String> f(Future<String> p) async => '${await p.timeout(Duration(seconds: 3))}';\n",
				wantLine: 1,
			},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				writeDart(t, root, "lib/bad.dart", tc.code)
				_, findings := auditRepoTimeoutBaseline(root)
				if len(findings) != 1 || findings[0].RuleID != "AP-01" {
					t.Fatalf("expected 1 AP-01 finding for %s, got: %+v", tc.name, findings)
				}
				if findings[0].Line != tc.wantLine {
					t.Fatalf("expected finding on line %d for %s, got line %d (%+v)", tc.wantLine, tc.name, findings[0].Line, findings[0])
				}
			})
		}
	})

	t.Run("ignores patterns inside strings raw strings triple quotes and comments", func(t *testing.T) {
		root := t.TempDir()
		writeDart(t, root, "lib/docs.dart", `// Avoid Timer.periodic(Duration(seconds: 5), (_) {}) in production.
/* Block comment with nested /* Timer(Duration(seconds: 1), () {}) */
   Future.delayed(const Duration(seconds: 2))
   connectTimeout: Duration(seconds: 3)
*/
const s1 = 'Timer.periodic(const Duration(seconds: 5), (_) {})';
const s2 = "f.timeout(const Duration(seconds: 5))";
const s3 = r'HttpClient()..connectionTimeout = Duration(seconds: 5)';
const s4 = r"BaseOptions(receiveTimeout: Duration(seconds: 5))";
const s5 = '''
  Future.delayed(
    const Duration(seconds: 1),
  )
''';
const s6 = """
  opts.sendTimeout = Duration(seconds: 10);
""";
const s7 = r'''
  c.idleTimeout = Duration(seconds: 15);
''';
const s8 = r"""
  Timer(Duration(milliseconds: 200), () {});
""";
`)
		stats, findings := auditRepoTimeoutBaseline(root)
		if stats.DartFiles != 1 || len(findings) != 0 {
			t.Fatalf("expected 0 false positives in strings/comments, got stats=%+v findings=%+v", stats, findings)
		}
	})

	t.Run("supports structured exemption comment with non-empty reason and rejects empty reason", func(t *testing.T) {
		root := t.TempDir()
		writeDart(t, root, "lib/ui_debounce.dart", `import 'dart:async';

void debounce(void Function() cb) {
  // timeout-baseline: allow (UI search box debounce timer)
  Timer(const Duration(milliseconds: 180), cb);
  Timer(const Duration(milliseconds: 240), cb); // timeout-baseline: allow (tooltip fade animation)
  Future<void>.delayed(
    const Duration(milliseconds: 50), // timeout-baseline: allow (frame settle animation)
    cb,
  );
}
`)
		_, findings := auditRepoTimeoutBaseline(root)
		if len(findings) != 0 {
			t.Fatalf("expected valid structured exemption comments to pass, got: %+v", findings)
		}

		for _, badComment := range []string{
			"// timeout-baseline: allow",
			"// timeout-baseline: allow ()",
			"// timeout-baseline: allow (   )",
		} {
			t.Run("rejects-"+badComment, func(t *testing.T) {
				badRoot := t.TempDir()
				writeDart(t, badRoot, "lib/bad_exempt.dart", badComment+"\nvoid f() { Timer(const Duration(milliseconds: 100), () {}); }\n")
				_, got := auditRepoTimeoutBaseline(badRoot)
				if len(got) != 1 || got[0].RuleID != "AP-01" {
					t.Fatalf("expected AP-01 for invalid exemption %q, got: %+v", badComment, got)
				}
			})
		}
	})

	t.Run("enforces monotonic legacy timeout ratchet and zero tolerance on fast_window", func(t *testing.T) {
		prev := legacyDartTimeoutRatchet
		t.Cleanup(func() { legacyDartTimeoutRatchet = prev })

		legacyDartTimeoutRatchet = map[string]int{
			"lib/legacy_sample.dart": 1,
		}

		// Legacy file within ratchet passes; growing by +1 immediately fails with AP-01.
		rootOk := t.TempDir()
		writeDart(t, rootOk, "lib/legacy_sample.dart", "void f() {\n  Timer(const Duration(seconds: 1), () {});\n}\n")
		if stats, got := auditRepoTimeoutBaseline(rootOk); stats.DartFiles != 1 || len(got) != 0 {
			t.Fatalf("expected ratcheted file at limit to pass, got stats=%+v findings=%+v", stats, got)
		}

		rootGrow := t.TempDir()
		writeDart(t, rootGrow, "lib/legacy_sample.dart", "void f() {\n  Timer(const Duration(seconds: 1), () {});\n  Timer(const Duration(seconds: 2), () {});\n}\n")
		if _, got := auditRepoTimeoutBaseline(rootGrow); len(got) != 2 || got[0].RuleID != "AP-01" {
			t.Fatalf("expected ratcheted file overflow to fail with AP-01, got: %+v", got)
		}

		// lib/fast_window/ always has strict zero tolerance.
		rootFW := t.TempDir()
		writeDart(t, rootFW, "lib/fast_window/probe.dart", "void f() {\n  Timer(const Duration(milliseconds: 50), () {});\n}\n")
		if _, got := auditRepoTimeoutBaseline(rootFW); len(got) != 1 || got[0].RuleID != "AP-01" {
			t.Fatalf("expected lib/fast_window/ to reject any inline Duration, got: %+v", got)
		}
	})
}
