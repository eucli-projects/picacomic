package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func validWorkflowYAML() string {
	return `name: Sample
jobs:
  build:
    runs-on: windows-latest
    steps:
      - name: Setup Flutter
        id: flutter
        uses: subosito/flutter-action@v2
        with:
          flutter-version: '3.47.6'
          channel: stable
          cache: true
          cache-key: 'flutter-:os:-:channel:-:version:-:arch:-:hash:'
      - name: Setup Go
        id: setup-go
        uses: actions/setup-go@v7
        with:
          go-version: '^1.24.0'
          cache: false
      - name: Configure Go build cache
        shell: pwsh
        run: |
          $goCache = Join-Path $env:RUNNER_TEMP "go-build-cache"
          Add-Content -Path $env:GITHUB_ENV -Value "GOCACHE=$goCache"
      - name: Cache Go build cache
        uses: actions/cache@v5
        with:
          path: ${{ runner.temp }}\go-build-cache
          key: ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-${{ hashFiles('.dev-tools/**/*.go', '.dev-tools/go.mod') }}
          restore-keys: |
            ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-
      - name: Detect MSVC
        id: msvc
        shell: pwsh
        run: |
          Add-Content -Path $env:GITHUB_OUTPUT -Value "fingerprint=vs18-msvc14.52"
      - name: Cache Windows native build
        uses: actions/cache@v5
        with:
          path: |
            build/windows/x64
            windows/flutter/ephemeral/*
            !windows/flutter/ephemeral/.plugin_symlinks
            .dart_tool/flutter_build
          key: ${{ runner.os }}-flutter-win-build-${{ steps.flutter.outputs.VERSION }}-${{ steps.msvc.outputs.fingerprint }}-${{ hashFiles('**/pubspec.lock', 'windows/CMakeLists.txt', 'windows/runner/CMakeLists.txt', 'windows/flutter/CMakeLists.txt', 'windows/flutter/generated_plugins.cmake') }}
`
}

func validSplitCIWorkflowYAML() string {
	return `name: CI
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - name: Setup Flutter
        id: flutter
        uses: subosito/flutter-action@v2
        with:
          flutter-version: '3.47.6'
          channel: stable
          cache: true
          cache-key: 'flutter-:os:-:channel:-:version:-:arch:-:hash:'
      - name: Restore Pub cache fallback
        if: steps.flutter.outputs.PUB-CACHE-HIT != 'true'
        uses: actions/cache/restore@v5
        with:
          path: ${{ steps.flutter.outputs.PUB-CACHE-PATH }}
          key: ${{ steps.flutter.outputs.PUB-CACHE-KEY }}-${{ hashFiles('**/pubspec.lock') }}
          restore-keys: |
            ${{ steps.flutter.outputs.PUB-CACHE-KEY }}-
      - name: Setup Go
        id: setup-go
        uses: actions/setup-go@v7
        with:
          go-version: '^1.24.0'
          cache: false
      - name: Configure Go build cache
        shell: bash
        run: |
          echo "GOCACHE=${RUNNER_TEMP}/go-build-cache" >> "$GITHUB_ENV"
      - name: Cache Go build cache
        uses: actions/cache@v5
        with:
          path: ${{ runner.temp }}/go-build-cache
          key: ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-${{ hashFiles('.dev-tools/**/*.go', '.dev-tools/go.mod') }}
          restore-keys: |
            ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-
  package-and-verify-windows:
    runs-on: windows-latest
    timeout-minutes: 25
    steps:
      - name: Setup Flutter
        id: flutter
        uses: subosito/flutter-action@v2
        with:
          flutter-version: '3.47.6'
          channel: stable
          cache: true
          cache-key: 'flutter-:os:-:channel:-:version:-:arch:-:hash:'
      - name: Restore Pub cache fallback
        if: steps.flutter.outputs.PUB-CACHE-HIT != 'true'
        uses: actions/cache/restore@v5
        with:
          path: ${{ steps.flutter.outputs.PUB-CACHE-PATH }}
          key: ${{ steps.flutter.outputs.PUB-CACHE-KEY }}-${{ hashFiles('**/pubspec.lock') }}
          restore-keys: |
            ${{ steps.flutter.outputs.PUB-CACHE-KEY }}-
      - name: Setup Go
        id: setup-go
        uses: actions/setup-go@v7
        with:
          go-version: '^1.24.0'
          cache: false
      - name: Configure Go build cache
        shell: pwsh
        run: |
          $goCache = Join-Path $env:RUNNER_TEMP "go-build-cache"
          Add-Content -Path $env:GITHUB_ENV -Value "GOCACHE=$goCache"
      - name: Cache Go build cache
        uses: actions/cache@v5
        with:
          path: ${{ runner.temp }}\go-build-cache
          key: ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-${{ hashFiles('.dev-tools/**/*.go', '.dev-tools/go.mod') }}
          restore-keys: |
            ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-
      - name: Detect MSVC
        id: msvc
        shell: pwsh
        run: |
          Add-Content -Path $env:GITHUB_OUTPUT -Value "fingerprint=vs18-msvc14.52"
      - name: Cache Windows native build
        uses: actions/cache@v5
        with:
          path: |
            build/windows/x64
            windows/flutter/ephemeral/*
            !windows/flutter/ephemeral/.plugin_symlinks
            .dart_tool/flutter_build
          key: ${{ runner.os }}-flutter-win-build-${{ steps.flutter.outputs.VERSION }}-${{ steps.msvc.outputs.fingerprint }}-${{ hashFiles('**/pubspec.lock', 'windows/CMakeLists.txt', 'windows/runner/CMakeLists.txt', 'windows/flutter/CMakeLists.txt', 'windows/flutter/generated_plugins.cmake') }}
`
}

