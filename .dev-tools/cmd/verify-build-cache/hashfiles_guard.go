package main

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"picacomic-devtools/common/toolutil"
)

var (
	hashFilesCallRe   = regexp.MustCompile(`hashFiles\(([^)]*)\)`)
	quotedArgStringRe = regexp.MustCompile(`'([^']+)'|"([^"]+)"`)
)

// extractHashFilesLiterals returns every literal (non-wildcard, non-negation) path argument
// referenced inside hashFiles(...) calls of a GitHub Actions cache key expression.
func extractHashFilesLiterals(expr string) []string {
	matches := hashFilesCallRe.FindAllStringSubmatch(expr, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range matches {
		for _, q := range quotedArgStringRe.FindAllStringSubmatch(m[1], -1) {
			raw := q[1]
			if raw == "" {
				raw = q[2]
			}
			lit := normalizeHashFilesLiteral(raw)
			if lit == "" || seen[lit] {
				continue
			}
			seen[lit] = true
			out = append(out, lit)
		}
	}
	return out
}

func normalizeHashFilesLiteral(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "!") {
		return ""
	}
	if strings.ContainsAny(trimmed, "*?[{") {
		return ""
	}
	normalized := strings.ReplaceAll(trimmed, `\`, "/")
	normalized = strings.TrimPrefix(normalized, "./")
	normalized = path.Clean(normalized)
	if normalized == "." || strings.HasPrefix(normalized, "../") {
		return ""
	}
	return normalized
}

func validateHashFilesLiterals(absRoot string, spec workflowCacheSpec) []toolutil.Finding {
	isGitRoot := isExactGitRepoRoot(absRoot)
	var findings []toolutil.Finding
	reported := map[string]bool{}

	for _, job := range spec.jobs {
		for _, cs := range job.allCacheSteps {
			for _, lit := range extractHashFilesLiterals(cs.key) {
				if spec.generatedBeforeRestore[lit] {
					continue
				}
				dedupKey := job.name + "|" + lit
				if reported[dedupKey] {
					continue
				}
				reported[dedupKey] = true
				if finding, bad := checkSingleHashFilesLiteral(absRoot, isGitRoot, spec.relPath, job.name, lit); bad {
					findings = append(findings, finding)
				}
			}
		}
	}
	return findings
}

func checkSingleHashFilesLiteral(absRoot string, isGitRoot bool, relWorkflow, jobName, lit string) (toolutil.Finding, bool) {
	if isGitRoot {
		if gitFileIsTracked(absRoot, lit) {
			return toolutil.Finding{}, false
		}
		reason := "未被 Git 追踪（克隆后缺失会导致 hashFiles 返回空串并引发假命中）"
		if gitFileIsIgnored(absRoot, lit) {
			reason = "已被 .gitignore 忽略且未被 Git 追踪（克隆后缺失会导致 hashFiles 返回空串并引发假命中）"
		}
		return toolutil.Finding{
			RuleID:  "CACHE-06",
			File:    relWorkflow,
			Message: fmt.Sprintf("作业 %s 缓存键 hashFiles 字面量路径 %q %s", jobName, lit, reason),
			FixHint: fmt.Sprintf("将 %s 纳入 Git 追踪，改用已追踪的输入文件，或在工作流注释 # cache-generated-before-restore: %s 标明缓存恢复前已生成", lit, lit),
		}, true
	}

	if isIgnoredByLocalGitignore(absRoot, lit) {
		return toolutil.Finding{
			RuleID:  "CACHE-06",
			File:    relWorkflow,
			Message: fmt.Sprintf("作业 %s 缓存键 hashFiles 字面量路径 %q 被 .gitignore 忽略，新鲜检出时不存在将导致缓存假命中", jobName, lit),
			FixHint: fmt.Sprintf("取消忽略并追踪 %s，或在工作流注释 # cache-generated-before-restore: %s 标明缓存恢复前已生成", lit, lit),
		}, true
	}
	fullPath := filepath.Join(absRoot, filepath.FromSlash(lit))
	if !toolutil.PathFileExists(fullPath) {
		return toolutil.Finding{
			RuleID:  "CACHE-06",
			File:    relWorkflow,
			Message: fmt.Sprintf("作业 %s 缓存键 hashFiles 字面量路径 %q 在仓库中不存在，会导致 hashFiles 返回空串并引发缓存假命中", jobName, lit),
			FixHint: fmt.Sprintf("确认文件路径 %s 正确且随源码提交，或改用已存在的锁文件/构建清单", lit),
		}, true
	}
	return toolutil.Finding{}, false
}

func isExactGitRepoRoot(absRoot string) bool {
	if _, err := os.Stat(filepath.Join(absRoot, ".git")); err != nil {
		return false
	}
	cmd := exec.Command("git", "-C", absRoot, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	topCanon, err := toolutil.CanonicalPath(strings.TrimSpace(string(out)))
	if err != nil {
		return false
	}
	return toolutil.SamePath(topCanon, absRoot)
}

func gitFileIsTracked(absRoot, relSlash string) bool {
	cmd := exec.Command("git", "-C", absRoot, "ls-files", "--error-unmatch", "--", relSlash)
	return cmd.Run() == nil
}

func gitFileIsIgnored(absRoot, relSlash string) bool {
	cmd := exec.Command("git", "-C", absRoot, "check-ignore", "-q", "--", relSlash)
	return cmd.Run() == nil
}

func isIgnoredByLocalGitignore(absRoot, relSlash string) bool {
	segments := strings.Split(relSlash, "/")
	for depth := 0; depth < len(segments); depth++ {
		dirRel := strings.Join(segments[:depth], "/")
		subRel := strings.Join(segments[depth:], "/")
		giPath := filepath.Join(absRoot, filepath.FromSlash(dirRel), ".gitignore")
		raw, err := os.ReadFile(giPath)
		if err != nil {
			continue
		}
		if matchSimpleGitignore(string(raw), subRel) {
			return true
		}
	}
	return false
}

func matchSimpleGitignore(content, relSlash string) bool {
	ignored := false
	base := path.Base(relSlash)
	for _, rawLine := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		negated := strings.HasPrefix(line, "!")
		if negated {
			line = strings.TrimSpace(strings.TrimPrefix(line, "!"))
		}
		pat := strings.TrimPrefix(strings.ReplaceAll(line, `\`, "/"), "/")
		if pat == "" {
			continue
		}
		if matchGitignorePattern(pat, relSlash, base) {
			ignored = !negated
		}
	}
	return ignored
}

func matchGitignorePattern(pat, relSlash, base string) bool {
	if strings.HasSuffix(pat, "/") {
		dirPrefix := strings.TrimSuffix(pat, "/") + "/"
		return strings.HasPrefix(relSlash, dirPrefix) || strings.Contains(relSlash, "/"+dirPrefix)
	}
	if strings.Contains(pat, "/") {
		if pat == relSlash {
			return true
		}
		matched, _ := path.Match(pat, relSlash)
		return matched
	}
	if pat == base || pat == relSlash {
		return true
	}
	matched, _ := path.Match(pat, base)
	return matched
}
