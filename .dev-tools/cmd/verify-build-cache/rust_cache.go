package main

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"picacomic-devtools/common/toolutil"
)

func detectRustRepo(absRoot string) bool {
	found := false
	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != absRoot && (toolutil.IsIgnoredWalkDir(d.Name()) || d.Name() == ".dev-tools") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "Cargo.toml" || d.Name() == "Cargo.lock" {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func isCargoCacheSpec(cs cacheStepSpec) bool {
	lowerKey := strings.ToLower(cs.key)
	if strings.Contains(lowerKey, "cargo") || strings.Contains(lowerKey, "rust") {
		return true
	}
	for _, p := range cs.paths {
		lp := strings.ToLower(p)
		if strings.Contains(lp, ".cargo") || strings.Contains(lp, "cargo_home") {
			return true
		}
	}
	return false
}

func validateRustCacheForWindowsJob(relPath string, job jobCacheSpec) []toolutil.Finding {
	if !job.isWindows {
		return nil
	}
	if job.swatinemRustCacheFound {
		return validateSwatinemRustCache(relPath, job)
	}
	if !job.rustCacheFound {
		return []toolutil.Finding{{
			RuleID:  "CACHE-07",
			File:    relPath,
			Message: fmt.Sprintf("检测到 Rust 工程（Cargo.toml/Cargo.lock），但 Windows 作业 %s 未配置 Cargo/target 构建缓存", job.name),
			FixHint: "在 Windows 构建作业中配置 actions/cache@v5（缓存 ~/.cargo 与 target 并绑定 Cargo.lock + Rust/MSVC 指纹）或 Swatinem/rust-cache@v2",
		}}
	}

	var findings []toolutil.Finding
	cs := job.rustCache
	if strings.Contains(cs.key, "github.job") || strings.Contains(cs.key, "github.workflow") {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-02",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Rust 缓存键混入了 github.job/github.workflow，会阻断 CI 与发版互通", job.name),
			FixHint: "从 Rust 缓存键中移除 github.job 与 github.workflow",
		})
	}
	if !strings.Contains(cs.key, "Cargo.lock") {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-07",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Rust 缓存键未绑定 Cargo.lock 哈希", job.name),
			FixHint: "在 Rust 缓存 key 中加入 hashFiles('**/Cargo.lock') 或具体 Cargo.lock 路径",
		})
	}
	if !hasRustToolchainFingerprint(cs.key) {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-07",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Rust 缓存键未绑定 Rust/MSVC 工具链指纹", job.name),
			FixHint: "在 Rust 缓存 key 中引用 steps.msvc.outputs.fingerprint 或 Rust 工具链版本指纹",
		})
	}
	if !hasCargoAndTargetPaths(cs.paths) {
		findings = append(findings, toolutil.Finding{
			RuleID:  "CACHE-07",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Rust 缓存 path 必须同时包含 Cargo 目录与 target 编译产物目录", job.name),
			FixHint: "在 Rust 缓存 path 中同时包含 ~/.cargo/registry（或 CARGO_HOME）与 target 目录",
		})
	}
	return findings
}

func validateSwatinemRustCache(relPath string, job jobCacheSpec) []toolutil.Finding {
	cs := job.swatinemRustCache
	combined := cs.key + " " + cs.sharedKey
	if strings.Contains(combined, "github.job") || strings.Contains(combined, "github.workflow") {
		return []toolutil.Finding{{
			RuleID:  "CACHE-02",
			File:    relPath,
			Message: fmt.Sprintf("作业 %s 的 Swatinem/rust-cache 键混入了 github.job/github.workflow，会阻断互通", job.name),
			FixHint: "从 key/shared-key 中移除 github.job 与 github.workflow",
		}}
	}
	return nil
}

func hasRustToolchainFingerprint(key string) bool {
	lower := strings.ToLower(key)
	for _, tok := range []string{"msvc", "rustc", "rust-toolchain", "rust-version", "steps.rust."} {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func hasCargoAndTargetPaths(paths []string) bool {
	hasCargo := false
	hasTarget := false
	for _, p := range paths {
		lp := strings.ToLower(p)
		if strings.Contains(lp, ".cargo") || strings.Contains(lp, "cargo_home") || strings.Contains(lp, "cargo/") || strings.Contains(lp, `cargo\`) {
			hasCargo = true
		}
		if lp == "target" || strings.HasSuffix(lp, "/target") || strings.HasSuffix(lp, `\target`) || strings.Contains(lp, "/target/") {
			hasTarget = true
		}
	}
	return hasCargo && hasTarget
}

func compareRustCachePair(relPath string, ciJob, relJob jobCacheSpec) []toolutil.Finding {
	var findings []toolutil.Finding
	if ciJob.swatinemRustCacheFound != relJob.swatinemRustCacheFound || ciJob.rustCacheFound != relJob.rustCacheFound {
		return []toolutil.Finding{{
			RuleID:  "CACHE-01",
			File:    relPath,
			Message: "日常 CI 与发版工作流的 Rust 缓存实现方式不一致，无法共享缓存",
			FixHint: "在 ci.yml 与 release.yml 的 Windows 构建作业中使用一致的 Rust 缓存方案",
		}}
	}
	if ciJob.swatinemRustCacheFound {
		if ciJob.swatinemRustCache.workspaces != relJob.swatinemRustCache.workspaces ||
			ciJob.swatinemRustCache.sharedKey != relJob.swatinemRustCache.sharedKey ||
			ciJob.swatinemRustCache.key != relJob.swatinemRustCache.key {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: "日常 CI 与发版工作流的 Swatinem/rust-cache 配置（workspaces/shared-key/key）不一致",
				FixHint: "将 ci.yml 与 release.yml 的 Swatinem/rust-cache 参数对齐",
			})
		}
		return findings
	}
	if ciJob.rustCacheFound {
		if ciJob.rustCache.key != relJob.rustCache.key {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: fmt.Sprintf("日常 CI 与发版工作流的 Rust 缓存键不一致（ci=%q vs release=%q）", ciJob.rustCache.key, relJob.rustCache.key),
				FixHint: "将 ci.yml 与 release.yml 的 Rust 缓存 key 保持完全一致",
			})
		}
		if !slices.Equal(ciJob.rustCache.paths, relJob.rustCache.paths) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: "日常 CI 与发版工作流的 Rust 缓存 path 列表不一致",
				FixHint: "将 ci.yml 与 release.yml 的 Rust 缓存 path 与顺序对齐",
			})
		}
		if !slices.Equal(ciJob.rustCache.restoreKeys, relJob.rustCache.restoreKeys) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CACHE-01",
				File:    relPath,
				Message: "日常 CI 与发版工作流的 Rust 缓存 restore-keys 不一致",
				FixHint: "将 ci.yml 与 release.yml 的 Rust 缓存 restore-keys 对齐",
			})
		}
	}
	return findings
}
