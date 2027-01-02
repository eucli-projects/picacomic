package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLogArchiveFIFO105EntriesRetainsExact100(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "logs", "runs")
	baseTime := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	for i := 1; i <= 105; i++ {
		ts := baseTime.Add(time.Duration(i) * time.Second)
		var out, errBuf bytes.Buffer
		code := runWithDeps(
			[]string{
				"--dir", targetDir,
				"--category", "runs",
				"--max-entries", "100",
				"--slug", fmt.Sprintf("Run #%03d!!", i),
				"--status", "pass",
				"--title", fmt.Sprintf("Entry %03d", i),
				"--body", fmt.Sprintf("Body for entry %03d", i),
				"--meta", fmt.Sprintf(`{"seq":%d,"cache_hit":true}`, i),
			},
			strings.NewReader(""),
			&out,
			&errBuf,
			func() time.Time { return ts },
		)
		if code != 0 {
			t.Fatalf("write #%d failed with code %d: stderr=%s", i, code, errBuf.String())
		}
	}

	entries, err := os.ReadDir(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	var logNames []string
	hasLedger := false
	for _, e := range entries {
		if e.Name() == "INDEX.md" {
			t.Fatalf("must not generate INDEX.md (forbidden by edm)")
		}
		if e.Name() == ledgerFileName {
			hasLedger = true
			continue
		}
		if strings.HasSuffix(e.Name(), ".md") {
			logNames = append(logNames, e.Name())
		}
	}
	if !hasLedger {
		t.Fatalf("expected %s to be generated", ledgerFileName)
	}
	if len(logNames) != 100 {
		t.Fatalf("expected exactly 100 retained log files, got %d", len(logNames))
	}

	// Entries #1..#5 must have been evicted; #6..#105 must be retained.
	for i := 1; i <= 5; i++ {
		wantEvicted := fmt.Sprintf("run-%03d.md", i)
		for _, name := range logNames {
			if strings.HasSuffix(name, wantEvicted) {
				t.Fatalf("entry #%d (%s) should have been evicted", i, name)
			}
		}
	}
	for i := 6; i <= 105; i++ {
		wantSuffix := fmt.Sprintf("-run-%03d.md", i)
		found := false
		for _, name := range logNames {
			if strings.HasSuffix(name, wantSuffix) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected retained entry #%d with suffix %s", i, wantSuffix)
		}
	}

	ledgerBytes, err := os.ReadFile(filepath.Join(targetDir, ledgerFileName))
	if err != nil {
		t.Fatal(err)
	}
	var ledger LedgerDocument
	if err := json.Unmarshal(ledgerBytes, &ledger); err != nil {
		t.Fatalf("invalid %s JSON: %v\n%s", ledgerFileName, err, string(ledgerBytes))
	}
	if ledger.Category != "runs" || ledger.Count != 100 || ledger.MaxEntries != 100 || len(ledger.Entries) != 100 {
		t.Fatalf("unexpected ledger header: category=%q count=%d max=%d len=%d", ledger.Category, ledger.Count, ledger.MaxEntries, len(ledger.Entries))
	}
	if ledger.Entries[0].Title != "Entry 105" || ledger.Entries[99].Title != "Entry 006" {
		t.Fatalf("expected newest-first ordering (Entry 105..Entry 006), got first=%q last=%q", ledger.Entries[0].Title, ledger.Entries[99].Title)
	}
	if ledger.Entries[0].Meta["cache_hit"] != true {
		t.Fatalf("expected preserved meta in ledger entry, got: %+v", ledger.Entries[0].Meta)
	}
}

