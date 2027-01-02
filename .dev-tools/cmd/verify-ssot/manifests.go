package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"picacomic-devtools/common/toolutil"
)

const minVersionManifestsRequired = 2

// VersionSource records a single project version declared by a present manifest.
type VersionSource struct {
	File    string `json:"file"`
	Field   string `json:"field"`
	Version string `json:"version"`
}

// IdentitySource records an application or package identity declared by a manifest.
type IdentitySource struct {
	File  string `json:"file"`
	Field string `json:"field"`
	Value string `json:"value"`
}

type manifestKind int

const (
	kindJSONVersion manifestKind = iota
	kindTemplateSelfVersion
	kindTOMLSectionVersion
	kindPubspecYAMLVersion
)

type manifestSpec struct {
	relPath string
	kind    manifestKind
	section string
	field   string
}

var trackedManifests = []manifestSpec{
	{relPath: "eucli-templates.json", kind: kindTemplateSelfVersion, field: "self.version"},
	{relPath: "version.json", kind: kindJSONVersion, field: "version"},
	{relPath: "release.json", kind: kindJSONVersion, field: "version"},
	{relPath: "pubspec.yaml", kind: kindPubspecYAMLVersion, field: "version"},
	{relPath: "package.json", kind: kindJSONVersion, field: "version"},
	{relPath: "src-tauri/tauri.conf.json", kind: kindJSONVersion, field: "version"},
	{relPath: "src-tauri/tauri.conf.dev.json", kind: kindJSONVersion, field: "version"},
	{relPath: "src-tauri/Cargo.toml", kind: kindTOMLSectionVersion, section: "package", field: "[package].version"},
	{relPath: "Cargo.toml", kind: kindTOMLSectionVersion, section: "package", field: "[package].version"},
	{relPath: "pyproject.toml", kind: kindTOMLSectionVersion, section: "project", field: "[project].version"},
}

type fwAppMeta struct {
	present       bool
	id            string
	versionSource string
	winExeStem    string
	version       string
}

func auditRepoSSOT(absRoot string) ([]VersionSource, []IdentitySource, []toolutil.Finding) {
	var sources []VersionSource
	var identities []IdentitySource
	var findings []toolutil.Finding

	for _, spec := range trackedManifests {
		src, found, finding := inspectManifest(absRoot, spec)
		if finding != nil {
			findings = append(findings, *finding)
			continue
		}
		if found {
			sources = append(sources, src)
		}
	}

	fwMeta, fwIdentities, fwFindings := inspectFWAppManifest(absRoot)
	identities = append(identities, fwIdentities...)
	findings = append(findings, fwFindings...)
	if fwMeta.version != "" {
		sources = append(sources, VersionSource{
			File:    "fw-app.json",
			Field:   "version",
			Version: fwMeta.version,
		})
	}

	pubspecName, pubspecPresent, pubFindings := inspectPubspecIdentity(absRoot, fwMeta.present)
	findings = append(findings, pubFindings...)
	if pubspecName != "" {
		identities = append(identities, IdentitySource{
			File:  "pubspec.yaml",
			Field: "name",
			Value: pubspecName,
		})
	}

	templateSelfName := inspectTemplateSelfName(absRoot)
	if templateSelfName != "" {
		identities = append(identities, IdentitySource{
			File:  "eucli-templates.json",
			Field: "self.name",
			Value: templateSelfName,
		})
	}

	hasPubspecVersion := false
	hasPubspecFinding := false
	for _, src := range sources {
		if src.File == "pubspec.yaml" {
			hasPubspecVersion = true
			break
		}
	}
	for _, f := range findings {
		if f.File == "pubspec.yaml" {
			hasPubspecFinding = true
			break
		}
	}

	if fwMeta.present {
		findings = append(findings, checkFWAppPresenceAndIdentity(absRoot, fwMeta, pubspecName, pubspecPresent, hasPubspecVersion, hasPubspecFinding, templateSelfName)...)
	}

	if len(findings) == 0 && len(sources) < minVersionManifestsRequired {
		findings = append(findings, ssotMissingFinding(
			"release.json / pubspec.yaml",
			fmt.Sprintf("受管版本清单数量不足（checked=%d < 最低要求 %d），禁止静默放行", len(sources), minVersionManifestsRequired),
			"确保仓库至少存在 2 份受管版本清单（如 release.json 与 pubspec.yaml）且声明合法版本号",
		))
	} else if len(sources) >= minVersionManifestsRequired {
		findings = append(findings, checkVersionConsistency(sources)...)
	}

	return sources, identities, findings
}

