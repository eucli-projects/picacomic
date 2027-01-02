package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"picacomic-devtools/common/toolutil"
)

// 外来开源仓既有 Dart 业务文件内联超时单调棘轮上限：
// 仅允许缩减、禁止新增；lib/fast_window/ 与全部新增文件严格执行 0 容忍。
var legacyDartTimeoutRatchet = map[string]int{
	"lib/comic_source/comic_source.dart":                    1,
	"lib/comic_source/parser.dart":                          1,
	"lib/components/comics_list.dart":                       1,
	"lib/components/message.dart":                           1,
	"lib/components/window_frame.dart":                      1,
	"lib/foundation/image_loader/base_image_provider.dart":  1,
	"lib/foundation/image_loader/image_recombine.dart":      1,
	"lib/foundation/image_manager.dart":                     6,
	"lib/foundation/local_favorites.dart":                   1,
	"lib/init.dart":                                         1,
	"lib/main.dart":                                         1,
	"lib/network/app_dio.dart":                              2,
	"lib/network/custom_download_model.dart":                2,
	"lib/network/download_model.dart":                       2,
	"lib/network/eh_network/eh_main_network.dart":           11,
	"lib/network/file_downloader.dart":                      2,
	"lib/network/hitomi_network/fetch_data.dart":            3,
	"lib/network/hitomi_network/hitomi_main_network.dart":   3,
	"lib/network/htmanga_network/htmanga_main_network.dart": 1,
	"lib/network/http_client.dart":                          2,
	"lib/network/jm_network/headers.dart":                   1,
	"lib/network/jm_network/jm_download.dart":               2,
	"lib/network/jm_network/jm_network.dart":                3,
	"lib/network/net_fav_to_local.dart":                     2,
	"lib/network/pica_server.dart":                          4,
	"lib/network/picacg_network/methods.dart":               3,
	"lib/network/webdav.dart":                               3,
	"lib/pages/comic_page.dart":                             2,
	"lib/pages/download_page.dart":                          12,
	"lib/pages/favorites/local_favorites.dart":              4,
	"lib/pages/favorites/local_search_page.dart":            1,
	"lib/pages/favorites/main_favorites_page.dart":          3,
	"lib/pages/favorites/network_favorite_page.dart":        1,
	"lib/pages/main_page.dart":                              3,
	"lib/pages/picacg/comments_page.dart":                   2,
	"lib/pages/reader/reading_logic.dart":                   1,
	"lib/pages/reader/touch_control.dart":                   2,
	"lib/pages/server_comic_page.dart":                      3,
	"lib/pages/server_library_page.dart":                    1,
	"lib/pages/server_tasks_page.dart":                      1,
	"lib/pages/settings/app_settings.dart":                  2,
	"lib/pages/settings/server_settings.dart":               2,
	"lib/pages/settings/settings_page.dart":                 4,
	"lib/pages/webview.dart":                                2,
}

var (
	dartInlineTimeoutRe = regexp.MustCompile(
		`(?:\.\s*timeout\s*\(` +
			`|\bFuture\s*\.\s*delayed\s*\(` +
			`|\bTimer(?:\s*\.\s*periodic)?\s*\(` +
			`|\b(?:connectTimeout|receiveTimeout|sendTimeout|connectionTimeout|idleTimeout)\s*[:=]` +
			`)\s*(?:const\s+)?Duration\s*\(`,
	)
	dartTimeoutExemptRe = regexp.MustCompile(`//\s*timeout-baseline:\s*allow\s*\(([^)\n]+)\)`)
	futureIdentRe       = regexp.MustCompile(`\bFuture\b`)
)

func isNonTestDartFile(relSlash, name string) bool {
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, ".dart") {
		return false
	}
	if strings.HasSuffix(lower, "_test.dart") {
		return false
	}
	return strings.HasPrefix(relSlash, "lib/")
}

