package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"picacomic-devtools/common/toolutil"
)

const (
	defaultMaxEntries   = 100
	maxSameSecondSeq    = 999
	utcStampLayout      = "20060102T150405Z"
	archiveLockFileName = ".log-archive.lock"
	lockAcquireTimeout  = 15 * time.Second
	lockRetryInterval   = 15 * time.Millisecond
	staleLockAge        = 60 * time.Second
)

var (
	errValidation      = errors.New("validation error")
	nonSlugCharsRe     = regexp.MustCompile(`[^a-z0-9]+`)
	validMetaKeyRe     = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	allowedCategories  = map[string]bool{"runs": true, "tasks": true}
	allowedStatuses    = map[string]bool{"pass": true, "fail": true, "warn": true, "info": true}
	reservedIndexNames = map[string]bool{"index.md": true, "readme.md": true}
)

// ArchiveRequest captures validated inputs for writing one rolling log entry.
type ArchiveRequest struct {
	Root        string
	Dir         string
	Category    string
	MaxEntries  int
	Slug        string
	Status      string
	Title       string
	Body        string
	MetaJSON    string
	AllowInRepo bool
	Now         func() time.Time
}

// ArchiveResult summarizes the atomic write, eviction, and regenerated ledger.
type ArchiveResult struct {
	Dir        string   `json:"dir"`
	File       string   `json:"file"`
	LedgerFile string   `json:"ledgerFile"`
	Retained   int      `json:"retained"`
	MaxEntries int      `json:"maxEntries"`
	Evicted    []string `json:"evicted,omitempty"`
}

type validatedArchive struct {
	targetDir  string
	category   string
	maxEntries int
	slug       string
	status     string
	title      string
	body       string
	meta       map[string]any
	now        time.Time
}

func executeArchive(req ArchiveRequest) (ArchiveResult, error) {
	v, err := validateArchiveRequest(req)
	if err != nil {
		return ArchiveResult{}, err
	}
	if err := os.MkdirAll(v.targetDir, 0o755); err != nil {
		return ArchiveResult{}, fmt.Errorf("创建归档目录 %q 失败: %w", v.targetDir, err)
	}

	unlock, err := acquireArchiveLock(v.targetDir)
	if err != nil {
		return ArchiveResult{}, err
	}
	defer unlock()

	stamp := v.now.Format(utcStampLayout)
	seq, err := nextSameSecondSeq(v.targetDir, stamp)
	if err != nil {
		return ArchiveResult{}, err
	}
	filename := fmt.Sprintf("%s-%03d-%s.md", stamp, seq, v.slug)
	entryPath := filepath.Join(v.targetDir, filename)

	content := renderEntryMarkdown(v, seq)
	if err := toolutil.AtomicWriteFile(entryPath, []byte(content), 0o644); err != nil {
		return ArchiveResult{}, fmt.Errorf("写入归档日志失败: %w", err)
	}

	retained, evicted, err := enforceFIFORetention(v.targetDir, v.maxEntries)
	if err != nil {
		return ArchiveResult{}, err
	}

	ledgerPath := filepath.Join(v.targetDir, ledgerFileName)
	ledgerBytes, err := renderLedgerJSON(v.targetDir, v.category, retained, v.maxEntries, v.now)
	if err != nil {
		return ArchiveResult{}, err
	}
	if err := toolutil.AtomicWriteFile(ledgerPath, ledgerBytes, 0o644); err != nil {
		return ArchiveResult{}, fmt.Errorf("更新 %s 失败: %w", ledgerFileName, err)
	}

	return ArchiveResult{
		Dir:        v.targetDir,
		File:       entryPath,
		LedgerFile: ledgerPath,
		Retained:   len(retained),
		MaxEntries: v.maxEntries,
		Evicted:    evicted,
	}, nil
}

func acquireArchiveLock(targetDir string) (func(), error) {
	lockPath := filepath.Join(targetDir, archiveLockFileName)
	start := time.Now()
	deadline := start.Add(lockAcquireTimeout)

	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d\nutc=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano))
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !isRetryableLockError(err) {
			return nil, fmt.Errorf("创建归档锁文件 %q 失败: %w", lockPath, err)
		}
		if tryClearStaleLock(lockPath) {
			continue
		}
		if !time.Now().Before(deadline) {
			return nil, &toolutil.TimeoutError{
				Phase:     "acquire-archive-lock",
				Threshold: lockAcquireTimeout,
				Elapsed:   time.Since(start),
			}
		}
		if werr := toolutil.WaitContext(context.Background(), lockRetryInterval); werr != nil {
			return nil, fmt.Errorf("等待归档锁取消: %w", werr)
		}
	}
}

