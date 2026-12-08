package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverPnpmWorkspaceAndLongestPrefixMatch(t *testing.T) {
	tmp := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("pnpm-workspace.yaml", "packages:\n  - 'apps/*'\n  - 'packages/*'\n")
	mustWrite("apps/web/package.json", `{"name":"@acme/web"}`)
	mustWrite("packages/ui/package.json", `{"name":"@acme/ui"}`)

	res, err := Discover(tmp, nil)
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(res.Projects) != 2 {
		t.Fatalf("expected 2 workspace projects, got %d: %+v", len(res.Projects), res.Projects)
	}

	if got := res.ResolveProject("apps/web/src/app/page.tsx"); got != "@acme/web" {
		t.Fatalf("expected @acme/web, got %q", got)
	}
	if got := res.ResolveProject("packages/ui/src/Button.tsx"); got != "@acme/ui" {
		t.Fatalf("expected @acme/ui, got %q", got)
	}
}

func TestDiscoverPackageJSONWorkspaces(t *testing.T) {
	tmp := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("package.json", `{"name":"monorepo","workspaces":{"packages":["apps/*"]}}`)
	mustWrite("apps/admin/package.json", `{"name":"@acme/admin"}`)

	res, err := Discover(tmp, nil)
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if got := res.ResolveProject("apps/admin/src/index.ts"); got != "@acme/admin" {
		t.Fatalf("expected @acme/admin, got %q", got)
	}
}
