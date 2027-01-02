package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func seedFlutterSSOTRepo(t *testing.T, dir string) {
	t.Helper()
	writeTestFile(t, dir, "fw-app.json", `{
  "type": "desktop-app",
  "id": "demo-app",
  "name": "Demo App",
  "versionSource": "release.json",
  "package": {
    "windowsExecutable": "demo_app.exe",
    "icon": "assets/icon.svg"
  }
}`)
	writeTestFile(t, dir, "release.json", `{"version": "1.2.3"}`)
	writeTestFile(t, dir, "pubspec.yaml", "name: demo_app\nversion: 1.2.3+4\n")
	writeTestFile(t, dir, "eucli-templates.json", `{
  "schemaVersion": 1,
  "self": { "name": "demo-app", "version": "1.2.3" },
  "templates": { "eucli-repo-base": "0.1.0" }
}`)
	writeTestFile(t, dir, "lib/main.dart", "void main() {}\n")
}

func TestVerifySSOTFailsLoudlyWhenFewerThanTwoManifests(t *testing.T) {
	t.Run("zero manifests fails with SSOT-03", func(t *testing.T) {
		dir := t.TempDir()
		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected exit 1 when checked=0, got %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "SSOT-03") {
			t.Fatalf("expected SSOT-03 finding when checked=0, got:\n%s", stderr.String())
		}
	})

	t.Run("single manifest fails with SSOT-03", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, dir, "release.json", `{"version": "0.7.0"}`)
		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir, "--json"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected exit 1 when checked=1, got %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
		var rep ssotReport
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
		}
		if rep.Passed || rep.Status != "failed" || len(rep.Checked) != 1 {
			t.Fatalf("expected failed report with checked=1, got: %+v", rep)
		}
		if len(rep.Findings) == 0 || rep.Findings[0].RuleID != "SSOT-03" {
			t.Fatalf("expected SSOT-03 finding, got: %+v", rep.Findings)
		}
	})
}

func TestVerifySSOTFlutterVersionAndIdentityPass(t *testing.T) {
	t.Run("template repo with all four manifests passes cleanly without template notice", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)

		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
		if strings.Contains(stdout.String(), "模板基线提示") {
			t.Fatalf("finalized Flutter SSOT check must not print template baseline notice:\n%s", stdout.String())
		}

		stdout.Reset()
		stderr.Reset()
		code = run([]string{"--root", dir, "--json"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("expected --json exit 0, got %d (stderr=%q)", code, stderr.String())
		}
		var rep ssotReport
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
		}
		if !rep.Passed || rep.Status != "passed" || rep.Version != "1.2.3" || len(rep.Checked) != 3 {
			t.Fatalf("unexpected report: %+v", rep)
		}
		if len(rep.Identities) < 3 {
			t.Fatalf("expected identity sources for fw-app/pubspec/eucli-templates, got: %+v", rep.Identities)
		}
	})

	t.Run("downstream non-template Flutter app without eucli-templates self passes", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)
		writeTestFile(t, dir, "eucli-templates.json", `{
  "schemaVersion": 1,
  "templates": { "eucli-repo-base": "0.1.0", "v5-reference-app-flutter": "0.1.0" }
}`)
		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir, "--json"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
		var rep ssotReport
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if !rep.Passed || rep.Version != "1.2.3" || len(rep.Checked) != 2 {
			t.Fatalf("expected 2 checked manifests (release.json + pubspec.yaml), got: %+v", rep)
		}
	})
}

