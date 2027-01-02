package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestVerifyReproBuildExplicitGoMode(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected --help exit 0, got %d", code)
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--root", "../../..", "--module-dir", ".dev-tools", "--pkg", "./cmd/run-actions"}, &out, &errBuf); code != 0 {
		t.Fatalf("explicit Go mode failed (code=%d):\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "PASS") {
		t.Fatalf("expected PASS output, got: %q", out.String())
	}
}

func TestVerifyReproBuildNeverBlindlyRecompilesRunActionsByDefault(t *testing.T) {
	// Even when .dev-tools/cmd/run-actions exists in a non-Flutter repo, invoking without
	// --build-cmd or explicit --module-dir/--pkg must fail fast instead of silently compiling it.
	repo := t.TempDir()
	mustWriteArtifact(t, filepath.Join(repo, ".dev-tools", "go.mod"), []byte("module dummy\n\ngo 1.24\n"))
	mustWriteArtifact(t, filepath.Join(repo, ".dev-tools", "cmd", "run-actions", "main.go"), []byte("package main\nfunc main() {}\n"))

	var out, errBuf bytes.Buffer
	code := run([]string{"--root", repo}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("expected exit 2 refusing blind run-actions default, got %d (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "--build-cmd") || !strings.Contains(errBuf.String(), "--module-dir") {
		t.Fatalf("expected actionable guidance in stderr, got: %s", errBuf.String())
	}
}

func TestVerifyReproBuildFlutterDefaultPackageMode(t *testing.T) {
	repoRoot, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}

	spec, err := loadFlutterPackageSpec(repoRoot)
	if err != nil {
		t.Fatalf("loadFlutterPackageSpec failed: %v", err)
	}

	type buildFileSpec struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	var buildCfg struct {
		Profiles struct {
			Release struct {
				Files []buildFileSpec `json:"files"`
			} `json:"release"`
		} `json:"profiles"`
	}
	rawBuildCfg, err := os.ReadFile(filepath.Join(repoRoot, "fw-app.build.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawBuildCfg, &buildCfg); err != nil {
		t.Fatal(err)
	}

	writeStubReleaseFiles := func(t *testing.T, tmpRepo, oldPrefix, newPrefix string) {
		t.Helper()
		for _, entry := range buildCfg.Profiles.Release.Files {
			fromRel := filepath.ToSlash(filepath.Clean(entry.From))
			if !strings.HasPrefix(fromRel, oldPrefix) {
				continue
			}
			mapped := newPrefix + strings.TrimPrefix(fromRel, oldPrefix)
			dst := filepath.Join(tmpRepo, filepath.FromSlash(mapped))
			if filepath.ToSlash(filepath.Clean(entry.To)) == "data" {
				mustWriteArtifact(t, filepath.Join(dst, "icudtl.dat"), []byte("stub-icudtl"))
			} else {
				mustWriteArtifact(t, dst, []byte("stub-"+filepath.Base(mapped)))
			}
		}
	}

	seedFlutterPackageRepo := func(t *testing.T, withReleaseOutputs bool) string {
		t.Helper()
		tmpRepo := t.TempDir()
		for _, rel := range []string{
			"fw-app.json",
			"fw-app.build.json",
			"release.json",
			"pubspec.yaml",
			"eucli-templates.json",
			"LICENSE",
			"lib/foundation/def.dart",
		} {
			src := filepath.Join(repoRoot, filepath.FromSlash(rel))
			if _, statErr := os.Stat(src); statErr == nil {
				copyFileForTest(t, src, filepath.Join(tmpRepo, filepath.FromSlash(rel)))
			}
		}
		for _, entry := range buildCfg.Profiles.Release.Files {
			fromRel := filepath.ToSlash(filepath.Clean(entry.From))
			if strings.HasPrefix(fromRel, "build/") {
				continue
			}
			src := filepath.Join(repoRoot, filepath.FromSlash(fromRel))
			if _, statErr := os.Stat(src); statErr == nil {
				copyFileForTest(t, src, filepath.Join(tmpRepo, filepath.FromSlash(fromRel)))
			}
		}
		copyDirForTest(t, filepath.Join(repoRoot, "scripts"), filepath.Join(tmpRepo, "scripts"))

		if withReleaseOutputs {
			writeStubReleaseFiles(t, tmpRepo, "build/windows/x64/runner/Release/", "build/windows/x64/runner/Release/")
		}
		return tmpRepo
	}

	t.Run("passes with byte-identical deterministic ZIP when Release outputs exist", func(t *testing.T) {
		tmpRepo := seedFlutterPackageRepo(t, true)
		var out, errBuf bytes.Buffer
		code := run([]string{"--root", tmpRepo}, &out, &errBuf)
		if code != 0 {
			t.Fatalf("expected PASS (exit 0) for Flutter deterministic package, got %d\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "PASS") || !strings.Contains(out.String(), ".zip") || !strings.Contains(out.String(), "sha256=") {
			t.Fatalf("expected PASS summary with .zip and sha256, got: %q", out.String())
		}
	})

	t.Run("fails loudly when Release outputs are missing without compiling run-actions", func(t *testing.T) {
		tmpRepo := seedFlutterPackageRepo(t, false)
		var out, errBuf bytes.Buffer
		code := run([]string{"--root", tmpRepo}, &out, &errBuf)
		if code != 1 {
			t.Fatalf("expected exit 1 when Release build outputs are missing, got %d (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
		}
		if !strings.Contains(errBuf.String(), spec.winExe) {
			t.Fatalf("expected missing executable %q diagnostic in stderr, got: %s", spec.winExe, errBuf.String())
		}
	})

	t.Run("resolves release executable from path from fw-app.build.json instead of hardcoding", func(t *testing.T) {
		tmpRepo := seedFlutterPackageRepo(t, false)
		buildCfgPath := filepath.Join(tmpRepo, "fw-app.build.json")
		rawCfg, err := os.ReadFile(buildCfgPath)
		if err != nil {
			t.Fatal(err)
		}
		customCfg := strings.ReplaceAll(string(rawCfg), "build/windows/x64/runner/Release/", "custom-out/win-rel/")
		if err := os.WriteFile(buildCfgPath, []byte(customCfg), 0o644); err != nil {
			t.Fatal(err)
		}
		writeStubReleaseFiles(t, tmpRepo, "build/windows/x64/runner/Release/", "custom-out/win-rel/")

		var out, errBuf bytes.Buffer
		code := run([]string{"--root", tmpRepo}, &out, &errBuf)
		if code != 0 {
			t.Fatalf("expected PASS using custom fw-app.build.json from path, got %d\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "PASS") || !strings.Contains(out.String(), ".zip") {
			t.Fatalf("unexpected output: %q", out.String())
		}
	})
}

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func copyDirForTest(t *testing.T, srcDir, dstDir string) {
	t.Helper()
	err := filepath.Walk(srcDir, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		copyFileForTest(t, p, target)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestReproHelperProcess acts as a cross-platform mock build command when
// EUCLI_REPRO_TEST_HELPER is set by generic-mode tests.
func TestReproHelperProcess(t *testing.T) {
	mode := os.Getenv("EUCLI_REPRO_TEST_HELPER")
	if mode == "" {
		return
	}

	outEnv := os.Getenv("EUCLI_REPRO_TEST_OUT_VAR")
	if outEnv == "" {
		outEnv = "EUCLI_REPRO_OUT_DIR"
	}
	outDir := os.Getenv(outEnv)
	if outDir == "" {
		t.Fatalf("missing output dir env %s", outEnv)
	}

	callNum := nextHelperInvocation(t, os.Getenv("EUCLI_REPRO_TEST_COUNTER"))
	fixedTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	switch mode {
	case "regular-det":
		mustWriteArtifact(t, filepath.Join(outDir, "dist", "app.bin"), []byte("deterministic-binary-v1"))
	case "regular-nondet":
		mustWriteArtifact(t, filepath.Join(outDir, "dist", "app.bin"), []byte(fmt.Sprintf("build-run-%d", callNum)))
	case "zip-det":
		writeTestZip(t, filepath.Join(outDir, "dist", "pkg.zip"), []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
			{name: "sub/b.txt", body: "beta", modTime: fixedTime},
		})
	case "zip-nondet-content":
		bBody := "beta-1"
		if callNum > 1 {
			bBody = "beta-2"
		}
		writeTestZip(t, filepath.Join(outDir, "dist", "pkg.zip"), []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
			{name: "sub/b.txt", body: bBody, modTime: fixedTime},
		})
	case "zip-nondet-mtime":
		mt := fixedTime
		if callNum > 1 {
			mt = fixedTime.Add(2 * time.Minute)
		}
		writeTestZip(t, filepath.Join(outDir, "dist", "pkg.zip"), []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
			{name: "sub/b.txt", body: "beta", modTime: mt},
		})
	case "zip-nondet-extra-entry":
		files := []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
		}
		if callNum > 1 {
			files = append(files, testArchiveFile{name: "extra.txt", body: "surprise", modTime: fixedTime})
		}
		writeTestZip(t, filepath.Join(outDir, "dist", "pkg.zip"), files)
	case "zip-nondet-order":
		files := []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
			{name: "b.txt", body: "beta", modTime: fixedTime},
		}
		if callNum > 1 {
			files[0], files[1] = files[1], files[0]
		}
		writeTestZip(t, filepath.Join(outDir, "dist", "pkg.zip"), files)
	case "targz-det":
		writeTestTarGz(t, filepath.Join(outDir, "dist", "pkg.tar.gz"), fixedTime, []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
			{name: "sub/b.txt", body: "beta", modTime: fixedTime},
		})
	case "targz-nondet-content":
		bBody := "beta-1"
		if callNum > 1 {
			bBody = "beta-2"
		}
		writeTestTarGz(t, filepath.Join(outDir, "dist", "pkg.tar.gz"), fixedTime, []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
			{name: "sub/b.txt", body: bBody, modTime: fixedTime},
		})
	case "targz-nondet-gzip-header":
		gzTime := fixedTime
		if callNum > 1 {
			gzTime = fixedTime.Add(time.Hour)
		}
		writeTestTarGz(t, filepath.Join(outDir, "dist", "pkg.tar.gz"), gzTime, []testArchiveFile{
			{name: "a.txt", body: "alpha", modTime: fixedTime},
		})
	case "missing-output":
		// Intentionally succeeds without creating the expected artifact.
	case "corrupt-zip":
		mustWriteArtifact(t, filepath.Join(outDir, "dist", "broken.zip"), []byte("not-a-valid-zip-stream"))
	default:
		t.Fatalf("unknown helper mode: %s", mode)
	}
}

