// Package routes normalizes concrete URL paths visited by test cases (e.g. "/items/123")
// into route patterns (e.g. "/items/[id]") so IDs embedded in paths are never stored.
package routes

import (
	"regexp"
	"sort"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// DynamicPlaceholder replaces a path segment that looks like an ID when no route definition matches.
const DynamicPlaceholder = "[id]"

var (
	reAllDigits = regexp.MustCompile(`^[0-9]+$`)
	reUUID      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	reHexToken  = regexp.MustCompile(`^[0-9a-fA-F]{8,}$`)
	reAlnumLong = regexp.MustCompile(`^[0-9A-Za-z_-]{20,}$`)
	reHasDigit  = regexp.MustCompile(`[0-9]`)
	reHasAlpha  = regexp.MustCompile(`[A-Za-z]`)
	rePageFile  = regexp.MustCompile(`^page\.(tsx|ts|jsx|js)$`)
	reRouteFile = regexp.MustCompile(`^route\.(ts|js)$`)
	reSourceExt = regexp.MustCompile(`\.(tsx|ts|jsx|js)$`)
)

type segmentKind int

const (
	segStatic segmentKind = iota
	segDynamic
	segCatchAll
	segOptionalCatchAll
)

type compiledDef struct {
	def       model.RouteDef
	kinds     []segmentKind
	statics   []string
	staticCnt int
}

// Matcher resolves concrete URL paths to route patterns of one kind (page or API).
type Matcher struct {
	defs []compiledDef
}

// NewMatcher compiles the route definitions of the given kind.
func NewMatcher(defs []model.RouteDef, kind string) *Matcher {
	m := &Matcher{}
	for _, d := range defs {
		if d.Kind != kind {
			continue
		}
		m.defs = append(m.defs, compile(d))
	}
	// Most specific first: more static segments, then fewer catch-alls, then pattern order.
	sort.SliceStable(m.defs, func(i, j int) bool {
		a, b := m.defs[i], m.defs[j]
		if a.staticCnt != b.staticCnt {
			return a.staticCnt > b.staticCnt
		}
		ca, cb := catchAllCount(a), catchAllCount(b)
		if ca != cb {
			return ca < cb
		}
		if len(a.kinds) != len(b.kinds) {
			return len(a.kinds) > len(b.kinds)
		}
		return a.def.Pattern < b.def.Pattern
	})
	return m
}

func catchAllCount(c compiledDef) int {
	n := 0
	for _, k := range c.kinds {
		if k == segCatchAll || k == segOptionalCatchAll {
			n++
		}
	}
	return n
}

func compile(d model.RouteDef) compiledDef {
	c := compiledDef{def: d}
	for _, seg := range splitPath(d.Pattern) {
		switch {
		case strings.HasPrefix(seg, "[[...") && strings.HasSuffix(seg, "]]"):
			c.kinds = append(c.kinds, segOptionalCatchAll)
			c.statics = append(c.statics, "")
		case strings.HasPrefix(seg, "[...") && strings.HasSuffix(seg, "]"):
			c.kinds = append(c.kinds, segCatchAll)
			c.statics = append(c.statics, "")
		case (strings.HasPrefix(seg, "[") && strings.HasSuffix(seg, "]")) || strings.HasPrefix(seg, ":"):
			c.kinds = append(c.kinds, segDynamic)
			c.statics = append(c.statics, "")
		default:
			c.kinds = append(c.kinds, segStatic)
			c.statics = append(c.statics, seg)
			c.staticCnt++
		}
	}
	return c
}

func (c compiledDef) matches(segs []string) bool {
	for i, kind := range c.kinds {
		switch kind {
		case segOptionalCatchAll:
			return true
		case segCatchAll:
			return len(segs) > i
		case segDynamic:
			if i >= len(segs) {
				return false
			}
		default:
			if i >= len(segs) || segs[i] != c.statics[i] {
				return false
			}
		}
	}
	return len(segs) == len(c.kinds)
}

// Resolve returns the route pattern for a concrete URL path. When a route definition matches,
// its pattern and source file are returned. Otherwise ID-like segments are replaced by "[id]".
func (m *Matcher) Resolve(rawPath string) (pattern string, sourceFile string) {
	clean := CleanPath(rawPath)
	segs := splitPath(clean)
	if m != nil {
		for _, c := range m.defs {
			if c.matches(segs) {
				return c.def.Pattern, c.def.SourceFile
			}
		}
	}
	return heuristicPattern(segs), ""
}

// CleanPath strips origin, query string, fragment and trailing slash from a URL or path.
func CleanPath(raw string) string {
	p := strings.TrimSpace(raw)
	if idx := strings.Index(p, "://"); idx >= 0 {
		rest := p[idx+3:]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			p = rest[slash:]
		} else {
			p = "/"
		}
	}
	if idx := strings.IndexAny(p, "?#"); idx >= 0 {
		p = p[:idx]
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = p[:len(p)-1]
	}
	return p
}

