package testdatagen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"picacomic-devtools/common/toolutil"
)

func newReferenceRegistry() *Registry {
	return NewReferenceRegistry()
}

func TestGenerateDeterminismAndAppendAndClean(t *testing.T) {
	reg := newReferenceRegistry()
	repo := t.TempDir()
	left := filepath.Join(t.TempDir(), "left-out")
	right := filepath.Join(t.TempDir(), "right-out")

	opts := GenerateOptions{
		OutDir:   left,
		RepoRoot: repo,
		Preset:   "showcase",
		Seed:     20261225,
		Scale:    3,
	}
	res1, err := reg.Generate(opts)
	if err != nil {
		t.Fatalf("left generate failed: %v", err)
	}
	opts.OutDir = right
	res2, err := reg.Generate(opts)
	if err != nil {
		t.Fatalf("right generate failed: %v", err)
	}
	if res1.BatchPrefix != "b001" || res2.BatchPrefix != "b001" {
		t.Fatalf("unexpected batch prefixes: %q vs %q", res1.BatchPrefix, res2.BatchPrefix)
	}

	fpLeft, err := toolutil.DirFingerprint(left)
	if err != nil {
		t.Fatal(err)
	}
	fpRight, err := toolutil.DirFingerprint(right)
	if err != nil {
		t.Fatal(err)
	}
	if diffs := toolutil.DiffFingerprints(fpLeft, fpRight); len(diffs) > 0 {
		t.Fatalf("expected deterministic byte equality, diffs: %v", diffs)
	}

	if !toolutil.PathFileExists(filepath.Join(left, "window-bounds.json")) {
		t.Fatalf("expected base window-bounds.json at instance root")
	}
	if toolutil.PathFileExists(filepath.Join(left, "user-data", "window-bounds.json")) {
		t.Fatalf("window-bounds.json must live at <root>/window-bounds.json, NOT inside user-data/")
	}

	appendRes, err := reg.Generate(GenerateOptions{
		OutDir:   left,
		RepoRoot: repo,
		Topics:   []string{"stress"},
		Seed:     20261225,
		Scale:    2,
		Append:   true,
	})
	if err != nil {
		t.Fatalf("append generate failed: %v", err)
	}
	if appendRes.BatchPrefix != "b002" {
		t.Fatalf("expected second batch prefix b002, got %q", appendRes.BatchPrefix)
	}
	fpAfter, err := toolutil.DirFingerprint(left)
	if err != nil {
		t.Fatal(err)
	}
	for rel, oldHash := range fpLeft {
		if rel == ManifestFileName {
			continue
		}
		if fpAfter[rel] != oldHash {
			t.Fatalf("append mutated existing file %q", rel)
		}
	}

	if err := Clean(CleanOptions{OutDir: left, RepoRoot: repo}); err != nil {
		t.Fatalf("Clean failed: %v", err)
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatalf("expected cleaned directory to be removed, stat err=%v", err)
	}
}