type testArchiveFile struct {
	name    string
	body    string
	modTime time.Time
}

func nextHelperInvocation(t *testing.T, counterPath string) int {
	t.Helper()
	if counterPath == "" {
		return 1
	}
	n := 0
	if raw, err := os.ReadFile(counterPath); err == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
	}
	n++
	if err := os.WriteFile(counterPath, []byte(strconv.Itoa(n)), 0o644); err != nil {
		t.Fatal(err)
	}
	return n
}

func mustWriteArtifact(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeTestZip(t *testing.T, path string, files []testArchiveFile) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, item := range files {
		hdr := &zip.FileHeader{
			Name:     item.name,
			Method:   zip.Deflate,
			Modified: item.modTime,
		}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(item.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeTestTarGz(t *testing.T, path string, gzModTime time.Time, files []testArchiveFile) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	gw.ModTime = gzModTime
	gw.OS = 3
	tw := tar.NewWriter(gw)
	for _, item := range files {
		hdr := &tar.Header{
			Name:     item.name,
			Mode:     0o644,
			Size:     int64(len(item.body)),
			ModTime:  item.modTime,
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(item.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func helperBuildCommand(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`"%s" -test.run=TestReproHelperProcess`, exe)
}

func TestVerifyReproBuildGenericModePositive(t *testing.T) {
	buildCmd := helperBuildCommand(t)

	cases := []struct {
		name           string
		mode           string
		output         string
		outDirEnv      string
		zipEntriesOnly bool
	}{
		{
			name:   "deterministic regular file",
			mode:   "regular-det",
			output: "dist/app.bin",
		},
		{
			name:      "deterministic regular file with custom out-dir-env",
			mode:      "regular-det",
			output:    "dist/app.bin",
			outDirEnv: "CUSTOM_BUILD_OUT",
		},
		{
			name:   "deterministic zip archive byte-identical SHA-256",
			mode:   "zip-det",
			output: "dist/pkg.zip",
		},
		{
			name:           "zip mtime drift allowed ONLY when --zip-entries-only is explicitly requested",
			mode:           "zip-nondet-mtime",
			output:         "dist/pkg.zip",
			zipEntriesOnly: true,
		},
		{
			name:   "deterministic tar.gz archive",
			mode:   "targz-det",
			output: "dist/pkg.tar.gz",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoRoot := t.TempDir()
			counter := filepath.Join(t.TempDir(), "counter.txt")
			t.Setenv("EUCLI_REPRO_TEST_HELPER", tc.mode)
			t.Setenv("EUCLI_REPRO_TEST_COUNTER", counter)
			t.Setenv("EUCLI_REPRO_TEST_OUT_VAR", tc.outDirEnv)

			args := []string{"--root", repoRoot, "--build-cmd", buildCmd, "--output", tc.output}
			if tc.outDirEnv != "" {
				args = append(args, "--out-dir-env", tc.outDirEnv)
			}
			if tc.zipEntriesOnly {
				args = append(args, "--zip-entries-only")
			}

			var out, errBuf bytes.Buffer
			code := run(args, &out, &errBuf)
			if code != 0 {
				t.Fatalf("expected PASS (exit 0), got %d\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
			}
			if !strings.Contains(out.String(), "PASS") {
				t.Fatalf("expected PASS in stdout, got: %q", out.String())
			}
		})
	}
}

func TestVerifyReproBuildGenericModeNegative(t *testing.T) {
	buildCmd := helperBuildCommand(t)

	cases := []struct {
		name           string
		mode           string
		output         string
		zipEntriesOnly bool
		wantErrContain string
	}{
		{
			name:           "non-deterministic regular file",
			mode:           "regular-nondet",
			output:         "dist/app.bin",
			wantErrContain: "shaA=",
		},
		{
			name:           "zip entry content drift",
			mode:           "zip-nondet-content",
			output:         "dist/pkg.zip",
			wantErrContain: "sub/b.txt",
		},
		{
			name:           "zip entry content drift still fails with --zip-entries-only",
			mode:           "zip-nondet-content",
			output:         "dist/pkg.zip",
			zipEntriesOnly: true,
			wantErrContain: "sub/b.txt",
		},
		{
			name:           "zip entry metadata mtime drift fails by default",
			mode:           "zip-nondet-mtime",
			output:         "dist/pkg.zip",
			wantErrContain: "sub/b.txt",
		},
		{
			name:           "zip extra entry drift",
			mode:           "zip-nondet-extra-entry",
			output:         "dist/pkg.zip",
			wantErrContain: "extra.txt",
		},
		{
			name:           "zip entry order drift still fails with --zip-entries-only",
			mode:           "zip-nondet-order",
			output:         "dist/pkg.zip",
			zipEntriesOnly: true,
			wantErrContain: "order",
		},
		{
			name:           "tar.gz entry content drift",
			mode:           "targz-nondet-content",
			output:         "dist/pkg.tar.gz",
			wantErrContain: "sub/b.txt",
		},
		{
			name:           "tar.gz gzip header mtime drift",
			mode:           "targz-nondet-gzip-header",
			output:         "dist/pkg.tar.gz",
			wantErrContain: "gzip",
		},
		{
			name:           "missing output artifact",
			mode:           "missing-output",
			output:         "dist/missing.bin",
			wantErrContain: "dist/missing.bin",
		},
		{
			name:           "corrupt zip archive rejected even if byte-identical",
			mode:           "corrupt-zip",
			output:         "dist/broken.zip",
			wantErrContain: "dist/broken.zip",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoRoot := t.TempDir()
			counter := filepath.Join(t.TempDir(), "counter.txt")
			t.Setenv("EUCLI_REPRO_TEST_HELPER", tc.mode)
			t.Setenv("EUCLI_REPRO_TEST_COUNTER", counter)
			t.Setenv("EUCLI_REPRO_TEST_OUT_VAR", "")

			args := []string{"--root", repoRoot, "--build-cmd", buildCmd, "--output", tc.output}
			if tc.zipEntriesOnly {
				args = append(args, "--zip-entries-only")
			}
			var out, errBuf bytes.Buffer
			code := run(args, &out, &errBuf)
			if code == 0 {
				t.Fatalf("expected non-zero exit for %s, got 0\nstdout=%s", tc.name, out.String())
			}
			if !strings.Contains(strings.ToLower(errBuf.String()), strings.ToLower(tc.wantErrContain)) {
				t.Fatalf("expected stderr to contain %q, got:\n%s", tc.wantErrContain, errBuf.String())
			}
		})
	}
}

func TestVerifyReproBuildGenericModeUsageValidation(t *testing.T) {
	repoRoot := t.TempDir()
	cases := []struct {
		name string
		args []string
	}{
		{"build-cmd without output", []string{"--root", repoRoot, "--build-cmd", "echo ok"}},
		{"output without build-cmd", []string{"--root", repoRoot, "--output", "dist/a.bin"}},
		{"output escapes dir", []string{"--root", repoRoot, "--build-cmd", "echo ok", "--output", "../escape.bin"}},
		{"invalid out-dir-env", []string{"--root", repoRoot, "--build-cmd", "echo ok", "--output", "a.bin", "--out-dir-env", "123BAD"}},
		{"zip-entries-only on non-zip output", []string{"--root", repoRoot, "--build-cmd", "echo ok", "--output", "dist/a.bin", "--zip-entries-only"}},
		{"module-dir without pkg", []string{"--root", repoRoot, "--module-dir", ".dev-tools"}},
		{"pkg without module-dir", []string{"--root", repoRoot, "--pkg", "./cmd/run-actions"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := run(tc.args, &out, &errBuf)
			if code != 2 {
				t.Fatalf("expected exit 2 for %s, got %d (stderr=%s)", tc.name, code, errBuf.String())
			}
		})
	}
}
