package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"picacomic-devtools/common/toolutil"
)

func checkCIWorkflows(absRoot string) []toolutil.Finding {
	var findings []toolutil.Finding
	wfDir := filepath.Join(absRoot, ".github", "workflows")
	docWfPath := filepath.Join(wfDir, "doc-check.yml")
	docRaw, err := os.ReadFile(docWfPath)
	if err != nil {
		findings = append(findings, toolutil.Finding{
			RuleID:  "DOC-08",
			File:    ".github/workflows/doc-check.yml",
			Message: "缺少独立的云端文档门禁工作流 .github/workflows/doc-check.yml",
			FixHint: "复用共享文档体检工作流（reusable-doc-check.yml）守护每次推送与 PR",
		})
	} else {
		docText := strings.ReplaceAll(string(docRaw), "\r\n", "\n")
		if !strings.Contains(docText, "uses:") || strings.Contains(docText, "\n      run:") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "DOC-08",
				File:    ".github/workflows/doc-check.yml",
				Message: "云端文档门禁应极薄复用共享工作流，不得内联自定义检查脚本",
				FixHint: "通过 uses: 直接调用 reusable-doc-check.yml",
			})
		}
		if strings.Contains(docText, "actions/checkout") && !strings.Contains(docText, "fetch-depth: 0") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "DOC-08",
				File:    ".github/workflows/doc-check.yml",
				Message: "文档门禁检出代码未配置 fetch-depth: 0，无法核验 Git 依赖锚点",
				FixHint: "在 actions/checkout 下显式添加 fetch-depth: 0",
			})
		}
	}

	entries, err := os.ReadDir(wfDir)
	if err != nil {
		return findings
	}
	for _, e := range entries {
		if e.IsDir() || (!strings.HasSuffix(e.Name(), ".yml") && !strings.HasSuffix(e.Name(), ".yaml")) {
			continue
		}
		rel := ".github/workflows/" + e.Name()
		raw, rerr := os.ReadFile(filepath.Join(wfDir, e.Name()))
		if rerr != nil {
			continue
		}
		txt := strings.ReplaceAll(string(raw), "\r\n", "\n")
		findings = append(findings, checkWorkflowConcurrencyGroup(rel, txt)...)
		findings = append(findings, checkWorkflowDuplicateBranchTrigger(rel, txt)...)
		findings = append(findings, checkWorkflowJobTimeouts(rel, txt)...)
		findings = append(findings, checkWorkflowPinnedGolangciLint(rel, txt)...)
		findings = append(findings, checkWorkflowPinnedEdm(rel, txt)...)
		if e.Name() == "doc-check.yml" || strings.HasPrefix(e.Name(), "release") {
			continue
		}
		findings = append(findings, checkHeavyWorkflowEvents(rel, txt)...)
		if strings.Contains(txt, "actions/checkout") && (e.Name() == "ci.yml" || strings.Contains(txt, "gitleaks") || strings.Contains(txt, "edm")) && !strings.Contains(txt, "fetch-depth: 0") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "DOC-08",
				File:    rel,
				Message: "执行密钥扫描或文档核验的 CI 工作流未配置 fetch-depth: 0",
				FixHint: "在 actions/checkout 下显式添加 fetch-depth: 0",
			})
		}
	}
	findings = append(findings, checkCompositeActionsToolPins(absRoot)...)
	return findings
}

func checkCompositeActionsToolPins(absRoot string) []toolutil.Finding {
	actionsDir := filepath.Join(absRoot, ".github", "actions")
	if info, err := os.Stat(actionsDir); err != nil || !info.IsDir() {
		return nil
	}
	var findings []toolutil.Finding
	_ = filepath.WalkDir(actionsDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		lower := strings.ToLower(d.Name())
		if !strings.HasSuffix(lower, ".yml") && !strings.HasSuffix(lower, ".yaml") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(absRoot, p)
		if rerr != nil {
			return rerr
		}
		relSlash := filepath.ToSlash(rel)
		txt := strings.ReplaceAll(string(raw), "\r\n", "\n")
		findings = append(findings, checkWorkflowPinnedGolangciLint(relSlash, txt)...)
		findings = append(findings, checkWorkflowPinnedEdm(relSlash, txt)...)
		return nil
	})
	return findings
}

