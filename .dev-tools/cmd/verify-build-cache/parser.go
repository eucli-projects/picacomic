package main

import (
	"regexp"
	"strings"

	"picacomic-devtools/common/toolutil"
)

var (
	legacyCacheActionRe         = regexp.MustCompile(`actions/cache(?:/(?:restore|save))?@v[1-4]\b`)
	unquotedTrailingKeyRe       = regexp.MustCompile(`^\s*(?:cache-key|pub-cache-key):\s*[^'"\r\n]*:\s*$`)
	pubCacheOverrideRe          = regexp.MustCompile(`(?:^|[\s"'$])PUB_CACHE\s*(?:=|:)`)
	generatedBeforeRestoreTagRe = regexp.MustCompile(`(?i)#\s*cache-generated-before-restore:\s*(.+)$`)
)

type cacheStepSpec struct {
	uses        string
	key         string
	paths       []string
	restoreKeys []string
	workspaces  string
	sharedKey   string
}

type jobCacheSpec struct {
	name                      string
	runsOn                    string
	reusableUses              string
	isWindows                 bool
	flutterStepID             string
	flutterVersion            string
	flutterChannel            string
	flutterCacheEnabled       bool
	flutterPubCacheDisabled   bool
	flutterCacheKey           string
	flutterPubCacheKey        string
	hasFlutterAction          bool
	setupGoFound              bool
	setupGoStepID             string
	setupGoVersion            string
	setupGoCacheDisabled      bool
	hasGoCacheEnvExport       bool
	msvcStepID                string
	goCache                   cacheStepSpec
	goCacheFound              bool
	winBuildCache             cacheStepSpec
	winBuildCacheFound        bool
	rustCache                 cacheStepSpec
	rustCacheFound            bool
	swatinemRustCache         cacheStepSpec
	swatinemRustCacheFound    bool
	allCacheSteps             []cacheStepSpec
	hasCustomPubCacheOverride bool
}

type workflowCacheSpec struct {
	relPath                  string
	jobs                     []jobCacheSpec
	generatedBeforeRestore   map[string]bool
	hasLegacyCacheAction     bool
	hasInvalidScopeRunnerEnv bool
	hasUnquotedTrailingKey   bool
}

func parseWorkflowCacheSpec(relPath, rawContent string) workflowCacheSpec {
	lines := strings.Split(strings.ReplaceAll(rawContent, "\r\n", "\n"), "\n")
	stripped := make([]string, len(lines))
	generatedAllow := map[string]bool{}
	for i, raw := range lines {
		collectGeneratedBeforeRestore(raw, generatedAllow)
		stripped[i] = stripTrailingCommentPreservingIndent(raw)
	}

	spec := workflowCacheSpec{
		relPath:                  relPath,
		generatedBeforeRestore:   generatedAllow,
		hasInvalidScopeRunnerEnv: detectDisallowedRunnerEnv(stripped),
	}

	for _, line := range stripped {
		if legacyCacheActionRe.MatchString(line) {
			spec.hasLegacyCacheAction = true
		}
		if unquotedTrailingKeyRe.MatchString(line) {
			spec.hasUnquotedTrailingKey = true
		}
	}

	spec.jobs = parseWorkflowJobs(stripped)
	return spec
}

