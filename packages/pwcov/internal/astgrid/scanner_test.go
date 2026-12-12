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

func TestScanSourceOptionalParamNotTernaryAndDetectsClassMethods(t *testing.T) {
	// Reproduces Findings #2 and #9:
	// - `a?: number` must NOT register ternary branches
	// - class methods `greet` and `unusedMethod` must be detected
	src := `export function withOptional(a?: number): number {
  return a ?? 0;
}

export class Greeter {
  greet(name: string): string {
    return "こんにちは " + name || "anon";
  }
  unusedMethod(): string {
    return "unused";
  }
}
`
	fc := ScanSource("src/greeter.ts", "root", []byte(src))

	// Line 1 (`withOptional(a?: number)`) must have 0 branches.
	for _, br := range fc.Branches {
		if br.StartLine == 1 {
			t.Fatalf("optional parameter `a?: number` on line 1 must not be treated as a ternary branch: %+v", br)
		}
	}

	// Verify class methods are detected alongside function declaration.
	names := make(map[string]bool)
	for _, fn := range fc.Functions {
		names[fn.Name] = true
	}
	for _, want := range []string{"withOptional", "greet", "unusedMethod"} {
		if !names[want] {
			t.Fatalf("expected function/method %q to be detected, got %+v", want, fc.Functions)
		}
	}

	// Verify line 7 `||` branch Arm 0 (left) is before `||` (trimmed of trailing space) and Arm 1 (right) is after `||` in UTF-16 columns.
	foundLogical := false
	for _, br := range fc.Branches {
		if br.StartLine == 7 && br.Arm == 0 {
			foundLogical = true
			// `    return "こんにちは " + name || "anon";` -> `name` ends at UTF-16 col 26 (NOT UTF-8 byte 36!)
			if br.EndCol != 26 {
				t.Fatalf("expected UTF-16 EndCol=26 for trimmed logical || left arm on Japanese line, got %d", br.EndCol)
			}
		}
	}
	if !foundLogical {
		t.Fatalf("expected logical || branch on line 7, got %+v", fc.Branches)
	}
}

func TestScanSourceTrimsSingleLineTernaryBranchArms(t *testing.T) {
	src := "const picked2 = calledArrow(1) > 5 ? 'yes' : 'no';\n"
	fc := ScanSource("src/main.ts", "root", []byte(src))
	if len(fc.Branches) != 2 {
		t.Fatalf("expected 2 ternary branch arms, got %d: %+v", len(fc.Branches), fc.Branches)
	}
	// `'yes'` is at UTF-16 cols [37, 42), excluding spaces around `?` and `:`.
	if fc.Branches[0].StartCol != 37 || fc.Branches[0].EndCol != 42 {
		t.Fatalf("expected Arm 0 ('yes') range [37, 42), got [%d, %d)", fc.Branches[0].StartCol, fc.Branches[0].EndCol)
	}
	// `'no'` is at UTF-16 cols [45, 49), excluding space after `:` and trailing `;`.
	if fc.Branches[1].StartCol != 45 || fc.Branches[1].EndCol != 49 {
		t.Fatalf("expected Arm 1 ('no') range [45, 49), got [%d, %d)", fc.Branches[1].StartCol, fc.Branches[1].EndCol)
	}
}

func TestScanSourceSkipsMultilineUnionTypeAlias(t *testing.T) {
	// Reproduces v0.2.2 Finding #2: multiline union type alias ending with `;`
	// must NOT register the final `| 'b';` line as executable.
	src := `export type Mode =
  | 'a'
  | 'b';

export function handle(mode: Mode): string {
  return mode;
}
`
	fc := ScanSource("src/handler.ts", "root", []byte(src))
	for _, nonExec := range []int{1, 2, 3} {
		if _, exists := fc.Lines[nonExec]; exists {
			t.Fatalf("type-only line %d should not be executable, got lines=%+v", nonExec, fc.Lines)
		}
	}
	if _, exists := fc.Lines[5]; !exists {
		t.Fatalf("expected function line 5 to be executable")
	}
	if _, exists := fc.Lines[6]; !exists {
		t.Fatalf("expected return line 6 to be executable")
	}
}

func TestScanWorkspaceKeepsDefaultTestExcludesAndAllowsNestedBuildDir(t *testing.T) {
	// Reproduces Findings #4 and #5:
	// - Adding `exclude: ['**/__mocks__/**']` must NOT stop excluding `*.test.ts`
	// - `src/build/thing.ts` must NOT be skipped, while root `build/out.ts` IS skipped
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

	write("package.json", `{"name":"demo"}`)
	write("src/main.ts", "export const x = 1;\n")
	write("src/main.test.ts", "export const t = 1;\n")
	write("src/__mocks__/m.ts", "export const m = 1;\n")
	write("src/build/thing.ts", "export const b = 1;\n")
	write("build/generated.ts", "export const g = 1;\n")

	res, err := workspace.Discover(tmp, nil)
	if err != nil {
		t.Fatal(err)
	}

	files, err := ScanWorkspace(tmp, res, ScanOptions{
		Include: []string{"src/**/*.ts"},
		Exclude: []string{"**/__mocks__/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["src/main.test.ts"]; ok {
		t.Fatalf("expected src/main.test.ts to stay excluded by default even when Exclude is set")
	}
	if _, ok := files["src/build/thing.ts"]; !ok {
		t.Fatalf("expected nested src/build/thing.ts to be scanned, got %+v", files)
	}
	if _, ok := files["build/generated.ts"]; ok {
		t.Fatalf("expected root build/generated.ts to be skipped")
	}
}