func TestVerifySSOTFlutterIdentityAndMissingManifestFailures(t *testing.T) {
	t.Run("rejects pubspec.yaml version drift against release.json", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)
		writeTestFile(t, dir, "pubspec.yaml", "name: demo_app\nversion: 1.2.4+5\n")

		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "SSOT-02") {
			t.Fatalf("expected exit 1 + SSOT-02, got code=%d stderr=%s", code, stderr.String())
		}
	})

	t.Run("rejects fw-app.json id mismatch against eucli-templates.json self.name", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)
		writeTestFile(t, dir, "eucli-templates.json", `{
  "schemaVersion": 1,
  "self": { "name": "wrong-id", "version": "1.2.3" },
  "templates": {}
}`)
		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "SSOT-04") {
			t.Fatalf("expected exit 1 + SSOT-04 for self.name drift, got code=%d stderr=%s", code, stderr.String())
		}
	})

	t.Run("rejects fw-app.json windowsExecutable mismatch against pubspec.yaml name", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)
		writeTestFile(t, dir, "pubspec.yaml", "name: drifted_pkg\nversion: 1.2.3+4\n")

		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "SSOT-04") {
			t.Fatalf("expected exit 1 + SSOT-04 for pubspec name drift, got code=%d stderr=%s", code, stderr.String())
		}
	})

	t.Run("rejects missing release.json referenced by fw-app.json versionSource", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)
		if err := os.Remove(filepath.Join(dir, "release.json")); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "SSOT-03") {
			t.Fatalf("expected exit 1 + SSOT-03 for missing versionSource release.json, got code=%d stderr=%s", code, stderr.String())
		}
	})

	t.Run("rejects missing pubspec.yaml when fw-app.json and lib/ exist", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)
		if err := os.Remove(filepath.Join(dir, "pubspec.yaml")); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "SSOT-03") {
			t.Fatalf("expected exit 1 + SSOT-03 for missing pubspec.yaml, got code=%d stderr=%s", code, stderr.String())
		}
	})

	t.Run("rejects pubspec.yaml missing version field alongside fw-app.json even when other manifests match", func(t *testing.T) {
		dir := t.TempDir()
		seedFlutterSSOTRepo(t, dir)
		writeTestFile(t, dir, "pubspec.yaml", "name: demo_app\ndescription: no version line\n")

		var stdout, stderr bytes.Buffer
		code := run([]string{"--root", dir}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "SSOT-01") || !strings.Contains(stderr.String(), "pubspec.yaml") {
			t.Fatalf("expected exit 1 + SSOT-01 referencing pubspec.yaml, got code=%d stderr=%s", code, stderr.String())
		}
	})
}

func TestVerifySSOTMultiManifestAllMatchPasses(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "eucli-templates.json", `{"schemaVersion":1,"self":{"name":"multi","version":"1.2.3"},"templates":{}}`)
	writeTestFile(t, dir, "version.json", `{"version":"1.2.3"}`)
	writeTestFile(t, dir, "release.json", `{"version":"1.2.3"}`)
	writeTestFile(t, dir, "package.json", `{"name":"multi","version":"1.2.3"}`)
	writeTestFile(t, dir, "src-tauri/tauri.conf.json", `{"version":"1.2.3"}`)
	writeTestFile(t, dir, "src-tauri/tauri.conf.dev.json", `{"version":"1.2.3"}`)
	writeTestFile(t, dir, "src-tauri/Cargo.toml", "[package]\nname = \"app\"\nversion = \"1.2.3\"\n\n[dependencies]\nserde = { version = \"1.0\" }\n")
	writeTestFile(t, dir, "Cargo.toml", "[package]\nname = \"root\"\nversion = '1.2.3'\n\n[workspace.dependencies]\ntokio = { version = \"1.40\" }\n")
	writeTestFile(t, dir, "pyproject.toml", "[project]\nname = \"pyapp\"\nversion = \"1.2.3\"\n\n[tool.poetry]\nversion = \"9.9.9\"\n")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--root", dir, "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q stdout=%q)", code, stderr.String(), stdout.String())
	}
	var rep ssotReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	if !rep.Passed || rep.Version != "1.2.3" || len(rep.Checked) != 9 {
		t.Fatalf("expected 9 matching manifests at 1.2.3, got %+v", rep)
	}
}

func TestVerifySSOTMismatchFailsExit1(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "package.json", `{"name":"demo","version":"1.0.0"}`)
	writeTestFile(t, dir, "src-tauri/Cargo.toml", "[package]\nname = \"demo\"\nversion = \"1.0.1\"\n")
	writeTestFile(t, dir, "src-tauri/tauri.conf.json", `{"version":"1.0.0"}`)

	var stdout, stderr bytes.Buffer
	code := run([]string{"--root", dir}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit 1 on mismatch, got %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout on failure, got stdout=%q", stdout.String())
	}
	errOut := stderr.String()
	for _, want := range []string{"SSOT-02", "package.json", "1.0.0", "src-tauri/Cargo.toml", "1.0.1"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("expected mismatch report to contain %q, got:\n%s", want, errOut)
		}
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--root", dir, "--json"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit 1 for --json mismatch, got %d (stderr=%q)", code, stderr.String())
	}
	var rep ssotReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	if rep.Passed || rep.Status != "failed" || len(rep.Findings) == 0 || len(rep.Checked) != 3 {
		t.Fatalf("unexpected JSON mismatch report: %+v", rep)
	}
}

