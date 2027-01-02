package main

import (
	"testing"
)

func TestDartLayerIsolationRule(t *testing.T) {
	t.Run("passes/sibling-fast-window-and-external-packages", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, "pubspec.yaml", "name: app\nversion: 0.1.0\n")
		writeMiniFile(t, root, "lib/main.dart", "void main() {}\n")
		writeMiniFile(t, root, "lib/page/foo.dart", "class Foo {}\n")
		writeMiniFile(t, root, "lib/store/x.dart", "class Store {}\n")
		writeMiniFile(t, root, "lib/fast_window/fs_atomic.dart", "void write() {}\n")
		writeMiniFile(t, root, "lib/fast_window/sub/helper.dart", `import 'dart:async';
import 'package:window_manager/window_manager.dart';
import 'package:app/fast_window/fs_atomic.dart';
import '../fs_atomic.dart';
// import '../page/foo.dart';
/* import 'package:app/main.dart'; */
/* outer
  /* inner */
import '../page/foo.dart';
*/
void ok() {}
`)
		if findings := checkDartLayerIsolation(root); len(findings) != 0 {
			t.Fatalf("expected 0 ISO-04 findings for valid fast_window imports, got: %+v", findings)
		}

		// A real forbidden import immediately AFTER a nested block comment must still be caught!
		rootAfter := seedValidMiniRepo(t)
		writeMiniFile(t, rootAfter, "pubspec.yaml", "name: app\nversion: 0.1.0\n")
		writeMiniFile(t, rootAfter, "lib/page/foo.dart", "class Foo {}\n")
		writeMiniFile(t, rootAfter, "lib/fast_window/after_nested.dart", "/* outer /* inner */ */\nimport '../page/foo.dart';\n")
		assertHitsRule(t, rootAfter, "ISO-04")
	})

	t.Run("rejects/relative-and-package-imports-to-sibling-dirs-and-main", func(t *testing.T) {
		cases := []struct {
			name        string
			withPubspec bool
			fileRel     string
			importStmt  string
		}{
			{
				name:        "relative sibling ../page/foo.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import '../page/foo.dart';\n",
			},
			{
				name:        "relative sibling ../store/x.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import '../store/x.dart';\n",
			},
			{
				name:        "relative sibling ../fluent/theme.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import '../fluent/theme.dart';\n",
			},
			{
				name:        "relative sibling ../network/client.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import '../network/client.dart';\n",
			},
			{
				name:        "relative ../main.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import '../main.dart';\n",
			},
			{
				name:        "nested relative ../../page/foo.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/sub/bad.dart",
				importStmt:  "import '../../page/foo.dart';\n",
			},
			{
				name:        "nested relative ../../main.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/sub/bad.dart",
				importStmt:  "import '../../main.dart';\n",
			},
			{
				name:        "package:app/store/x.dart with pubspec",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import 'package:app/store/x.dart';\n",
			},
			{
				name:        "package:app/main.dart with pubspec",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import 'package:app/main.dart';\n",
			},
			{
				name:        "package:app/store/x.dart via dynamic sibling discovery without pubspec",
				withPubspec: false,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import 'package:app/store/x.dart';\n",
			},
			{
				name:        "package:app/main.dart without pubspec",
				withPubspec: false,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "import 'package:app/main.dart';\n",
			},
			{
				name:        "re-exporting ../page/foo.dart",
				withPubspec: true,
				fileRel:     "lib/fast_window/bad.dart",
				importStmt:  "export '../page/foo.dart';\n",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				root := seedValidMiniRepo(t)
				if tc.withPubspec {
					writeMiniFile(t, root, "pubspec.yaml", "name: app\nversion: 0.1.0\n")
				}
				writeMiniFile(t, root, "lib/main.dart", "void main() {}\n")
				writeMiniFile(t, root, "lib/page/foo.dart", "class Foo {}\n")
				writeMiniFile(t, root, "lib/store/x.dart", "class Store {}\n")
				writeMiniFile(t, root, "lib/fluent/theme.dart", "class Theme {}\n")
				writeMiniFile(t, root, "lib/network/client.dart", "class Client {}\n")
				writeMiniFile(t, root, tc.fileRel, tc.importStmt)
				assertHitsRule(t, root, "ISO-04")
			})
		}
	})
}
