package main

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"picacomic-devtools/common/toolutil"
)

var dartDirectiveLineRe = regexp.MustCompile(`(?m)^\s*(?:import|export)\s+['"]([^'"]+)['"]`)

// checkDartLayerIsolation enforces that lib/fast_window/ remains a pure,
// business-agnostic desktop shell layer with zero imports/exports from
// any sibling directory under lib/ or lib/main.dart.
func checkDartLayerIsolation(absRoot string) []toolutil.Finding {
	libDir := filepath.Join(absRoot, "lib")
	fwDir := filepath.Join(libDir, "fast_window")
	if _, err := os.Stat(fwDir); err != nil {
		return nil
	}

	selfPkg := readPubspecPackageName(filepath.Join(absRoot, "pubspec.yaml"))
	siblingDirs := discoverLibSiblingDirs(libDir)

	var findings []toolutil.Finding
	_ = filepath.WalkDir(fwDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".dart") {
			return walkErr
		}
		relFromRoot, err := filepath.Rel(absRoot, p)
		if err != nil {
			return err
		}
		relFromLib, err := filepath.Rel(libDir, p)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		findings = append(findings, inspectDartFastWindowFile(
			filepath.ToSlash(relFromRoot),
			filepath.ToSlash(relFromLib),
			string(raw),
			selfPkg,
			siblingDirs,
		)...)
		return nil
	})
	return findings
}

func discoverLibSiblingDirs(libDir string) map[string]bool {
	out := make(map[string]bool)
	entries, err := os.ReadDir(libDir)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "fast_window" || strings.HasPrefix(name, ".") {
			continue
		}
		out[name] = true
	}
	return out
}

func readPubspecPackageName(pubspecPath string) string {
	raw, err := os.ReadFile(pubspecPath)
	if err != nil {
		return ""
	}
	clean := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	for _, line := range strings.Split(strings.ReplaceAll(string(clean), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		trimmed := toolutil.StripYAMLComment(line)
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok || strings.TrimSpace(k) != "name" {
			continue
		}
		return strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return ""
}

func inspectDartFastWindowFile(relFromRoot, relFromLib, src, selfPkg string, siblingDirs map[string]bool) []toolutil.Finding {
	clean := stripDartCommentsPreserveNewlines(src)
	var findings []toolutil.Finding
	for _, m := range dartDirectiveLineRe.FindAllStringSubmatchIndex(clean, -1) {
		uri := strings.TrimSpace(clean[m[2]:m[3]])
		if !isForbiddenFastWindowURI(relFromLib, uri, selfPkg, siblingDirs) {
			continue
		}
		line := 1 + strings.Count(clean[:m[0]], "\n")
		findings = append(findings, toolutil.Finding{
			RuleID:  "ISO-04",
			File:    relFromRoot,
			Line:    line,
			Message: "lib/fast_window/ 通用桌面壳层禁止反向导入上层业务、同级模块或入口文件: " + uri,
			FixHint: "将共享身份、页面导航与业务回调从上层注入 lib/fast_window/，保持桌面壳层单向解耦",
		})
	}
	return findings
}

func stripDartCommentsPreserveNewlines(src string) string {
	b := []byte(strings.ReplaceAll(src, "\r\n", "\n"))
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '"', '\'':
			i = advanceDartString(b, i)
		case '/':
			if i+1 < len(b) && b[i+1] == '/' {
				i = toolutil.BlankUntilNewline(b, i)
			} else if i+1 < len(b) && b[i+1] == '*' {
				i = blankNestedDartBlockComment(b, i)
			}
		}
	}
	return string(b)
}

func advanceDartString(b []byte, start int) int {
	quote := b[start]
	isRaw := start > 0 && b[start-1] == 'r' && (start == 1 || !isDartIdentByte(b[start-2]))
	if start+2 < len(b) && b[start+1] == quote && b[start+2] == quote {
		for i := start + 3; i < len(b); i++ {
			if !isRaw && b[i] == '\\' && i+1 < len(b) {
				i++
				continue
			}
			if i+2 < len(b) && b[i] == quote && b[i+1] == quote && b[i+2] == quote {
				return i + 2
			}
		}
		return len(b) - 1
	}
	for i := start + 1; i < len(b); i++ {
		if b[i] == '\n' {
			return i
		}
		if !isRaw && b[i] == '\\' && i+1 < len(b) {
			i++
			continue
		}
		if b[i] == quote {
			return i
		}
	}
	return len(b) - 1
}

func isDartIdentByte(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '$'
}

func blankNestedDartBlockComment(b []byte, start int) int {
	depth := 1
	b[start], b[start+1] = ' ', ' '
	for i := start + 2; i < len(b); i++ {
		if b[i] == '/' && i+1 < len(b) && b[i+1] == '*' {
			depth++
			b[i], b[i+1] = ' ', ' '
			i++
			continue
		}
		if b[i] == '*' && i+1 < len(b) && b[i+1] == '/' {
			depth--
			b[i], b[i+1] = ' ', ' '
			i++
			if depth == 0 {
				return i
			}
			continue
		}
		if b[i] != '\n' {
			b[i] = ' '
		}
	}
	return len(b) - 1
}

func isForbiddenFastWindowURI(relFromLib, uri, selfPkg string, siblingDirs map[string]bool) bool {
	if uri == "" || strings.HasPrefix(uri, "dart:") {
		return false
	}
	if strings.HasPrefix(uri, "package:") {
		return isForbiddenFastWindowPackageURI(uri, selfPkg, siblingDirs)
	}
	resolved := path.Clean(path.Join(path.Dir(relFromLib), strings.ReplaceAll(uri, `\`, "/")))
	return resolved != "fast_window" && !strings.HasPrefix(resolved, "fast_window/")
}

func isForbiddenFastWindowPackageURI(uri, selfPkg string, siblingDirs map[string]bool) bool {
	rest := strings.TrimPrefix(uri, "package:")
	pkg, rawSubpath, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	subpath := strings.TrimPrefix(path.Clean(rawSubpath), "/")
	if subpath == "fast_window" || strings.HasPrefix(subpath, "fast_window/") {
		return false
	}
	if selfPkg != "" {
		return pkg == selfPkg
	}
	if subpath == "main.dart" {
		return true
	}
	firstSeg, _, _ := strings.Cut(subpath, "/")
	return siblingDirs[firstSeg] || firstSeg == "app" || firstSeg == "features"
}