func TestFlutterFastWindowStateFixtures(t *testing.T) {
	reg := newReferenceRegistry()
	repo := t.TempDir()

	t.Run("corrupt-shared-prefs writes truncated invalid user-data/shared_preferences.json", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "corrupt-prefs")
		if _, err := reg.Generate(GenerateOptions{
			OutDir:   out,
			RepoRoot: repo,
			Preset:   "corrupt-shared-prefs",
		}); err != nil {
			t.Fatalf("corrupt-shared-prefs generate failed: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(out, "user-data", "shared_preferences.json"))
		if err != nil {
			t.Fatalf("expected user-data/shared_preferences.json: %v", err)
		}
		if len(raw) == 0 {
			t.Fatal("corrupt-shared-prefs file must not be empty")
		}
		var parsed any
		if json.Unmarshal(raw, &parsed) == nil {
			t.Fatalf("expected invalid/truncated JSON in corrupt-shared-prefs, got valid JSON: %s", string(raw))
		}
	})

	t.Run("legacy-window-bounds writes exact PersistedWindowBounds schema at <root>/window-bounds.json", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "legacy-bounds")
		if _, err := reg.Generate(GenerateOptions{
			OutDir:   out,
			RepoRoot: repo,
			Preset:   "legacy-window-bounds",
		}); err != nil {
			t.Fatalf("legacy-window-bounds generate failed: %v", err)
		}
		if toolutil.PathFileExists(filepath.Join(out, "user-data", "window-bounds.json")) {
			t.Fatal("legacy-window-bounds must NOT write user-data/window-bounds.json; real path is <root>/window-bounds.json")
		}
		raw, err := os.ReadFile(filepath.Join(out, "window-bounds.json"))
		if err != nil {
			t.Fatalf("expected <root>/window-bounds.json: %v", err)
		}
		var rawMap map[string]any
		if err := json.Unmarshal(raw, &rawMap); err != nil {
			t.Fatalf("invalid window-bounds.json: %v", err)
		}
		if _, hasFabricated := rawMap["minimized"]; hasFabricated {
			t.Fatalf("window-bounds.json must match exact PersistedWindowBounds schema without fabricated minimized field: %+v", rawMap)
		}
		if len(rawMap) != 5 {
			t.Fatalf("expected exact 5 fields {x,y,width,height,maximized}, got: %+v", rawMap)
		}
		var bounds struct {
			X         int  `json:"x"`
			Y         int  `json:"y"`
			Width     int  `json:"width"`
			Height    int  `json:"height"`
			Maximized bool `json:"maximized"`
		}
		if err := json.Unmarshal(raw, &bounds); err != nil {
			t.Fatalf("decode window-bounds.json: %v", err)
		}
		if bounds.X > -9000 || bounds.Y > -9000 || bounds.Width >= 320 || bounds.Height >= 220 || bounds.Maximized {
			t.Fatalf("expected off-screen/undersized PersistedWindowBounds, got: %+v", bounds)
		}
	})

	t.Run("override-launch-config writes strict <root>/launch.local.json with only instance and dataDir", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "override-launch")
		if _, err := reg.Generate(GenerateOptions{
			OutDir:   out,
			RepoRoot: repo,
			Preset:   "override-launch-config",
		}); err != nil {
			t.Fatalf("override-launch-config generate failed: %v", err)
		}
		if toolutil.PathFileExists(filepath.Join(out, "launch", "launch.json")) {
			t.Fatal("override-launch-config must NOT write launch/launch.json; real path is <root>/launch.local.json")
		}
		raw, err := os.ReadFile(filepath.Join(out, "launch.local.json"))
		if err != nil {
			t.Fatalf("expected <root>/launch.local.json: %v", err)
		}
		var rawMap map[string]any
		if err := json.Unmarshal(raw, &rawMap); err != nil {
			t.Fatalf("invalid launch.local.json: %v", err)
		}
		for k := range rawMap {
			if k != "instance" && k != "dataDir" {
				t.Fatalf("launch.local.json contains key %q rejected by LaunchConfig._allowedFileKeys", k)
			}
		}
		inst, _ := rawMap["instance"].(string)
		dataDir, _ := rawMap["dataDir"].(string)
		if inst == "" || !strings.HasPrefix(dataDir, "C:/") {
			t.Fatalf("expected non-empty instance and Windows absolute dataDir, got: %+v", rawMap)
		}

		outBad := filepath.Join(t.TempDir(), "override-launch-bad")
		if _, err := reg.Generate(GenerateOptions{
			OutDir:   outBad,
			RepoRoot: repo,
			Preset:   "override-launch-config",
			Custom:   map[string]any{"start_mode": "hidden"},
		}); err == nil {
			t.Fatal("expected unknown custom key start_mode to be rejected")
		}
	})

	t.Run("multi-instance-state writes <root>/single-instance.json with picacomic identity", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "multi-inst")
		if _, err := reg.Generate(GenerateOptions{
			OutDir:   out,
			RepoRoot: repo,
			Preset:   "multi-instance-state",
		}); err != nil {
			t.Fatalf("multi-instance-state generate failed: %v", err)
		}
		if toolutil.PathFileExists(filepath.Join(out, "user-data", "single-instance.json")) {
			t.Fatal("single-instance.json must live at <root>/single-instance.json, NOT user-data/single-instance.json")
		}
		if toolutil.PathFileExists(filepath.Join(out, "user-data", "instance.lock")) {
			t.Fatal("fabricated user-data/instance.lock must NOT exist")
		}
		siRaw, err := os.ReadFile(filepath.Join(out, "single-instance.json"))
		if err != nil {
			t.Fatalf("expected <root>/single-instance.json: %v", err)
		}
		var si struct {
			AppID             string `json:"appId"`
			DesktopIdentifier string `json:"desktopIdentifier"`
			ServerID          string `json:"serverId"`
			Addr              string `json:"addr"`
			Token             string `json:"token"`
			PID               int    `json:"pid"`
			UpdatedAt         int64  `json:"updatedAt"`
		}
		if err := json.Unmarshal(siRaw, &si); err != nil {
			t.Fatalf("invalid single-instance.json: %v", err)
		}
		if si.AppID != picaAppID || !strings.HasPrefix(si.DesktopIdentifier, picaBaseDesktopID+".") ||
			si.ServerID != "single-instance" || !strings.HasPrefix(si.Addr, "127.0.0.1:") ||
			si.Token == "" || si.PID <= 0 || si.UpdatedAt <= 0 {
			t.Fatalf("incomplete picacomic single-instance.json metadata: %+v", si)
		}
	})
}