func collectGeneratedBeforeRestore(rawLine string, dst map[string]bool) {
	m := generatedBeforeRestoreTagRe.FindStringSubmatch(rawLine)
	if len(m) < 2 {
		return
	}
	for _, part := range strings.Split(m[1], ",") {
		cleaned := strings.Trim(strings.TrimSpace(part), `'"`)
		cleaned = strings.TrimPrefix(strings.ReplaceAll(cleaned, `\`, "/"), "./")
		if cleaned != "" {
			dst[cleaned] = true
		}
	}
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
	id   string
	uses string
	run  []string
	with map[string][]string
}

type stepParserState struct {
	steps           []parsedStep
	current         *parsedStep
	stepIndent      int
	inWith          bool
	withIndent      int
	inRun           bool
	runIndent       int
	activeKey       string
	activeKeyIndent int
}

func newStepParserState() stepParserState {
	return stepParserState{
		stepIndent:      -1,
		withIndent:      -1,
		runIndent:       -1,
		activeKeyIndent: -1,
	}
}

func (s *stepParserState) flush() {
	if s.current != nil {
		s.steps = append(s.steps, *s.current)
		s.current = nil
	}
	s.inWith = false
	s.inRun = false
	s.activeKey = ""
}

func (s *stepParserState) feed(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	indent := leadingSpaces(line)

	if strings.HasPrefix(trimmed, "- ") && (s.current == nil || indent <= s.stepIndent) {
		s.flush()
		s.current = &parsedStep{with: map[string][]string{}}
		s.stepIndent = indent
		s.parseField(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), indent)
		return
	}
	if s.current == nil {
		return
	}
	if indent <= s.stepIndent {
		s.flush()
		return
	}
	if s.inRun && indent > s.runIndent {
		s.current.run = append(s.current.run, trimmed)
		return
	}
	s.inRun = false

	if s.inWith && indent <= s.withIndent {
		s.inWith = false
		s.activeKey = ""
	}
	if s.inWith {
		s.activeKey, s.activeKeyIndent = parseWithLine(s.current, trimmed, indent, s.activeKey, s.activeKeyIndent)
		return
	}
	if trimmed == "with:" {
		s.inWith = true
		s.withIndent = indent
		s.activeKey = ""
		return
	}
	s.parseField(trimmed, indent)
}

func (s *stepParserState) parseField(trimmed string, indent int) {
	switch {
	case strings.HasPrefix(trimmed, "id:"):
		s.current.id = unquoteYAMLValue(strings.TrimPrefix(trimmed, "id:"))
	case strings.HasPrefix(trimmed, "uses:"):
		s.current.uses = unquoteYAMLValue(strings.TrimPrefix(trimmed, "uses:"))
	case strings.HasPrefix(trimmed, "run:"):
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "run:"))
		if rest == "|" || rest == "|-" || rest == ">" || rest == ">-" || rest == "" {
			s.inRun = true
			s.runIndent = indent
		} else {
			s.current.run = append(s.current.run, rest)
		}
	}
}

type jobParserState struct {
	jobs        []jobCacheSpec
	inJobs      bool
	jobIndent   int
	curJob      *jobCacheSpec
	inSteps     bool
	stepsIndent int
	stepParser  stepParserState
}

func (p *jobParserState) flushJob() {
	if p.curJob == nil {
		return
	}
	p.stepParser.flush()
	for _, st := range p.stepParser.steps {
		applyStepToJobSpec(p.curJob, st)
	}
	p.jobs = append(p.jobs, *p.curJob)
	p.curJob = nil
	p.inSteps = false
	p.stepsIndent = -1
	p.stepParser = newStepParserState()
}

func (p *jobParserState) feed(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	indent := leadingSpaces(line)

	if indent == 0 {
		if trimmed == "jobs:" {
			p.inJobs = true
			p.jobIndent = -1
			return
		}
		if p.inJobs {
			p.flushJob()
			p.inJobs = false
		}
		return
	}
	if !p.inJobs {
		return
	}

	if p.jobIndent < 0 {
		p.jobIndent = indent
	}
	if indent == p.jobIndent {
		p.startJob(trimmed)
		return
	}
	if p.curJob == nil || indent < p.jobIndent {
		return
	}
	if pubCacheOverrideRe.MatchString(line) {
		p.curJob.hasCustomPubCacheOverride = true
	}
	p.feedJobBody(line, trimmed, indent)
}

func (p *jobParserState) startJob(trimmed string) {
	key, _, ok := strings.Cut(trimmed, ":")
	if !ok {
		return
	}
	p.flushJob()
	p.curJob = &jobCacheSpec{name: unquoteYAMLValue(key)}
}

func (p *jobParserState) feedJobBody(line, trimmed string, indent int) {
	if p.inSteps {
		if indent > p.stepsIndent || (indent == p.stepsIndent && strings.HasPrefix(trimmed, "- ")) {
			p.stepParser.feed(line)
			return
		}
		p.stepParser.flush()
		p.inSteps = false
	}

	switch {
	case trimmed == "steps:":
		p.inSteps = true
		p.stepsIndent = indent
	case strings.HasPrefix(trimmed, "runs-on:"):
		p.curJob.runsOn = unquoteYAMLValue(strings.TrimPrefix(trimmed, "runs-on:"))
		p.curJob.isWindows = strings.Contains(strings.ToLower(p.curJob.runsOn), "windows")
	case strings.HasPrefix(trimmed, "uses:"):
		p.curJob.reusableUses = unquoteYAMLValue(strings.TrimPrefix(trimmed, "uses:"))
	}
}

func parseWorkflowJobs(strippedLines []string) []jobCacheSpec {
	parser := jobParserState{
		jobIndent:   -1,
		stepsIndent: -1,
		stepParser:  newStepParserState(),
	}
	for _, line := range strippedLines {
		parser.feed(line)
	}
	parser.flushJob()
	return parser.jobs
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

func applyStepToJobSpec(job *jobCacheSpec, step parsedStep) {
	if strings.HasPrefix(step.uses, "subosito/flutter-action@") {
		job.hasFlutterAction = true
		job.flutterStepID = step.id
		job.flutterVersion = joinScalar(step.with["flutter-version"])
		job.flutterChannel = joinScalar(step.with["channel"])
		job.flutterCacheEnabled = strings.EqualFold(joinScalar(step.with["cache"]), "true")
		job.flutterPubCacheDisabled = strings.EqualFold(joinScalar(step.with["pub-cache"]), "false")
		job.flutterCacheKey = joinScalar(step.with["cache-key"])
		job.flutterPubCacheKey = joinScalar(step.with["pub-cache-key"])
		return
	}
	if strings.HasPrefix(step.uses, "actions/setup-go@") {
		job.setupGoFound = true
		job.setupGoStepID = step.id
		job.setupGoVersion = joinScalar(step.with["go-version"])
		job.setupGoCacheDisabled = strings.EqualFold(joinScalar(step.with["cache"]), "false")
		return
	}
	if strings.HasPrefix(step.uses, "Swatinem/rust-cache@") {
		job.swatinemRustCacheFound = true
		job.swatinemRustCache = cacheStepSpec{
			uses:       step.uses,
			key:        joinScalar(step.with["key"]),
			workspaces: joinScalar(step.with["workspaces"]),
			sharedKey:  joinScalar(step.with["shared-key"]),
		}
		return
	}
	if strings.HasPrefix(step.uses, "actions/cache@") ||
		strings.HasPrefix(step.uses, "actions/cache/restore@") ||
		strings.HasPrefix(step.uses, "actions/cache/save@") {
		classifyCacheStep(job, step)
		return
	}
	runBody := strings.Join(step.run, "\n")
	if strings.Contains(runBody, "GOCACHE=") && strings.Contains(runBody, "GITHUB_ENV") {
		job.hasGoCacheEnvExport = true
	}
	if strings.Contains(runBody, "fingerprint=") && strings.Contains(runBody, "GITHUB_OUTPUT") {
		job.msvcStepID = step.id
	}
}

func classifyCacheStep(job *jobCacheSpec, step parsedStep) {
	cs := cacheStepSpec{
		uses:        step.uses,
		key:         joinScalar(step.with["key"]),
		paths:       append([]string(nil), step.with["path"]...),
		restoreKeys: append([]string(nil), step.with["restore-keys"]...),
	}
	job.allCacheSteps = append(job.allCacheSteps, cs)
	switch {
	case strings.Contains(cs.key, "-go-build-"):
		job.goCache = cs
		job.goCacheFound = true
	case strings.Contains(cs.key, "-flutter-win-build-"):
		job.winBuildCache = cs
		job.winBuildCacheFound = true
	case isCargoCacheSpec(cs):
		job.rustCache = cs
		job.rustCacheFound = true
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
