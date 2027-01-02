package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"picacomic-devtools/common/toolutil"
)

var (
	requiredDartLanguageFlags = []string{
		"strict-casts",
		"strict-inference",
		"strict-raw-types",
	}
	requiredDartLinterRules = []string{
		"empty_catches",
		"unawaited_futures",
		"avoid_print",
		"cancel_subscriptions",
		"close_sinks",
	}
	protectedDartAnalyzerErrors = map[string]bool{
		"empty_catches":        true,
		"unawaited_futures":    true,
		"avoid_print":          true,
		"cancel_subscriptions": true,
		"close_sinks":          true,
		"invalid_assignment":   true,
		"strict_raw_type":      true,
		"inference_failure_on_collection_literal":     true,
		"inference_failure_on_function_invocation":    true,
		"inference_failure_on_function_return_type":   true,
		"inference_failure_on_generic_invocation":     true,
		"inference_failure_on_instance_creation":      true,
		"inference_failure_on_uninitialized_variable": true,
		"inference_failure_on_untyped_parameter":      true,
	}
	blanketDartExcludePatterns = map[string]bool{
		"**":             true,
		"**/*":           true,
		"**/**":          true,
		"*.dart":         true,
		"**/*.dart":      true,
		"lib":            true,
		"lib/*":          true,
		"lib/**":         true,
		"lib/*.dart":     true,
		"lib/**/*.dart":  true,
		"test":           true,
		"test/*":         true,
		"test/**":        true,
		"test/*.dart":    true,
		"test/**/*.dart": true,
	}
)

type dartYAMLVal struct {
	val  string
	line int
}

type dartAnalysisDoc struct {
	language    map[string]dartYAMLVal
	errors      map[string]dartYAMLVal
	excludes    []dartYAMLVal
	linterRules map[string]dartYAMLVal
}

type yamlSectionFrame struct {
	indent int
	key    string
}

func checkDartLintConfigs(absRoot string, analysisRels []string) ([]CheckedConfig, []toolutil.Finding) {
	if len(analysisRels) == 0 {
		return nil, nil
	}
	var checked []CheckedConfig
	var findings []toolutil.Finding
	for _, rel := range analysisRels {
		checked = append(checked, CheckedConfig{Stack: "dart", File: rel})
		abs := filepath.Join(absRoot, filepath.FromSlash(rel))
		findings = append(findings, checkSingleAnalysisOptions(abs, rel)...)
	}
	return checked, findings
}

func checkSingleAnalysisOptions(absPath, relFile string) []toolutil.Finding {
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return []toolutil.Finding{lint12Finding(relFile, 0, "无法读取 "+relFile+": "+err.Error(), "检查文件可读性")}
	}
	doc := parseDartAnalysisOptions(string(raw))
	var findings []toolutil.Finding
	findings = append(findings, validateDartExcludes(relFile, doc.excludes)...)
	findings = append(findings, validateDartLanguageFlags(relFile, doc.language)...)
	findings = append(findings, validateDartAnalyzerErrors(relFile, doc.errors)...)
	findings = append(findings, validateDartLinterRules(relFile, doc.linterRules)...)
	return findings
}

func parseDartAnalysisOptions(content string) dartAnalysisDoc {
	doc := dartAnalysisDoc{
		language:    make(map[string]dartYAMLVal),
		errors:      make(map[string]dartYAMLVal),
		linterRules: make(map[string]dartYAMLVal),
	}
	text := strings.TrimPrefix(strings.ReplaceAll(content, "\r\n", "\n"), "\uFEFF")
	var stack []yamlSectionFrame

	for idx, rawLine := range strings.Split(text, "\n") {
		lineNo := idx + 1
		clean := toolutil.StripYAMLComment(rawLine)
		if clean == "" {
			continue
		}
		indent := countLeadingIndent(rawLine)

		if isYAMLSequenceItem(clean) {
			stack = popSectionsForSequence(stack, indent)
			item := unquoteDartYAML(strings.TrimSpace(strings.TrimPrefix(clean, "-")))
			recordDartSequenceItem(&doc, joinSectionPath(stack), item, lineNo)
			continue
		}

		stack = popSectionsForMapping(stack, indent)
		k, v, ok := strings.Cut(clean, ":")
		if !ok {
			continue
		}
		key := unquoteDartYAML(k)
		val := strings.TrimSpace(v)
		if val == "" {
			stack = append(stack, yamlSectionFrame{indent: indent, key: key})
			continue
		}
		parentPath := joinSectionPath(stack)
		recordDartKeyValue(&doc, parentPath, key, val, lineNo)
	}
	return doc
}

func countLeadingIndent(line string) int {
	n := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			n++
		case '\t':
			n += 2
		default:
			return n
		}
	}
	return n
}

func isYAMLSequenceItem(clean string) bool {
	return clean == "-" || strings.HasPrefix(clean, "- ") || strings.HasPrefix(clean, "-\t")
}

func popSectionsForMapping(stack []yamlSectionFrame, indent int) []yamlSectionFrame {
	for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
		stack = stack[:len(stack)-1]
	}
	return stack
}

func popSectionsForSequence(stack []yamlSectionFrame, indent int) []yamlSectionFrame {
	for len(stack) > 0 && stack[len(stack)-1].indent > indent {
		stack = stack[:len(stack)-1]
	}
	return stack
}

func joinSectionPath(stack []yamlSectionFrame) string {
	if len(stack) == 0 {
		return ""
	}
	parts := make([]string, len(stack))
	for i, f := range stack {
		parts[i] = f.key
	}
	return strings.Join(parts, ".")
}

