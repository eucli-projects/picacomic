package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCI01ConcurrencyGroupEventDistinction(t *testing.T) {
	write := func(t *testing.T, root, rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("rejects shared push+PR concurrency group without event_name in ci.yml", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		write(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    paths-ignore:
      - '**/*.md'
  pull_request:
    paths-ignore:
      - '**/*.md'
concurrency:
  group: ${{ github.workflow }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  t:
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
`)
		assertHitsRule(t, root, "CI-01")
	})

	t.Run("rejects shared push+PR concurrency group without event_name in doc-check.yml", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		write(t, root, ".github/workflows/doc-check.yml", `name: Doc Check
on:
  push:
    branches: [main]
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`)
		assertHitsRule(t, root, "CI-01")
	})

	t.Run("passes when group distinguishes github.event_name", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		write(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches:
      - main
    paths-ignore:
      - '**/*.md'
  pull_request:
    branches:
      - main
    paths-ignore:
      - '**/*.md'
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  t:
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
`)
		write(t, root, ".github/workflows/doc-check.yml", `name: Doc Check
on:
  push:
    branches: [main]
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`)
		if findings := auditRepo(root); len(findings) > 0 {
			t.Fatalf("expected 0 findings with github.event_name in concurrency.group, got: %+v", findings)
		}
	})

	t.Run("passes when cancel-in-progress is false", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		write(t, root, ".github/workflows/doc-check.yml", `name: Doc Check
on:
  push:
    branches: [main]
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }}
  cancel-in-progress: false
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`)
		if findings := auditRepo(root); len(findings) > 0 {
			t.Fatalf("expected 0 findings when cancel-in-progress is false, got: %+v", findings)
		}
	})

	t.Run("catches CI-01 across all valid YAML on trigger forms and inline comment tricks", func(t *testing.T) {
		badWorkflows := map[string]string{
			"flow-array-on": `name: Doc
on: [push, pull_request]
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
			"block-sequence-on": `name: Doc
on:
  - push
  - pull_request
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
			"zero-indent-block-sequence-on": `name: Doc
on:
- push
- pull_request
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
			"inline-map-events": `name: Doc
on:
  push: {}
  pull_request: { branches: [main] }
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
			"quoted-on-key": `name: Doc
'on':
  push:
  pull_request:
concurrency:
  group: "${{ github.workflow }}-${{ github.ref_name }}"
  cancel-in-progress: "true"
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
			"inline-comment-event-name-trick": `name: Doc
on:
  push:
  pull_request:
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }} # github.event_name
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		}
		for name, wf := range badWorkflows {
			t.Run(name, func(t *testing.T) {
				root := seedValidMiniRepo(t)
				write(t, root, ".github/workflows/doc-check.yml", wf)
				assertHitsRule(t, root, "CI-01")
			})
		}
	})

	t.Run("passes with missing concurrency single-event trigger or quoted group with event_name", func(t *testing.T) {
		goodWorkflows := map[string]string{
			"missing-concurrency": `name: Doc
on:
  push:
    branches: [main]
  pull_request:
    branches: [main]
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
			"single-event-push-only": `name: Doc
on:
  push:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
			"quoted-group-with-event-name": `name: Doc
"on":
  push:
    branches:
      - main
  pull_request:
    branches:
      - main
concurrency:
  group: "${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}"
  cancel-in-progress: "true"
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		}
		for name, wf := range goodWorkflows {
			t.Run(name, func(t *testing.T) {
				root := seedValidMiniRepo(t)
				write(t, root, ".github/workflows/doc-check.yml", wf)
				if findings := auditRepo(root); len(findings) > 0 {
					t.Fatalf("expected 0 findings for %s, got: %+v", name, findings)
				}
			})
		}
	})
}

func TestWorkflowDuplicateBranchTriggerRule(t *testing.T) {
	write := func(t *testing.T, root, rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	badWorkflows := map[string]string{
		"feature-globs-block-list": `name: Doc Check
on:
  push:
    branches:
      - main
      - 'feat/**'
      - 'fix/**'
  pull_request:
    branches:
      - main
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"feature-globs-flow-array": `name: Doc Check
on:
  push:
    branches: [main, "chore/**"]
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"unfiltered-push-with-pr": `name: Doc Check
on:
  push:
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"flow-on-array-push-and-pr": `name: Doc Check
on: [push, pull_request]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"push-inline-empty-map-with-pr": `name: Doc Check
on:
  push: {}
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"push-only-paths-ignore-no-branches": `name: CI
on:
  push:
    paths-ignore:
      - '**/*.md'
  pull_request:
    branches:
      - main
    paths-ignore:
      - '**/*.md'
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  t:
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
`,
	}

	for name, wf := range badWorkflows {
		t.Run("rejects/"+name, func(t *testing.T) {
			root := seedValidMiniRepo(t)
			target := ".github/workflows/doc-check.yml"
			if name == "push-only-paths-ignore-no-branches" {
				target = ".github/workflows/ci.yml"
			}
			write(t, root, target, wf)
			assertHitsRule(t, root, "CI-02")
		})
	}

	goodWorkflows := map[string]string{
		"main-only-block-list": `name: Doc Check
on:
  workflow_dispatch:
  push:
    branches:
      - main
  pull_request:
    branches:
      - main
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"master-and-main-flow-array": `name: Doc Check
on:
  push:
    branches: [master, main]
  pull_request:
    branches: [master, main]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"push-tags-only-with-pr": `name: Doc Check
on:
  push:
    tags:
      - 'v*'
  pull_request:
    branches:
      - main
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
		"pr-only-no-push": `name: Doc Check
on:
  pull_request:
    branches:
      - main
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc:
    uses: org/repo/.github/workflows/reusable-doc-check.yml@main
`,
	}

	for name, wf := range goodWorkflows {
		t.Run("passes/"+name, func(t *testing.T) {
			root := seedValidMiniRepo(t)
			write(t, root, ".github/workflows/doc-check.yml", wf)
			if findings := auditRepo(root); len(findings) > 0 {
				t.Fatalf("expected 0 findings for %s, got: %+v", name, findings)
			}
		})
	}
}

func TestCI03JobTimeoutMinutesRule(t *testing.T) {
	t.Run("rejects runner job missing timeout-minutes in ci.yml", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches: [main]
    paths-ignore: ['**/*.md']
  pull_request:
    branches: [main]
    paths-ignore: ['**/*.md']
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
  package-windows:
    runs-on: windows-latest
    steps:
      - uses: actions/checkout@v7
`)
		assertHitsRule(t, root, "CI-03")
	})

	t.Run("rejects commented-out or non-positive timeout-minutes in release.yml", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/release.yml", `name: Release
on:
  workflow_dispatch:
jobs:
  build:
    runs-on: windows-latest
    # timeout-minutes: 25
    steps:
      - uses: actions/checkout@v7
`)
		assertHitsRule(t, root, "CI-03")

		root2 := seedValidMiniRepo(t)
		writeMiniFile(t, root2, ".github/workflows/release.yml", `name: Release
on:
  workflow_dispatch:
jobs:
  build:
    runs-on: windows-latest
    timeout-minutes: 0
    steps:
      - uses: actions/checkout@v7
`)
		assertHitsRule(t, root2, "CI-03")
	})

	t.Run("passes when all runner jobs have timeout-minutes and reusable caller jobs omit it", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches: [main]
    paths-ignore: ['**/*.md']
  pull_request:
    branches: [main]
    paths-ignore: ['**/*.md']
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
  package-windows:
    runs-on: windows-latest
    timeout-minutes: 25
    steps:
      - uses: actions/checkout@v7
`)
		writeMiniFile(t, root, ".github/workflows/release.yml", `name: Release
on:
  workflow_dispatch:
jobs:
  resolve:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - uses: actions/checkout@v7
  publish:
    needs: resolve
    uses: eucli-projects/fast-window-release-workflows/.github/workflows/release-fw-app.yml@main
`)
		if findings := auditRepo(root); len(findings) > 0 {
			t.Fatalf("expected 0 findings with valid timeouts and reusable caller job, got: %+v", findings)
		}
	})

	t.Run("accepts timeout-minutes placed after steps and rejects step-only timeout-minutes", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/release.yml", `name: Release
on:
  workflow_dispatch:
jobs:
  build:
    runs-on: windows-latest
    steps:
      - uses: actions/checkout@v7
    timeout-minutes: 25
`)
		if findings := auditRepo(root); len(findings) > 0 {
			t.Fatalf("timeout-minutes after steps must pass CI-03, got: %+v", findings)
		}

		root2 := seedValidMiniRepo(t)
		writeMiniFile(t, root2, ".github/workflows/release.yml", `name: Release
on:
  workflow_dispatch:
jobs:
  build:
    runs-on: windows-latest
    steps:
      - uses: actions/checkout@v7
        timeout-minutes: 5
`)
		assertHitsRule(t, root2, "CI-03")
	})
}

func TestCI04GolangciLintPinnedVersionRule(t *testing.T) {
	t.Run("rejects golangci-lint-action with version latest", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches: [main]
    paths-ignore: ['**/*.md']
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: golangci/golangci-lint-action@v9
        with:
          version: latest
          install-only: true
`)
		assertHitsRule(t, root, "CI-04")
	})

	t.Run("rejects golangci-lint-action with omitted version and version-file", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches: [main]
    paths-ignore: ['**/*.md']
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: golangci/golangci-lint-action@v9
        with:
          install-only: true
`)
		assertHitsRule(t, root, "CI-04")
	})

	t.Run("passes when golangci-lint-action pins concrete version", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches: [main]
    paths-ignore: ['**/*.md']
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: golangci/golangci-lint-action@v9
        with:
          version: v2.16.0 # never use version: latest
          working-directory: .dev-tools
          install-only: true
`)
		if findings := auditRepo(root); len(findings) > 0 {
			t.Fatalf("expected 0 findings with pinned golangci-lint version, got: %+v", findings)
		}
	})
}

