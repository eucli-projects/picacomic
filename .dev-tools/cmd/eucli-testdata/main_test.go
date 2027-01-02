package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIListGenerateAndClean(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"list", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("list failed: %d %s", code, errBuf.String())
	}
	for _, want := range []string{
		"minimal",
		"showcase",
		"corrupt-shared-prefs",
		"legacy-window-bounds",
		"override-launch-config",
		"multi-instance-state",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("expected %q in list JSON: %s", want, out.String())
		}
	}

	target := filepath.Join(t.TempDir(), "cli-out")
	repo := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"generate", "--out", target, "--repo-root", repo, "--preset", "override-launch-config", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("generate failed: %d %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"batchPrefix": "b001"`) {
		t.Fatalf("unexpected generate JSON: %s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"clean", "--out", target, "--repo-root", repo}, &out, &errBuf); code != 0 {
		t.Fatalf("clean failed: %d %s", code, errBuf.String())
	}
}