func checkWorkflowConcurrencyGroup(rel, txt string) []toolutil.Finding {
	if !workflowTriggersEvent(txt, "push") || !workflowTriggersEvent(txt, "pull_request") {
		return nil
	}
	groupVal, cancelInProgress, lineNo := parseTopLevelConcurrency(txt)
	if !cancelInProgress || strings.Contains(groupVal, "github.event_name") {
		return nil
	}
	return []toolutil.Finding{{
		RuleID:  "CI-01",
		File:    rel,
		Line:    lineNo,
		Message: "同时监听 push 与 pull_request 且启用 cancel-in-progress: true 时，concurrency.group 未区分 github.event_name，会导致 push 与 PR 互取消",
		FixHint: "将 group 改为 ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}",
	}}
}

func checkWorkflowDuplicateBranchTrigger(rel, txt string) []toolutil.Finding {
	if !workflowTriggersEvent(txt, "push") || !workflowTriggersEvent(txt, "pull_request") {
		return nil
	}
	block := extractTopOnEventBlock(txt, "push")
	hasBranches, branches, hasTags := parsePushBranchFilters(block)
	if !hasBranches && hasTags {
		return nil
	}
	if !hasBranches || len(branches) == 0 {
		return []toolutil.Finding{{
			RuleID:  "CI-02",
			File:    rel,
			Message: "同时监听 push 与 pull_request 时，push 未限定受保护主分支（会导致功能分支每次更新 PR 重复触发两次流水线）",
			FixHint: "将 push.branches 收敛为仅包含主干（如 main），功能分支统一交由 pull_request 触发",
		}}
	}
	for _, b := range branches {
		if !isConcreteProtectedBranch(b) {
			return []toolutil.Finding{{
				RuleID:  "CI-02",
				File:    rel,
				Message: "同时监听 push 与 pull_request 时，push.branches 包含功能分支或通配符 (" + b + ")，会导致 PR 更新重复触发两次流水线",
				FixHint: "从 push.branches 中移除功能分支/通配符，仅保留主干分支（如 main），功能分支交由 pull_request 触发",
			}}
		}
	}
	return nil
}

func parsePushBranchFilters(pushBlock string) (hasBranches bool, branches []string, hasTags bool) {
	if strings.TrimSpace(pushBlock) == "" {
		return false, nil, false
	}
	lines := strings.Split(pushBlock, "\n")
	if ok, hb, brs, ht := parseInlinePushMap(lines[0]); ok {
		return hb, brs, ht
	}
	inBranches := false
	for _, raw := range lines[1:] {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			continue
		}
		if strings.HasPrefix(clean, "-") {
			if inBranches {
				if item := unquoteYAML(strings.TrimPrefix(clean, "-")); item != "" {
					branches = append(branches, item)
				}
			}
			continue
		}
		inBranches = false
		hb, brs, ht, openList := parsePushBlockKey(clean)
		if hb {
			hasBranches = true
			branches = append(branches, brs...)
			inBranches = openList
		}
		if ht {
			hasTags = true
		}
	}
	return hasBranches, branches, hasTags
}

func parseInlinePushMap(firstLine string) (matched, hasBranches bool, branches []string, hasTags bool) {
	first := strings.TrimSpace(firstLine)
	if !strings.HasPrefix(first, "push:") {
		return false, false, nil, false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(first, "push:"))
	if !strings.HasPrefix(rest, "{") || !strings.HasSuffix(rest, "}") {
		return false, false, nil, false
	}
	inner := strings.TrimSpace(rest[1 : len(rest)-1])
	for _, pair := range splitTopLevelYAMLFlow(inner) {
		hb, brs, ht, _ := parsePushBlockKey(pair)
		if hb {
			hasBranches = true
			branches = append(branches, brs...)
		}
		if ht {
			hasTags = true
		}
	}
	return true, hasBranches, branches, hasTags
}

