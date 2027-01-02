package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"picacomic-devtools/common/toolutil"
)

const (
	maxProdFileLines = 1000
	maxTestFileLines = 1500
)

var sizeCheckSkipDirs = map[string]bool{
	".git":                 true,
	".dart_tool":           true,
	"node_modules":         true,
	"vendor":               true,
	"target":               true,
	"dist":                 true,
	"dist-app":             true,
	"build":                true,
	"ephemeral":            true,
	"out":                  true,
	"coverage":             true,
	".tmp":                 true,
	".dev-workspace":       true,
	"release-raw-artifact": true,
	"__pycache__":          true,
	".venv":                true,
	"venv":                 true,
	".next":                true,
	".nuxt":                true,
	".cache":               true,
	"testdata":             true,
}

// 外来开源仓既有大文件单调棘轮上限：只允许缩减、禁止再膨胀，任何新增文件严格执行 1000 行上限。
var legacyFileSizeRatchet = map[string]int{
	"backend/lib/server.dart":                      7133,
	"lib/pages/comic_page.dart":                    2666,
	"lib/network/pica_server.dart":                 1605,
	"lib/pages/favorites/local_favorites.dart":     1293,
	"lib/network/eh_network/eh_main_network.dart":  1208,
	"lib/pages/download_page.dart":                 1195,
	"lib/network/jm_network/jm_network.dart":       1164,
	"lib/pages/favorites/main_favorites_page.dart": 1092,
	"lib/components/comic_tile.dart":               1075,
	"lib/network/picacg_network/methods.dart":      1040,
}

var sizeCheckNonCodeExts = map[string]bool{
	".md": true, ".txt": true, ".rst": true, ".adoc": true,
	".json": true, ".jsonc": true, ".jsonl": true,
	".yaml": true, ".yml": true, ".toml": true, ".xml": true, ".ini": true, ".cfg": true,
	".csv": true, ".tsv": true, ".svg": true, ".lock": true, ".sum": true, ".log": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true, ".bmp": true,
	".pdf": true, ".zip": true, ".gz": true, ".tar": true, ".7z": true, ".rar": true,
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".wasm": true, ".bin": true,
	".ttf": true, ".otf": true, ".woff": true, ".woff2": true,
	".mp3": true, ".mp4": true, ".wav": true, ".ogg": true, ".webm": true,
	".map": true, ".snap": true, ".patch": true, ".diff": true,
}

var sizeCheckNonCodeNames = map[string]bool{
	"license": true, "license.md": true, "license.txt": true,
	"notice": true, "copying": true,
	"pnpm-lock.yaml": true, "package-lock.json": true, "yarn.lock": true,
	"cargo.lock": true, "go.sum": true, "uv.lock": true, "poetry.lock": true, "pubspec.lock": true,
	".gitignore": true, ".gitattributes": true, ".editorconfig": true,
	".dockerignore": true, ".npmrc": true, ".prettierignore": true,
}

func checkFileSizeLimits(absRoot string) []toolutil.Finding {
	var findings []toolutil.Finding
	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != absRoot && sizeCheckSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if f, hit := inspectSingleFileSize(absRoot, p, d.Name()); hit {
			findings = append(findings, f)
		}
		return nil
	})
	return findings
}

func inspectSingleFileSize(absRoot, path, name string) (toolutil.Finding, bool) {
	if shouldSkipFileSizeCheck(name) {
		return toolutil.Finding{}, false
	}
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return toolutil.Finding{}, false
	}
	rel = filepath.ToSlash(rel)
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || isBinaryPayload(raw) || isGeneratedSource(raw) {
		return toolutil.Finding{}, false
	}
	lines := countTextLines(raw)
	limit := maxProdFileLines
	kind := "生产代码"
	if ratchetMax, ok := legacyFileSizeRatchet[rel]; ok {
		limit = ratchetMax
		kind = "存量棘轮代码"
	} else if isTestSourcePath(rel) {
		limit = maxTestFileLines
		kind = "测试代码"
	}
	if lines <= limit {
		return toolutil.Finding{}, false
	}
	return toolutil.Finding{
		RuleID:  "SIZE-01",
		File:    rel,
		Line:    lines,
		Message: fmt.Sprintf("%s单文件行数超限（%d 行 > 上限 %d 行）", kind, lines, limit),
		FixHint: fmt.Sprintf("按职责拆分为多个高内聚小模块，将单文件控制在 %d 行以内", limit),
	}, true
}

func shouldSkipFileSizeCheck(name string) bool {
	lower := strings.ToLower(name)
	if sizeCheckNonCodeNames[lower] {
		return true
	}
	if strings.HasSuffix(lower, ".min.js") ||
		strings.HasSuffix(lower, ".min.css") ||
		strings.HasSuffix(lower, ".g.dart") ||
		strings.HasSuffix(lower, ".freezed.dart") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(lower))
	return sizeCheckNonCodeExts[ext]
}

func isBinaryPayload(raw []byte) bool {
	sample := raw
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

func isGeneratedSource(raw []byte) bool {
	clean := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	limit := len(clean)
	if limit > 2048 {
		limit = 2048
	}
	head := strings.ReplaceAll(string(clean[:limit]), "\r\n", "\n")
	lines := strings.Split(head, "\n")
	if len(lines) > 15 {
		lines = lines[:15]
	}
	for _, line := range lines {
		lower := strings.ToLower(strings.TrimSpace(line))
		if (strings.Contains(lower, "code generated") && strings.Contains(lower, "do not edit")) ||
			strings.HasPrefix(lower, "// generated code - do not modify by hand") ||
			strings.Contains(lower, "@generated") ||
			strings.Contains(lower, "auto-generated") ||
			strings.Contains(lower, "autogenerated") {
			return true
		}
	}
	return false
}

func countTextLines(raw []byte) int {
	if len(raw) == 0 {
		return 0
	}
	n := bytes.Count(raw, []byte{'\n'})
	if raw[len(raw)-1] != '\n' {
		n++
	}
	return n
}

func isTestSourcePath(relSlash string) bool {
	parts := strings.Split(relSlash, "/")
	for _, seg := range parts[:len(parts)-1] {
		lower := strings.ToLower(seg)
		if lower == "tests" || lower == "test" || lower == "__tests__" {
			return true
		}
	}
	base := parts[len(parts)-1]
	lower := strings.ToLower(base)
	if strings.HasPrefix(lower, "test_") ||
		strings.Contains(lower, "_test.") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.Contains(lower, "_spec.") {
		return true
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Spec")
}