func inspectFWAppManifest(absRoot string) (fwAppMeta, []IdentitySource, []toolutil.Finding) {
	fullPath := filepath.Join(absRoot, "fw-app.json")
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fwAppMeta{}, nil, nil
		}
		return fwAppMeta{}, nil, []toolutil.Finding{ssotParseFinding("fw-app.json", "读取 fw-app.json 失败: "+err.Error())}
	}
	trimmedRaw := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	obj, err := decodeStrictJSONObject(trimmedRaw)
	if err != nil {
		return fwAppMeta{}, nil, []toolutil.Finding{ssotParseFinding("fw-app.json", "解析 fw-app.json 失败: "+err.Error())}
	}

	id, hasID, err := extractJSONStringField(obj, "id")
	if err != nil || !hasID {
		msg := "fw-app.json 缺少非空字符串字段 id"
		if err != nil {
			msg = "fw-app.json 解析 id 失败: " + err.Error()
		}
		return fwAppMeta{}, nil, []toolutil.Finding{ssotParseFinding("fw-app.json", msg)}
	}

	meta := fwAppMeta{present: true, id: id}
	identities := []IdentitySource{{File: "fw-app.json", Field: "id", Value: id}}

	if verSrc, ok, verr := extractJSONStringField(obj, "versionSource"); verr != nil {
		return meta, identities, []toolutil.Finding{ssotParseFinding("fw-app.json", "fw-app.json 解析 versionSource 失败: "+verr.Error())}
	} else if ok {
		meta.versionSource = filepath.ToSlash(filepath.Clean(verSrc))
	}

	if ver, ok, verr := extractJSONStringField(obj, "version"); verr != nil {
		return meta, identities, []toolutil.Finding{ssotParseFinding("fw-app.json", "fw-app.json 解析 version 失败: "+verr.Error())}
	} else if ok {
		meta.version = ver
	}

	if rawPkg, ok := obj["package"]; ok && !bytes.Equal(bytes.TrimSpace(rawPkg), []byte("null")) {
		pkgObj, perr := decodeStrictJSONObject(rawPkg)
		if perr != nil {
			return meta, identities, []toolutil.Finding{ssotParseFinding("fw-app.json", "fw-app.json 字段 \"package\" 须为对象: "+perr.Error())}
		}
		winExe, hasExe, eerr := extractJSONStringField(pkgObj, "windowsExecutable")
		if eerr != nil {
			return meta, identities, []toolutil.Finding{ssotParseFinding("fw-app.json", "fw-app.json 解析 package.windowsExecutable 失败: "+eerr.Error())}
		}
		if hasExe {
			stem := trimExeSuffix(filepath.Base(winExe))
			meta.winExeStem = stem
			identities = append(identities, IdentitySource{
				File:  "fw-app.json",
				Field: "package.windowsExecutable",
				Value: stem,
			})
		}
	}
	return meta, identities, nil
}

func trimExeSuffix(name string) string {
	if len(name) > 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
		return name[:len(name)-4]
	}
	return name
}

func inspectPubspecIdentity(absRoot string, requireName bool) (string, bool, []toolutil.Finding) {
	fullPath := filepath.Join(absRoot, "pubspec.yaml")
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, []toolutil.Finding{ssotParseFinding("pubspec.yaml", "读取 pubspec.yaml 失败: "+err.Error())}
	}
	trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	name, found := extractPubspecTopLevelScalar(string(trimmed), "name")
	if !found && requireName {
		return "", true, []toolutil.Finding{ssotParseFinding("pubspec.yaml", "pubspec.yaml 缺少顶层 name 字段")}
	}
	return name, true, nil
}

func inspectTemplateSelfName(absRoot string) string {
	raw, err := os.ReadFile(filepath.Join(absRoot, "eucli-templates.json"))
	if err != nil {
		return ""
	}
	trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	obj, err := decodeStrictJSONObject(trimmed)
	if err != nil {
		return ""
	}
	rawSelf, ok := obj["self"]
	if !ok || bytes.Equal(bytes.TrimSpace(rawSelf), []byte("null")) {
		return ""
	}
	selfObj, err := decodeStrictJSONObject(rawSelf)
	if err != nil {
		return ""
	}
	name, found, err := extractJSONStringField(selfObj, "name")
	if err != nil || !found {
		return ""
	}
	return name
}