func TestCI05EdmPinnedVersionRule(t *testing.T) {
	t.Run("rejects edm /releases/latest/download in workflow and composite action", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches: [main]
    paths-ignore: ['**/*.md']
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - name: Install edm
        run: curl -fsSL https://github.com/eucli-projects/eucli-doc-manager/releases/latest/download/edm-linux-x86_64
`)
		assertHitsRule(t, root, "CI-05")

		root2 := seedValidMiniRepo(t)
		writeMiniFile(t, root2, ".github/actions/install-edm/action.yml", `name: Install edm
runs:
  using: composite
  steps:
    - shell: bash
      run: curl -fsSL https://github.com/eucli-projects/eucli-doc-manager/releases/latest/download/edm-linux-x86_64
`)
		assertHitsRule(t, root2, "CI-05")
	})

	t.Run("rejects unpinned edm_version in doc-check.yml reusable workflow call", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/doc-check.yml", `name: Doc Check
on:
  push:
    branches: [main]
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc-check:
    uses: eucli-projects/eucli-doc-manager/.github/workflows/reusable-doc-check.yml@main
`)
		assertHitsRule(t, root, "CI-05")

		root2 := seedValidMiniRepo(t)
		writeMiniFile(t, root2, ".github/workflows/doc-check.yml", `name: Doc Check
on:
  push:
    branches: [main]
  pull_request:
    branches: [main]
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc-check:
    uses: eucli-projects/eucli-doc-manager/.github/workflows/reusable-doc-check.yml@main
    with:
      edm_version: latest
`)
		assertHitsRule(t, root2, "CI-05")
		ci05Count := 0
		for _, f := range auditRepo(root2) {
			if f.RuleID == "CI-05" {
				ci05Count++
			}
		}
		if ci05Count != 1 {
			t.Fatalf("expected exactly 1 CI-05 finding for explicit edm_version: latest, got %d", ci05Count)
		}
	})

	t.Run("does not misattribute unrelated tool latest download URL to edm", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/ci.yml", `name: CI
on:
  push:
    branches: [main]
    paths-ignore: ['**/*.md']
jobs:
  verify-linux:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - name: Install pinned edm
        run: curl -fsSL https://github.com/eucli-projects/eucli-doc-manager/releases/download/eucli-doc-manager-v0.4.0/edm-linux-x86_64
      - name: Fetch unrelated tool
        run: curl -fsSL https://github.com/example/other-tool/releases/latest/download/other-tool
`)
		if findings := auditRepo(root); len(findings) > 0 {
			t.Fatalf("unrelated /releases/latest/download must not trigger CI-05, got: %+v", findings)
		}
	})

	t.Run("passes when edm release tag and reusable edm_version are pinned", func(t *testing.T) {
		root := seedValidMiniRepo(t)
		writeMiniFile(t, root, ".github/workflows/doc-check.yml", `name: Doc Check
on:
  push:
    branches: [main]
    paths: ['**/*.md', 'docs/**']
  pull_request:
    branches: [main]
    paths: ['**/*.md', 'docs/**']
concurrency:
  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.head_ref || github.ref_name }}
  cancel-in-progress: true
jobs:
  doc-check:
    uses: eucli-projects/eucli-doc-manager/.github/workflows/reusable-doc-check.yml@main
    with:
      edm_version: '0.4.0'
`)
		writeMiniFile(t, root, ".github/actions/install-edm/action.yml", `name: Install edm
runs:
  using: composite
  steps:
    - shell: bash
      run: curl -fsSL https://github.com/eucli-projects/eucli-doc-manager/releases/download/eucli-doc-manager-v0.4.0/edm-linux-x86_64
`)
		if findings := auditRepo(root); len(findings) > 0 {
			t.Fatalf("expected 0 findings with pinned edm version, got: %+v", findings)
		}
	})
}