func tryClearStaleLock(lockPath string) bool {
	info, err := os.Stat(lockPath)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if time.Since(info.ModTime()) <= staleLockAge {
		return false
	}
	remErr := os.Remove(lockPath)
	return remErr == nil || errors.Is(remErr, os.ErrNotExist)
}

func validateArchiveRequest(req ArchiveRequest) (validatedArchive, error) {
	category := strings.ToLower(strings.TrimSpace(req.Category))
	if !allowedCategories[category] {
		return validatedArchive{}, fmt.Errorf("%w: --category 必填且仅允许 runs 或 tasks，收到 %q", errValidation, req.Category)
	}
	if req.MaxEntries < 1 {
		return validatedArchive{}, fmt.Errorf("%w: --max-entries 必须 >= 1，收到 %d", errValidation, req.MaxEntries)
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status == "" {
		status = "info"
	}
	if !allowedStatuses[status] {
		return validatedArchive{}, fmt.Errorf("%w: --status 仅允许 pass|fail|warn|info，收到 %q", errValidation, req.Status)
	}
	slug := sanitizeSlug(req.Slug)
	if slug == "" {
		return validatedArchive{}, fmt.Errorf("%w: --slug 必填且清洗后必须包含 [a-z0-9-] 字符，收到 %q", errValidation, req.Slug)
	}
	title := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(req.Title, "\r\n", " "), "\n", " "))
	if title == "" {
		return validatedArchive{}, fmt.Errorf("%w: --title 不能为空", errValidation)
	}

	meta, err := parseMetaObject(req.MetaJSON)
	if err != nil {
		return validatedArchive{}, err
	}

	targetDir, err := resolveArchiveTargetDir(req.Root, req.Dir, category)
	if err != nil {
		return validatedArchive{}, err
	}
	if !req.AllowInRepo {
		if gitRoot := findEnclosingGitWorktree(targetDir); gitRoot != "" && !isAllowedLocalManagementLogsRepo(gitRoot, targetDir, req.Root) {
			return validatedArchive{}, fmt.Errorf(
				"%w: 拒绝向 Git 仓库工作树内写入日志 (%s 位于 %s 内)；请将日志写入仓外 management 目录，或显式传入 --allow-in-repo",
				errValidation, targetDir, gitRoot,
			)
		}
	}

	clock := req.Now
	if clock == nil {
		clock = time.Now
	}
	return validatedArchive{
		targetDir:  targetDir,
		category:   category,
		maxEntries: req.MaxEntries,
		slug:       slug,
		status:     status,
		title:      title,
		body:       strings.ReplaceAll(req.Body, "\r\n", "\n"),
		meta:       meta,
		now:        clock().UTC(),
	}, nil
}

func sanitizeSlug(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	cleaned := nonSlugCharsRe.ReplaceAllString(lower, "-")
	return strings.Trim(cleaned, "-")
}

func parseMetaObject(raw string) (map[string]any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: --meta 不是合法 JSON: %w", errValidation, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: --meta 包含多余尾部内容", errValidation)
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: --meta 必须是 JSON 对象（例如 {\"duration_s\":120}）", errValidation)
	}
	for k := range obj {
		if !validMetaKeyRe.MatchString(k) {
			return nil, fmt.Errorf("%w: --meta 键名 %q 非法（仅允许 [A-Za-z0-9_.-]）", errValidation, k)
		}
	}
	return obj, nil
}

func resolveArchiveTargetDir(rootFlag, dirFlag, category string) (string, error) {
	var rawTarget string
	if strings.TrimSpace(dirFlag) != "" {
		rawTarget = dirFlag
	} else {
		root := strings.TrimSpace(rootFlag)
		if root == "" {
			root = "."
		}
		absRoot, err := toolutil.CanonicalPath(root)
		if err != nil {
			return "", fmt.Errorf("%w: 无法解析 --root %q: %w", errValidation, root, err)
		}
		spaceRoot := filepath.Dir(absRoot)
		if strings.EqualFold(filepath.Base(spaceRoot), "worktrees") {
			spaceRoot = filepath.Dir(spaceRoot)
		}
		rawTarget = filepath.Join(spaceRoot, "management", "logs", category)
	}

	canonTarget, err := toolutil.CanonicalPath(rawTarget)
	if err != nil {
		return "", fmt.Errorf("%w: 无法解析目标目录 %q: %w", errValidation, rawTarget, err)
	}
	if toolutil.IsVolumeOrFSRoot(canonTarget) {
		return "", fmt.Errorf("%w: 禁止直接向文件系统根目录写入日志: %q", errValidation, canonTarget)
	}
	return canonTarget, nil
}

func isRetryableLockError(err error) bool {
	if errors.Is(err, os.ErrExist) {
		return true
	}
	// On Windows NTFS, removing a lock file while another goroutine/process opens it
	// with O_CREATE|O_EXCL transiently returns ERROR_ACCESS_DENIED (DELETE_PENDING).
	return runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission)
}