func inspectDartTimeoutAntiPatterns(absPath, relSlash string) []toolutil.Finding {
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	clean, exemptLines := blankDartNonCodeAndCollectExemptions(normalized)
	scanTarget := blankBalancedFutureTypeArgs(clean)
	matches := dartInlineTimeoutRe.FindAllStringIndex(scanTarget, -1)
	if len(matches) == 0 {
		return nil
	}

	rawLines := strings.Split(normalized, "\n")
	findings := make([]toolutil.Finding, 0, len(matches))
	for _, loc := range matches {
		startLine := 1 + strings.Count(scanTarget[:loc[0]], "\n")
		endLine := 1 + strings.Count(scanTarget[:loc[1]], "\n")
		if isDartMatchExempted(startLine, endLine, exemptLines, rawLines) {
			continue
		}
		findings = append(findings, ap01Finding(
			relSlash,
			startLine,
			"检测到 Dart 内联硬编码超时或延迟字面量（直接将 Duration(...) 传入 timeout/Timer/Timer.periodic/Future.delayed/Dio 或 HttpClient 超时字段）",
			"将超时时长提取为具名常量或外部可配置参数；若确属非网络 UI 防抖/动画定时器，请在同行或紧邻上一行补充 // timeout-baseline: allow (<原因>)",
		))
	}
	if ratchetMax, ok := legacyDartTimeoutRatchet[relSlash]; ok {
		if len(findings) <= ratchetMax {
			return nil
		}
		for i := range findings {
			findings[i].Message = fmt.Sprintf(
				"存量棘轮文件内联硬编码超时数量超限（%d > 上限 %d）：%s",
				len(findings), ratchetMax, findings[i].Message,
			)
		}
	}
	return findings
}

func isDartMatchExempted(startLine, endLine int, exemptLines map[int]bool, rawLines []string) bool {
	for line := startLine; line <= endLine; line++ {
		if exemptLines[line] {
			return true
		}
	}
	prevLine := startLine - 1
	if prevLine >= 1 && exemptLines[prevLine] && prevLine <= len(rawLines) {
		trimmed := strings.TrimSpace(rawLines[prevLine-1])
		return strings.HasPrefix(trimmed, "//")
	}
	return false
}

// blankBalancedFutureTypeArgs replaces balanced generic type arguments immediately
// following `Future` (e.g. `Future<List<Map<String, Object?>>>`) with spaces while
// preserving newlines and exact byte offsets so arbitrary nesting depths match cleanly.
func blankBalancedFutureTypeArgs(clean string) string {
	locs := futureIdentRe.FindAllStringIndex(clean, -1)
	if len(locs) == 0 {
		return clean
	}
	b := []byte(clean)
	for _, loc := range locs {
		i := skipDartSpace(b, loc[1])
		if i >= len(b) || b[i] != '<' {
			continue
		}
		end := findBalancedAngleEnd(b, i)
		if end < 0 {
			continue
		}
		for p := i; p <= end; p++ {
			if b[p] != '\n' {
				b[p] = ' '
			}
		}
	}
	return string(b)
}

func skipDartSpace(b []byte, pos int) int {
	for pos < len(b) && (b[pos] == ' ' || b[pos] == '\t' || b[pos] == '\n') {
		pos++
	}
	return pos
}

func findBalancedAngleEnd(b []byte, openPos int) int {
	depth := 0
	for i := openPos; i < len(b); i++ {
		switch b[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return i
			}
		case ';', '{', '}':
			return -1
		}
	}
	return -1
}

// blankDartNonCodeAndCollectExemptions blanks Dart comments (// and nested /* */)
// and string literals (single/double/triple-quoted and raw r-prefixed strings)
// while preserving newlines, scanning ${...} interpolations, and recording lines
// carrying valid `// timeout-baseline: allow (<non-empty reason>)` directives.
func blankDartNonCodeAndCollectExemptions(src string) (string, map[int]bool) {
	b := []byte(src)
	exemptLines := make(map[int]bool)
	scanDartSegment(b, 0, false, exemptLines)
	return string(b), exemptLines
}

func scanDartSegment(b []byte, start int, stopOnCloseBrace bool, exemptLines map[int]bool) int {
	braceDepth := 0
	for i := start; i < len(b); i++ {
		ch := b[i]
		if stopOnCloseBrace {
			if ch == '{' {
				braceDepth++
				continue
			}
			if ch == '}' {
				if braceDepth == 0 {
					return i
				}
				braceDepth--
				continue
			}
		}
		switch ch {
		case '/':
			i = handleDartSlash(b, i, exemptLines)
		case 'r':
			if next, handled := tryBlankDartRawString(b, i); handled {
				i = next
			}
		case '\'', '"':
			i = blankDartString(b, i, ch, exemptLines)
		}
	}
	return len(b) - 1
}

func handleDartSlash(b []byte, pos int, exemptLines map[int]bool) int {
	if pos+1 >= len(b) {
		return pos
	}
	if b[pos+1] == '/' {
		end := findLineEnd(b, pos)
		recordDartExemption(b, pos, end, exemptLines)
		return toolutil.BlankUntilNewline(b, pos)
	}
	if b[pos+1] == '*' {
		return blankDartNestedBlockComment(b, pos)
	}
	return pos
}

func findLineEnd(b []byte, start int) int {
	i := start
	for i < len(b) && b[i] != '\n' {
		i++
	}
	return i
}

