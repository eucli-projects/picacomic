package ciroute

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type fakeCall struct {
	name string
	args []string
}

type fakeRunner struct {
	lookPathErr error
	onCapture   func(name string, args []string) (CommandResult, error)
	onStream    func(name string, args []string, stdout, stderr io.Writer) (int, error)
	calls       []fakeCall
}

func (f *fakeRunner) Capture(_ context.Context, _ string, name string, args ...string) (CommandResult, error) {
	f.calls = append(f.calls, fakeCall{name: name, args: append([]string(nil), args...)})
	if f.onCapture != nil {
		return f.onCapture(name, args)
	}
	return CommandResult{}, nil
}

func (f *fakeRunner) Stream(_ context.Context, _ string, stdout, stderr io.Writer, name string, args ...string) (int, error) {
	f.calls = append(f.calls, fakeCall{name: name, args: append([]string(nil), args...)})
	if f.onStream != nil {
		return f.onStream(name, args, stdout, stderr)
	}
	return 0, nil
}

func (f *fakeRunner) LookPath(_ string) (string, error) {
	if f.lookPathErr != nil {
		return "", f.lookPathErr
	}
	return "/usr/bin/gh", nil
}

func assertEveryGHCallHasRepo(t *testing.T, calls []fakeCall, wantSlug string) {
	t.Helper()
	ghCount := 0
	for _, c := range calls {
		if c.name != "gh" {
			continue
		}
		ghCount++
		found := false
		for i := 0; i+1 < len(c.args); i++ {
			if c.args[i] == "-R" && c.args[i+1] == wantSlug {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("gh call missing -R %s: gh %s", wantSlug, strings.Join(c.args, " "))
		}
	}
	if ghCount == 0 {
		t.Fatalf("expected at least one gh call, got 0")
	}
}

func TestParseGitHubRepoSlug(t *testing.T) {
	validCases := []struct {
		raw  string
		want string
	}{
		{"https://github.com/alice/v5-reference-app-flutter", "alice/v5-reference-app-flutter"},
		{"https://github.com/alice/v5-reference-app-flutter.git", "alice/v5-reference-app-flutter"},
		{"https://github.com/alice/v5-reference-app-flutter/", "alice/v5-reference-app-flutter"},
		{"https://x-access-token:tok@github.com/alice/my.repo_1.git", "alice/my.repo_1"},
		{"http://github.com/alice/demo.git", "alice/demo"},
		{"git@github.com:alice/v5-reference-app-flutter", "alice/v5-reference-app-flutter"},
		{"git@github.com:alice/v5-reference-app-flutter.git", "alice/v5-reference-app-flutter"},
		{"ssh://git@github.com/alice/v5-reference-app-flutter", "alice/v5-reference-app-flutter"},
		{"ssh://git@github.com/alice/v5-reference-app-flutter.git", "alice/v5-reference-app-flutter"},
		{"ssh://git@github.com:22/alice/v5-reference-app-flutter.git", "alice/v5-reference-app-flutter"},
		{"  https://GITHUB.COM/Alice-Org/My-Repo.git \n", "Alice-Org/My-Repo"},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.raw, func(t *testing.T) {
			got, err := ParseGitHubRepoSlug(tc.raw)
			if err != nil {
				t.Fatalf("ParseGitHubRepoSlug(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("ParseGitHubRepoSlug(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	invalidCases := []string{
		"",
		"   ",
		"not-a-url",
		"/local/path/repo",
		"file:///tmp/repo.git",
		"https://gitlab.com/alice/repo.git",
		"git@gitlab.com:alice/repo.git",
		"ssh://git@gitlab.com/alice/repo.git",
		"https://github.com/only-owner",
		"https://github.com/alice/repo/extra",
		"https://github.com/alice/..",
		"https://github.com/./repo",
		"git@github.com:only-owner",
		"git@github.com:alice/repo/extra.git",
		"ftp://github.com/alice/repo.git",
		"github.com:alice/repo.git",
	}
	for _, raw := range invalidCases {
		t.Run("invalid/"+raw, func(t *testing.T) {
			got, err := ParseGitHubRepoSlug(raw)
			if err == nil {
				t.Fatalf("ParseGitHubRepoSlug(%q) expected error, got slug %q", raw, got)
			}
		})
	}
}

func TestRecursionGuardBlocksInsideCI(t *testing.T) {
	var out, errBuf bytes.Buffer
	r := &Router{
		Root:   ".",
		Stdout: &out,
		Stderr: &errBuf,
		Runner: &fakeRunner{},
		Getenv: func(k string) string {
			if k == "GITHUB_ACTIONS" {
				return "true"
			}
			return ""
		},
		Wait: func(context.Context, time.Duration) error { return nil },
		Now:  time.Now,
	}
	code := r.Run(context.Background(), Options{Action: "verify-all", LocalAction: "verify-all-local"})
	if code != ExitBlocked {
		t.Fatalf("expected exit %d inside GITHUB_ACTIONS, got %d", ExitBlocked, code)
	}
	if !strings.Contains(errBuf.String(), "verify-all-local") {
		t.Fatalf("expected local fallback hint in stderr, got %q", errBuf.String())
	}
}

func TestPreflightBlocksDirtyTreeUnpushedBranchAndInvalidOrigin(t *testing.T) {
	fr := &fakeRunner{
		onCapture: func(name string, args []string) (CommandResult, error) {
			if name == "git" && len(args) > 1 && args[1] == "status" {
				return CommandResult{Stdout: " M README.md\n"}, nil
			}
			return CommandResult{}, nil
		},
	}
	var out, errBuf bytes.Buffer
	r := &Router{Root: ".", Stdout: &out, Stderr: &errBuf, Runner: fr, Getenv: func(string) string { return "" }, Wait: func(context.Context, time.Duration) error { return nil }, Now: time.Now}
	if code := r.Run(context.Background(), Options{Action: "verify-all", LocalAction: "verify-all-local"}); code != ExitBlocked {
		t.Fatalf("expected dirty tree to return ExitBlocked (%d), got %d", ExitBlocked, code)
	}

	// Clean tree but unpushed branch -> ExitBlocked with git push -u hint.
	fr2 := &fakeRunner{
		onCapture: func(name string, args []string) (CommandResult, error) {
			joined := strings.Join(args, " ")
			switch {
			case strings.Contains(joined, "status"):
				return CommandResult{Stdout: ""}, nil
			case strings.Contains(joined, "symbolic-ref"):
				return CommandResult{Stdout: "feat/demo\n"}, nil
			case strings.Contains(joined, "rev-parse HEAD"):
				return CommandResult{Stdout: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"}, nil
			case strings.Contains(joined, "remote get-url origin"):
				return CommandResult{Stdout: "git@github.com:forkuser/v5-reference-app-flutter.git\n"}, nil
			case strings.Contains(joined, "ls-remote"):
				return CommandResult{Stdout: ""}, nil
			}
			return CommandResult{}, nil
		},
	}
	errBuf.Reset()
	r.Runner = fr2
	if code := r.Run(context.Background(), Options{Action: "verify-all", LocalAction: "verify-all-local"}); code != ExitBlocked {
		t.Fatalf("expected unpushed branch to return ExitBlocked, got %d", code)
	}
	if !strings.Contains(errBuf.String(), "git push -u origin feat/demo") {
		t.Fatalf("expected push hint, got %q", errBuf.String())
	}

	// Non-GitHub origin URL -> ExitBlocked before any gh call.
	fr3 := &fakeRunner{
		onCapture: func(name string, args []string) (CommandResult, error) {
			joined := strings.Join(args, " ")
			switch {
			case strings.Contains(joined, "status"):
				return CommandResult{Stdout: ""}, nil
			case strings.Contains(joined, "symbolic-ref"):
				return CommandResult{Stdout: "feat/demo\n"}, nil
			case strings.Contains(joined, "rev-parse HEAD"):
				return CommandResult{Stdout: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"}, nil
			case strings.Contains(joined, "remote get-url origin"):
				return CommandResult{Stdout: "https://gitlab.com/forkuser/repo.git\n"}, nil
			case strings.Contains(joined, "ls-remote"):
				return CommandResult{Stdout: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\trefs/heads/feat/demo\n"}, nil
			}
			return CommandResult{}, nil
		},
	}
	errBuf.Reset()
	r.Runner = fr3
	if code := r.Run(context.Background(), Options{Action: "verify-all", LocalAction: "verify-all-local"}); code != ExitBlocked {
		t.Fatalf("expected invalid origin URL to return ExitBlocked, got %d", code)
	}
	for _, c := range fr3.calls {
		if c.name == "gh" {
			t.Fatalf("gh must not be called when origin URL is invalid: %+v", c)
		}
	}
}

func TestRerunExcludesAllPreviousRunIDsAndPassesRepoSlugToEveryGHCall(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	const forkSlug = "forkuser/v5-reference-app-flutter"
	listCalls := 0
	var watchedArgs []string
	fr := &fakeRunner{
		onCapture: func(name string, args []string) (CommandResult, error) {
			joined := strings.Join(args, " ")
			if name == "git" {
				switch {
				case strings.Contains(joined, "status"):
					return CommandResult{}, nil
				case strings.Contains(joined, "symbolic-ref"):
					return CommandResult{Stdout: "feat/test\n"}, nil
				case strings.Contains(joined, "rev-parse HEAD"):
					return CommandResult{Stdout: sha + "\n"}, nil
				case strings.Contains(joined, "remote get-url origin"):
					return CommandResult{Stdout: "git@github.com:" + forkSlug + ".git\n"}, nil
				case strings.Contains(joined, "ls-remote"):
					return CommandResult{Stdout: sha + "\trefs/heads/feat/test\n"}, nil
				}
			}
			if name == "gh" && strings.HasPrefix(joined, "run list") {
				listCalls++
				runs := []WorkflowRun{
					{DatabaseID: 101, HeadSHA: sha, Status: "completed", Conclusion: "failure"},
					{DatabaseID: 102, HeadSHA: sha, Status: "completed", Conclusion: "success"},
				}
				if listCalls >= 2 {
					runs = append([]WorkflowRun{{DatabaseID: 103, HeadSHA: sha, Status: "in_progress"}}, runs...)
				}
				raw, _ := json.Marshal(runs)
				return CommandResult{Stdout: string(raw)}, nil
			}
			if name == "gh" && strings.HasPrefix(joined, "workflow run") {
				return CommandResult{}, nil
			}
			return CommandResult{}, errors.New("unexpected command: " + name + " " + joined)
		},
		onStream: func(name string, args []string, _ io.Writer, _ io.Writer) (int, error) {
			if name == "gh" && len(args) > 1 && args[0] == "run" && args[1] == "watch" {
				watchedArgs = args
				return 0, nil
			}
			return 0, nil
		},
	}

	var out, errBuf bytes.Buffer
	nowVal := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	r := &Router{
		Root:   ".",
		Stdout: &out,
		Stderr: &errBuf,
		Runner: fr,
		Getenv: func(string) string { return "" },
		Wait: func(_ context.Context, d time.Duration) error {
			nowVal = nowVal.Add(d)
			return nil
		},
		Now: func() time.Time { return nowVal },
	}
	code := r.Run(context.Background(), Options{
		Action:      "verify-all",
		LocalAction: "verify-all-local",
		Workflow:    "ci.yml",
		IntervalSec: 3, // must clamp to 10
		ForceRerun:  true,
	})
	if code != ExitOK {
		t.Fatalf("expected ExitOK, got %d; stderr=%q", code, errBuf.String())
	}
	joinedWatch := strings.Join(watchedArgs, " ")
	if !strings.Contains(joinedWatch, "103") || !strings.Contains(joinedWatch, "--interval 10") {
		t.Fatalf("expected watch of run 103 with clamped interval 10, got %q", joinedWatch)
	}
	assertEveryGHCallHasRepo(t, fr.calls, forkSlug)
}

func TestExistingFailedRunViewAndLogsPassRepoSlug(t *testing.T) {
	const sha = "2222222222222222222222222222222222222222"
	const forkSlug = "bob/v5-reference-app-flutter"
	fr := &fakeRunner{
		onCapture: func(name string, args []string) (CommandResult, error) {
			joined := strings.Join(args, " ")
			if name == "git" {
				switch {
				case strings.Contains(joined, "status"):
					return CommandResult{}, nil
				case strings.Contains(joined, "symbolic-ref"):
					return CommandResult{Stdout: "feat/fail\n"}, nil
				case strings.Contains(joined, "rev-parse HEAD"):
					return CommandResult{Stdout: sha + "\n"}, nil
				case strings.Contains(joined, "remote get-url origin"):
					return CommandResult{Stdout: "ssh://git@github.com/" + forkSlug + ".git\n"}, nil
				case strings.Contains(joined, "ls-remote"):
					return CommandResult{Stdout: sha + "\trefs/heads/feat/fail\n"}, nil
				}
			}
			if name == "gh" && strings.HasPrefix(joined, "run list") {
				raw, _ := json.Marshal([]WorkflowRun{
					{DatabaseID: 205, HeadSHA: sha, Status: "completed", Conclusion: "failure"},
				})
				return CommandResult{Stdout: string(raw)}, nil
			}
			if name == "gh" && strings.HasPrefix(joined, "run view") && strings.Contains(joined, "--log-failed") {
				return CommandResult{Stdout: "error: boom\n"}, nil
			}
			return CommandResult{}, errors.New("unexpected command: " + name + " " + joined)
		},
	}

	var out, errBuf bytes.Buffer
	r := &Router{
		Root:   ".",
		Stdout: &out,
		Stderr: &errBuf,
		Runner: fr,
		Getenv: func(string) string { return "" },
		Wait:   func(context.Context, time.Duration) error { return nil },
		Now:    time.Now,
	}
	if code := r.Run(context.Background(), Options{Action: "verify-all"}); code != ExitFailed {
		t.Fatalf("expected ExitFailed, got %d", code)
	}
	if !strings.Contains(errBuf.String(), "error: boom") {
		t.Fatalf("expected failed log tail in stderr, got %q", errBuf.String())
	}
	assertEveryGHCallHasRepo(t, fr.calls, forkSlug)
}

func TestRunStatusAndRunWatchPassRepoSlug(t *testing.T) {
	const forkSlug = "carol/v5-reference-app-flutter"
	fr := &fakeRunner{
		onCapture: func(name string, args []string) (CommandResult, error) {
			if name == "git" && strings.Join(args, " ") == "remote get-url origin" {
				return CommandResult{Stdout: "https://github.com/" + forkSlug + ".git\n"}, nil
			}
			return CommandResult{}, errors.New("unexpected capture: " + name + " " + strings.Join(args, " "))
		},
	}

	var out, errBuf bytes.Buffer
	r := &Router{
		Root:   ".",
		Stdout: &out,
		Stderr: &errBuf,
		Runner: fr,
		Getenv: func(string) string { return "" },
		Wait:   func(context.Context, time.Duration) error { return nil },
		Now:    time.Now,
	}
	if code := r.RunStatus(context.Background(), 5); code != ExitOK {
		t.Fatalf("RunStatus expected ExitOK, got %d; stderr=%q", code, errBuf.String())
	}
	if code := r.RunWatch(context.Background(), 20); code != ExitOK {
		t.Fatalf("RunWatch expected ExitOK, got %d; stderr=%q", code, errBuf.String())
	}
	assertEveryGHCallHasRepo(t, fr.calls, forkSlug)
}