func parsePushBlockKey(clean string) (hasBranches bool, branches []string, hasTags, openBlockList bool) {
	k, v, ok := strings.Cut(clean, ":")
	if !ok {
		return false, nil, false, false
	}
	switch unquoteYAML(k) {
	case "branches":
		v = strings.TrimSpace(v)
		if v == "" {
			return true, nil, false, true
		}
		return true, parseYAMLFlowSequence(v), false, false
	case "tags":
		return false, nil, true, false
	default:
		return false, nil, false, false
	}
}

func parseYAMLFlowSequence(raw string) []string {
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		inner := strings.TrimSpace(raw[1 : len(raw)-1])
		if inner == "" {
			return nil
		}
		var out []string
		for _, item := range strings.Split(inner, ",") {
			if v := unquoteYAML(item); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	if v := unquoteYAML(raw); v != "" {
		return []string{v}
	}
	return nil
}

func isConcreteProtectedBranch(branch string) bool {
	if branch == "" {
		return false
	}
	return !strings.ContainsAny(branch, "*?[!/@")
}

func workflowTriggersEvent(txt, eventName string) bool {
	inOn := false
	childIndent := -1
	for _, line := range strings.Split(txt, "\n") {
		clean := toolutil.StripYAMLComment(line)
		if clean == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 && (!inOn || !strings.HasPrefix(clean, "-")) {
			isOn, rest := parseTopLevelOnLine(clean)
			if !isOn {
				if inOn {
					break
				}
				continue
			}
			if rest != "" {
				return matchInlineOnEvents(rest, eventName)
			}
			inOn = true
			childIndent = -1
			continue
		}
		if !inOn {
			continue
		}
		if childIndent < 0 {
			childIndent = indent
		}
		if indent != childIndent {
			continue
		}
		if matchBlockOnChild(clean, eventName) {
			return true
		}
	}
	return false
}

func parseTopLevelOnLine(clean string) (bool, string) {
	k, v, ok := strings.Cut(clean, ":")
	if !ok || unquoteYAML(k) != "on" {
		return false, ""
	}
	return true, strings.TrimSpace(v)
}

func matchInlineOnEvents(rest, eventName string) bool {
	if strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
		for _, item := range strings.Split(strings.Trim(rest, "[]"), ",") {
			if unquoteYAML(item) == eventName {
				return true
			}
		}
		return false
	}
	if strings.HasPrefix(rest, "{") && strings.HasSuffix(rest, "}") {
		inner := strings.TrimSpace(rest[1 : len(rest)-1])
		for _, pair := range splitTopLevelYAMLFlow(inner) {
			if k, _, ok := strings.Cut(pair, ":"); ok && unquoteYAML(k) == eventName {
				return true
			}
		}
		return false
	}
	return unquoteYAML(rest) == eventName
}

func splitTopLevelYAMLFlow(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[', '{':
			depth++
		case ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		parts = append(parts, tail)
	}
	return parts
}

func matchBlockOnChild(clean, eventName string) bool {
	if strings.HasPrefix(clean, "-") {
		return unquoteYAML(strings.TrimPrefix(clean, "-")) == eventName
	}
	if k, _, ok := strings.Cut(clean, ":"); ok {
		return unquoteYAML(k) == eventName
	}
	return false
}

func parseTopLevelConcurrency(txt string) (groupVal string, cancelInProgress bool, lineNo int) {
	inConc := false
	concLine := 0
	groupLine := 0
	for idx, line := range strings.Split(txt, "\n") {
		clean := toolutil.StripYAMLComment(line)
		if clean == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			if clean == "concurrency:" {
				inConc = true
				concLine = idx + 1
				continue
			}
			if inConc {
				break
			}
			continue
		}
		if !inConc {
			continue
		}
		k, v, ok := strings.Cut(clean, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "group":
			groupVal = unquoteYAML(v)
			groupLine = idx + 1
		case "cancel-in-progress":
			cancelInProgress = strings.EqualFold(unquoteYAML(v), "true")
		}
	}
	if groupLine > 0 {
		return groupVal, cancelInProgress, groupLine
	}
	return groupVal, cancelInProgress, concLine
}

