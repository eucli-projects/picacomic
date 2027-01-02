package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"picacomic-devtools/common/actionrunner"
	"picacomic-devtools/common/localinst"
	"picacomic-devtools/common/toolutil"
)

const (
	reproBuildTimeout      = 120 * time.Second
	reproProbeTimeout      = 15 * time.Second
	defaultOutDirEnvVar    = "EUCLI_REPRO_OUT_DIR"
	reproCacheDirEnvVar    = "EUCLI_REPRO_CACHE_DIR"
	maxArchiveDiffLinesOut = 20
)

var validEnvVarNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type reproOptions struct {
	root           string
	modRel         string
	pkgPath        string
	probeFlag      string
	probeExplicit  bool
	buildCmd       string
	outputRel      string
	outDirEnv      string
	workDirRel     string
	zipEntriesOnly bool
}

type flutterPackageSpec struct {
	appID      string
	version    string
	winExe     string
	zipName    string
	releaseExe string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	opts, exitCode, done := parseReproFlags(args, stdout, stderr)
	if done {
		return exitCode
	}

	absRoot, err := toolutil.CanonicalPath(opts.root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] %v\n", err)
		return 2
	}

	hasGeneric := strings.TrimSpace(opts.buildCmd) != "" || strings.TrimSpace(opts.outputRel) != ""
	hasExplicitGo := strings.TrimSpace(opts.modRel) != "" || strings.TrimSpace(opts.pkgPath) != ""

	if hasGeneric {
		return runGenericMode(absRoot, opts, stdout, stderr)
	}
	if hasExplicitGo {
		return runExplicitGoMode(absRoot, opts, stdout, stderr)
	}
	if isFlutterPackageRepo(absRoot) {
		return runFlutterPackageMode(absRoot, opts, stdout, stderr)
	}

	_, _ = fmt.Fprintf(
		stderr,
		"[verify-repro-build] 未检测到 Flutter 打包清单 (fw-app.json + scripts/package-app.mjs)，且未指定构建目标；请传入 --build-cmd + --output，或显式指定 --module-dir + --pkg\n",
	)
	return 2
}

func parseReproFlags(args []string, stdout, stderr io.Writer) (reproOptions, int, bool) {
	fs := flag.NewFlagSet("verify-repro-build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var opts reproOptions
	fs.StringVar(&opts.root, "root", ".", "目标仓库根目录")
	fs.StringVar(&opts.modRel, "module-dir", "", "显式 Go 模式：模块相对路径（须与 --pkg 同时指定，如 .dev-tools）")
	fs.StringVar(&opts.pkgPath, "pkg", "", "显式 Go 模式：目标 main 包路径（须与 --module-dir 同时指定，如 ./cmd/run-actions）")
	fs.StringVar(&opts.probeFlag, "probe-arg", "--help", "产物健康探针参数（显式 Go 模式默认 --help，留空跳过；通用模式须显式传入才执行）")
	fs.StringVar(&opts.buildCmd, "build-cmd", "", "通用模式：可复现构建命令（配合 --output 使用，在两处隔离输出目录各执行一次）")
	fs.StringVar(&opts.outputRel, "output", "", "通用模式：相对隔离输出目录的产物路径（支持常规文件及 .zip/.tar.gz/.tgz 归档）")
	fs.StringVar(&opts.outDirEnv, "out-dir-env", defaultOutDirEnvVar, "通用模式：注入隔离输出目录路径的环境变量名")
	fs.StringVar(&opts.workDirRel, "work-dir", ".", "通用模式：相对 --root 的构建工作目录")
	fs.BoolVar(&opts.zipEntriesOnly, "zip-entries-only", false, "仅针对 .zip 产物显式放宽外层容器/时间戳差异，仍严格校验条目顺序、大小与逐项 SHA-256（默认要求整个 ZIP 逐字节 SHA-256 一致）")
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stdout, "用法: verify-repro-build [选项]\n\n在两处独立临时输出目录与独立缓存下双次构建并核验产物 SHA-256 逐字节一致（支持 Flutter Windows 确定性 ZIP 打包默认模式、--build-cmd + --output 通用模式及显式 --module-dir + --pkg Go 模式）。\n")
		fs.SetOutput(stdout)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return reproOptions{}, 0, true
		}
		return reproOptions{}, 2, true
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "probe-arg" {
			opts.probeExplicit = true
		}
	})
	return opts, 0, false
}

