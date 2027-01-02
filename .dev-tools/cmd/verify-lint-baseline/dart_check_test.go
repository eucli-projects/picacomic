package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDartAnalysisOptionsBaseline(t *testing.T) {
	valid := `include: package:flutter_lints/flutter.yaml
analyzer:
  exclude:
    - build/**
    - android/**
    - ios/**
    - windows/**
    - "**/*.g.dart"
  errors:
    deprecated_member_use: info
  language:
    strict-casts: true
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
    avoid_print: true
    cancel_subscriptions: true
    close_sinks: true
    empty_catches: true
    unawaited_futures: true
`
	t.Run("passes valid strict analysis_options.yaml", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(valid), 0o644); err != nil {
			t.Fatal(err)
		}
		checked, findings := auditRepoLintBaseline(root)
		if len(checked) != 1 || checked[0].Stack != "dart" || len(findings) != 0 {
			t.Fatalf("expected 1 dart checked & 0 findings, got checked=%+v findings=%+v", checked, findings)
		}
	})

	t.Run("passes valid sequence-style linter.rules and same-indent exclude", func(t *testing.T) {
		seqValid := `analyzer:
  exclude:
  - build/**
  language:
    strict-casts: true
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
  - avoid_print
  - cancel_subscriptions
  - close_sinks
  - empty_catches
  - unawaited_futures
`
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(seqValid), 0o644); err != nil {
			t.Fatal(err)
		}
		checked, findings := auditRepoLintBaseline(root)
		if len(checked) != 1 || len(findings) != 0 {
			t.Fatalf("expected sequence-style rules to pass, got checked=%+v findings=%+v", checked, findings)
		}
	})

	t.Run("rejects strict-casts placed outside analyzer.language", func(t *testing.T) {
		cases := []struct {
			name string
			yaml string
		}{
			{
				name: "top-level strict-casts",
				yaml: `strict-casts: true
analyzer:
  language:
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
    avoid_print: true
    cancel_subscriptions: true
    close_sinks: true
    empty_catches: true
    unawaited_futures: true
`,
			},
			{
				name: "direct under analyzer instead of analyzer.language",
				yaml: `analyzer:
  strict-casts: true
  language:
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
    avoid_print: true
    cancel_subscriptions: true
    close_sinks: true
    empty_catches: true
    unawaited_futures: true
`,
			},
			{
				name: "inside linter.rules instead of analyzer.language",
				yaml: `analyzer:
  language:
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
    strict-casts: true
    avoid_print: true
    cancel_subscriptions: true
    close_sinks: true
    empty_catches: true
    unawaited_futures: true
`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(tc.yaml), 0o644); err != nil {
					t.Fatal(err)
				}
				_, findings := auditRepoLintBaseline(root)
				if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
					t.Fatalf("expected LINT-12 finding for %s, got: %+v", tc.name, findings)
				}
			})
		}
	})

	t.Run("rejects missing or false strict language flags", func(t *testing.T) {
		for _, flag := range []string{"strict-casts", "strict-inference", "strict-raw-types"} {
			t.Run("false-"+flag, func(t *testing.T) {
				root := t.TempDir()
				bad := strings.ReplaceAll(valid, flag+": true", flag+": false")
				if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(bad), 0o644); err != nil {
					t.Fatal(err)
				}
				_, findings := auditRepoLintBaseline(root)
				if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
					t.Fatalf("expected LINT-12 finding for %s: false, got: %+v", flag, findings)
				}
			})
			t.Run("missing-"+flag, func(t *testing.T) {
				root := t.TempDir()
				bad := strings.ReplaceAll(valid, "    "+flag+": true\n", "")
				if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(bad), 0o644); err != nil {
					t.Fatal(err)
				}
				_, findings := auditRepoLintBaseline(root)
				if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
					t.Fatalf("expected LINT-12 finding for missing %s, got: %+v", flag, findings)
				}
			})
		}
	})

	t.Run("rejects blanket exclusions in analyzer.exclude", func(t *testing.T) {
		blankets := []string{
			"lib/**",
			"test/**",
			"**/*.dart",
			"**",
			"*.dart",
			"./lib/**",
			"lib/**/*.dart",
			"test/**/*.dart",
		}
		for _, pat := range blankets {
			t.Run(pat, func(t *testing.T) {
				root := t.TempDir()
				bad := strings.ReplaceAll(valid, "- build/**", "- build/**\n    - \""+pat+"\"")
				if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(bad), 0o644); err != nil {
					t.Fatal(err)
				}
				_, findings := auditRepoLintBaseline(root)
				if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
					t.Fatalf("expected LINT-12 finding for blanket exclude %q, got: %+v", pat, findings)
				}
			})
		}

		t.Run("inline list exclude", func(t *testing.T) {
			root := t.TempDir()
			inlineBad := `analyzer:
  exclude: [build/**, "**/*.dart"]
  language:
    strict-casts: true
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
    avoid_print: true
    cancel_subscriptions: true
    close_sinks: true
    empty_catches: true
    unawaited_futures: true
`
			if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(inlineBad), 0o644); err != nil {
				t.Fatal(err)
			}
			_, findings := auditRepoLintBaseline(root)
			if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
				t.Fatalf("expected LINT-12 finding for inline exclude, got: %+v", findings)
			}
		})
	})

	t.Run("rejects silencing required rules in analyzer.errors", func(t *testing.T) {
		for _, silenced := range []string{"empty_catches: ignore", "strict_raw_type: ignore", "invalid_assignment: ignore"} {
			t.Run(silenced, func(t *testing.T) {
				root := t.TempDir()
				bad := strings.ReplaceAll(valid, "deprecated_member_use: info", silenced)
				if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(bad), 0o644); err != nil {
					t.Fatal(err)
				}
				_, findings := auditRepoLintBaseline(root)
				if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
					t.Fatalf("expected LINT-12 finding for analyzer.errors %q, got: %+v", silenced, findings)
				}
			})
		}
	})

	t.Run("rejects required linter rule placed outside linter.rules", func(t *testing.T) {
		root := t.TempDir()
		bad := `analyzer:
  empty_catches: true
  language:
    strict-casts: true
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
    avoid_print: true
    cancel_subscriptions: true
    close_sinks: true
    unawaited_futures: true
`
		if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		_, findings := auditRepoLintBaseline(root)
		if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
			t.Fatalf("expected LINT-12 finding when empty_catches is outside linter.rules, got: %+v", findings)
		}
	})

	t.Run("supports inline YAML flow mappings for analyzer.language analyzer.errors and linter.rules", func(t *testing.T) {
		t.Run("rejects inline flow-map silencing in analyzer.errors", func(t *testing.T) {
			root := t.TempDir()
			bad := `analyzer:
  errors: { empty_catches: ignore }
  language:
    strict-casts: true
    strict-inference: true
    strict-raw-types: true
linter:
  rules:
    avoid_print: true
    cancel_subscriptions: true
    close_sinks: true
    empty_catches: true
    unawaited_futures: true
`
			if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(bad), 0o644); err != nil {
				t.Fatal(err)
			}
			_, findings := auditRepoLintBaseline(root)
			if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
				t.Fatalf("expected LINT-12 finding for inline analyzer.errors flow map, got: %+v", findings)
			}
		})

		t.Run("passes valid inline flow mappings under analyzer.language and linter.rules", func(t *testing.T) {
			root := t.TempDir()
			flowValid := `analyzer:
  exclude: [build/**, "**/*.g.dart"]
  errors: { deprecated_member_use: info }
  language: { strict-casts: true, strict-inference: true, strict-raw-types: true }
linter:
  rules: { avoid_print: true, cancel_subscriptions: true, close_sinks: true, empty_catches: true, unawaited_futures: true }
`
			if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(flowValid), 0o644); err != nil {
				t.Fatal(err)
			}
			checked, findings := auditRepoLintBaseline(root)
			if len(checked) != 1 || len(findings) != 0 {
				t.Fatalf("expected valid inline flow mappings to pass, got checked=%+v findings=%+v", checked, findings)
			}
		})

		t.Run("rejects nested inline analyzer flow map silencing errors", func(t *testing.T) {
			root := t.TempDir()
			nestedBad := `analyzer: { errors: { strict_raw_type: ignore }, language: { strict-casts: true, strict-inference: true, strict-raw-types: true } }
linter: { rules: { avoid_print: true, cancel_subscriptions: true, close_sinks: true, empty_catches: true, unawaited_futures: true } }
`
			if err := os.WriteFile(filepath.Join(root, "analysis_options.yaml"), []byte(nestedBad), 0o644); err != nil {
				t.Fatal(err)
			}
			_, findings := auditRepoLintBaseline(root)
			if len(findings) == 0 || findings[0].RuleID != "LINT-12" {
				t.Fatalf("expected LINT-12 for nested inline flow map, got: %+v", findings)
			}
		})
	})
}
