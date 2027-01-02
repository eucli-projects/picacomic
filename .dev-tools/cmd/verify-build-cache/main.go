package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"picacomic-devtools/common/toolutil"
)

type buildCacheReport struct {
	Name      string             `json:"name"`
	Title     string             `json:"title"`
	Status    string             `json:"status"`
	Passed    bool               `json:"passed"`
	Workflows []string           `json:"workflows"`
	Findings  []toolutil.Finding `json:"findings,omitempty"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

	fs := flag.NewFlagSet("verify-build-cache", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "目标仓库根目录")
	asJSON := fs.Bool("json", false, "以结构化 JSON 输出检查结果")
	fs.Usage = func() {}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			if _, werr := fmt.Fprintf(stdout, "用法: verify-build-cache [--root <DIR>] [--json] [--help]\n\n按作业粒度校验日常 CI 与发版工作流的云端缓存键/路径互通性、步骤 ID 绑定、hashFiles 追踪守卫与 Rust 可选缓存。\n"); werr != nil {
				_, _ = fmt.Fprintf(stderr, "[verify-build-cache] 写入帮助信息失败: %v\n", werr)
				return 1
			}
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "[verify-build-cache] 不支持额外位置参数: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	absRoot, err := toolutil.ResolveExistingDir(*root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-build-cache] %v\n", err)
		return 2
	}

	pairWorkflows := []string{".github/workflows/ci.yml", ".github/workflows/release.yml"}
	findings := auditBuildCache(absRoot, pairWorkflows)
	if *asJSON {
		return emitJSON(pairWorkflows, findings, stdout, stderr)
	}
	return emitHuman(pairWorkflows, findings, stdout, stderr)
}

func auditBuildCache(absRoot string, pairRelPaths []string) []toolutil.Finding {
	hasRust := detectRustRepo(absRoot)
	specs := make([]workflowCacheSpec, 0, len(pairRelPaths))
	var findings []toolutil.Finding
	seen := map[string]bool{}

	for _, rel := range pairRelPaths {
		seen[rel] = true
		raw, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
		if err != nil {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    rel,
				Message: fmt.Sprintf("缺少工作流文件，无法核对缓存互通: %v", err),
				FixHint: "补齐日常 CI 与发版工作流并配置共享构建缓存",
			})
			continue
		}
		spec := parseWorkflowCacheSpec(rel, string(raw))
		specs = append(specs, spec)
		findings = append(findings, validateSingleWorkflow(absRoot, spec, hasRust)...)
	}

	if len(specs) == 2 {
		findings = append(findings, compareWorkflowPair(specs[0], specs[1], hasRust)...)
	}

	findings = append(findings, auditExtraWorkflowPitfalls(absRoot, seen)...)
	return findings
}

func auditExtraWorkflowPitfalls(absRoot string, seen map[string]bool) []toolutil.Finding {
	wfDir := filepath.Join(absRoot, ".github", "workflows")
	entries, err := os.ReadDir(wfDir)
	if err != nil {
		return nil
	}
	var findings []toolutil.Finding
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if !strings.HasSuffix(lower, ".yml") && !strings.HasSuffix(lower, ".yaml") {
			continue
		}
		rel := ".github/workflows/" + entry.Name()
		if seen[rel] {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(wfDir, entry.Name()))
		if rerr != nil {
			continue
		}
		spec := parseWorkflowCacheSpec(rel, string(raw))
		findings = append(findings, validateWorkflowPitfalls(spec)...)
	}
	return findings
}

func findWindowsBuildJob(spec workflowCacheSpec) (jobCacheSpec, bool) {
	for _, job := range spec.jobs {
		if job.isWindows && job.winBuildCacheFound {
			return job, true
		}
	}
	for _, job := range spec.jobs {
		if job.isWindows {
			return job, true
		}
	}
	return jobCacheSpec{}, false
}

func validateSingleWorkflow(absRoot string, spec workflowCacheSpec, hasRust bool) []toolutil.Finding {
	var findings []toolutil.Finding
	findings = append(findings, validateWorkflowPitfalls(spec)...)
	findings = append(findings, validateHashFilesLiterals(absRoot, spec)...)

	winJob, ok := findWindowsBuildJob(spec)
	if !ok {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-01",
			File:    spec.relPath,
			Message: "工作流缺少 Windows 构建作业（runs-on: windows-*），无法核对 Windows 构建缓存",
			FixHint: "确保 ci.yml 与 release.yml 均包含带共享缓存配置的 Windows 构建作业",
		})
		return findings
	}

	findings = append(findings, validateWindowsBuildJob(spec.relPath, winJob, hasRust)...)
	for _, job := range spec.jobs {
		if job.name == winJob.name || job.reusableUses != "" {
			continue
		}
		findings = append(findings, validateSecondaryJob(spec.relPath, job, winJob)...)
	}
	return findings
}

func validateWindowsBuildJob(relPath string, job jobCacheSpec, hasRust bool) []toolutil.Finding {
	var findings []toolutil.Finding
	findings = append(findings, validateRequiredFlutterAndGoKeys(relPath, job, true)...)
	findings = append(findings, validateGoCacheDetails(relPath, job)...)
	findings = append(findings, validateWindowsBuildCacheDetails(relPath, job)...)
	if hasRust {
		findings = append(findings, validateRustCacheForWindowsJob(relPath, job)...)
	}
	return findings
}

func validateSecondaryJob(relPath string, job, winJob jobCacheSpec) []toolutil.Finding {
	var findings []toolutil.Finding
	if job.hasFlutterAction {
		findings = append(findings, validateRequiredFlutterAndGoKeys(relPath, job, false)...)
		if winJob.flutterVersion != "" && job.flutterVersion != winJob.flutterVersion {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 与 Windows 作业 %s 的 flutter-version 不一致（%q vs %q）", job.name, winJob.name, job.flutterVersion, winJob.flutterVersion),
				FixHint: "将同一工作流内所有 Flutter 作业的 flutter-version 保持一致",
			})
		}
		if winJob.flutterChannel != "" && job.flutterChannel != winJob.flutterChannel {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 与 Windows 作业 %s 的 Flutter channel 不一致（%q vs %q）", job.name, winJob.name, job.flutterChannel, winJob.flutterChannel),
				FixHint: "将同一工作流内所有 Flutter 作业的 channel 保持一致",
			})
		}
	}
	if job.setupGoFound || job.goCacheFound {
		findings = append(findings, validateGoCacheDetails(relPath, job)...)
		if job.goCacheFound && (strings.Contains(job.goCache.key, "github.job") || strings.Contains(job.goCache.key, "github.workflow")) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-02",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 的 Go 构建缓存键混入了 job/workflow 名，会阻断缓存互通", job.name),
				FixHint: "从缓存键中移除 github.job 与 github.workflow",
			})
		}
		if winJob.setupGoVersion != "" && job.setupGoVersion != "" && job.setupGoVersion != winJob.setupGoVersion {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 与 Windows 作业 %s 的 go-version 不一致（%q vs %q）", job.name, winJob.name, job.setupGoVersion, winJob.setupGoVersion),
				FixHint: "将同一工作流内所有 Go 作业的 go-version 保持一致",
			})
		}
	}
	return findings
}

func validateRequiredFlutterAndGoKeys(relPath string, job jobCacheSpec, requireWinBuild bool) []toolutil.Finding {
	var findings []toolutil.Finding
	if !job.flutterCacheEnabled || job.flutterPubCacheDisabled {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-01",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 subosito/flutter-action 未启用 SDK 与 Pub 缓存（需 cache: true 且不禁用 pub-cache）", job.name),
			FixHint: "在 Setup Flutter 步骤中启用 cache: true 并保留默认 pub-cache",
		})
	}
	if job.flutterStepID != "flutter" {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Setup Flutter 步骤缺少 id: flutter，steps.flutter.outputs.VERSION 将静默为空", job.name),
			FixHint: "在 Setup Flutter 步骤显式设置 id: flutter",
		})
	}

	requiredKeys := []struct {
		name string
		val  string
	}{
		{"Flutter SDK version (flutter-version)", job.flutterVersion},
		{"Flutter SDK channel", job.flutterChannel},
		{"Flutter SDK cache-key", job.flutterCacheKey},
		{"Go build cache key (-go-build-)", job.goCache.key},
	}
	if requireWinBuild {
		requiredKeys = append(requiredKeys, struct {
			name string
			val  string
		}{"Windows native build cache key (-flutter-win-build-)", job.winBuildCache.key})
	}
	for _, item := range requiredKeys {
		if item.val == "" {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 缺少必填构建缓存配置: %s", job.name, item.name),
				FixHint: "在工作流中补齐该缓存项并与另一工作流保持键一致",
			})
			continue
		}
		if strings.Contains(item.val, "github.job") || strings.Contains(item.val, "github.workflow") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-02",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 的缓存键 %s 混入了 job/workflow 名，会阻断 CI 与发版互通", job.name, item.name),
				FixHint: "从缓存键中移除 github.job 与 github.workflow",
			})
		}
	}
	return findings
}

func validateGoCacheDetails(relPath string, job jobCacheSpec) []toolutil.Finding {
	if !job.goCacheFound {
		return nil
	}
	var findings []toolutil.Finding
	if !job.setupGoFound || job.setupGoStepID != "setup-go" || !job.setupGoCacheDisabled || job.setupGoVersion == "" {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 actions/setup-go 必须配置 id: setup-go、非空 go-version 且 cache: false（交由自定义 GOCACHE 缓存）", job.name),
			FixHint: "在 Setup Go 步骤声明 id: setup-go、go-version 与 cache: false",
		})
	}
	if !job.hasGoCacheEnvExport {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 缺少将 GOCACHE 写入 GITHUB_ENV 的步骤，Go 构建缓存将为空目录", job.name),
			FixHint: "在缓存步骤前创建 runner temp 下的 go-build-cache 目录并导出 GOCACHE 到 GITHUB_ENV",
		})
	}
	for _, token := range []string{"steps.setup-go.outputs.go-version", ".dev-tools/**/*.go", ".dev-tools/go.mod"} {
		if !strings.Contains(job.goCache.key, token) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-03",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 的 Go 构建缓存键缺少关键指纹: %s", job.name, token),
				FixHint: "在 Go 缓存 key 中补齐 Go 版本输出与 .dev-tools 源码/go.mod 哈希",
			})
		}
	}
	if !strings.Contains(strings.Join(job.goCache.restoreKeys, "\n"), "steps.setup-go.outputs.go-version") {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Go 构建缓存 restore-keys 未绑定 steps.setup-go.outputs.go-version", job.name),
			FixHint: "在 Go 缓存 restore-keys 前缀中包含 ${{ steps.setup-go.outputs.go-version }}",
		})
	}
	return findings
}

func validateWindowsBuildCacheDetails(relPath string, job jobCacheSpec) []toolutil.Finding {
	if !job.winBuildCacheFound {
		return nil
	}
	var findings []toolutil.Finding
	if job.msvcStepID != "msvc" {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 缺少 id: msvc 的 MSVC 工具链指纹探测步骤，steps.msvc.outputs.fingerprint 将静默为空", job.name),
			FixHint: "添加 id: msvc 步骤探测 VS/MSVC 版本并输出 fingerprint 到 GITHUB_OUTPUT",
		})
	}
	key := job.winBuildCache.key
	requiredKeyTokens := []string{
		"**/pubspec.lock",
		"windows/CMakeLists.txt",
		"windows/runner/CMakeLists.txt",
		"windows/flutter/CMakeLists.txt",
		"windows/flutter/generated_plugins.cmake",
		"steps.msvc.outputs.fingerprint",
	}
	for _, token := range requiredKeyTokens {
		if !strings.Contains(key, token) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-03",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 的 Windows 原生构建缓存键缺少关键依赖或工具链指纹: %s", job.name, token),
				FixHint: "在 Windows 原生构建缓存 key 中补齐该指纹",
			})
		}
	}
	hasFlutterVer := strings.Contains(key, "steps.flutter.outputs.VERSION") ||
		(job.flutterVersion != "" && strings.Contains(key, job.flutterVersion))
	if !hasFlutterVer {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Windows 原生构建缓存键未绑定当前 Flutter 版本，升级 SDK 时会命中旧 ABI 缓存", job.name),
			FixHint: "在 Windows 原生构建缓存 key 中引用 ${{ steps.flutter.outputs.VERSION }}",
		})
	}

	paths := job.winBuildCache.paths
	for _, reqPath := range []string{"build/windows/x64", ".dart_tool/flutter_build"} {
		if !slices.Contains(paths, reqPath) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-03",
				File:    relPath,
				Message: fmt.Sprintf("作业 %s 的 Windows 原生构建缓存 path 缺少必备增量目录: %s", job.name, reqPath),
				FixHint: "在 Windows 原生构建缓存 path 中包含 build/windows/x64 与 .dart_tool/flutter_build",
			})
		}
	}
	hasBareEphemeral := slices.Contains(paths, "windows/flutter/ephemeral")
	globIdx := slices.Index(paths, "windows/flutter/ephemeral/*")
	exclIdx := slices.Index(paths, "!windows/flutter/ephemeral/.plugin_symlinks")
	if hasBareEphemeral || globIdx < 0 || exclIdx < 0 || exclIdx < globIdx {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Windows 原生构建缓存 path 必须先写 windows/flutter/ephemeral/* 再跟 !windows/flutter/ephemeral/.plugin_symlinks", job.name),
			FixHint: "调整 path 顺序，确保 windows/flutter/ephemeral/* 位于 !windows/flutter/ephemeral/.plugin_symlinks 之前且无裸目录写法",
		})
	}
	return findings
}

func validateWorkflowPitfalls(spec workflowCacheSpec) []toolutil.Finding {
	var findings []toolutil.Finding
	if spec.hasLegacyCacheAction {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-04",
			File:    spec.relPath,
			Message: "使用了旧版 actions/cache@v1~v4（Node 20 已废弃）",
			FixHint: "升级为 actions/cache@v5",
		})
	}
	if spec.hasInvalidScopeRunnerEnv {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-04",
			File:    spec.relPath,
			Message: "workflow 顶层或 job 级 env 不支持引用 runner.* 上下文",
			FixHint: "改在步骤内写入 GITHUB_ENV",
		})
	}
	if spec.hasUnquotedTrailingKey {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-04",
			File:    spec.relPath,
			Message: "以冒号结尾的 cache-key/pub-cache-key 未加引号，会导致 GitHub Actions YAML 解析失败",
			FixHint: "使用单引号包裹该键值",
		})
	}
	for _, job := range spec.jobs {
		if job.hasFlutterAction && job.hasCustomPubCacheOverride {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-05",
				File:    spec.relPath,
				Message: fmt.Sprintf("作业 %s 同时启用了 flutter-action 内置缓存与自定义 PUB_CACHE 覆写，会导致 Pub 缓存失配或重复缓存", job.name),
				FixHint: "移除手动 PUB_CACHE 覆写，统一交由 subosito/flutter-action 管理 SDK 与 Pub 缓存",
			})
		}
	}
	return findings
}

func compareWorkflowPair(ciSpec, relSpec workflowCacheSpec, hasRust bool) []toolutil.Finding {
	ciWin, ciOK := findWindowsBuildJob(ciSpec)
	relWin, relOK := findWindowsBuildJob(relSpec)
	if !ciOK || !relOK {
		return nil
	}

	var findings []toolutil.Finding
	scalarPairs := []struct {
		label string
		a, b  string
	}{
		{"flutter-version", ciWin.flutterVersion, relWin.flutterVersion},
		{"Flutter channel", ciWin.flutterChannel, relWin.flutterChannel},
		{"Flutter SDK cache-key", ciWin.flutterCacheKey, relWin.flutterCacheKey},
		{"Flutter pub-cache-key", ciWin.flutterPubCacheKey, relWin.flutterPubCacheKey},
		{"Go setup go-version", ciWin.setupGoVersion, relWin.setupGoVersion},
		{"Go build cache key", ciWin.goCache.key, relWin.goCache.key},
		{"Windows native build cache key", ciWin.winBuildCache.key, relWin.winBuildCache.key},
	}
	for _, p := range scalarPairs {
		if p.a != p.b {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relSpec.relPath,
				Message: fmt.Sprintf("日常 CI (%s) 与发版工作流 (%s) 的 %s 不一致（ci=%q vs release=%q），无法共享缓存", ciWin.name, relWin.name, p.label, p.a, p.b),
				FixHint: "将 ci.yml 与 release.yml 的 Windows 构建作业该缓存配置对齐为完全一致的值",
			})
		}
	}

	slicePairs := []struct {
		label string
		a, b  []string
	}{
		{"Go build cache path", ciWin.goCache.paths, relWin.goCache.paths},
		{"Go build restore-keys", ciWin.goCache.restoreKeys, relWin.goCache.restoreKeys},
		{"Windows native build cache path", ciWin.winBuildCache.paths, relWin.winBuildCache.paths},
		{"Windows native build restore-keys", ciWin.winBuildCache.restoreKeys, relWin.winBuildCache.restoreKeys},
	}
	for _, p := range slicePairs {
		if !slices.Equal(p.a, p.b) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relSpec.relPath,
				Message: fmt.Sprintf("日常 CI (%s) 与发版工作流 (%s) 的 %s 列表不一致（ci=%v vs release=%v），会导致缓存版本哈希不互通", ciWin.name, relWin.name, p.label, p.a, p.b),
				FixHint: "将 ci.yml 与 release.yml 的缓存 path/restore-keys 保持完全一致（含顺序）",
			})
		}
	}
	if hasRust {
		findings = append(findings, compareRustCachePair(relSpec.relPath, ciWin, relWin)...)
	}
	return findings
}

func emitJSON(workflows []string, findings []toolutil.Finding, stdout, stderr io.Writer) int {
	report := buildCacheReport{
		Name:      "verify-build-cache",
		Title:     "云端构建缓存配置与同仓互通门禁",
		Status:    "passed",
		Passed:    len(findings) == 0,
		Workflows: workflows,
		Findings:  findings,
	}
	exitCode := 0
	if len(findings) > 0 {
		report.Status = "failed"
		exitCode = 1
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(report); err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-build-cache] 编码 JSON 失败: %v\n", err)
		return 1
	}
	return exitCode
}

func emitHuman(workflows []string, findings []toolutil.Finding, stdout, stderr io.Writer) int {
	if len(findings) > 0 {
		for _, f := range findings {
			_, _ = fmt.Fprintf(stderr, "%s\n", f.String())
		}
		_, _ = fmt.Fprintf(stderr, "[verify-build-cache] FAIL (%d findings)\n", len(findings))
		return 1
	}
	if _, err := fmt.Fprintf(stdout, "[verify-build-cache] PASS: %s 全部构建缓存键与路径互通且合规\n", strings.Join(workflows, " <-> ")); err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-build-cache] 写入输出失败: %v\n", err)
		return 1
	}
	return 0
}