func recordDartExemption(b []byte, start, end int, exemptLines map[int]bool) {
	comment := string(b[start:end])
	m := dartTimeoutExemptRe.FindStringSubmatch(comment)
	if m == nil || strings.TrimSpace(m[1]) == "" {
		return
	}
	lineNo := 1 + countNewlines(b[:start])
	exemptLines[lineNo] = true
}

func countNewlines(slice []byte) int {
	n := 0
	for _, ch := range slice {
		if ch == '\n' {
			n++
		}
	}
	return n
}

func blankDartNestedBlockComment(b []byte, start int) int {
	depth := 1
	b[start] = ' '
	b[start+1] = ' '
	for i := start + 2; i < len(b); i++ {
		if b[i] == '/' && i+1 < len(b) && b[i+1] == '*' {
			depth++
			b[i] = ' '
			b[i+1] = ' '
			i++
			continue
		}
		if b[i] == '*' && i+1 < len(b) && b[i+1] == '/' {
			depth--
			b[i] = ' '
			b[i+1] = ' '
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

func isDartIdentChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '$'
}

func hasTripleQuoteAt(b []byte, pos int, quote byte) bool {
	return pos+2 < len(b) && b[pos] == quote && b[pos+1] == quote && b[pos+2] == quote
}

func tryBlankDartRawString(b []byte, pos int) (int, bool) {
	if pos+1 >= len(b) {
		return pos, false
	}
	if pos > 0 && isDartIdentChar(b[pos-1]) {
		return pos, false
	}
	quote := b[pos+1]
	if quote != '\'' && quote != '"' {
		return pos, false
	}
	b[pos] = ' '
	if hasTripleQuoteAt(b, pos+1, quote) {
		return blankDartRawTripleString(b, pos+1, quote), true
	}
	return blankDartRawSingleString(b, pos+1, quote), true
}

func blankDartRawTripleString(b []byte, start int, quote byte) int {
	b[start], b[start+1], b[start+2] = ' ', ' ', ' '
	for i := start + 3; i < len(b); i++ {
		if hasTripleQuoteAt(b, i, quote) {
			b[i], b[i+1], b[i+2] = ' ', ' ', ' '
			return i + 2
		}
		if b[i] != '\n' {
			b[i] = ' '
		}
	}
	return len(b) - 1
}

func blankDartRawSingleString(b []byte, start int, quote byte) int {
	b[start] = ' '
	for i := start + 1; i < len(b); i++ {
		ch := b[i]
		if ch == '\n' {
			return i
		}
		b[i] = ' '
		if ch == quote {
			return i
		}
	}
	return len(b) - 1
}

func blankDartString(b []byte, start int, quote byte, exemptLines map[int]bool) int {
	if hasTripleQuoteAt(b, start, quote) {
		return blankDartTripleString(b, start, quote, exemptLines)
	}
	return blankDartSingleString(b, start, quote, exemptLines)
}

func blankDartTripleString(b []byte, start int, quote byte, exemptLines map[int]bool) int {
	b[start], b[start+1], b[start+2] = ' ', ' ', ' '
	for i := start + 3; i < len(b); i++ {
		ch := b[i]
		if ch == '\\' && i+1 < len(b) {
			b[i] = ' '
			if b[i+1] != '\n' {
				b[i+1] = ' '
			}
			i++
			continue
		}
		if hasTripleQuoteAt(b, i, quote) {
			b[i], b[i+1], b[i+2] = ' ', ' ', ' '
			return i + 2
		}
		if ch == '$' && i+1 < len(b) && b[i+1] == '{' {
			b[i], b[i+1] = ' ', ' '
			i = scanDartSegment(b, i+2, true, exemptLines)
			if i < len(b) && b[i] == '}' {
				b[i] = ' '
			}
			continue
		}
		if ch != '\n' {
			b[i] = ' '
		}
	}
	return len(b) - 1
}

func blankDartSingleString(b []byte, start int, quote byte, exemptLines map[int]bool) int {
	b[start] = ' '
	for i := start + 1; i < len(b); i++ {
		ch := b[i]
		if ch == '\n' {
			return i
		}
		if ch == '\\' && i+1 < len(b) {
			b[i] = ' '
			if b[i+1] != '\n' {
				b[i+1] = ' '
			}
			i++
			continue
		}
		if ch == quote {
			b[i] = ' '
			return i
		}
		if ch == '$' && i+1 < len(b) && b[i+1] == '{' {
			b[i], b[i+1] = ' ', ' '
			i = scanDartSegment(b, i+2, true, exemptLines)
			if i < len(b) && b[i] == '}' {
				b[i] = ' '
			}
			continue
		}
		b[i] = ' '
	}
	return len(b) - 1
}
