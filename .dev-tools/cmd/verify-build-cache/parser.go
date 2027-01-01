package main

import (
	"regexp"
	"strings"

	"picacomic-devtools/common/toolutil"
)

var (
	legacyCacheActionRe   = regexp.MustCompile(`actions/cache(?:/(?:restore|save))?@v[1-4]\b`)
	unquotedTrailingKeyRe = regexp.MustCompile(`^\s*(?:cache-key|pub-cache-key):\s*[^'"\r\n]*:\s*$`)
	pubCacheOverrideRe    = regexp.MustCompile(`(?:^|[\s"'$])PUB_CACHE\s*(?:=|:)`)
)

type cacheStepSpec struct {
	uses        string
	key         string
	paths       []string
	restoreKeys []string
}

type workflowCacheSpec struct {
	relPath                   string
	flutterVersion            string
	flutterCacheEnabled       bool
	flutterPubCacheDisabled   bool
	flutterCacheKey           string
	flutterPubCacheKey        string
	goCache                   cacheStepSpec
	winBuildCache             cacheStepSpec
	hasLegacyCacheAction      bool
	hasInvalidScopeRunnerEnv  bool
	hasUnquotedTrailingKey    bool
	hasCustomPubCacheOverride bool
	hasFlutterAction          bool
	goCacheFound              bool
	winBuildCacheFound        bool
}

func parseWorkflowCacheSpec(relPath, rawContent string) workflowCacheSpec {
	lines := strings.Split(strings.ReplaceAll(rawContent, "\r\n", "\n"), "\n")
	stripped := make([]string, len(lines))
	for i, raw := range lines {
		stripped[i] = stripTrailingCommentPreservingIndent(raw)
	}

	spec := workflowCacheSpec{
		relPath:                  relPath,
		hasInvalidScopeRunnerEnv: detectDisallowedRunnerEnv(stripped),
	}

	for _, line := range stripped {
		if legacyCacheActionRe.MatchString(line) {
			spec.hasLegacyCacheAction = true
		}
		if unquotedTrailingKeyRe.MatchString(line) {
			spec.hasUnquotedTrailingKey = true
		}
		if strings.Contains(line, "subosito/flutter-action") {
			spec.hasFlutterAction = true
		}
		if pubCacheOverrideRe.MatchString(line) {
			spec.hasCustomPubCacheOverride = true
		}
	}

	for _, step := range extractStepsWithProps(stripped) {
		applyStepToSpec(&spec, step)
	}
	return spec
}

func stripTrailingCommentPreservingIndent(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(trimmed)]
	return indent + toolutil.StripYAMLComment(trimmed)
}

// detectDisallowedRunnerEnv flags runner.* expressions inside top-level or job-level env: blocks.
func detectDisallowedRunnerEnv(strippedLines []string) bool {
	inEnvBlock := false
	envIndent := -1
	for _, line := range strippedLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		indent := leadingSpaces(line)
		if inEnvBlock {
			if indent <= envIndent {
				inEnvBlock = false
			} else if strings.Contains(trimmed, "runner.") && strings.Contains(trimmed, "${{") {
				return true
			}
		}
		// Top-level env (indent 0) or job-level env (indent 4); step-level env is deeper (>= 8).
		if trimmed == "env:" && indent <= 4 {
			inEnvBlock = true
			envIndent = indent
		}
	}
	return false
}

type parsedStep struct {
	uses string
	with map[string][]string
}

func extractStepsWithProps(lines []string) []parsedStep {
	var steps []parsedStep
	var current *parsedStep
	stepIndent := -1
	inWith := false
	withIndent := -1
	activeKey := ""
	activeKeyIndent := -1

	flush := func() {
		if current != nil {
			steps = append(steps, *current)
			current = nil
		}
		inWith = false
		activeKey = ""
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		indent := leadingSpaces(line)

		if strings.HasPrefix(trimmed, "- ") && (current == nil || indent <= stepIndent) {
			flush()
			current = &parsedStep{with: map[string][]string{}}
			stepIndent = indent
			parseStepField(current, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
			continue
		}
		if current == nil {
			continue
		}
		if indent <= stepIndent {
			flush()
			continue
		}
		if inWith && indent <= withIndent {
			inWith = false
			activeKey = ""
		}

		if inWith {
			activeKey, activeKeyIndent = parseWithLine(current, trimmed, indent, activeKey, activeKeyIndent)
			continue
		}

		if trimmed == "with:" {
			inWith = true
			withIndent = indent
			activeKey = ""
			continue
		}
		parseStepField(current, trimmed)
	}
	flush()
	return steps
}

func parseStepField(step *parsedStep, trimmed string) {
	if strings.HasPrefix(trimmed, "uses:") {
		step.uses = unquoteYAMLValue(strings.TrimPrefix(trimmed, "uses:"))
	}
}

func parseWithLine(step *parsedStep, trimmed string, indent int, activeKey string, activeKeyIndent int) (string, int) {
	if activeKey != "" && indent > activeKeyIndent {
		step.with[activeKey] = append(step.with[activeKey], trimmed)
		return activeKey, activeKeyIndent
	}
	colonIdx := strings.IndexByte(trimmed, ':')
	if colonIdx <= 0 {
		return "", -1
	}
	key := strings.TrimSpace(trimmed[:colonIdx])
	rest := strings.TrimSpace(trimmed[colonIdx+1:])
	if rest == "|" || rest == "|-" || rest == ">" || rest == ">-" || rest == "" {
		step.with[key] = nil
		return key, indent
	}
	step.with[key] = []string{unquoteYAMLValue(rest)}
	return "", -1
}

func applyStepToSpec(spec *workflowCacheSpec, step parsedStep) {
	if strings.HasPrefix(step.uses, "subosito/flutter-action@") {
		spec.flutterVersion = joinScalar(step.with["flutter-version"])
		spec.flutterCacheEnabled = strings.EqualFold(joinScalar(step.with["cache"]), "true")
		spec.flutterPubCacheDisabled = strings.EqualFold(joinScalar(step.with["pub-cache"]), "false")
		spec.flutterCacheKey = joinScalar(step.with["cache-key"])
		spec.flutterPubCacheKey = joinScalar(step.with["pub-cache-key"])
		return
	}
	if !strings.HasPrefix(step.uses, "actions/cache@") {
		return
	}
	cs := cacheStepSpec{
		uses:        step.uses,
		key:         joinScalar(step.with["key"]),
		paths:       append([]string(nil), step.with["path"]...),
		restoreKeys: append([]string(nil), step.with["restore-keys"]...),
	}
	if strings.Contains(cs.key, "-go-build-") {
		spec.goCache = cs
		spec.goCacheFound = true
	} else if strings.Contains(cs.key, "-flutter-win-build-") {
		spec.winBuildCache = cs
		spec.winBuildCacheFound = true
	}
}

func joinScalar(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(values, " "))
}

func unquoteYAMLValue(raw string) string {
	val := strings.TrimSpace(raw)
	if len(val) >= 2 && ((val[0] == '\'' && val[len(val)-1] == '\'') || (val[0] == '"' && val[len(val)-1] == '"')) {
		return val[1 : len(val)-1]
	}
	return val
}

func leadingSpaces(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}
