package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
)

// Resolver maps normalized Monorepo-relative POSIX file paths to WorkspaceProjects.
type Resolver struct {
	Root     string
	Projects []model.WorkspaceProject
}

type packageJSON struct {
	Name       string `json:"name"`
	Workspaces any    `json:"workspaces"`
}

// Discover detects WorkspaceProjects in rootDir using:
// 1. explicit overrides (if non-empty)
// 2. pnpm-workspace.yaml
// 3. root package.json "workspaces" (array or { packages: [...] })
// 4. fallback single root project "."
func Discover(rootDir string, explicit []model.WorkspaceProject) (*Resolver, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}

	if len(explicit) > 0 {
		projects := make([]model.WorkspaceProject, 0, len(explicit))
		for _, p := range explicit {
			normRoot := normalizeRelRoot(p.Root)
			id := p.ID
			if id == "" {
				id = p.Name
			}
			if id == "" {
				id = normRoot
			}
			name := p.Name
			if name == "" {
				name = id
			}
			projects = append(projects, model.WorkspaceProject{
				ID:      id,
				Name:    name,
				Root:    normRoot,
				Include: p.Include,
			})
		}
		sortByPrefixLenDesc(projects)
		return &Resolver{Root: absRoot, Projects: projects}, nil
	}

	patterns := readPnpmWorkspacePatterns(absRoot)
	if len(patterns) == 0 {
		patterns = readPackageJSONWorkspacePatterns(absRoot)
	}

	projects := expandWorkspacePatterns(absRoot, patterns)
	if len(projects) == 0 {
		rootName := readPackageName(filepath.Join(absRoot, "package.json"))
		if rootName == "" {
			rootName = filepath.Base(absRoot)
		}
		projects = []model.WorkspaceProject{{
			ID:   rootName,
			Name: rootName,
			Root: ".",
		}}
	}

	sortByPrefixLenDesc(projects)
	return &Resolver{Root: absRoot, Projects: projects}, nil
}

// ResolveProject returns the WorkspaceProject ID owning the given Monorepo-relative POSIX path.
func (r *Resolver) ResolveProject(relPOSIXPath string) string {
	clean := strings.TrimPrefix(filepath.ToSlash(relPOSIXPath), "./")
	for _, p := range r.Projects {
		if p.Root == "." || p.Root == "" {
			continue
		}
		if clean == p.Root || strings.HasPrefix(clean, p.Root+"/") {
			return p.ID
		}
	}
	for _, p := range r.Projects {
		if p.Root == "." || p.Root == "" {
			return p.ID
		}
	}
	return "root"
}

func normalizeRelRoot(root string) string {
	s := filepath.ToSlash(strings.TrimSpace(root))
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return "."
	}
	return s
}

func sortByPrefixLenDesc(projects []model.WorkspaceProject) {
	sort.SliceStable(projects, func(i, j int) bool {
		ri, rj := projects[i].Root, projects[j].Root
		if ri == "." {
			return false
		}
		if rj == "." {
			return true
		}
		if len(ri) != len(rj) {
			return len(ri) > len(rj)
		}
		return ri < rj
	})
}

func readPnpmWorkspacePatterns(absRoot string) []string {
	data, err := os.ReadFile(filepath.Join(absRoot, "pnpm-workspace.yaml"))
	if err != nil {
		return nil
	}
	var patterns []string
	inPackages := false
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "packages:") {
			inPackages = true
			continue
		}
		if inPackages {
			if strings.HasPrefix(line, "-") {
				item := strings.TrimSpace(strings.TrimPrefix(line, "-"))
				item = strings.Trim(item, `"'`)
				if item != "" && !strings.HasPrefix(item, "!") {
					patterns = append(patterns, item)
				}
			} else if !strings.HasPrefix(rawLine, " ") && !strings.HasPrefix(rawLine, "\t") {
				inPackages = false
			}
		}
	}
	return patterns
}

func readPackageJSONWorkspacePatterns(absRoot string) []string {
	data, err := os.ReadFile(filepath.Join(absRoot, "package.json"))
	if err != nil {
		return nil
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil
	}
	switch v := pkg.Workspaces.(type) {
	case []any:
		return toStringSlice(v)
	case map[string]any:
		if pkgs, ok := v["packages"].([]any); ok {
			return toStringSlice(pkgs)
		}
	}
	return nil
}

func toStringSlice(items []any) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok && s != "" && !strings.HasPrefix(s, "!") {
			out = append(out, s)
		}
	}
	return out
}

func expandWorkspacePatterns(absRoot string, patterns []string) []model.WorkspaceProject {
	seen := make(map[string]bool)
	var projects []model.WorkspaceProject

	for _, pat := range patterns {
		globPath := filepath.Join(absRoot, filepath.FromSlash(pat))
		matches, err := filepath.Glob(globPath)
		if err != nil {
			continue
		}
		for _, match := range matches {
			info, err := os.Stat(match)
			if err != nil || !info.IsDir() {
				continue
			}
			pkgPath := filepath.Join(match, "package.json")
			if _, err := os.Stat(pkgPath); err != nil {
				continue
			}
			rel, err := filepath.Rel(absRoot, match)
			if err != nil {
				continue
			}
			relPOSIX := normalizeRelRoot(rel)
			if seen[relPOSIX] {
				continue
			}
			seen[relPOSIX] = true
			name := readPackageName(pkgPath)
			if name == "" {
				name = relPOSIX
			}
			projects = append(projects, model.WorkspaceProject{
				ID:   name,
				Name: name,
				Root: relPOSIX,
			})
		}
	}
	return projects
}

func readPackageName(pkgPath string) string {
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		return ""
	}
	var pkg struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return ""
	}
	return strings.TrimSpace(pkg.Name)
}
