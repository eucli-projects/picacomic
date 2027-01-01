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
			if _, werr := fmt.Fprintf(stdout, "用法: verify-build-cache [--root <DIR>] [--json] [--help]\n\n校验日常 CI 与发版工作流的云端缓存键/路径互通性、依赖指纹完整性与 YAML 合规性。\n"); werr != nil {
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
		findings = append(findings, validateSingleWorkflow(spec)...)
	}

	if len(specs) == 2 {
		findings = append(findings, compareWorkflowPair(specs[0], specs[1])...)
	}

	// 顺带扫描同目录其余工作流的通用 CACHE-04 YAML/动作陷阱。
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

func validateSingleWorkflow(spec workflowCacheSpec) []toolutil.Finding {
	var findings []toolutil.Finding
	findings = append(findings, validateRequiredKeys(spec)...)
	findings = append(findings, validateGoCacheDetails(spec)...)
	findings = append(findings, validateWindowsBuildCacheDetails(spec)...)
	findings = append(findings, validateWorkflowPitfalls(spec)...)
	return findings
}

func validateRequiredKeys(spec workflowCacheSpec) []toolutil.Finding {
	var findings []toolutil.Finding
	if !spec.flutterCacheEnabled || spec.flutterPubCacheDisabled {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-01",
			File:    spec.relPath,
			Message: "subosito/flutter-action 未启用 SDK 与 Pub 缓存（需 cache: true 且不禁用 pub-cache）",
			FixHint: "在 Setup Flutter 步骤中启用 cache: true 并保留默认 pub-cache",
		})
	}

	requiredKeys := []struct {
		name string
		val  string
	}{
		{"Flutter SDK version (flutter-version)", spec.flutterVersion},
		{"Flutter SDK cache-key", spec.flutterCacheKey},
		{"Go build cache key (-go-build-)", spec.goCache.key},
		{"Windows native build cache key (-flutter-win-build-)", spec.winBuildCache.key},
	}
	for _, item := range requiredKeys {
		if item.val == "" {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    spec.relPath,
				Message: "缺少必填构建缓存配置: " + item.name,
				FixHint: "在工作流中补齐该缓存项并与另一工作流保持键一致",
			})
			continue
		}
		if strings.Contains(item.val, "github.job") || strings.Contains(item.val, "github.workflow") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-02",
				File:    spec.relPath,
				Message: fmt.Sprintf("缓存键 %s 混入了 job/workflow 名，会阻断 CI 与发版互通", item.name),
				FixHint: "从缓存键中移除 github.job 与 github.workflow",
			})
		}
	}
	return findings
}

func validateGoCacheDetails(spec workflowCacheSpec) []toolutil.Finding {
	if !spec.goCacheFound {
		return nil
	}
	var findings []toolutil.Finding
	if !strings.Contains(spec.goCache.key, "steps.setup-go.outputs.go-version") {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    spec.relPath,
			Message: "Go 构建缓存键未绑定真实 Go 版本输出（steps.setup-go.outputs.go-version），工具链升级后会永久失配",
			FixHint: "为 Setup Go 设置 id: setup-go 并在 Go 缓存 key/restore-keys 引用 ${{ steps.setup-go.outputs.go-version }}",
		})
	}
	return findings
}

func validateWindowsBuildCacheDetails(spec workflowCacheSpec) []toolutil.Finding {
	if !spec.winBuildCacheFound {
		return nil
	}
	var findings []toolutil.Finding
	key := spec.winBuildCache.key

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
				File:    spec.relPath,
				Message: "Windows 原生构建缓存键缺少关键依赖或工具链指纹: " + token,
				FixHint: "在 Windows 原生构建缓存 key 中补齐该指纹",
			})
		}
	}
	hasFlutterVer := strings.Contains(key, "steps.flutter.outputs.VERSION") ||
		(spec.flutterVersion != "" && strings.Contains(key, spec.flutterVersion))
	if !hasFlutterVer {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    spec.relPath,
			Message: "Windows 原生构建缓存键未绑定当前 Flutter 版本，升级 SDK 时会命中旧 ABI 缓存",
			FixHint: "在 Windows 原生构建缓存 key 中引用 ${{ steps.flutter.outputs.VERSION }}",
		})
	}

	hasBareEphemeral := slices.Contains(spec.winBuildCache.paths, "windows/flutter/ephemeral")
	hasGlobEphemeral := slices.Contains(spec.winBuildCache.paths, "windows/flutter/ephemeral/*")
	hasExcludeSymlinks := slices.Contains(spec.winBuildCache.paths, "!windows/flutter/ephemeral/.plugin_symlinks")
	if hasBareEphemeral || !hasGlobEphemeral || !hasExcludeSymlinks {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-03",
			File:    spec.relPath,
			Message: "Windows 原生构建缓存 path 必须使用 windows/flutter/ephemeral/* 配合 !windows/flutter/ephemeral/.plugin_symlinks（裸写目录会使排除失效）",
			FixHint: "将 path 中的 windows/flutter/ephemeral 改为 windows/flutter/ephemeral/* 并紧跟 !windows/flutter/ephemeral/.plugin_symlinks",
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
	if spec.hasFlutterAction && spec.hasCustomPubCacheOverride {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-05",
			File:    spec.relPath,
			Message: "同时启用了 flutter-action 内置缓存与自定义 PUB_CACHE 覆写，会导致 Pub 缓存失配或重复缓存",
			FixHint: "移除手动 PUB_CACHE 覆写，统一交由 subosito/flutter-action 管理 SDK 与 Pub 缓存",
		})
	}
	return findings
}

func compareWorkflowPair(ciSpec, relSpec workflowCacheSpec) []toolutil.Finding {
	var findings []toolutil.Finding
	scalarPairs := []struct {
		label string
		a, b  string
	}{
		{"flutter-version", ciSpec.flutterVersion, relSpec.flutterVersion},
		{"Flutter SDK cache-key", ciSpec.flutterCacheKey, relSpec.flutterCacheKey},
		{"Flutter pub-cache-key", ciSpec.flutterPubCacheKey, relSpec.flutterPubCacheKey},
		{"Go build cache key", ciSpec.goCache.key, relSpec.goCache.key},
		{"Windows native build cache key", ciSpec.winBuildCache.key, relSpec.winBuildCache.key},
	}
	for _, p := range scalarPairs {
		if p.a != p.b {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relSpec.relPath,
				Message: fmt.Sprintf("日常 CI 与发版工作流的 %s 不一致（ci=%q vs release=%q），无法共享缓存", p.label, p.a, p.b),
				FixHint: "将 ci.yml 与 release.yml 的该缓存配置对齐为完全一致的值",
			})
		}
	}

	slicePairs := []struct {
		label string
		a, b  []string
	}{
		{"Go build cache path", ciSpec.goCache.paths, relSpec.goCache.paths},
		{"Go build restore-keys", ciSpec.goCache.restoreKeys, relSpec.goCache.restoreKeys},
		{"Windows native build cache path", ciSpec.winBuildCache.paths, relSpec.winBuildCache.paths},
		{"Windows native build restore-keys", ciSpec.winBuildCache.restoreKeys, relSpec.winBuildCache.restoreKeys},
	}
	for _, p := range slicePairs {
		if !slices.Equal(p.a, p.b) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relSpec.relPath,
				Message: fmt.Sprintf("日常 CI 与发版工作流的 %s 列表不一致（ci=%v vs release=%v），会导致缓存版本哈希不互通", p.label, p.a, p.b),
				FixHint: "将 ci.yml 与 release.yml 的缓存 path/restore-keys 保持完全一致（含顺序）",
			})
		}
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