func TestVerifySSOTTOMLSectionAwarenessAndWorkspaceInheritance(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "package.json", `{"private":true}`)
	writeTestFile(t, dir, "Cargo.toml", `
[workspace]
members = ["crates/a"]

[workspace.dependencies]
serde = { version = "1.0.200" }
version = "9.9.9"

[dependencies]
version = "8.8.8"
`)
	writeTestFile(t, dir, "src-tauri/Cargo.toml", `
[package]
name = "ws-member"
version.workspace = true
description = """
[package]
version = "7.7.7"
"""

[dependencies]
tauri = { version = "2.13" }
`)
	writeTestFile(t, dir, "pyproject.toml", `
[tool.ruff]
line-length = 100

[project]
name = "py-pkg"
version = "3.1.4"
description = '''
[project]
version = "0.0.1"
'''

[project.dependencies]
version = "0.0.2"
`)
	writeTestFile(t, dir, "version.json", `{"version":"3.1.4"}`)

	var stdout, stderr bytes.Buffer
	code := run([]string{"--root", dir, "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q stdout=%q)", code, stderr.String(), stdout.String())
	}
	var rep ssotReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !rep.Passed || rep.Version != "3.1.4" || len(rep.Checked) != 2 {
		t.Fatalf("expected only version.json and pyproject.toml [project].version, got %+v", rep)
	}
}

func TestVerifySSOTMalformedManifestFailFast(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		content string
	}{
		{name: "broken json", file: "package.json", content: `{"version": "1.0.0"`},
		{name: "non-object json", file: "version.json", content: `["1.0.0"]`},
		{name: "non-string version", file: "release.json", content: `{"version": 123}`},
		{name: "broken fw-app.json", file: "fw-app.json", content: `{"id": 123}`},
		{name: "broken self in templates", file: "eucli-templates.json", content: `{"schemaVersion":1,"self":"oops"}`},
		{name: "broken toml header", file: "Cargo.toml", content: "[package\nversion = \"1.0.0\"\n"},
		{name: "unclosed toml string", file: "src-tauri/Cargo.toml", content: "[package]\nversion = \"1.0.0\n"},
		{name: "non-string toml version", file: "pyproject.toml", content: "[project]\nversion = 123\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, dir, tc.file, tc.content)
			var stdout, stderr bytes.Buffer
			code := run([]string{"--root", dir}, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("expected exit 1 for %s, got %d (stdout=%q stderr=%q)", tc.name, code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stderr.String(), "SSOT-01") || !strings.Contains(stderr.String(), tc.file) {
				t.Fatalf("expected SSOT-01 finding referencing %s, got:\n%s", tc.file, stderr.String())
			}
		})
	}
}

func TestVerifySSOTFlagsAndSelfRepoPass(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("expected exit 0 on --help, got %d (stderr=%q)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "verify-ssot") || !strings.Contains(stdout.String(), "-root") {
		t.Fatalf("unexpected help output:\n%s", stdout.String())
	}

	for _, badArgs := range [][]string{
		{"--unknown"},
		{"extra-arg"},
		{"--root", filepath.Join(t.TempDir(), "does-not-exist")},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := run(badArgs, &stdout, &stderr); code != 2 {
			t.Fatalf("expected exit 2 for %v, got %d (stdout=%q stderr=%q)", badArgs, code, stdout.String(), stderr.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--root", "../../..", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("expected self-repo pass, got %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	var rep ssotReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid self-repo JSON: %v\n%s", err, stdout.String())
	}
	minChecked := 2
	if rawTpl, err := os.ReadFile(filepath.Join("..", "..", "..", "eucli-templates.json")); err == nil {
		var tplMeta struct {
			Self *struct {
				Version string `json:"version"`
			} `json:"self"`
		}
		if json.Unmarshal(rawTpl, &tplMeta) == nil && tplMeta.Self != nil && strings.TrimSpace(tplMeta.Self.Version) != "" {
			minChecked = 3
		}
	}
	if !rep.Passed || rep.Status != "passed" || len(rep.Checked) < minChecked {
		t.Fatalf("expected self-repo to pass with >=%d version manifests, got: %+v", minChecked, rep)
	}
}