func checkFWAppPresenceAndIdentity(absRoot string, fwMeta fwAppMeta, pubspecName string, pubspecPresent, hasPubspecVersion, hasPubspecFinding bool, templateSelfName string) []toolutil.Finding {
	var findings []toolutil.Finding

	if fwMeta.versionSource != "" {
		verSrcPath := filepath.Join(absRoot, filepath.FromSlash(fwMeta.versionSource))
		if !toolutil.PathFileExists(verSrcPath) {
			findings = append(findings, ssotMissingFinding(
				fwMeta.versionSource,
				fmt.Sprintf("fw-app.json 声明的 versionSource=%q 文件缺失", fwMeta.versionSource),
				"恢复 "+fwMeta.versionSource+" 或将其与 fw-app.json.versionSource 保持同步",
			))
		}
	}

	if !pubspecPresent {
		if info, err := os.Stat(filepath.Join(absRoot, "lib")); err == nil && info.IsDir() {
			findings = append(findings, ssotMissingFinding(
				"pubspec.yaml",
				"检测到 fw-app.json 与 lib/ 目录但缺少 pubspec.yaml 清单",
				"补齐仓库根 pubspec.yaml 并保持 name 与 version 与 fw-app.json / release.json 一致",
			))
		}
	} else if !hasPubspecVersion && !hasPubspecFinding {
		findings = append(findings, ssotParseFinding(
			"pubspec.yaml",
			"pubspec.yaml 与 fw-app.json 并存但缺少顶层 version 字段",
		))
	}

	if templateSelfName != "" && templateSelfName != fwMeta.id {
		findings = append(findings, ssotIdentityFinding(
			"eucli-templates.json",
			fmt.Sprintf("eucli-templates.json (self.name=%s) 与 fw-app.json (id=%s) 应用身份不一致", templateSelfName, fwMeta.id),
			"以 fw-app.json.id 为单一事实源同步 eucli-templates.json 的 self.name",
		))
	}

	if pubspecName != "" {
		expectedPkg := fwMeta.winExeStem
		expectedField := "fw-app.json (package.windowsExecutable)"
		if expectedPkg == "" {
			expectedPkg = strings.ReplaceAll(fwMeta.id, "-", "_")
			expectedField = "fw-app.json (id)"
		}
		if pubspecName != expectedPkg {
			findings = append(findings, ssotIdentityFinding(
				"pubspec.yaml",
				fmt.Sprintf("pubspec.yaml (name=%s) 与 %s 派生的 Dart 包名 (%s) 不一致", pubspecName, expectedField, expectedPkg),
				"统一同步 pubspec.yaml 的 name 与 fw-app.json 的 package.windowsExecutable / id",
			))
		}
	}

	return findings
}

func inspectManifest(absRoot string, spec manifestSpec) (VersionSource, bool, *toolutil.Finding) {
	fullPath := filepath.Join(absRoot, filepath.FromSlash(spec.relPath))
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return VersionSource{}, false, nil
		}
		f := ssotParseFinding(spec.relPath, "读取清单失败: "+err.Error())
		return VersionSource{}, false, &f
	}

	trimmedRaw := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var (
		ver   string
		found bool
	)
	switch spec.kind {
	case kindTemplateSelfVersion:
		ver, found, err = extractTemplateSelfVersion(trimmedRaw)
	case kindJSONVersion:
		ver, found, err = extractTopLevelJSONVersion(trimmedRaw)
	case kindTOMLSectionVersion:
		ver, found, err = extractTOMLSectionVersion(spec.section, "version", string(trimmedRaw))
	case kindPubspecYAMLVersion:
		ver, found, err = extractPubspecYAMLVersion(string(trimmedRaw))
	default:
		err = fmt.Errorf("不支持的清单类型: %d", spec.kind)
	}
	if err != nil {
		f := ssotParseFinding(spec.relPath, "解析清单失败: "+err.Error())
		return VersionSource{}, false, &f
	}
	if !found {
		return VersionSource{}, false, nil
	}
	return VersionSource{
		File:    spec.relPath,
		Field:   spec.field,
		Version: ver,
	}, true, nil
}

func decodeStrictJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, errors.New("顶层必须是 JSON 对象")
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("JSON 末尾存在多余内容")
	}
	return obj, nil
}