func TestPathSafetyGuardsAndNegativeProofs(t *testing.T) {
	reg := newReferenceRegistry()
	repo := t.TempDir()
	foreign := t.TempDir()
	sentinelFile := filepath.Join(foreign, "precious.txt")
	if err := os.WriteFile(sentinelFile, []byte("do-not-touch"), 0o644); err != nil {
		t.Fatal(err)
	}
	regularFile := filepath.Join(t.TempDir(), "not-a-dir.txt")
	if err := os.WriteFile(regularFile, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	volRoot := filepath.VolumeName(repo) + string(filepath.Separator)

	protectedCases := []struct {
		name string
		dir  string
	}{
		{"empty", ""},
		{"volume-root", volRoot},
		{"cwd", cwd},
		{"inside-repo", filepath.Join(repo, "sub-data")},
		{"repo-root", repo},
		{"ancestor-of-repo", filepath.Dir(repo)},
		{"regular-file", regularFile},
	}
	if home != "" {
		protectedCases = append(protectedCases, struct {
			name string
			dir  string
		}{"user-home", home})
	}
	if runtime.GOOS == "windows" {
		if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
			protectedCases = append(protectedCases, struct {
				name string
				dir  string
			}{"win-system-root", sysRoot})
		}
	} else {
		protectedCases = append(protectedCases, struct {
			name string
			dir  string
		}{"unix-etc", "/etc"})
	}

	for _, tc := range protectedCases {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			if _, gerr := reg.Generate(GenerateOptions{OutDir: tc.dir, RepoRoot: repo, Preset: "minimal"}); gerr == nil {
				t.Fatalf("expected protected dir %q (%s) to be rejected", tc.dir, tc.name)
			}
		})
	}

	for _, tc := range []struct {
		name string
		opts GenerateOptions
	}{
		{"fresh-non-empty", GenerateOptions{OutDir: foreign, RepoRoot: repo, Preset: "minimal"}},
		{"reset-unmarked", GenerateOptions{OutDir: foreign, RepoRoot: repo, Preset: "minimal", Reset: true}},
		{"append-unmarked", GenerateOptions{OutDir: foreign, RepoRoot: repo, Preset: "minimal", Append: true}},
		{"append-and-reset", GenerateOptions{OutDir: foreign, RepoRoot: repo, Preset: "minimal", Append: true, Reset: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, gerr := reg.Generate(tc.opts); gerr == nil {
				t.Fatalf("expected %s to fail", tc.name)
			}
		})
	}
	if err := Clean(CleanOptions{OutDir: foreign, RepoRoot: repo}); err == nil {
		t.Fatal("expected Clean to reject unmarked foreign directory")
	}
	raw, err := os.ReadFile(sentinelFile)
	if err != nil || string(raw) != "do-not-touch" {
		t.Fatalf("foreign file was damaged: err=%v content=%q", err, string(raw))
	}

	validUnicode := filepath.Join(t.TempDir(), "测试 数据 目录 (v1)")
	if _, err := reg.Generate(GenerateOptions{OutDir: validUnicode, RepoRoot: repo, Preset: "minimal"}); err != nil {
		t.Fatalf("expected valid unicode path with spaces to succeed, got %v", err)
	}

	linkPath := filepath.Join(t.TempDir(), "dangling-escape")
	if err := os.Symlink(filepath.Join(repo, "not-yet-created-escape"), linkPath); err == nil {
		if _, gerr := reg.Generate(GenerateOptions{OutDir: linkPath, RepoRoot: repo, Preset: "minimal"}); gerr == nil {
			t.Fatalf("SECURITY BYPASS: dangling symlink pointing into repo was not rejected!")
		}
	}
}

func TestStandaloneCorruptSharedPrefsCannotMixOrAppend(t *testing.T) {
	reg := newReferenceRegistry()
	repo := t.TempDir()
	out := filepath.Join(t.TempDir(), "corrupt-out")

	if _, err := reg.Generate(GenerateOptions{
		OutDir:   out,
		RepoRoot: repo,
		Topics:   []string{"minimal", "corrupt-shared-prefs"},
	}); err == nil {
		t.Fatal("expected mixing regular topic with standalone corrupt-shared-prefs to fail")
	}

	if _, err := reg.Generate(GenerateOptions{
		OutDir:   out,
		RepoRoot: repo,
		Topics:   []string{"corrupt-shared-prefs"},
	}); err != nil {
		t.Fatalf("standalone corrupt-shared-prefs should generate cleanly: %v", err)
	}

	if _, err := reg.Generate(GenerateOptions{
		OutDir:   out,
		RepoRoot: repo,
		Topics:   []string{"corrupt-shared-prefs"},
		Append:   true,
	}); err == nil || !strings.Contains(err.Error(), "append") {
		t.Fatalf("expected append of standalone corrupt-shared-prefs to be rejected, got %v", err)
	}
}