func validSplitReleaseWorkflowYAML() string {
	return `name: Release
jobs:
  resolve-ci-artifact:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - uses: actions/checkout@v7
      - run: echo "reused=false" >> "$GITHUB_OUTPUT"
  build:
    needs: resolve-ci-artifact
    runs-on: windows-latest
    timeout-minutes: 25
    steps:
      - name: Setup Flutter
        id: flutter
        uses: subosito/flutter-action@v2
        with:
          flutter-version: '3.47.6'
          channel: stable
          cache: true
          cache-key: 'flutter-:os:-:channel:-:version:-:arch:-:hash:'
      - name: Restore Pub cache fallback
        if: steps.flutter.outputs.PUB-CACHE-HIT != 'true'
        uses: actions/cache/restore@v5
        with:
          path: ${{ steps.flutter.outputs.PUB-CACHE-PATH }}
          key: ${{ steps.flutter.outputs.PUB-CACHE-KEY }}-${{ hashFiles('**/pubspec.lock') }}
          restore-keys: |
            ${{ steps.flutter.outputs.PUB-CACHE-KEY }}-
      - name: Setup Go
        id: setup-go
        uses: actions/setup-go@v7
        with:
          go-version: '^1.24.0'
          cache: false
      - name: Configure Go build cache
        shell: pwsh
        run: |
          $goCache = Join-Path $env:RUNNER_TEMP "go-build-cache"
          Add-Content -Path $env:GITHUB_ENV -Value "GOCACHE=$goCache"
      - name: Cache Go build cache
        uses: actions/cache@v5
        with:
          path: ${{ runner.temp }}\go-build-cache
          key: ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-${{ hashFiles('.dev-tools/**/*.go', '.dev-tools/go.mod') }}
          restore-keys: |
            ${{ runner.os }}-go-build-${{ steps.setup-go.outputs.go-version }}-
      - name: Detect MSVC
        id: msvc
        shell: pwsh
        run: |
          Add-Content -Path $env:GITHUB_OUTPUT -Value "fingerprint=vs18-msvc14.52"
      - name: Cache Windows native build
        uses: actions/cache@v5
        with:
          path: |
            build/windows/x64
            windows/flutter/ephemeral/*
            !windows/flutter/ephemeral/.plugin_symlinks
            .dart_tool/flutter_build
          key: ${{ runner.os }}-flutter-win-build-${{ steps.flutter.outputs.VERSION }}-${{ steps.msvc.outputs.fingerprint }}-${{ hashFiles('**/pubspec.lock', 'windows/CMakeLists.txt', 'windows/runner/CMakeLists.txt', 'windows/flutter/CMakeLists.txt', 'windows/flutter/generated_plugins.cmake') }}
  publish:
    needs: [resolve-ci-artifact, build]
    uses: eucli-projects/fast-window-release-workflows/.github/workflows/release-fw-app.yml@main
`
}

func writeFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedTrackedHashInputs(t *testing.T, root string) {
	t.Helper()
	for _, rel := range []string{
		".dev-tools/go.mod",
		"windows/CMakeLists.txt",
		"windows/runner/CMakeLists.txt",
		"windows/flutter/CMakeLists.txt",
		"windows/flutter/generated_plugins.cmake",
	} {
		writeFixtureFile(t, root, rel, "# fixture\n")
	}
}

func seedWorkflowPair(t *testing.T, ciContent, releaseContent string) string {
	t.Helper()
	root := t.TempDir()
	writeFixtureFile(t, root, ".github/workflows/ci.yml", ciContent)
	writeFixtureFile(t, root, ".github/workflows/release.yml", releaseContent)
	seedTrackedHashInputs(t, root)
	return root
}

func assertHasRule(t *testing.T, root, wantRule string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run([]string{"--root", root, "--json"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit 1 for %s, got %d\nstdout=%s\nstderr=%s", wantRule, code, stdout.String(), stderr.String())
	}
	var rep buildCacheReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	for _, f := range rep.Findings {
		if f.RuleID == wantRule {
			return
		}
	}
	t.Fatalf("expected rule %s in findings, got: %+v", wantRule, rep.Findings)
}

func TestSelfRepoBuildCacheAndCLIBehavior(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("expected --help exit 0, got %d", code)
	}
	if !strings.Contains(stdout.String(), "verify-build-cache") {
		t.Fatalf("unexpected help output: %s", stdout.String())
	}

	for _, badArgs := range [][]string{{"--unknown"}, {"extra-pos"}, {"--root", filepath.Join(t.TempDir(), "missing")}} {
		stdout.Reset()
		stderr.Reset()
		if code := run(badArgs, &stdout, &stderr); code != 2 {
			t.Fatalf("args %v expected exit 2, got %d", badArgs, code)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--root", "../../.."}, &stdout, &stderr); code != 0 {
		t.Fatalf("repo itself must pass human mode (code=%d): %s %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "[verify-build-cache] PASS") {
		t.Fatalf("unexpected human PASS output: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--root", "../../..", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("repo itself must pass JSON mode (code=%d):\n%s\n%s", code, stdout.String(), stderr.String())
	}
	var rep buildCacheReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	if !rep.Passed || rep.Status != "passed" || len(rep.Findings) != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestMultiJobSplitWorkflowPassAndMismatchFail(t *testing.T) {
	t.Run("split Linux+Windows CI paired with resolve+build+publish Release passes", func(t *testing.T) {
		root := seedWorkflowPair(t, validSplitCIWorkflowYAML(), validSplitReleaseWorkflowYAML())
		var stdout, stderr bytes.Buffer
		if code := run([]string{"--root", root, "--json"}, &stdout, &stderr); code != 0 {
			t.Fatalf("expected split workflow to pass, got code=%d:\n%s\n%s", code, stdout.String(), stderr.String())
		}
	})

	t.Run("mismatched Windows cache key between split CI and Release fails CACHE-01", func(t *testing.T) {
		rel := strings.ReplaceAll(
			validSplitReleaseWorkflowYAML(),
			"-flutter-win-build-",
			"-flutter-win-build-v2-",
		)
		root := seedWorkflowPair(t, validSplitCIWorkflowYAML(), rel)
		assertHasRule(t, root, "CACHE-01")
	})

	t.Run("linux job Flutter version drift from Windows job fails CACHE-01", func(t *testing.T) {
		ci := strings.Replace(validSplitCIWorkflowYAML(), "flutter-version: '3.47.6'", "flutter-version: '3.47.5'", 1)
		root := seedWorkflowPair(t, ci, validSplitReleaseWorkflowYAML())
		assertHasRule(t, root, "CACHE-01")
	})
}

func TestAntiFakeHitHashFilesLiteralGuard(t *testing.T) {
	t.Run("git repo rejects untracked and gitignored hashFiles literals with CACHE-06", func(t *testing.T) {
		root := seedWorkflowPair(t, validSplitCIWorkflowYAML(), validSplitReleaseWorkflowYAML())
		writeFixtureFile(t, root, ".gitignore", "windows/flutter/generated_plugins.cmake\n")

		runGit := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", args...)
			cmd.Dir = root
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
			}
		}
		runGit("init")
		// Track all literal files EXCEPT windows/flutter/generated_plugins.cmake (which is gitignored!).
		runGit("add", ".gitignore", ".dev-tools/go.mod", "windows/CMakeLists.txt", "windows/runner/CMakeLists.txt", "windows/flutter/CMakeLists.txt", ".github/workflows/ci.yml", ".github/workflows/release.yml")

		assertHasRule(t, root, "CACHE-06")

		// Once removed from .gitignore and tracked in Git, CACHE-06 must pass!
		writeFixtureFile(t, root, ".gitignore", "# empty\n")
		runGit("add", ".gitignore", "windows/flutter/generated_plugins.cmake")
		var stdout, stderr bytes.Buffer
		if code := run([]string{"--root", root, "--json"}, &stdout, &stderr); code != 0 {
			t.Fatalf("expected tracked git repo to pass after tracking file, got %d:\n%s", code, stdout.String())
		}
	})

	t.Run("non-git repo rejects gitignored or missing literal path unless annotated", func(t *testing.T) {
		root := seedWorkflowPair(t, validWorkflowYAML(), validWorkflowYAML())
		writeFixtureFile(t, root, ".gitignore", "windows/flutter/generated_plugins.cmake\n")
		assertHasRule(t, root, "CACHE-06")

		// Explicit annotation documenting file is generated before cache restore allows it.
		annotated := "# cache-generated-before-restore: windows/flutter/generated_plugins.cmake\n" + validWorkflowYAML()
		root2 := seedWorkflowPair(t, annotated, annotated)
		writeFixtureFile(t, root2, ".gitignore", "windows/flutter/generated_plugins.cmake\n")
		var stdout, stderr bytes.Buffer
		if code := run([]string{"--root", root2, "--json"}, &stdout, &stderr); code != 0 {
			t.Fatalf("annotated generated-before-restore path should pass, got %d:\n%s", code, stdout.String())
		}
	})

	t.Run("standalone actions/cache/save@v5 untracked hashFiles literal also triggers CACHE-06", func(t *testing.T) {
		extraSaveStep := `      - name: Save extra cache
        uses: actions/cache/save@v5
        with:
          path: .tmp/extra
          key: ${{ runner.os }}-extra-${{ hashFiles('missing-save-input.lock') }}
`
		ci := validWorkflowYAML() + extraSaveStep
		root := seedWorkflowPair(t, ci, validWorkflowYAML())
		assertHasRule(t, root, "CACHE-06")
	})
}

func TestOptionalRustCacheVerification(t *testing.T) {
	rustValidStep := `      - name: Cache Cargo artifacts
        uses: actions/cache@v5
        with:
          path: |
            ~/.cargo/registry
            ~/.cargo/git
            src-tauri/target
          key: ${{ runner.os }}-cargo-${{ steps.msvc.outputs.fingerprint }}-${{ hashFiles('src-tauri/Cargo.lock') }}
          restore-keys: |
            ${{ runner.os }}-cargo-${{ steps.msvc.outputs.fingerprint }}-
`

	t.Run("Rust repo missing Cargo cache fails CACHE-07", func(t *testing.T) {
		root := seedWorkflowPair(t, validSplitCIWorkflowYAML(), validSplitReleaseWorkflowYAML())
		writeFixtureFile(t, root, "src-tauri/Cargo.toml", "[package]\nname = \"demo\"\n")
		writeFixtureFile(t, root, "src-tauri/Cargo.lock", "# lock\n")
		assertHasRule(t, root, "CACHE-07")
	})

	t.Run("Rust repo with explicit Cargo+target cache keyed on Cargo.lock and MSVC passes", func(t *testing.T) {
		ci := validSplitCIWorkflowYAML() + rustValidStep
		rel := strings.Replace(validSplitReleaseWorkflowYAML(), "  publish:", rustValidStep+"  publish:", 1)
		root := seedWorkflowPair(t, ci, rel)
		writeFixtureFile(t, root, "src-tauri/Cargo.toml", "[package]\nname = \"demo\"\n")
		writeFixtureFile(t, root, "src-tauri/Cargo.lock", "# lock\n")

		var stdout, stderr bytes.Buffer
		if code := run([]string{"--root", root, "--json"}, &stdout, &stderr); code != 0 {
			t.Fatalf("expected valid Rust cache workflow to pass, got %d:\n%s", code, stdout.String())
		}
	})

	t.Run("Rust repo missing Cargo.lock or MSVC fingerprint in key fails CACHE-07", func(t *testing.T) {
		badRustStep := strings.ReplaceAll(rustValidStep, "-${{ steps.msvc.outputs.fingerprint }}", "")
		ci := validSplitCIWorkflowYAML() + badRustStep
		rel := strings.Replace(validSplitReleaseWorkflowYAML(), "  publish:", badRustStep+"  publish:", 1)
		root := seedWorkflowPair(t, ci, rel)
		writeFixtureFile(t, root, "src-tauri/Cargo.toml", "[package]\nname = \"demo\"\n")
		writeFixtureFile(t, root, "src-tauri/Cargo.lock", "# lock\n")
		assertHasRule(t, root, "CACHE-07")
	})

	t.Run("Rust repo with Swatinem/rust-cache passes when CI and Release match", func(t *testing.T) {
		swatinemStep := `      - name: Cache Cargo artifacts
        uses: Swatinem/rust-cache@v2
        with:
          workspaces: src-tauri
          shared-key: rust-tauri-${{ steps.msvc.outputs.fingerprint }}
`
		ci := validSplitCIWorkflowYAML() + swatinemStep
		rel := strings.Replace(validSplitReleaseWorkflowYAML(), "  publish:", swatinemStep+"  publish:", 1)
		root := seedWorkflowPair(t, ci, rel)
		writeFixtureFile(t, root, "src-tauri/Cargo.toml", "[package]\nname = \"demo\"\n")
		writeFixtureFile(t, root, "src-tauri/Cargo.lock", "# lock\n")

		var stdout, stderr bytes.Buffer
		if code := run([]string{"--root", root, "--json"}, &stdout, &stderr); code != 0 {
			t.Fatalf("expected valid Swatinem/rust-cache workflow to pass, got %d:\n%s", code, stdout.String())
		}
	})
}

func TestCommentsDoNotCauseFalsePositivesOrFalseNegatives(t *testing.T) {
	clean := validWorkflowYAML() + "# NOTE: replaced actions/cache@v4 and PUB_CACHE=override\n"
	root := seedWorkflowPair(t, clean, clean)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--root", root, "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("comments should not trigger false positives (code=%d): %s", code, stdout.String())
	}

	commentedOut := strings.ReplaceAll(
		validWorkflowYAML(),
		"!windows/flutter/ephemeral/.plugin_symlinks",
		"# !windows/flutter/ephemeral/.plugin_symlinks",
	)
	root2 := seedWorkflowPair(t, commentedOut, commentedOut)
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--root", root2, "--json"}, &stdout, &stderr); code != 1 {
		t.Fatalf("commented-out exclusion must fail CACHE-03, got %d", code)
	}
}