func extractJSONStringField(obj map[string]json.RawMessage, key string) (string, bool, error) {
	rawVal, ok := obj[key]
	if !ok {
		return "", false, nil
	}
	if bytes.Equal(bytes.TrimSpace(rawVal), []byte("null")) {
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(rawVal, &s); err != nil {
		return "", false, fmt.Errorf("字段 %q 须为字符串: %w", key, err)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false, nil
	}
	return s, true, nil
}

func extractTopLevelJSONVersion(raw []byte) (string, bool, error) {
	obj, err := decodeStrictJSONObject(raw)
	if err != nil {
		return "", false, err
	}
	return extractJSONStringField(obj, "version")
}

func extractTemplateSelfVersion(raw []byte) (string, bool, error) {
	obj, err := decodeStrictJSONObject(raw)
	if err != nil {
		return "", false, err
	}
	rawSelf, ok := obj["self"]
	if !ok || bytes.Equal(bytes.TrimSpace(rawSelf), []byte("null")) {
		return "", false, nil
	}
	selfObj, err := decodeStrictJSONObject(rawSelf)
	if err != nil {
		return "", false, fmt.Errorf("字段 \"self\" 须为对象: %w", err)
	}
	return extractJSONStringField(selfObj, "version")
}

func extractPubspecTopLevelScalar(content, targetKey string) (string, bool) {
	for _, rawLine := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(rawLine, " ") || strings.HasPrefix(rawLine, "\t") {
			continue
		}
		clean := toolutil.StripYAMLComment(rawLine)
		k, v, ok := strings.Cut(clean, ":")
		if !ok || strings.TrimSpace(k) != targetKey {
			continue
		}
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		if val == "" {
			return "", false
		}
		return val, true
	}
	return "", false
}

func extractPubspecYAMLVersion(content string) (string, bool, error) {
	for _, rawLine := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(rawLine, " ") || strings.HasPrefix(rawLine, "\t") {
			continue
		}
		clean := toolutil.StripYAMLComment(rawLine)
		k, v, ok := strings.Cut(clean, ":")
		if !ok || strings.TrimSpace(k) != "version" {
			continue
		}
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		if val == "" {
			return "", false, errors.New("pubspec.yaml 的 version 字段不能为空")
		}
		semver, _, _ := strings.Cut(val, "+")
		return strings.TrimSpace(semver), true, nil
	}
	return "", false, nil
}

func checkVersionConsistency(sources []VersionSource) []toolutil.Finding {
	distinct := make(map[string][]VersionSource)
	var order []string
	for _, src := range sources {
		if _, exists := distinct[src.Version]; !exists {
			order = append(order, src.Version)
		}
		distinct[src.Version] = append(distinct[src.Version], src)
	}
	if len(order) <= 1 {
		return nil
	}

	details := make([]string, 0, len(sources))
	for _, src := range sources {
		details = append(details, fmt.Sprintf("%s (%s=%s)", src.File, src.Field, src.Version))
	}
	summary := "跨清单版本号不一致: " + strings.Join(details, " | ")

	var findings []toolutil.Finding
	baseVersion := sources[0].Version
	for _, src := range sources[1:] {
		if src.Version == baseVersion {
			continue
		}
		findings = append(findings, toolutil.Finding{
			RuleID:  "SSOT-02",
			File:    src.File,
			Message: fmt.Sprintf("%s=%s 与 %s (%s=%s) 不一致；%s", src.Field, src.Version, sources[0].File, sources[0].Field, baseVersion, summary),
			FixHint: "以唯一版本权威源统一同步所有受管清单的版本号，禁止各清单手工分头改版",
		})
	}
	return findings
}

func ssotParseFinding(file, msg string) toolutil.Finding {
	return toolutil.Finding{
		RuleID:  "SSOT-01",
		File:    file,
		Message: msg,
		FixHint: "修复该清单文件语法或字段类型后再运行 verify-ssot",
	}
}

func ssotMissingFinding(file, msg, hint string) toolutil.Finding {
	return toolutil.Finding{
		RuleID:  "SSOT-03",
		File:    file,
		Message: msg,
		FixHint: hint,
	}
}

func ssotIdentityFinding(file, msg, hint string) toolutil.Finding {
	return toolutil.Finding{
		RuleID:  "SSOT-04",
		File:    file,
		Message: msg,
		FixHint: hint,
	}
}