func isAllowedLocalManagementLogsRepo(gitRoot, targetDir, rootFlag string) bool {
	if !strings.EqualFold(filepath.Base(gitRoot), "management") {
		return false
	}
	dotGit := filepath.Join(gitRoot, ".git")
	info, err := os.Stat(dotGit)
	if err != nil || !info.IsDir() {
		return false
	}
	// Reject if management/.git has any remote configured (must be strictly local-only).
	if rawCfg, rerr := os.ReadFile(filepath.Join(dotGit, "config")); rerr == nil {
		if strings.Contains(strings.ToLower(string(rawCfg)), "[remote ") {
			return false
		}
	}
	// Must write strictly under <gitRoot>/logs/...
	logsRoot := filepath.Join(gitRoot, "logs")
	rel, err := filepath.Rel(logsRoot, targetDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	// Never allow if the caller's --root itself resides inside gitRoot.
	if trimmedRoot := strings.TrimSpace(rootFlag); trimmedRoot != "" {
		if absRoot, cerr := toolutil.CanonicalPath(trimmedRoot); cerr == nil {
			if rootRel, rerr := filepath.Rel(gitRoot, absRoot); rerr == nil &&
				rootRel != ".." && !strings.HasPrefix(rootRel, ".."+string(filepath.Separator)) {
				return false
			}
		}
	}
	return true
}

func findEnclosingGitWorktree(targetDir string) string {
	cur := filepath.Clean(targetDir)
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func nextSameSecondSeq(dir, stamp string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 1, nil
		}
		return 0, fmt.Errorf("读取归档目录失败: %w", err)
	}
	prefix := stamp + "-"
	maxSeq := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		rest := strings.TrimPrefix(e.Name(), prefix)
		seqPart, _, ok := strings.Cut(rest, "-")
		if !ok {
			continue
		}
		n, convErr := strconv.Atoi(seqPart)
		if convErr == nil && n > maxSeq {
			maxSeq = n
		}
	}
	next := maxSeq + 1
	if next > maxSameSecondSeq {
		return 0, fmt.Errorf("同一秒 (%s) 归档序号超出 3 位上限 (%d)", stamp, maxSameSecondSeq)
	}
	return next, nil
}

func listLogEntriesAscending(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("枚举归档日志失败: %w", err)
	}
	var logs []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(lower, ".md") {
			continue
		}
		if reservedIndexNames[lower] {
			continue
		}
		logs = append(logs, name)
	}
	sort.Strings(logs)
	return logs, nil
}

func enforceFIFORetention(dir string, maxEntries int) ([]string, []string, error) {
	logs, err := listLogEntriesAscending(dir)
	if err != nil {
		return nil, nil, err
	}
	if len(logs) <= maxEntries {
		return logs, nil, nil
	}
	evictCount := len(logs) - maxEntries
	toEvict := logs[:evictCount]
	retained := logs[evictCount:]
	for _, name := range toEvict {
		if rerr := os.Remove(filepath.Join(dir, name)); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return nil, nil, fmt.Errorf("FIFO 淘汰旧日志 %q 失败: %w", name, rerr)
		}
	}
	return retained, toEvict, nil
}

func renderEntryMarkdown(v validatedArchive, seq int) string {
	var sb strings.Builder
	sb.WriteString("---\n")
	fmt.Fprintf(&sb, "timestamp: %s\n", strconv.Quote(v.now.Format(time.RFC3339)))
	fmt.Fprintf(&sb, "sequence: %d\n", seq)
	fmt.Fprintf(&sb, "category: %s\n", strconv.Quote(v.category))
	fmt.Fprintf(&sb, "slug: %s\n", strconv.Quote(v.slug))
	fmt.Fprintf(&sb, "status: %s\n", strconv.Quote(v.status))
	fmt.Fprintf(&sb, "title: %s\n", strconv.Quote(v.title))
	if len(v.meta) > 0 {
		sb.WriteString("meta:\n")
		keys := make([]string, 0, len(v.meta))
		for k := range v.meta {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&sb, "  %s: %s\n", k, formatYAMLMetaValue(v.meta[k]))
		}
	}
	sb.WriteString("---\n\n")
	fmt.Fprintf(&sb, "# %s\n", v.title)
	if trimmedBody := strings.TrimSpace(v.body); trimmedBody != "" {
		sb.WriteByte('\n')
		sb.WriteString(trimmedBody)
		sb.WriteByte('\n')
	}
	return sb.String()
}

func formatYAMLMetaValue(val any) string {
	switch typed := val.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(typed)
	case json.Number:
		return typed.String()
	case string:
		return strconv.Quote(typed)
	default:
		raw, err := json.Marshal(typed)
		if err != nil {
			return strconv.Quote(fmt.Sprint(typed))
		}
		return string(raw)
	}
}
