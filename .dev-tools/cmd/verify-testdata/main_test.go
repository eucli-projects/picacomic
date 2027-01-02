package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"picacomic-devtools/common/testdatagen"
)

func TestVerifyTestdataFlagsAndHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected --help exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	help := out.String()
	for _, want := range []string{"--static", "--json", "--root"} {
		if !strings.Contains(help, want) {
			t.Fatalf("expected %q in --help output, got:\n%s", want, help)
		}
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--static", "unexpected-arg"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on positional arg, got %d", code)
	}

	out.Reset()
	errBuf.Reset()
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if code := run([]string{"--root", missing, "--static"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on nonexistent --root, got %d (stderr=%q)", code, errBuf.String())
	}
}

func TestVerifyTestdataStaticFinalizedHumanAndJSON(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"--root", "../../..", "--static"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected --static exit 0, got %d; stdout=%q stderr=%q", code, out.String(), errBuf.String())
	}
	got := out.String()
	if !strings.Contains(got, "[verify-testdata] PASS") {
		t.Fatalf("expected PASS banner, got:\n%s", got)
	}
	if strings.Contains(got, "模板基线提示") {
		t.Fatalf("finalized verify-testdata must not print uncustomized template baseline notice:\n%s", got)
	}

	out.Reset()
	errBuf.Reset()
	code = run([]string{"--root", "../../..", "--static", "--json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected --static --json exit 0, got %d; stdout=%q stderr=%q", code, out.String(), errBuf.String())
	}

	var rep testdataReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON output: %v\nraw=%s", err, out.String())
	}
	if rep.Name != "verify-testdata" || !rep.Passed || rep.Status != "passed" || rep.Mode != "static" {
		t.Fatalf("unexpected static JSON report header: %+v", rep)
	}
	if rep.PresetCount < 4 || rep.TopicCount < 4 {
		t.Fatalf("expected Flutter FastWindow fixtures in catalog, got presets=%d topics=%d", rep.PresetCount, rep.TopicCount)
	}
}

func TestVerifyTestdataStaticCatalogValidation(t *testing.T) {
	if err := validateCatalog(testdatagen.Catalog{}); err == nil {
		t.Fatalf("expected empty catalog to fail validation")
	}
	onlyTopics := testdatagen.Catalog{
		Topics: []testdatagen.TopicInfo{{Name: "minimal", Description: "d"}},
	}
	if err := validateCatalog(onlyTopics); err == nil {
		t.Fatalf("expected catalog without presets to fail validation")
	}
	onlyPresets := testdatagen.Catalog{
		Presets: []testdatagen.Preset{{Name: "minimal", Topics: []string{"minimal"}}},
	}
	if err := validateCatalog(onlyPresets); err == nil {
		t.Fatalf("expected catalog without topics to fail validation")
	}
	missingFlutterFixtures := testdatagen.Catalog{
		Topics:  []testdatagen.TopicInfo{{Name: "minimal", Description: "d"}},
		Presets: []testdatagen.Preset{{Name: "minimal", Topics: []string{"minimal"}}},
	}
	if err := validateCatalog(missingFlutterFixtures); err == nil {
		t.Fatalf("expected catalog missing Flutter FastWindow fixture topics to fail validation")
	}
}

func TestVerifyTestdataEndToEnd(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--root", "../../.."}, &out, &errBuf); code != 0 {
		t.Fatalf("verify-testdata failed (code=%d):\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
	}
	got := out.String()
	if !strings.Contains(got, "[verify-testdata] PASS") || !strings.Contains(got, "determinism") {
		t.Fatalf("expected PASS summary with determinism, got:\n%s", got)
	}
	if strings.Contains(got, "模板基线提示") {
		t.Fatalf("finalized verify-testdata must not print template baseline notice:\n%s", got)
	}
}

func TestVerifyTestdataEndToEndJSON(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--root", "../../..", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("verify-testdata --json failed (code=%d):\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
	}
	var rep testdataReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid end-to-end JSON output: %v\nraw=%s", err, out.String())
	}
	if !rep.Passed || rep.Status != "passed" || rep.Mode != "full" {
		t.Fatalf("unexpected end-to-end JSON report: %+v", rep)
	}
	if rep.PresetCount < 4 || rep.TopicCount < 4 {
		t.Fatalf("incomplete end-to-end JSON report: %+v", rep)
	}
}