func TestNegativeProofBuildCacheRules(t *testing.T) {
	cases := []struct {
		name      string
		wantRule  string
		ciMutate  func(string) string
		relMutate func(string) string
		extraFile map[string]string
	}{
		{
			name:     "mismatch between ci and release windows cache path order",
			wantRule: "CACHE-01",
			relMutate: func(s string) string {
				return strings.ReplaceAll(
					s,
					"build/windows/x64\n            windows/flutter/ephemeral/*",
					"windows/flutter/ephemeral/*\n            build/windows/x64",
				)
			},
		},
		{
			name:     "mismatch between ci and release flutter version",
			wantRule: "CACHE-01",
			relMutate: func(s string) string {
				return strings.ReplaceAll(s, "flutter-version: '3.47.6'", "flutter-version: '3.47.5'")
			},
		},
		{
			name:     "mismatch between ci and release flutter channel",
			wantRule: "CACHE-01",
			relMutate: func(s string) string {
				return strings.ReplaceAll(s, "channel: stable", "channel: beta")
			},
		},
		{
			name:     "mismatch between ci and release go-version",
			wantRule: "CACHE-01",
			relMutate: func(s string) string {
				return strings.ReplaceAll(s, "go-version: '^1.24.0'", "go-version: '1.25.0'")
			},
		},
		{
			name:     "flutter pub-cache disabled",
			wantRule: "CACHE-01",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "cache: true", "cache: true\n          pub-cache: false")
			},
		},
		{
			name:     "job name embedded in cache key",
			wantRule: "CACHE-02",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "-go-build-", "-${{ github.job }}-go-build-")
			},
		},
		{
			name:     "workflow name embedded in cache key",
			wantRule: "CACHE-02",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "-flutter-win-build-", "-${{ github.workflow }}-flutter-win-build-")
			},
		},
		{
			name:     "missing flutter step id",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "        id: flutter\n", "")
			},
		},
		{
			name:     "missing setup-go step id",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "        id: setup-go\n", "")
			},
		},
		{
			name:     "missing msvc step id",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "        id: msvc\n", "")
			},
		},
		{
			name:     "missing GOCACHE export to GITHUB_ENV",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "GOCACHE=$goCache", "FOO=$goCache")
			},
		},
		{
			name:     "bare windows/flutter/ephemeral breaks exclusion",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "windows/flutter/ephemeral/*", "windows/flutter/ephemeral")
			},
		},
		{
			name:     "reversed ephemeral exclusion before wildcard breaks glob",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(
					s,
					"windows/flutter/ephemeral/*\n            !windows/flutter/ephemeral/.plugin_symlinks",
					"!windows/flutter/ephemeral/.plugin_symlinks\n            windows/flutter/ephemeral/*",
				)
			},
		},
		{
			name:     "missing .dart_tool/flutter_build in windows cache paths",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "            .dart_tool/flutter_build\n", "")
			},
		},
		{
			name:     "missing generated_plugins.cmake in windows cache key",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, ", 'windows/flutter/generated_plugins.cmake'", "")
			},
		},
		{
			name:     "missing MSVC toolchain fingerprint in windows cache key",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "-${{ steps.msvc.outputs.fingerprint }}", "")
			},
		},
		{
			name:     "root-only pubspec.lock misses nested pubspec.lock",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "'**/pubspec.lock'", "'pubspec.lock'")
			},
		},
		{
			name:     "hardcoded go version in go cache key",
			wantRule: "CACHE-03",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "${{ steps.setup-go.outputs.go-version }}", "1.24")
			},
		},
		{
			name:     "deprecated actions/cache/restore@v4 in extra workflow",
			wantRule: "CACHE-04",
			extraFile: map[string]string{
				"extra.yml": "name: Extra\njobs:\n  x:\n    steps:\n      - uses: actions/cache/restore@v4\n",
			},
		},
		{
			name:     "job-level env referencing runner.temp",
			wantRule: "CACHE-04",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "runs-on: windows-latest\n", "runs-on: windows-latest\n    env:\n      FOO: ${{ runner.temp }}\\x\n")
			},
		},
		{
			name:     "unquoted trailing colon cache-key",
			wantRule: "CACHE-04",
			ciMutate: func(s string) string {
				return strings.ReplaceAll(s, "'flutter-:os:-:channel:-:version:-:arch:-:hash:'", "flutter-:os:-:channel:-:version:-:arch:-:hash:")
			},
		},
		{
			name:     "custom PUB_CACHE override in YAML env",
			wantRule: "CACHE-05",
			ciMutate: func(s string) string {
				return s + "        env:\n          PUB_CACHE: foo\n"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci := validWorkflowYAML()
			rel := validWorkflowYAML()
			if tc.ciMutate != nil {
				ci = tc.ciMutate(ci)
			}
			if tc.relMutate != nil {
				rel = tc.relMutate(rel)
			}
			root := seedWorkflowPair(t, ci, rel)
			for name, body := range tc.extraFile {
				writeFixtureFile(t, root, ".github/workflows/"+name, body)
			}

			assertHasRule(t, root, tc.wantRule)

			var stdout, stderr bytes.Buffer
			if hcode := run([]string{"--root", root}, &stdout, &stderr); hcode != 1 || !strings.Contains(stderr.String(), tc.wantRule) {
				t.Fatalf("expected human FAIL with %s, got code=%d stderr=%s", tc.wantRule, hcode, stderr.String())
			}
		})
	}
}

func TestMissingWorkflowFailsCache01(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--root", root, "--json"}, &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 when workflows missing, got %d", code)
	}
	if !strings.Contains(stdout.String(), "CACHE-01") {
		t.Fatalf("expected CACHE-01 finding, got: %s", stdout.String())
	}
}
