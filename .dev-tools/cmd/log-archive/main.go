package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	return runWithDeps(args, os.Stdin, stdout, stderr, time.Now)
}

func runWithDeps(args []string, stdin io.Reader, stdout, stderr io.Writer, nowFn func() time.Time) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

	fs := flag.NewFlagSet("log-archive", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "仓库根目录路径（用于默认推导仓外归档路径）")
	dir := fs.String("dir", "", "显式指定归档目标目录（留空时默认落盘至仓外同级日志目录）")
	category := fs.String("category", "", "日志分类（必填：runs | tasks）")
	maxEntries := fs.Int("max-entries", defaultMaxEntries, "FIFO 最大保留条目数（>= 1）")
	slug := fs.String("slug", "", "条目标识短语（必填，自动清洗为 [a-z0-9-]）")
	status := fs.String("status", "info", "条目状态（pass | fail | warn | info）")
	title := fs.String("title", "", "条目标题（必填）")
	body := fs.String("body", "", "条目正文文本")
	bodyFile := fs.String("body-file", "", "从指定文件读取条目正文")
	useStdin := fs.Bool("stdin", false, "从标准输入读取条目正文")
	meta := fs.String("meta", "", "可选 JSON 对象元数据（例如 {\"duration_s\":120,\"cache_hit\":true}）")
	allowInRepo := fs.Bool("allow-in-repo", false, "显式允许写入 Git 仓库工作树内（默认拒绝以防污染源码仓）")
	asJSON := fs.Bool("json", false, "以结构化 JSON 输出归档结果")
	fs.Usage = func() {}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintf(stdout, "用法: log-archive --category <runs|tasks> --slug <kebab> --title <text> [选项]\n\n原子写入带 YAML Frontmatter 的运行/任务归档日志，执行 FIFO 滚动淘汰并原子重建 ledger.json。\n")
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "[log-archive] 不支持额外位置参数: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	resolvedBody, err := resolveBodyInput(*body, *bodyFile, *useStdin, stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[log-archive] %v\n", err)
		if errors.Is(err, errValidation) {
			return 2
		}
		return 1
	}

	res, err := executeArchive(ArchiveRequest{
		Root:        *root,
		Dir:         *dir,
		Category:    *category,
		MaxEntries:  *maxEntries,
		Slug:        *slug,
		Status:      *status,
		Title:       *title,
		Body:        resolvedBody,
		MetaJSON:    *meta,
		AllowInRepo: *allowInRepo,
		Now:         nowFn,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[log-archive] %v\n", err)
		if errors.Is(err, errValidation) {
			return 2
		}
		return 1
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			_, _ = fmt.Fprintf(stderr, "[log-archive] 编码 JSON 失败: %v\n", err)
			return 1
		}
		return 0
	}
	_, _ = fmt.Fprintf(stdout, "[log-archive] OK: %s (retained %d/%d, evicted %d)\n",
		res.File, res.Retained, res.MaxEntries, len(res.Evicted))
	return 0
}

func resolveBodyInput(body, bodyFile string, useStdin bool, stdin io.Reader) (string, error) {
	sources := 0
	if body != "" {
		sources++
	}
	if strings.TrimSpace(bodyFile) != "" {
		sources++
	}
	if useStdin {
		sources++
	}
	if sources > 1 {
		return "", fmt.Errorf("%w: --body、--body-file 与 --stdin 只能三选一", errValidation)
	}
	if strings.TrimSpace(bodyFile) != "" {
		raw, err := os.ReadFile(bodyFile)
		if err != nil {
			return "", fmt.Errorf("读取 --body-file %q 失败: %w", bodyFile, err)
		}
		return string(raw), nil
	}
	if useStdin {
		if stdin == nil {
			return "", nil
		}
		raw, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("读取标准输入失败: %w", err)
		}
		return string(raw), nil
	}
	return body, nil
}