func TestReadmeAndNonLogFilesNeverCountedOrEvicted(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "logs", "tasks")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	readmePath := filepath.Join(targetDir, "README.md")
	const readmeBody = "# Keep This Readme Intact\n"
	if err := os.WriteFile(readmePath, []byte(readmeBody), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pre-existing INDEX.md (if any) must also be excluded from counting/eviction.
	legacyIndexPath := filepath.Join(targetDir, "INDEX.md")
	const legacyBody = "# Legacy\n"
	if err := os.WriteFile(legacyIndexPath, []byte(legacyBody), 0o644); err != nil {
		t.Fatal(err)
	}

	baseTime := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)
	for i := 1; i <= 5; i++ {
		ts := baseTime.Add(time.Duration(i) * time.Second)
		var out, errBuf bytes.Buffer
		code := runWithDeps(
			[]string{
				"--dir", targetDir,
				"--category", "tasks",
				"--max-entries", "3",
				"--slug", fmt.Sprintf("task-%d", i),
				"--title", fmt.Sprintf("Task %d", i),
				"--body", "ok",
			},
			strings.NewReader(""),
			&out,
			&errBuf,
			func() time.Time { return ts },
		)
		if code != 0 {
			t.Fatalf("write #%d failed: code=%d stderr=%s", i, code, errBuf.String())
		}
	}

	gotReadme, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("README.md should never be evicted: %v", err)
	}
	if string(gotReadme) != readmeBody {
		t.Fatalf("README.md was modified unexpectedly: %q", string(gotReadme))
	}
	gotLegacy, err := os.ReadFile(legacyIndexPath)
	if err != nil || string(gotLegacy) != legacyBody {
		t.Fatalf("pre-existing INDEX.md must not be counted or evicted")
	}

	entries, err := os.ReadDir(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	logCount := 0
	for _, e := range entries {
		if e.Name() == "INDEX.md" || e.Name() == "README.md" || e.Name() == ledgerFileName {
			continue
		}
		if strings.HasSuffix(e.Name(), ".md") {
			logCount++
		}
	}
	if logCount != 3 {
		t.Fatalf("expected exactly 3 log entries alongside README.md and ledger.json, got %d", logCount)
	}
	ledgerBytes, err := os.ReadFile(filepath.Join(targetDir, ledgerFileName))
	if err != nil {
		t.Fatal(err)
	}
	var ledger LedgerDocument
	if err := json.Unmarshal(ledgerBytes, &ledger); err != nil {
		t.Fatal(err)
	}
	if ledger.Count != 3 || ledger.MaxEntries != 3 || len(ledger.Entries) != 3 {
		t.Fatalf("expected 3/3 in ledger.json, got %+v", ledger)
	}
}

func TestSameSecondWritesGetDistinctSequenceNumbers(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "logs", "runs")
	fixedTime := time.Date(2026, 12, 25, 12, 30, 45, 0, time.UTC)

	for i := 1; i <= 3; i++ {
		var out, errBuf bytes.Buffer
		code := runWithDeps(
			[]string{
				"--dir", targetDir,
				"--category", "runs",
				"--slug", "burst",
				"--status", "info",
				"--title", fmt.Sprintf("Burst %d", i),
				"--body", fmt.Sprintf("payload-%d", i),
			},
			strings.NewReader(""),
			&out,
			&errBuf,
			func() time.Time { return fixedTime },
		)
		if code != 0 {
			t.Fatalf("burst write #%d failed: code=%d stderr=%s", i, code, errBuf.String())
		}
	}

	wantFiles := []string{
		"20261225T123045Z-001-burst.md",
		"20261225T123045Z-002-burst.md",
		"20261225T123045Z-003-burst.md",
	}
	for idx, name := range wantFiles {
		raw, err := os.ReadFile(filepath.Join(targetDir, name))
		if err != nil {
			t.Fatalf("expected file %s to exist: %v", name, err)
		}
		wantPayload := fmt.Sprintf("payload-%d", idx+1)
		if !strings.Contains(string(raw), wantPayload) {
			t.Fatalf("file %s missing expected payload %q:\n%s", name, wantPayload, string(raw))
		}
	}
}

