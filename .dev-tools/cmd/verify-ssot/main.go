package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"picacomic-devtools/common/toolutil"
)

const (
	ssotAtomName  = "verify-ssot"
	ssotAtomTitle = "Flutter 清单版本与身份单一事实源校验"
)

type ssotReport struct {
	Name       string             `json:"name"`
	Title      string             `json:"title"`
	Status     string             `json:"status"`
	Passed     bool               `json:"passed"`
	Version    string             `json:"version,omitempty"`
	Checked    []VersionSource    `json:"checked"`
	Identities []IdentitySource   `json:"identities,omitempty"`
	Findings   []toolutil.Finding `json:"findings,omitempty"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

	fs := flag.NewFlagSet(ssotAtomName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "目标仓库根目录")
	asJSON := fs.Bool("json", false, "以结构化 JSON 输出检查结果")
	fs.Usage = func() {}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			if _, werr := fmt.Fprintf(stdout, "用法: verify-ssot [--root <DIR>] [--json] [--help]\n\n校验 fw-app.json、pubspec.yaml、release.json 与 eucli-templates.json 等受管清单的版本与身份单一事实源（至少需检出 2 份版本清单）。\n"); werr != nil {
				_, _ = fmt.Fprintf(stderr, "[verify-ssot] 写入帮助信息失败: %v\n", werr)
				return 1
			}
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "[verify-ssot] 不支持额外位置参数: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	absRoot, err := toolutil.ResolveExistingDir(*root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-ssot] %v\n", err)
		return 2
	}

	sources, identities, findings := auditRepoSSOT(absRoot)
	if *asJSON {
		return emitJSONReport(sources, identities, findings, stdout, stderr)
	}
	return emitHumanReport(sources, identities, findings, stdout, stderr)
}

func emitJSONReport(sources []VersionSource, identities []IdentitySource, findings []toolutil.Finding, stdout, stderr io.Writer) int {
	if sources == nil {
		sources = []VersionSource{}
	}
	report := ssotReport{
		Name:       ssotAtomName,
		Title:      ssotAtomTitle,
		Checked:    sources,
		Identities: identities,
	}
	exitCode := 0
	if len(findings) > 0 {
		report.Status = "failed"
		report.Passed = false
		report.Findings = findings
		exitCode = 1
	} else {
		report.Status = "passed"
		report.Passed = true
		if len(sources) > 0 {
			report.Version = sources[0].Version
		}
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(report); err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-ssot] 编码 JSON 失败: %v\n", err)
		return 1
	}
	return exitCode
}

func emitHumanReport(sources []VersionSource, identities []IdentitySource, findings []toolutil.Finding, stdout, stderr io.Writer) int {
	if len(findings) > 0 {
		for _, f := range findings {
			_, _ = fmt.Fprintf(stderr, "%s\n", f.String())
		}
		_, _ = fmt.Fprintf(stderr, "[verify-ssot] FAIL (%d findings)\n", len(findings))
		return 1
	}

	if _, err := fmt.Fprintf(stdout, "%s\n", formatPassSummary(sources, identities)); err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-ssot] 写入输出失败: %v\n", err)
		return 1
	}
	return 0
}

func formatPassSummary(sources []VersionSource, identities []IdentitySource) string {
	files := make([]string, len(sources))
	for i, src := range sources {
		files[i] = src.File
	}
	if len(identities) == 0 {
		return fmt.Sprintf("[verify-ssot] PASS: 跨清单版本一致 (version=%s, checked=%d: %s)", sources[0].Version, len(sources), strings.Join(files, ", "))
	}
	return fmt.Sprintf(
		"[verify-ssot] PASS: 跨清单版本与身份一致 (version=%s, versions=%d [%s], identities=%d)",
		sources[0].Version,
		len(sources),
		strings.Join(files, ", "),
		len(identities),
	)
}