func checkHeavyWorkflowEvents(rel, txt string) []toolutil.Finding {
	var findings []toolutil.Finding
	for _, ev := range []string{"push", "pull_request"} {
		block := extractTopOnEventBlock(txt, ev)
		if block == "" {
			continue
		}
		if strings.Contains(block, "tags:") || strings.Contains(block, "paths:") {
			continue
		}
		if !strings.Contains(block, "paths-ignore:") || !strings.Contains(block, "**/*.md") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "DOC-09",
				File:    rel,
				Message: "重型 CI 工作流在 " + ev + " 触发条件中未配置 paths-ignore 忽略纯 **/*.md 文档变更",
				FixHint: "在 push 与 pull_request 下均添加 paths-ignore: ['**/*.md'] 实现轻重分离",
			})
		}
	}
	return findings
}

func extractTopOnEventBlock(txt, eventName string) string {
	lines := strings.Split(txt, "\n")
	inOn := false
	inEv := false
	evIndent := -1
	var sb strings.Builder
	for _, line := range lines {
		clean := toolutil.StripYAMLComment(line)
		if clean == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			isOn, _ := parseTopLevelOnLine(clean)
			inOn = isOn
			if inEv {
				break
			}
			continue
		}
		if !inOn {
			continue
		}
		if !inEv {
			if k, _, ok := strings.Cut(clean, ":"); ok && unquoteYAML(k) == eventName {
				inEv = true
				evIndent = indent
				sb.WriteString(clean + "\n")
			}
			continue
		}
		if indent <= evIndent {
			break
		}
		sb.WriteString(clean + "\n")
	}
	return sb.String()
}