func isFlutterPackageRepo(absRoot string) bool {
	return toolutil.PathFileExists(filepath.Join(absRoot, "fw-app.json")) &&
		toolutil.PathFileExists(filepath.Join(absRoot, "scripts", "package-app.mjs"))
}

func loadFlutterPackageSpec(absRoot string) (flutterPackageSpec, error) {
	rawApp, err := os.ReadFile(filepath.Join(absRoot, "fw-app.json"))
	if err != nil {
		return flutterPackageSpec{}, fmt.Errorf("读取 fw-app.json 失败: %w", err)
	}
	var fwApp struct {
		ID            string `json:"id"`
		VersionSource string `json:"versionSource"`
		Package       struct {
			WindowsExecutable string `json:"windowsExecutable"`
		} `json:"package"`
	}
	if err := json.Unmarshal(rawApp, &fwApp); err != nil {
		return flutterPackageSpec{}, fmt.Errorf("解析 fw-app.json 失败: %w", err)
	}
	appID := strings.TrimSpace(fwApp.ID)
	winExe := strings.TrimSpace(fwApp.Package.WindowsExecutable)
	verSrc := strings.TrimSpace(fwApp.VersionSource)
	if verSrc == "" {
		verSrc = "release.json"
	}
	if appID == "" || winExe == "" {
		return flutterPackageSpec{}, errors.New("fw-app.json 缺少 id 或 package.windowsExecutable")
	}

	rawVer, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(verSrc)))
	if err != nil {
		return flutterPackageSpec{}, fmt.Errorf("读取版本清单 %s 失败: %w", verSrc, err)
	}
	var verDoc struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rawVer, &verDoc); err != nil || strings.TrimSpace(verDoc.Version) == "" {
		return flutterPackageSpec{}, fmt.Errorf("版本清单 %s 缺少合法 version 字段", verSrc)
	}
	version := strings.TrimSpace(verDoc.Version)
	releaseExe := resolveFlutterReleaseExeFromBuildConfig(absRoot, winExe)
	return flutterPackageSpec{
		appID:      appID,
		version:    version,
		winExe:     winExe,
		zipName:    fmt.Sprintf("%s-%s-windows.zip", appID, version),
		releaseExe: releaseExe,
	}, nil
}