func TestRefusesWriteInsideGitTrackedRepoUnlessAllowed(t *testing.T) {
	repoDir := filepath.Join(t.TempDir(), "sample-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# sample\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")

	inRepoLogDir := filepath.Join(repoDir, "nested", "logs")
	fixedTime := time.Date(2026, 12, 25, 13, 0, 0, 0, time.UTC)

	// Without --allow-in-repo: MUST refuse and NOT create directory/files.
	var out, errBuf bytes.Buffer
	code := runWithDeps(
		[]string{
			"--dir", inRepoLogDir,
			"--category", "runs",
			"--slug", "blocked",
			"--title", "Blocked inside repo",
			"--body", "should not write",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return fixedTime },
	)
	if code == 0 {
		t.Fatalf("expected refusal when writing inside git repo without --allow-in-repo")
	}
	if !strings.Contains(errBuf.String(), "--allow-in-repo") {
		t.Fatalf("expected --allow-in-repo hint in stderr, got: %s", errBuf.String())
	}
	if _, statErr := os.Stat(inRepoLogDir); !os.IsNotExist(statErr) {
		t.Fatalf("refused write must not create target directory %s", inRepoLogDir)
	}

	// Also verify git worktree style `.git` file is refused.
	worktreeDir := filepath.Join(t.TempDir(), "wt-repo")
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreeDir, ".git"), []byte("gitdir: ../main/.git/worktrees/wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if wtCode := runWithDeps(
		[]string{
			"--dir", filepath.Join(worktreeDir, "logs"),
			"--category", "runs",
			"--slug", "wt-blocked",
			"--title", "Worktree blocked",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return fixedTime },
	); wtCode == 0 {
		t.Fatalf("expected refusal inside git worktree (.git file)")
	}

	// With --allow-in-repo: MUST succeed.
	out.Reset()
	errBuf.Reset()
	code = runWithDeps(
		[]string{
			"--dir", inRepoLogDir,
			"--category", "runs",
			"--slug", "allowed",
			"--title", "Allowed inside repo",
			"--body", "explicitly allowed",
			"--allow-in-repo",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return fixedTime },
	)
	if code != 0 {
		t.Fatalf("expected success with --allow-in-repo, got code=%d stderr=%s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(inRepoLogDir, ledgerFileName)); err != nil {
		t.Fatalf("expected %s after --allow-in-repo write: %v", ledgerFileName, err)
	}
}