func checkActionManifest(absRoot string) []toolutil.Finding {
	manifestPath := filepath.Join(absRoot, "eucli-run.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return []toolutil.Finding{{
			RuleID:  "ACT-01",
			File:    "eucli-run.json",
			Message: "仓库根缺少统一动作编排清单 eucli-run.json",
			FixHint: "创建 eucli-run.json 并配置分层验证入口",
		}}
	}
	var parsed struct {
		Actions map[string]json.RawMessage `json:"actions"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return []toolutil.Finding{{
			RuleID:  "ACT-01",
			File:    "eucli-run.json",
			Message: "eucli-run.json JSON 语法错误: " + err.Error(),
			FixHint: "修复 JSON 语法错误",
		}}
	}

	var findings []toolutil.Finding
	for _, req := range []string{"verify-static", "verify-unit", "verify-fast", "verify-all", "verify-all-local"} {
		if _, ok := parsed.Actions[req]; !ok {
			findings = append(findings, toolutil.Finding{
				RuleID:  "ACT-01",
				File:    "eucli-run.json",
				Message: "统一动作清单缺少标准分层入口: " + req,
				FixHint: "在 eucli-run.json 的 actions 中补齐 " + req,
			})
		}
	}
	if vaRaw, ok := parsed.Actions["verify-all"]; ok && !strings.Contains(string(vaRaw), "ci-route") {
		findings = append(findings, toolutil.Finding{
			RuleID:  "ACT-01",
			File:    "eucli-run.json",
			Message: "verify-all 未经 ci-route 默认路由至云端 CI",
			FixHint: "将 verify-all 指向 ci-route 并通过 verify-all-local 提供离线本地兜底",
		})
	}
	return findings
}

type jobTimeoutInfo struct {
	name         string
	line         int
	hasRunsOn    bool
	hasUses      bool
	hasTimeout   bool
	validTimeout bool
	inSteps      bool
	stepsIndent  int
}

type jobTimeoutParser struct {
	rel       string
	findings  []toolutil.Finding
	inJobs    bool
	jobIndent int
	cur       *jobTimeoutInfo
}

func (p *jobTimeoutParser) flush() {
	if p.cur == nil {
		return
	}
	if p.cur.hasRunsOn && !p.cur.hasUses && (!p.cur.hasTimeout || !p.cur.validTimeout) {
		p.findings = append(p.findings, toolutil.Finding{
			RuleID:  "CI-03",
			File:    p.rel,
			Line:    p.cur.line,
			Message: "作业 " + p.cur.name + " 缺少有效的正整数 timeout-minutes 超时上限",
			FixHint: "为每个运行器作业显式设置合理的 timeout-minutes（如 10 / 15 / 25）防止挂起耗尽配额",
		})
	}
	p.cur = nil
}

func (p *jobTimeoutParser) feed(line string, lineNo int) {
	clean := toolutil.StripYAMLComment(line)
	if clean == "" {
		return
	}
	indent := len(line) - len(strings.TrimLeft(line, " "))
	if indent == 0 {
		p.handleTopLevel(clean)
		return
	}
	if !p.inJobs {
		return
	}
	if p.jobIndent < 0 {
		p.jobIndent = indent
	}
	if indent == p.jobIndent {
		p.flush()
		if k, _, ok := strings.Cut(clean, ":"); ok {
			p.cur = &jobTimeoutInfo{name: unquoteYAML(k), line: lineNo, stepsIndent: -1}
		}
		return
	}
	if p.cur == nil || indent < p.jobIndent {
		return
	}
	if p.inActiveStepsBlock(clean, indent) {
		return
	}
	applyJobTimeoutField(p.cur, clean, indent)
}

func (p *jobTimeoutParser) handleTopLevel(clean string) {
	if clean == "jobs:" {
		p.inJobs = true
		p.jobIndent = -1
		return
	}
	if p.inJobs {
		p.flush()
		p.inJobs = false
	}
}

func (p *jobTimeoutParser) inActiveStepsBlock(clean string, indent int) bool {
	if !p.cur.inSteps {
		return false
	}
	if indent > p.cur.stepsIndent || (indent == p.cur.stepsIndent && strings.HasPrefix(clean, "-")) {
		return true
	}
	p.cur.inSteps = false
	p.cur.stepsIndent = -1
	return false
}

func checkWorkflowJobTimeouts(rel, txt string) []toolutil.Finding {
	parser := jobTimeoutParser{rel: rel, jobIndent: -1}
	for idx, line := range strings.Split(txt, "\n") {
		parser.feed(line, idx+1)
	}
	parser.flush()
	return parser.findings
}

func applyJobTimeoutField(cur *jobTimeoutInfo, clean string, indent int) {
	k, v, ok := strings.Cut(clean, ":")
	if !ok {
		return
	}
	switch strings.TrimSpace(k) {
	case "steps":
		cur.inSteps = true
		cur.stepsIndent = indent
	case "runs-on":
		cur.hasRunsOn = true
	case "uses":
		cur.hasUses = true
	case "timeout-minutes":
		cur.hasTimeout = true
		val := unquoteYAML(v)
		if strings.Contains(val, "${{") {
			cur.validTimeout = true
			return
		}
		n, err := strconv.Atoi(val)
		cur.validTimeout = err == nil && n > 0
	}
}

type golangciStepInfo struct {
	line        int
	stepIndent  int
	inWith      bool
	withIndent  int
	version     string
	versionLine int
	versionFile string
}

func checkWorkflowPinnedGolangciLint(rel, txt string) []toolutil.Finding {
	var findings []toolutil.Finding
	var cur *golangciStepInfo

	flush := func() {
		if cur == nil {
			return
		}
		if strings.EqualFold(cur.version, "latest") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CI-04",
				File:    rel,
				Line:    cur.versionLine,
				Message: "golangci-lint-action 禁止使用浮动 version: latest，会导致构建不可复现与突发性误报",
				FixHint: "将 version 固定为明确版本（例如 version: v2.16.0）并配合 working-directory: .dev-tools",
			})
		} else if cur.version == "" && cur.versionFile == "" {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CI-04",
				File:    rel,
				Line:    cur.line,
				Message: "golangci-lint-action 未声明固定 version 或 version-file，会退化为非确定性版本",
				FixHint: "显式声明固定版本号（例如 version: v2.16.0）或 version-file",
			})
		}
		cur = nil
	}

	for idx, line := range strings.Split(txt, "\n") {
		clean := toolutil.StripYAMLComment(line)
		if clean == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		isStepStart := strings.HasPrefix(clean, "- ")
		if cur != nil && (indent < cur.stepIndent || (isStepStart && indent <= cur.stepIndent)) {
			flush()
		}
		if cur == nil {
			if isGolangciUsesLine(clean) {
				cur = &golangciStepInfo{line: idx + 1, stepIndent: indent, withIndent: -1}
			}
			continue
		}
		feedGolangciStepLine(cur, clean, indent, idx+1)
	}
	flush()
	return findings
}

func isGolangciUsesLine(clean string) bool {
	body := strings.TrimSpace(strings.TrimPrefix(clean, "- "))
	k, v, ok := strings.Cut(body, ":")
	if !ok || strings.TrimSpace(k) != "uses" {
		return false
	}
	return strings.Contains(unquoteYAML(v), "golangci/golangci-lint-action")
}

func feedGolangciStepLine(cur *golangciStepInfo, clean string, indent, lineNo int) {
	if cur.inWith && indent <= cur.withIndent {
		cur.inWith = false
	}
	if clean == "with:" {
		cur.inWith = true
		cur.withIndent = indent
		return
	}
	if !cur.inWith {
		return
	}
	k, v, ok := strings.Cut(clean, ":")
	if !ok {
		return
	}
	switch strings.TrimSpace(k) {
	case "version":
		cur.version = unquoteYAML(v)
		cur.versionLine = lineNo
	case "version-file":
		cur.versionFile = unquoteYAML(v)
	}
}

func checkWorkflowPinnedEdm(rel, txt string) []toolutil.Finding {
	var findings []toolutil.Finding
	lines := strings.Split(txt, "\n")

	for idx, line := range lines {
		clean := toolutil.StripYAMLComment(line)
		if clean == "" {
			continue
		}
		lowerClean := strings.ToLower(clean)
		if strings.Contains(lowerClean, "/releases/latest/download") &&
			(strings.Contains(lowerClean, "eucli-doc-manager") || strings.Contains(lowerClean, "edm")) {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CI-05",
				File:    rel,
				Line:    idx + 1,
				Message: "edm 下载地址禁止使用浮动路径 /releases/latest/download",
				FixHint: "将下载地址固定到明确发布 tag（例如 /releases/download/eucli-doc-manager-v0.4.0）",
			})
		}
		if k, v, ok := strings.Cut(clean, ":"); ok && strings.TrimSpace(k) == "edm_version" && strings.EqualFold(unquoteYAML(v), "latest") {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CI-05",
				File:    rel,
				Line:    idx + 1,
				Message: "reusable-doc-check 的 edm_version 禁止设为 latest",
				FixHint: "将 with.edm_version 固定为明确版本（例如 '0.4.0'）",
			})
		}
	}

	findings = append(findings, checkReusableDocCheckEdmPin(rel, lines)...)
	return findings
}

func checkReusableDocCheckEdmPin(rel string, lines []string) []toolutil.Finding {
	var findings []toolutil.Finding
	for idx, line := range lines {
		clean := toolutil.StripYAMLComment(line)
		if !strings.Contains(clean, "eucli-projects/eucli-doc-manager/.github/workflows/reusable-doc-check.yml") {
			continue
		}
		usesIndent := len(line) - len(strings.TrimLeft(line, " "))
		hasPinned := false
		sawExplicitLatest := false
		for j := idx + 1; j < len(lines); j++ {
			nextClean := toolutil.StripYAMLComment(lines[j])
			if nextClean == "" {
				continue
			}
			nextIndent := len(lines[j]) - len(strings.TrimLeft(lines[j], " "))
			if nextIndent < usesIndent {
				break
			}
			if k, v, ok := strings.Cut(nextClean, ":"); ok && strings.TrimSpace(k) == "edm_version" {
				val := unquoteYAML(v)
				if strings.EqualFold(val, "latest") {
					sawExplicitLatest = true
				} else if val != "" {
					hasPinned = true
				}
				break
			}
		}
		if !hasPinned && !sawExplicitLatest {
			findings = append(findings, toolutil.Finding{
				RuleID:  "CI-05",
				File:    rel,
				Line:    idx + 1,
				Message: "调用 eucli-doc-manager reusable-doc-check.yml 时未固定 with.edm_version（默认会拉取 latest）",
				FixHint: "在作业下补充 with: { edm_version: '0.4.0' } 固定 edm 版本",
			})
		}
	}
	return findings
}