func recordDartSequenceItem(doc *dartAnalysisDoc, section, item string, lineNo int) {
	if item == "" {
		return
	}
	switch section {
	case "analyzer.exclude":
		doc.excludes = append(doc.excludes, dartYAMLVal{val: item, line: lineNo})
	case "linter.rules":
		doc.linterRules[item] = dartYAMLVal{val: "true", line: lineNo}
	}
}

func recordDartKeyValue(doc *dartAnalysisDoc, parentPath, key, rawVal string, lineNo int) {
	fullPath := key
	if parentPath != "" {
		fullPath = parentPath + "." + key
	}
	trimmed := strings.TrimSpace(rawVal)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		for _, item := range parseInlineYAMLList(trimmed) {
			recordDartSequenceItem(doc, fullPath, item, lineNo)
		}
		return
	}
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		parseInlineYAMLMap(doc, fullPath, trimmed, lineNo)
		return
	}
	val := unquoteDartYAML(trimmed)
	switch parentPath {
	case "analyzer.language":
		doc.language[key] = dartYAMLVal{val: val, line: lineNo}
	case "analyzer.errors":
		doc.errors[key] = dartYAMLVal{val: val, line: lineNo}
	case "linter.rules":
		doc.linterRules[key] = dartYAMLVal{val: val, line: lineNo}
	}
}

func parseInlineYAMLMap(doc *dartAnalysisDoc, sectionPath, raw string, lineNo int) {
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "{"), "}"))
	if inner == "" {
		return
	}
	for _, entry := range splitTopLevelYAMLFlow(inner) {
		k, v, ok := strings.Cut(entry, ":")
		if !ok {
			continue
		}
		key := unquoteDartYAML(k)
		if key == "" {
			continue
		}
		recordDartKeyValue(doc, sectionPath, key, strings.TrimSpace(v), lineNo)
	}
}

func parseInlineYAMLList(raw string) []string {
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]"))
	if inner == "" {
		return nil
	}
	parts := splitTopLevelYAMLFlow(inner)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if item := unquoteDartYAML(p); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func splitTopLevelYAMLFlow(inner string) []string {
	var parts []string
	depth := 0
	var quote byte
	start := 0

	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(inner) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"':
			quote = ch
		case '{', '[':
			depth++
		case '}', ']':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				if seg := strings.TrimSpace(inner[start:i]); seg != "" {
					parts = append(parts, seg)
				}
				start = i + 1
			}
		}
	}
	if seg := strings.TrimSpace(inner[start:]); seg != "" {
		parts = append(parts, seg)
	}
	return parts
}

func unquoteDartYAML(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) >= 2 {
		if (trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"') ||
			(trimmed[0] == '\'' && trimmed[len(trimmed)-1] == '\'') {
			return strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		}
	}
	return trimmed
}

func validateDartExcludes(relFile string, excludes []dartYAMLVal) []toolutil.Finding {
	var findings []toolutil.Finding
	for _, item := range excludes {
		if isBlanketDartExclude(item.val) {
			findings = append(findings, lint12Finding(
				relFile, item.line,
				"analysis_options.yaml 的 analyzer.exclude 禁止大范围屏蔽源码或全部 Dart 文件: "+item.val,
				"仅排除构建产物或明确生成物（如 build/**、**/*.g.dart），移除 lib/**、test/**、**/*.dart、**、*.dart 等通配豁免",
			))
		}
	}
	return findings
}

func isBlanketDartExclude(raw string) bool {
	norm := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/")))
	norm = strings.TrimPrefix(norm, "./")
	norm = strings.TrimPrefix(norm, "/")
	norm = strings.TrimSuffix(norm, "/")
	return blanketDartExcludePatterns[norm]
}

func validateDartLanguageFlags(relFile string, lang map[string]dartYAMLVal) []toolutil.Finding {
	var missing []string
	for _, flag := range requiredDartLanguageFlags {
		entry, ok := lang[flag]
		if !ok || !strings.EqualFold(entry.val, "true") {
			missing = append(missing, flag)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return []toolutil.Finding{lint12Finding(
		relFile, 0,
		"Dart analyzer.language 缺少严格类型开关: "+strings.Join(missing, ", "),
		"在 analysis_options.yaml 的 analyzer.language 下启用 strict-casts: true、strict-inference: true 与 strict-raw-types: true",
	)}
}

func validateDartAnalyzerErrors(relFile string, errs map[string]dartYAMLVal) []toolutil.Finding {
	keys := make([]string, 0, len(errs))
	for k := range errs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var findings []toolutil.Finding
	for _, k := range keys {
		entry := errs[k]
		if protectedDartAnalyzerErrors[strings.ToLower(k)] && strings.EqualFold(entry.val, "ignore") {
			findings = append(findings, lint12Finding(
				relFile, entry.line,
				"analyzer.errors 禁止将关键静态检查或严格类型规则静默为 ignore: "+k,
				"移除 "+k+": ignore，保持告警或错误级别门禁生效",
			))
		}
	}
	return findings
}

func validateDartLinterRules(relFile string, rules map[string]dartYAMLVal) []toolutil.Finding {
	var missing []string
	for _, rule := range requiredDartLinterRules {
		entry, ok := rules[rule]
		if !ok || !strings.EqualFold(entry.val, "true") {
			missing = append(missing, rule)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return []toolutil.Finding{lint12Finding(
		relFile, 0,
		"Dart linter.rules 缺少关键安全与反偷懒规则: "+strings.Join(missing, ", "),
		"在 analysis_options.yaml 的 linter.rules 中补齐上述规则并设为 true",
	)}
}

func lint12Finding(file string, line int, msg, hint string) toolutil.Finding {
	return toolutil.Finding{
		RuleID:  "LINT-12",
		File:    file,
		Line:    line,
		Message: msg,
		FixHint: hint,
	}
}
