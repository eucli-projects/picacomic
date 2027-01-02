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
	timeoutAtomName  = "verify-timeout-baseline"
	timeoutAtomTitle = "Flutter/Dart、Go 与 JS/TS 防一刀切硬编码超时门禁"
)

// ScanStats summarizes how many non-test source files were inspected per stack.
type ScanStats struct {
	GoFiles   int `json:"goFiles"`
	JSTSFiles int `json:"jstsFiles"`
	DartFiles int `json:"dartFiles"`
}

type timeoutBaselineReport struct {
	Name     string             `json:"name"`
	Title    string             `json:"title"`
	Status   string             `json:"status"`
	Passed   bool               `json:"passed"`
	Scanned  ScanStats          `json:"scanned"`
	Findings []toolutil.Finding `json:"findings,omitempty"`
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

	fs := flag.NewFlagSet(timeoutAtomName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "目标仓库根目录")
	asJSON := fs.Bool("json", false, "以结构化 JSON 输出检查结果")
	fs.Usage = func() {}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			if _, werr := fmt.Fprintf(stdout, "用法: verify-timeout-baseline [--root <DIR>] [--json] [--help]\n\n全仓扫描非测试 Dart、Go 与 JS/TS 源码中的一刀切硬编码超时/延迟字面量（AP-01）。\n"); werr != nil {
				_, _ = fmt.Fprintf(stderr, "[verify-timeout-baseline] 写入帮助信息失败: %v\n", werr)
				return 1
			}
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "[verify-timeout-baseline] 不支持额外位置参数: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	absRoot, err := toolutil.ResolveExistingDir(*root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-timeout-baseline] %v\n", err)
		return 2
	}

	stats, findings := auditRepoTimeoutBaseline(absRoot)
	if *asJSON {
		return emitJSONReport(stats, findings, stdout, stderr)
	}
	return emitHumanReport(stats, findings, stdout, stderr)
}

func emitJSONReport(stats ScanStats, findings []toolutil.Finding, stdout, stderr io.Writer) int {
	report := timeoutBaselineReport{
		Name:    timeoutAtomName,
		Title:   timeoutAtomTitle,
		Scanned: stats,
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
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(report); err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-timeout-baseline] 编码 JSON 失败: %v\n", err)
		return 1
	}
	return exitCode
}

func emitHumanReport(stats ScanStats, findings []toolutil.Finding, stdout, stderr io.Writer) int {
	if len(findings) > 0 {
		for _, f := range findings {
			_, _ = fmt.Fprintf(stderr, "%s\n", f.String())
		}
		_, _ = fmt.Fprintf(stderr, "[verify-timeout-baseline] FAIL (%d findings)\n", len(findings))
		return 1
	}

	if _, err := fmt.Fprintf(stdout, "[verify-timeout-baseline] PASS: 未发现一刀切硬编码超时字面量 (go=%d, js/ts=%d, dart=%d)\n", stats.GoFiles, stats.JSTSFiles, stats.DartFiles); err != nil {
		_, _ = fmt.Fprintf(stderr, "[verify-timeout-baseline] 写入输出失败: %v\n", err)
		return 1
	}
	return 0
}