func splitPath(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func heuristicPattern(segs []string) string {
	if len(segs) == 0 {
		return "/"
	}
	out := make([]string, len(segs))
	for i, seg := range segs {
		if looksLikeID(seg) {
			out[i] = DynamicPlaceholder
		} else {
			out[i] = seg
		}
	}
	return "/" + strings.Join(out, "/")
}

func looksLikeID(seg string) bool {
	if reAllDigits.MatchString(seg) || reUUID.MatchString(seg) {
		return true
	}
	if reHexToken.MatchString(seg) && reHasDigit.MatchString(seg) {
		return true
	}
	return reAlnumLong.MatchString(seg) && reHasDigit.MatchString(seg) && reHasAlpha.MatchString(seg)
}

// ExplicitDefs converts route patterns passed through configuration into RouteDefs.
func ExplicitDefs(patterns []string, kind string) []model.RouteDef {
	var out []model.RouteDef
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		out = append(out, model.RouteDef{Kind: kind, Pattern: CleanPath(p)})
	}
	return out
}

// DiscoverNextRoutes derives route definitions from Next.js file conventions
// (App Router `app/**/page.*` / `app/**/route.*`, Pages Router `pages/**`) among the given
// monorepo-root-relative source file paths. workspaceRoots lists Workspace Project roots
// (e.g. "apps/web"); the `app/` or `pages/` directory must sit directly under such a root
// or under its `src/` directory.
func DiscoverNextRoutes(filePaths []string, workspaceRoots []string) []model.RouteDef {
	roots := make([]string, 0, len(workspaceRoots)+1)
	for _, r := range workspaceRoots {
		r = strings.Trim(r, "/")
		if r == "" || r == "." {
			continue
		}
		roots = append(roots, r+"/")
	}
	sort.Slice(roots, func(i, j int) bool { return len(roots[i]) > len(roots[j]) })
	roots = append(roots, "")

	var defs []model.RouteDef
	for _, full := range filePaths {
		rel := full
		for _, r := range roots {
			if strings.HasPrefix(full, r) {
				rel = full[len(r):]
				break
			}
		}
		rel = strings.TrimPrefix(rel, "src/")
		switch {
		case strings.HasPrefix(rel, "app/"):
			if def, ok := appRouterDef(strings.TrimPrefix(rel, "app/"), full); ok {
				defs = append(defs, def)
			}
		case strings.HasPrefix(rel, "pages/"):
			if def, ok := pagesRouterDef(strings.TrimPrefix(rel, "pages/"), full); ok {
				defs = append(defs, def)
			}
		}
	}
	return model.MergeRouteDefs(defs, nil)
}

func appRouterDef(relUnderApp, sourceFile string) (model.RouteDef, bool) {
	segs := strings.Split(relUnderApp, "/")
	base := segs[len(segs)-1]
	kind := ""
	switch {
	case rePageFile.MatchString(base):
		kind = model.RouteKindPage
	case reRouteFile.MatchString(base):
		kind = model.RouteKindAPI
	default:
		return model.RouteDef{}, false
	}
	var out []string
	for _, seg := range segs[:len(segs)-1] {
		// Parallel route slots (@slot) and private folders (_folder) never appear in URLs.
		if strings.HasPrefix(seg, "@") || strings.HasPrefix(seg, "_") {
			if strings.HasPrefix(seg, "_") {
				return model.RouteDef{}, false
			}
			continue
		}
		// Intercepting route markers: (.)seg, (..)seg, (...)seg, (..)(..)seg
		for _, marker := range []string{"(...)", "(..)", "(.)"} {
			for strings.HasPrefix(seg, marker) {
				seg = strings.TrimPrefix(seg, marker)
			}
		}
		// Route groups: (group)
		if seg == "" || (strings.HasPrefix(seg, "(") && strings.HasSuffix(seg, ")")) {
			continue
		}
		out = append(out, seg)
	}
	return model.RouteDef{Kind: kind, Pattern: "/" + strings.Join(out, "/"), SourceFile: sourceFile}, true
}

func pagesRouterDef(relUnderPages, sourceFile string) (model.RouteDef, bool) {
	if !reSourceExt.MatchString(relUnderPages) {
		return model.RouteDef{}, false
	}
	noExt := reSourceExt.ReplaceAllString(relUnderPages, "")
	segs := strings.Split(noExt, "/")
	base := segs[len(segs)-1]
	if strings.HasPrefix(base, "_") {
		return model.RouteDef{}, false
	}
	kind := model.RouteKindPage
	if segs[0] == "api" {
		kind = model.RouteKindAPI
	}
	if base == "index" {
		segs = segs[:len(segs)-1]
	}
	return model.RouteDef{Kind: kind, Pattern: "/" + strings.Join(segs, "/"), SourceFile: sourceFile}, true
}
