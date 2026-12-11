package astgrid

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/workspace"
)

func TestScanSourceExtractsLinesFunctionsBranchesAndSkipsTypes(t *testing.T) {
	src := `"use client";
import type { FC } from "react";

interface Props {
  label: string;
  active?: boolean;
}

// if (commentedOut) { return 0; }
export function Button(props: Props) {
  const text = props.label || "default";
  if (props.active) {
    return text ? text.toUpperCase() : "";
  }
  return text;
}
`
	fc := ScanSource("packages/ui/src/Button.tsx", "@acme/ui", []byte(src))

	// Type-only lines (4-7) and comment line (9) must not be counted as executable.
	for _, nonExec := range []int{1, 2, 4, 5, 6, 7, 9} {
		if _, exists := fc.Lines[nonExec]; exists {
			t.Fatalf("line %d should not be executable", nonExec)
		}
	}
	// Executable lines: 10, 11, 12, 13, 15
	for _, execLine := range []int{10, 11, 12, 13, 15} {
		if _, exists := fc.Lines[execLine]; !exists {
			t.Fatalf("line %d should be executable", execLine)
		}
	}

	if len(fc.Functions) != 1 || fc.Functions[0].Name != "Button" {
		t.Fatalf("expected 1 function 'Button', got %+v", fc.Functions)
	}
	// Branches: || (2 arms), if (2 arms), ternary (2 arms) = 6 branch arms
	if len(fc.Branches) != 6 {
		t.Fatalf("expected 6 branch arms, got %d: %+v", len(fc.Branches), fc.Branches)
	}
}

func TestScanWorkspaceFindsUntouchedFilesAcrossMonorepo(t *testing.T) {
	tmp := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("pnpm-workspace.yaml", "packages:\n  - apps/*\n  - packages/*\n")
	write("apps/web/package.json", `{"name":"@acme/web"}`)
	write("packages/ui/package.json", `{"name":"@acme/ui"}`)
	write("apps/web/src/page.tsx", "export function Page() { return 1; }\n")
	write("packages/ui/src/Unused.tsx", "export const Unused = () => 42;\n")
	write("packages/ui/src/Unused.test.tsx", "test('skip', () => {});\n")
	write("node_modules/pkg/index.js", "export const x = 1;\n")

	res, err := workspace.Discover(tmp, nil)
	if err != nil {
		t.Fatal(err)
	}

	files, err := ScanWorkspace(tmp, res, ScanOptions{
		Include: []string{"apps/**/src/**/*.{ts,tsx}", "packages/**/src/**/*.{ts,tsx}"},
		Exclude: []string{"**/*.test.{ts,tsx}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 scanned source files, got %d: %+v", len(files), files)
	}
	if files["apps/web/src/page.tsx"].WorkspaceProject != "@acme/web" {
		t.Fatalf("unexpected workspace project for page.tsx: %+v", files["apps/web/src/page.tsx"])
	}
	if files["packages/ui/src/Unused.tsx"].WorkspaceProject != "@acme/ui" {
		t.Fatalf("unexpected workspace project for Unused.tsx: %+v", files["packages/ui/src/Unused.tsx"])
	}
}

func TestScanSourceSkipsNext16UseCacheAndServerDirectives(t *testing.T) {
	src := `'use cache';
export async function getCachedValue() {
  'use cache: remote';
  return 42;
}
`
	fc := ScanSource("examples/nextjs-app/src/lib/cached.ts", "@himenon/nextjs-app", []byte(src))
	for _, directiveLine := range []int{1, 3} {
		if _, exists := fc.Lines[directiveLine]; exists {
			t.Fatalf("directive line %d should not be counted as executable", directiveLine)
		}
	}
	if _, exists := fc.Lines[4]; !exists {
		t.Fatalf("return line 4 should be counted as executable")
	}
}

func TestScanSourceSkipsMultiLineImportsParamTypesAndSplitsIfElseBranches(t *testing.T) {
	src := `import {
  Backdrop,
  Button,
} from '@mui/material';

export default async function Page({
  searchParams,
}: {
  searchParams: {
    error?: string;
  };
}) {
  if (searchParams.error) {
    return 'err';
  } else {
    return 'ok';
  }
}
`
	fc := ScanSource("apps/web/src/app/page.tsx", "@acme/web", []byte(src))

	// Multi-line import lines (1-4) and inline parameter type annotation lines (8-11) must not be executable.
	for _, nonExec := range []int{1, 2, 3, 4, 8, 9, 10, 11} {
		if _, exists := fc.Lines[nonExec]; exists {
			t.Fatalf("line %d should not be executable", nonExec)
		}
	}
	// Executable body lines: 13 (if), 14 (return 'err'), 16 (return 'ok')
	for _, execLine := range []int{13, 14, 16} {
		if _, exists := fc.Lines[execLine]; !exists {
			t.Fatalf("line %d should be executable", execLine)
		}
	}

	if len(fc.Branches) != 2 {
		t.Fatalf("expected 2 branch arms for if/else, got %d: %+v", len(fc.Branches), fc.Branches)
	}
	arm0, arm1 := fc.Branches[0], fc.Branches[1]
	if arm0.StartLine == arm1.StartLine && arm0.EndLine == arm1.EndLine {
		t.Fatalf("expected distinct spans for if/else branch arms, got arm0=%+v arm1=%+v", arm0, arm1)
	}
}
