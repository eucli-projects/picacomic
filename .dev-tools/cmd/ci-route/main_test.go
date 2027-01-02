package main

import (
	"bytes"
	"strings"
	"testing"

	"picacomic-devtools/common/ciroute"
)

func TestCIRouteHelpAndInvalidMode(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected --help exit 0, got %d", code)
	}
	if !strings.Contains(out.String(), "ci-route") || !strings.Contains(out.String(), "-R <owner/repo>") {
		t.Fatalf("unexpected help output: %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--mode", "invalid"}, &out, &errBuf); code != ciroute.ExitBlocked {
		t.Fatalf("expected invalid --mode to exit %d, got %d", ciroute.ExitBlocked, code)
	}
	if !strings.Contains(errBuf.String(), "route|status|watch") {
		t.Fatalf("expected valid mode hint in stderr, got %q", errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"extra-pos"}, &out, &errBuf); code != ciroute.ExitBlocked {
		t.Fatalf("expected extra positional args to exit %d, got %d", ciroute.ExitBlocked, code)
	}
	if !strings.Contains(errBuf.String(), "extra-pos") {
		t.Fatalf("expected positional arg diagnostic in stderr, got %q", errBuf.String())
	}
}