func TestRejectsInvalidArgumentsAndMeta(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	fixedTime := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)

	badCases := []struct {
		name string
		args []string
	}{
		{"invalid category", []string{"--dir", dir, "--category", "other", "--slug", "ok", "--title", "T"}},
		{"missing category", []string{"--dir", dir, "--slug", "ok", "--title", "T"}},
		{"zero max-entries", []string{"--dir", dir, "--category", "runs", "--max-entries", "0", "--slug", "ok", "--title", "T"}},
		{"negative max-entries", []string{"--dir", dir, "--category", "runs", "--max-entries", "-5", "--slug", "ok", "--title", "T"}},
		{"invalid status", []string{"--dir", dir, "--category", "runs", "--status", "fatal", "--slug", "ok", "--title", "T"}},
		{"empty sanitized slug", []string{"--dir", dir, "--category", "runs", "--slug", "!!!", "--title", "T"}},
		{"missing title", []string{"--dir", dir, "--category", "runs", "--slug", "ok"}},
		{"malformed json meta", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--meta", "{bad"}},
		{"json array meta", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--meta", "[1,2,3]"}},
		{"json scalar meta", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--meta", `"hello"`}},
		{"meta key with colon", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--meta", `{"bad:key":1}`}},
		{"meta key with newline", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--meta", `{"bad\nkey":1}`}},
		{"meta key empty", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--meta", `{"":1}`}},
		{"meta key with space", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--meta", `{"has space":1}`}},
		{"multiple body sources", []string{"--dir", dir, "--category", "runs", "--slug", "ok", "--title", "T", "--body", "a", "--stdin"}},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := runWithDeps(tc.args, strings.NewReader("stdin body"), &out, &errBuf, func() time.Time { return fixedTime })
			if code != 2 {
				t.Fatalf("case %q expected exit 2, got %d (stdout=%q stderr=%q)", tc.name, code, out.String(), errBuf.String())
			}
		})
	}
}

func TestDefaultDirBodyFileStdinAndHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected --help exit 0, got %d", code)
	}
	if !strings.Contains(out.String(), "log-archive") {
		t.Fatalf("unexpected help text: %s", out.String())
	}

	// Default dir resolves to <root>/../management/logs/<category>.
	space := t.TempDir()
	fakeRepo := filepath.Join(space, "repo")
	if err := os.MkdirAll(fakeRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	bodyFile := filepath.Join(space, "body.txt")
	if err := os.WriteFile(bodyFile, []byte("from body file\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t1 := time.Date(2026, 12, 25, 15, 0, 0, 0, time.UTC)
	out.Reset()
	errBuf.Reset()
	code := runWithDeps(
		[]string{
			"--root", fakeRepo,
			"--category", "tasks",
			"--slug", "from-file",
			"--status", "warn",
			"--title", "Body File Entry",
			"--body-file", bodyFile,
			"--meta", `{"duration_s":42,"cache_hit":false}`,
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return t1 },
	)
	if code != 0 {
		t.Fatalf("expected default dir write to succeed, got %d: %s", code, errBuf.String())
	}

	wantFile := filepath.Join(space, "management", "logs", "tasks", "20261225T150000Z-001-from-file.md")
	raw, err := os.ReadFile(wantFile)
	if err != nil {
		t.Fatalf("expected default path file %s: %v", wantFile, err)
	}
	text := string(raw)
	if !strings.Contains(text, "from body file") || !strings.Contains(text, "duration_s: 42") || !strings.Contains(text, "cache_hit: false") {
		t.Fatalf("unexpected archived content:\n%s", text)
	}

	// Stdin body test.
	t2 := t1.Add(time.Second)
	out.Reset()
	errBuf.Reset()
	code = runWithDeps(
		[]string{
			"--root", fakeRepo,
			"--category", "tasks",
			"--slug", "from-stdin",
			"--status", "fail",
			"--title", "Stdin Entry",
			"--stdin",
		},
		strings.NewReader("line from stdin\n"),
		&out,
		&errBuf,
		func() time.Time { return t2 },
	)
	if code != 0 {
		t.Fatalf("expected stdin write to succeed, got %d: %s", code, errBuf.String())
	}
	stdinFile := filepath.Join(space, "management", "logs", "tasks", "20261225T150001Z-001-from-stdin.md")
	raw2, err := os.ReadFile(stdinFile)
	if err != nil {
		t.Fatalf("expected stdin archived file %s: %v", stdinFile, err)
	}
	if !strings.Contains(string(raw2), "line from stdin") {
		t.Fatalf("missing stdin body:\n%s", string(raw2))
	}

	// Worktree default dir (<dev-space>/worktrees/<branch>) must ALSO resolve to <dev-space>/management/logs/<category>.
	wtRepo := filepath.Join(space, "worktrees", "feat-branch")
	if err := os.MkdirAll(wtRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	t3 := t2.Add(time.Second)
	out.Reset()
	errBuf.Reset()
	code = runWithDeps(
		[]string{
			"--root", wtRepo,
			"--category", "tasks",
			"--slug", "from-worktree",
			"--status", "pass",
			"--title", "Worktree Entry",
			"--body", "resolved to dev-space management/logs",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return t3 },
	)
	if code != 0 {
		t.Fatalf("expected worktree default dir write to succeed, got %d: %s", code, errBuf.String())
	}
	wtFile := filepath.Join(space, "management", "logs", "tasks", "20261225T150002Z-001-from-worktree.md")
	if _, err := os.Stat(wtFile); err != nil {
		t.Fatalf("expected worktree entry at dev-space management path %s: %v", wtFile, err)
	}
	badNested := filepath.Join(space, "worktrees", "management")
	if _, err := os.Stat(badNested); !os.IsNotExist(err) {
		t.Fatalf("worktree default dir must not create %s", badNested)
	}
}

func TestConcurrentSameSecondWritesAreSerializedAndLossless(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "logs", "runs")
	fixedTime := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)

	const workers = 20
	const maxEntries = 10
	start := make(chan struct{})
	errCh := make(chan string, workers)
	var wg sync.WaitGroup

	for i := 1; i <= workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			var out, errBuf bytes.Buffer
			code := runWithDeps(
				[]string{
					"--dir", targetDir,
					"--category", "runs",
					"--max-entries", fmt.Sprintf("%d", maxEntries),
					"--slug", fmt.Sprintf("worker-%02d", id),
					"--status", "pass",
					"--title", fmt.Sprintf("Concurrent worker %02d", id),
					"--body", fmt.Sprintf("payload-worker-%02d", id),
					"--meta", fmt.Sprintf(`{"worker":%d}`, id),
				},
				strings.NewReader(""),
				&out,
				&errBuf,
				func() time.Time { return fixedTime },
			)
			if code != 0 {
				errCh <- fmt.Sprintf("worker %02d exited %d: %s", id, code, errBuf.String())
			}
		}(i)
	}

	close(start)
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatalf("concurrent write error: %s", msg)
	}

	if _, err := os.Stat(filepath.Join(targetDir, archiveLockFileName)); !os.IsNotExist(err) {
		t.Fatalf("lock file %s must be removed after completion", archiveLockFileName)
	}

	retained, err := listLogEntriesAscending(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(retained) != maxEntries {
		t.Fatalf("expected exactly %d retained entries after %d concurrent writes, got %d: %v", maxEntries, workers, len(retained), retained)
	}

	// Sequences must be strictly 011..020 with intact, non-overwritten payloads matching filename slug.
	for idx, name := range retained {
		wantPrefix := fmt.Sprintf("20261225T160000Z-%03d-worker-", 11+idx)
		if !strings.HasPrefix(name, wantPrefix) {
			t.Fatalf("retained[%d]=%q expected prefix %q", idx, name, wantPrefix)
		}
		raw, rerr := os.ReadFile(filepath.Join(targetDir, name))
		if rerr != nil {
			t.Fatal(rerr)
		}
		slug := fallbackSlugFromName(name)
		if !strings.Contains(string(raw), "payload-"+slug) {
			t.Fatalf("file %s payload mismatch (possible overwrite):\n%s", name, string(raw))
		}
	}

	ledgerBytes, err := os.ReadFile(filepath.Join(targetDir, ledgerFileName))
	if err != nil {
		t.Fatal(err)
	}
	var ledger LedgerDocument
	if err := json.Unmarshal(ledgerBytes, &ledger); err != nil {
		t.Fatalf("ledger.json corrupted under concurrency: %v\n%s", err, string(ledgerBytes))
	}
	if ledger.Count != maxEntries || ledger.MaxEntries != maxEntries || len(ledger.Entries) != maxEntries {
		t.Fatalf("unexpected ledger counts: %+v", ledger)
	}
	for i, entry := range ledger.Entries {
		wantName := retained[len(retained)-1-i]
		if entry.Filename != wantName {
			t.Fatalf("ledger entry[%d]=%q != disk newest-first %q", i, entry.Filename, wantName)
		}
	}
}

func TestStaleLockIsRecoveredAutomatically(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "logs", "runs")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(targetDir, archiveLockFileName)
	if err := os.WriteFile(lockPath, []byte("stale\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	staleTime := time.Now().Add(-2 * staleLockAge)
	if err := os.Chtimes(lockPath, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	fixedTime := time.Date(2026, 12, 25, 17, 0, 0, 0, time.UTC)
	code := runWithDeps(
		[]string{
			"--dir", targetDir,
			"--category", "runs",
			"--slug", "recovered",
			"--title", "Recovered after stale lock",
			"--body", "ok",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return fixedTime },
	)
	if code != 0 {
		t.Fatalf("expected stale lock recovery to succeed, got code=%d stderr=%s", code, errBuf.String())
	}
}

func TestLocalOnlyManagementGitRepoLogsAllowedWhileRemoteOrNonLogsRejected(t *testing.T) {
	space := t.TempDir()
	srcRepo := filepath.Join(space, "demo-app")
	mgmtDir := filepath.Join(space, "management")
	if err := os.MkdirAll(filepath.Join(srcRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mgmtDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mgmtDir, ".git", "config"), []byte("[core]\n\trepositoryformatversion = 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	fixedTime := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

	// 1. Default resolution from sibling source repo into local-only management/.git/logs/tasks MUST succeed.
	code := runWithDeps(
		[]string{
			"--root", srcRepo,
			"--category", "tasks",
			"--slug", "local-mgmt-ok",
			"--title", "Local management repo logs allowed",
			"--body", "ok",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return fixedTime },
	)
	if code != 0 {
		t.Fatalf("expected local-only management/logs write to succeed, got code=%d stderr=%s", code, errBuf.String())
	}

	// 2. Writing outside management/logs/ (e.g. management/tasks/) MUST still be rejected.
	out.Reset()
	errBuf.Reset()
	code = runWithDeps(
		[]string{
			"--root", srcRepo,
			"--dir", filepath.Join(mgmtDir, "tasks"),
			"--category", "tasks",
			"--slug", "bad-dir",
			"--title", "Outside logs dir",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return fixedTime },
	)
	if code != 2 {
		t.Fatalf("expected exit 2 outside management/logs, got %d", code)
	}

	// 3. Adding a [remote "origin"] to management/.git/config MUST cause rejection.
	if err := os.WriteFile(
		filepath.Join(mgmtDir, ".git", "config"),
		[]byte("[core]\n\trepositoryformatversion = 0\n[remote \"origin\"]\n\turl = https://github.com/example/mgmt.git\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = runWithDeps(
		[]string{
			"--root", srcRepo,
			"--category", "tasks",
			"--slug", "remote-mgmt-blocked",
			"--title", "Remote management blocked",
		},
		strings.NewReader(""),
		&out,
		&errBuf,
		func() time.Time { return fixedTime },
	)
	if code != 2 {
		t.Fatalf("expected exit 2 when management/.git has a remote, got %d", code)
	}
}