func resolveFlutterReleaseExeFromBuildConfig(absRoot, winExe string) string {
	fallback := filepath.Join("build", "windows", "x64", "runner", "Release", winExe)
	raw, err := os.ReadFile(filepath.Join(absRoot, "fw-app.build.json"))
	if err != nil {
		return fallback
	}
	var buildCfg struct {
		Profiles struct {
			Release struct {
				Files []struct {
					From string `json:"from"`
					To   string `json:"to"`
				} `json:"files"`
			} `json:"release"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(raw, &buildCfg); err != nil {
		return fallback
	}
	wantTo := filepath.ToSlash(filepath.Clean(winExe))
	for _, entry := range buildCfg.Profiles.Release.Files {
		toNorm := filepath.ToSlash(filepath.Clean(strings.TrimSpace(entry.To)))
		fromNorm := strings.TrimSpace(entry.From)
		if toNorm == wantTo && fromNorm != "" {
			return filepath.FromSlash(filepath.Clean(fromNorm))
		}
	}
	return fallback
}

func runFlutterPackageMode(absRoot string, opts reproOptions, stdout, stderr io.Writer) int {
	spec, err := loadFlutterPackageSpec(absRoot)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] %v\n", err)
		return 1
	}

	releaseExeAbs := filepath.Join(absRoot, spec.releaseExe)
	if !toolutil.PathFileExists(releaseExeAbs) {
		_, _ = fmt.Fprintf(
			stderr,
			"[verify-repro-build] FAIL: 未检测到 Windows Release 构建产物 (%s)；请先执行 stage-app / package 构建，或显式传入 --build-cmd + --output / --module-dir + --pkg\n",
			filepath.ToSlash(spec.releaseExe),
		)
		return 1
	}

	sess, err := newReproSession(absRoot)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 创建隔离会话失败: %v\n", err)
		return 1
	}
	defer func() { _ = sess.Close() }()

	outDirA := filepath.Join(sess.TempDir, "pkg-out-a")
	outDirB := filepath.Join(sess.TempDir, "pkg-out-b")
	stageA := filepath.Join(sess.TempDir, "stage-a")
	stageB := filepath.Join(sess.TempDir, "stage-b")

	if err := runFlutterPackageOnce(absRoot, outDirA, stageA); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 首次确定性打包失败: %v\n", err)
		return 1
	}
	if err := runFlutterPackageOnce(absRoot, outDirB, stageB); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 二次确定性打包失败: %v\n", err)
		return 1
	}

	zipA := filepath.Join(outDirA, spec.zipName)
	zipB := filepath.Join(outDirB, spec.zipName)
	cmp, err := compareArtifactsWithOptions(zipA, zipB, compareOptions{zipEntriesOnly: opts.zipEntriesOnly})
	if err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL output=%s: %v\n", spec.zipName, err)
		return 1
	}
	if !cmp.Matches() {
		sess.MarkFailed()
		reportArtifactDrift(stderr, spec.zipName, cmp)
		return 1
	}
	if err := sess.VerifyZeroPollution(); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL (zero-pollution): %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(
		stdout,
		"[verify-repro-build] PASS output=%s format=%s entries=%d sha256=%s\n",
		spec.zipName, cmp.ArchiveFormat, cmp.EntryCount, cmp.SHA256A,
	)
	return 0
}

func runFlutterPackageOnce(absRoot, outDir, stageDir string) error {
	for _, dir := range []string{outDir, stageDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), reproBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		"node",
		filepath.Join("scripts", "package-app.mjs"),
		"--no-build",
		"--out-dir", outDir,
		"--stage-dir", stageDir,
	)
	cmd.Dir = absRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func runExplicitGoMode(absRoot string, opts reproOptions, stdout, stderr io.Writer) int {
	if strings.TrimSpace(opts.modRel) == "" || strings.TrimSpace(opts.pkgPath) == "" {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 显式 Go 模式须同时指定 --module-dir 与 --pkg\n")
		return 2
	}
	if opts.zipEntriesOnly {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] --zip-entries-only 仅支持 .zip 归档产物\n")
		return 2
	}

	modDir := filepath.Join(absRoot, filepath.FromSlash(opts.modRel))
	if _, err := os.Stat(filepath.Join(modDir, "go.mod")); err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 模块目录 %q 缺少 go.mod\n", modDir)
		return 1
	}

	sess, err := newReproSession(absRoot)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 创建隔离会话失败: %v\n", err)
		return 1
	}
	defer func() { _ = sess.Close() }()

	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	binA := filepath.Join(sess.TempDir, "build-a", "artifact"+ext)
	binB := filepath.Join(sess.TempDir, "build-b", "artifact"+ext)
	cacheA := filepath.Join(sess.TempDir, "gocache-a")
	cacheB := filepath.Join(sess.TempDir, "gocache-b")

	if err := buildReproducible(modDir, opts.pkgPath, binA, cacheA); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 首次构建失败: %v\n", err)
		return 1
	}
	if err := buildReproducible(modDir, opts.pkgPath, binB, cacheB); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 二次构建失败: %v\n", err)
		return 1
	}

	cmp, err := compareArtifacts(binA, binB)
	if err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] %v\n", err)
		return 1
	}
	if !cmp.Matches() {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL: 构建不可复现！shaA=%s != shaB=%s\n", cmp.SHA256A, cmp.SHA256B)
		return 1
	}

	if arg := strings.TrimSpace(opts.probeFlag); arg != "" {
		if err := probeBinary(binA, sess, arg); err != nil {
			sess.MarkFailed()
			_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL (probe): %v\n", err)
			return 1
		}
	}
	if err := sess.VerifyZeroPollution(); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL (zero-pollution): %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "[verify-repro-build] PASS pkg=%s sha256=%s\n", opts.pkgPath, cmp.SHA256A)
	return 0
}

func runGenericMode(absRoot string, opts reproOptions, stdout, stderr io.Writer) int {
	cleanOutput, workDir, err := validateGenericOptions(absRoot, opts)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] %v\n", err)
		return 2
	}

	sess, err := newReproSession(absRoot)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 创建隔离会话失败: %v\n", err)
		return 1
	}
	defer func() { _ = sess.Close() }()

	outDirA := filepath.Join(sess.TempDir, "build-a")
	outDirB := filepath.Join(sess.TempDir, "build-b")
	cacheA := filepath.Join(sess.TempDir, "cache-a")
	cacheB := filepath.Join(sess.TempDir, "cache-b")
	tmpA := filepath.Join(sess.TempDir, "tmp-a")
	tmpB := filepath.Join(sess.TempDir, "tmp-b")

	if err := runGenericBuildOnce(workDir, opts.buildCmd, opts.outDirEnv, outDirA, cacheA, tmpA); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 首次构建失败: %v\n", err)
		return 1
	}
	if err := runGenericBuildOnce(workDir, opts.buildCmd, opts.outDirEnv, outDirB, cacheB, tmpB); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] 二次构建失败: %v\n", err)
		return 1
	}

	artA := filepath.Join(outDirA, filepath.FromSlash(cleanOutput))
	artB := filepath.Join(outDirB, filepath.FromSlash(cleanOutput))
	cmp, err := compareArtifactsWithOptions(artA, artB, compareOptions{zipEntriesOnly: opts.zipEntriesOnly})
	if err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL output=%s: %v\n", cleanOutput, err)
		return 1
	}
	if !cmp.Matches() {
		sess.MarkFailed()
		reportArtifactDrift(stderr, cleanOutput, cmp)
		return 1
	}

	if opts.probeExplicit {
		if arg := strings.TrimSpace(opts.probeFlag); arg != "" {
			if err := probeBinary(artA, sess, arg); err != nil {
				sess.MarkFailed()
				_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL (probe): %v\n", err)
				return 1
			}
		}
	}
	if err := sess.VerifyZeroPollution(); err != nil {
		sess.MarkFailed()
		_, _ = fmt.Fprintf(stderr, "[verify-repro-build] FAIL (zero-pollution): %v\n", err)
		return 1
	}

	if cmp.ArchiveFormat != "" {
		_, _ = fmt.Fprintf(stdout, "[verify-repro-build] PASS output=%s format=%s entries=%d sha256=%s\n", cleanOutput, cmp.ArchiveFormat, cmp.EntryCount, cmp.SHA256A)
	} else {
		_, _ = fmt.Fprintf(stdout, "[verify-repro-build] PASS output=%s sha256=%s\n", cleanOutput, cmp.SHA256A)
	}
	return 0
}

func validateGenericOptions(absRoot string, opts reproOptions) (string, string, error) {
	if strings.TrimSpace(opts.buildCmd) == "" {
		return "", "", errors.New("指定 --output 时必须同时指定 --build-cmd")
	}
	rawOut := strings.TrimSpace(opts.outputRel)
	if rawOut == "" {
		return "", "", errors.New("指定 --build-cmd 时必须同时指定 --output 相对产物路径")
	}
	if filepath.IsAbs(rawOut) || strings.HasPrefix(rawOut, "/") || strings.HasPrefix(rawOut, `\`) {
		return "", "", fmt.Errorf("--output 须为相对隔离输出目录的相对路径: %q", rawOut)
	}
	cleanOut := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rawOut)))
	if cleanOut == "." || cleanOut == ".." || strings.HasPrefix(cleanOut, "../") {
		return "", "", fmt.Errorf("--output 不得越界逃逸输出目录: %q", rawOut)
	}
	if opts.zipEntriesOnly && detectArchiveFormat(cleanOut) != "zip" {
		return "", "", fmt.Errorf("--zip-entries-only 仅支持 .zip 归档产物: %q", cleanOut)
	}
	if !validEnvVarNameRe.MatchString(strings.TrimSpace(opts.outDirEnv)) {
		return "", "", fmt.Errorf("--out-dir-env 环境变量名非法: %q", opts.outDirEnv)
	}

	workDir := filepath.Clean(filepath.Join(absRoot, filepath.FromSlash(opts.workDirRel)))
	info, err := os.Stat(workDir)
	if err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("--work-dir 目录不存在或非目录: %q", workDir)
	}
	return cleanOut, workDir, nil
}

func newReproSession(absRoot string) (*localinst.Session, error) {
	_, hasGit := os.Stat(filepath.Join(absRoot, ".git"))
	return localinst.NewSession(localinst.SessionOptions{
		Prefix:   "verify-repro",
		RepoRoot: absRoot,
		SkipGit:  hasGit != nil,
	})
}

func runGenericBuildOnce(workDir, buildCmd, outDirEnv, outDir, cacheDir, tmpDir string) error {
	for _, dir := range []string{outDir, cacheDir, tmpDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), reproBuildTimeout)
	defer cancel()

	var combined bytes.Buffer
	env := toolutil.MergeEnv(os.Environ(), map[string]string{
		outDirEnv:           outDir,
		reproCacheDirEnvVar: cacheDir,
		"GOCACHE":           cacheDir,
		"TMP":               tmpDir,
		"TEMP":              tmpDir,
		"TMPDIR":            tmpDir,
		"GOTMPDIR":          tmpDir,
	}, nil)

	code := actionrunner.RunShell(ctx, actionrunner.ShellOptions{
		WorkDir: workDir,
		Command: buildCmd,
		Env:     env,
		Stdout:  &combined,
		Stderr:  &combined,
	})
	if code != 0 {
		return fmt.Errorf("exit=%d: %s", code, strings.TrimSpace(combined.String()))
	}
	return nil
}

func reportArtifactDrift(stderr io.Writer, outputRel string, cmp artifactComparison) {
	_, _ = fmt.Fprintf(
		stderr,
		"[verify-repro-build] FAIL: 构建不可复现！output=%s shaA=%s (size=%d) != shaB=%s (size=%d)\n",
		outputRel, cmp.SHA256A, cmp.SizeA, cmp.SHA256B, cmp.SizeB,
	)
	if len(cmp.ArchiveDiffs) == 0 {
		return
	}
	_, _ = fmt.Fprintf(stderr, "[verify-repro-build] %s 归档逐项差异（共 %d 处）:\n", cmp.ArchiveFormat, len(cmp.ArchiveDiffs))
	limit := len(cmp.ArchiveDiffs)
	if limit > maxArchiveDiffLinesOut {
		limit = maxArchiveDiffLinesOut
	}
	for i := 0; i < limit; i++ {
		_, _ = fmt.Fprintf(stderr, "  - %s\n", cmp.ArchiveDiffs[i])
	}
	if len(cmp.ArchiveDiffs) > limit {
		_, _ = fmt.Fprintf(stderr, "  ... 其余 %d 处差异已省略\n", len(cmp.ArchiveDiffs)-limit)
	}
}

func buildReproducible(modDir, pkgPath, outBin, goCacheDir string) error {
	if err := os.MkdirAll(filepath.Dir(outBin), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(goCacheDir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), reproBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", outBin, pkgPath)
	cmd.Dir = modDir
	cmd.Env = toolutil.MergeEnv(os.Environ(), map[string]string{
		"CGO_ENABLED": "0",
		"GOWORK":      "off",
		"GOCACHE":     goCacheDir,
		"GOTMPDIR":    filepath.Dir(goCacheDir),
	}, nil)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func probeBinary(binPath string, sess *localinst.Session, arg string) error {
	ctx, cancel := context.WithTimeout(context.Background(), reproProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, arg)
	cmd.Dir = sess.EmptyCWD
	cmd.Env = sess.IsolatedEnv(nil)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("产物探针执行失败: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
