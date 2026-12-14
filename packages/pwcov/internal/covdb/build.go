package covdb

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// SnapshotInfo describes what was measured when: the single snapshot row written by Build.
type SnapshotInfo struct {
	AppCommit     string
	TestsCommit   string
	CreatedAt     string
	ToolVersion   string
	Include       []string
	Exclude       []string
	Collection    map[string]string
	Shards        []model.ShardInfo
	ShardTotal    int
	MissingShards []int
	Complete      bool
}

// SnapshotFromShards derives the snapshot description from the shard IRs that were merged into
// merged. All values come from the inputs (never from the wall clock) so Build stays deterministic.
func SnapshotFromShards(merged *model.CoverageIR, shards []*model.CoverageIR) SnapshotInfo {
	info := SnapshotInfo{AppCommit: merged.GitCommit, Complete: true}
	if merged.Meta != nil {
		info.TestsCommit = merged.Meta.TestsGitCommit
		info.CreatedAt = merged.Meta.CreatedAt
		info.ToolVersion = merged.Meta.ToolVersion
		info.Include = merged.Meta.Include
		info.Exclude = merged.Meta.Exclude
		info.Collection = merged.Meta.Collection
	}

	totals := make(map[int]bool)
	seen := make(map[model.ShardInfo]bool)
	for _, sh := range shards {
		if sh == nil || sh.Shard == nil {
			continue
		}
		totals[sh.Shard.Total] = true
		if !seen[*sh.Shard] {
			seen[*sh.Shard] = true
			info.Shards = append(info.Shards, *sh.Shard)
		}
	}
	sort.Slice(info.Shards, func(i, j int) bool {
		if info.Shards[i].Total != info.Shards[j].Total {
			return info.Shards[i].Total < info.Shards[j].Total
		}
		return info.Shards[i].Index < info.Shards[j].Index
	})
	switch len(totals) {
	case 0:
		// A single non-sharded run: nothing can be missing.
	case 1:
		for total := range totals {
			info.ShardTotal = total
		}
		present := make(map[int]bool, len(info.Shards))
		for _, s := range info.Shards {
			present[s.Index] = true
		}
		for i := 1; i <= info.ShardTotal; i++ {
			if !present[i] {
				info.MissingShards = append(info.MissingShards, i)
			}
		}
		info.Complete = len(info.MissingShards) == 0
	default:
		// Inputs come from runs with different shard totals: completeness cannot be established.
		info.Complete = false
	}
	return info
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

func jsonStrings(list []string) string {
	if list == nil {
		list = []string{}
	}
	return mustJSON(list)
}

// Build writes the coverage map for ir to outPath (function granularity).
// The same ir and snapshot always produce a byte-identical file: every row is inserted in a
// fixed order with explicit IDs, and no wall-clock value is stored.
func Build(ir *model.CoverageIR, snap SnapshotInfo, outPath string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpPath := outPath + ".building"
	for _, stale := range []string{tmpPath, tmpPath + "-journal", tmpPath + "-wal", tmpPath + "-shm"} {
		_ = os.Remove(stale)
	}

	uri, err := dsn(tmpPath, url.Values{})
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	buildErr := populate(db, ir, snap)
	closeErr := db.Close()
	if buildErr != nil {
		_ = os.Remove(tmpPath)
		return buildErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	return os.Rename(tmpPath, outPath)
}

func populate(db *sql.DB, ir *model.CoverageIR, snap SnapshotInfo) error {
	for _, pragma := range []string{
		`PRAGMA page_size = 4096`,
		`PRAGMA journal_mode = OFF`,
		`PRAGMA synchronous = OFF`,
		`PRAGMA auto_vacuum = NONE`,
		fmt.Sprintf(`PRAGMA application_id = %d`, applicationID),
		fmt.Sprintf(`PRAGMA user_version = %d`, SchemaVersion),
	} {
		if _, err := db.Exec(pragma); err != nil {
			return fmt.Errorf("%s: %w", pragma, err)
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := insertAll(tx, ir, snap); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Rewrite the file into its canonical page layout.
	if _, err := db.Exec(`VACUUM`); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}
	return nil
}

const snapshotID = 1

func insertAll(tx *sql.Tx, ir *model.CoverageIR, snap SnapshotInfo) error {
	if _, err := tx.Exec(schemaSQL); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}

	metaRows := [][2]string{
		{"granularity", GranularityFunction},
		{"schema_version", strconv.Itoa(SchemaVersion)},
	}
	for _, row := range metaRows {
		if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES (?, ?)`, row[0], row[1]); err != nil {
			return err
		}
	}

	missing := snap.MissingShards
	if missing == nil {
		missing = []int{}
	}
	shards := snap.Shards
	if shards == nil {
		shards = []model.ShardInfo{}
	}
	collection := snap.Collection
	if collection == nil {
		collection = map[string]string{}
	}
	complete := 0
	if snap.Complete {
		complete = 1
	}
	if _, err := tx.Exec(
		`INSERT INTO snapshots(id, app_commit, tests_commit, created_at, tool_version, include_globs, exclude_globs, collection, shards, shard_total, missing_shards, is_complete)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		snapshotID, snap.AppCommit, snap.TestsCommit, snap.CreatedAt, snap.ToolVersion,
		jsonStrings(snap.Include), jsonStrings(snap.Exclude), mustJSON(collection),
		mustJSON(shards), snap.ShardTotal, mustJSON(missing), complete,
	); err != nil {
		return fmt.Errorf("insert snapshot: %w", err)
	}

	// --- tests ---
	insTest, err := tx.Prepare(`INSERT INTO tests(id, stable_id, spec_file, line, column_no, title, title_path, title_text, project, tags, annotations, measured, last_snapshot_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insTest.Close()
	insResult, err := tx.Prepare(`INSERT INTO test_results(test_id, snapshot_id, status, duration_ms, retries) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insResult.Close()
	insSearch, err := tx.Prepare(`INSERT INTO test_search(rowid, title, spec_file, tags) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insSearch.Close()

	for i, tc := range ir.Tests {
		testID := i + 1
		title := ""
		if n := len(tc.TitlePath); n > 0 {
			title = tc.TitlePath[n-1]
		}
		titleText := strings.Join(tc.TitlePath, model.TitleSeparator)
		annotations := tc.Annotations
		if annotations == nil {
			annotations = []model.TestAnnotation{}
		}
		titlePath := tc.TitlePath
		if titlePath == nil {
			titlePath = []string{}
		}
		measured := 0
		if tc.Measured {
			measured = 1
		}
		if _, err := insTest.Exec(testID, tc.ID, tc.File, tc.Line, tc.Column, title, mustJSON(titlePath), titleText, tc.Project, jsonStrings(tc.Tags), mustJSON(annotations), measured, snapshotID); err != nil {
			return fmt.Errorf("insert test %s: %w", tc.ID, err)
		}
		if tc.Result != nil {
			if _, err := insResult.Exec(testID, snapshotID, tc.Result.Status, tc.Result.DurationMs, tc.Result.Retries); err != nil {
				return fmt.Errorf("insert test result %s: %w", tc.ID, err)
			}
		}
		if _, err := insSearch.Exec(testID, titleText, tc.File, strings.Join(tc.Tags, " ")); err != nil {
			return fmt.Errorf("insert test search %s: %w", tc.ID, err)
		}
	}

	// --- source files, functions, per-test function hits, totals ---
	insFile, err := tx.Prepare(`INSERT INTO source_files(id, path, workspace_project, source_hash, lines_total) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insFile.Close()
	insFunc, err := tx.Prepare(`INSERT INTO functions(id, file_id, name, start_line, start_col, end_line, end_col, csr_hits, ssr_hits, test_count, snapshot_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insFunc.Close()
	insHit, err := tx.Prepare(`INSERT INTO test_function_hits(test_id, function_id, origin, hits, confidence) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insHit.Close()
	insTotals, err := tx.Prepare(`INSERT INTO coverage_totals(snapshot_id, file_id, lines_total, lines_covered, functions_total, functions_covered, branches_total, branches_covered) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insTotals.Close()

	functionID := 0
	for i, path := range ir.SortedFilePaths() {
		fileID := i + 1
		fc := ir.Files[path]
		if _, err := insFile.Exec(fileID, path, fc.WorkspaceProject, fc.SourceHash, len(fc.Lines)); err != nil {
			return fmt.Errorf("insert source file %s: %w", path, err)
		}
		sum := model.FileSummary(fc, "", model.EnvAll)
		if _, err := insTotals.Exec(snapshotID, fileID, sum.Lines.Total, sum.Lines.Covered, sum.Functions.Total, sum.Functions.Covered, sum.Branches.Total, sum.Branches.Covered); err != nil {
			return fmt.Errorf("insert coverage totals %s: %w", path, err)
		}

		funcs := make([]model.FunctionCoverage, len(fc.Functions))
		copy(funcs, fc.Functions)
		sort.SliceStable(funcs, func(a, b int) bool {
			fa, fb := funcs[a], funcs[b]
			if fa.StartLine != fb.StartLine {
				return fa.StartLine < fb.StartLine
			}
			if fa.StartCol != fb.StartCol {
				return fa.StartCol < fb.StartCol
			}
			if fa.Name != fb.Name {
				return fa.Name < fb.Name
			}
			if fa.EndLine != fb.EndLine {
				return fa.EndLine < fb.EndLine
			}
			return fa.EndCol < fb.EndCol
		})
		for _, fn := range funcs {
			functionID++
			csr := fn.Counts.CountFor("", model.EnvCSR)
			ssr := fn.Counts.CountFor("", model.EnvSSR)
			hits := model.CompactTestHits(append([]model.TestHit(nil), fn.TestHits...))
			if _, err := insFunc.Exec(functionID, fileID, fn.Name, fn.StartLine, fn.StartCol, fn.EndLine, fn.EndCol, int64(csr), int64(ssr), len(hits), snapshotID); err != nil {
				return fmt.Errorf("insert function %s#%s: %w", path, fn.Name, err)
			}
			for _, h := range hits {
				if h.Test < 0 || h.Test >= len(ir.Tests) {
					continue
				}
				testID := h.Test + 1
				if h.CSR > 0 {
					if _, err := insHit.Exec(testID, functionID, OriginBrowser, int64(h.CSR), ConfidenceExact); err != nil {
						return fmt.Errorf("insert test function hit: %w", err)
					}
				}
				if h.SSR > 0 {
					if _, err := insHit.Exec(testID, functionID, OriginServer, int64(h.SSR), ConfidenceEstimated); err != nil {
						return fmt.Errorf("insert test function hit: %w", err)
					}
				}
			}
		}
	}

	// --- routes (screens) ---
	routeSource := make(map[string]string)
	apiSource := make(map[string]string)
	for _, d := range ir.RouteDefs {
		switch d.Kind {
		case model.RouteKindPage:
			routeSource[d.Pattern] = d.SourceFile
		case model.RouteKindAPI:
			apiSource[d.Pattern] = d.SourceFile
		}
	}
	for _, tc := range ir.Tests {
		for _, r := range tc.Routes {
			if _, ok := routeSource[r.Pattern]; !ok {
				routeSource[r.Pattern] = ""
			}
		}
	}
	routePatterns := make([]string, 0, len(routeSource))
	for p := range routeSource {
		routePatterns = append(routePatterns, p)
	}
	sort.Strings(routePatterns)
	routeIDs := make(map[string]int, len(routePatterns))
	for i, p := range routePatterns {
		routeIDs[p] = i + 1
		if _, err := tx.Exec(`INSERT INTO routes(id, pattern, source_file) VALUES (?, ?, ?)`, i+1, p, routeSource[p]); err != nil {
			return fmt.Errorf("insert route %s: %w", p, err)
		}
	}
	for i, tc := range ir.Tests {
		for _, r := range tc.Routes {
			if _, err := tx.Exec(`INSERT INTO test_routes(test_id, route_id, visits) VALUES (?, ?, ?)`, i+1, routeIDs[r.Pattern], r.Visits); err != nil {
				return fmt.Errorf("insert test route: %w", err)
			}
		}
	}

	// --- API endpoints ---
	type endpointKey struct{ pattern, method string }
	observed := make(map[endpointKey]bool)
	calledPatterns := make(map[string]bool)
	for _, tc := range ir.Tests {
		for _, c := range tc.APICalls {
			observed[endpointKey{c.Pattern, c.Method}] = true
			calledPatterns[c.Pattern] = true
		}
	}
	// API route definitions that no test case called are kept with method "ANY",
	// so endpoints without any test case can be listed.
	for pattern := range apiSource {
		if !calledPatterns[pattern] {
			observed[endpointKey{pattern, "ANY"}] = true
		}
	}
	endpoints := make([]endpointKey, 0, len(observed))
	for k := range observed {
		endpoints = append(endpoints, k)
	}
	sort.Slice(endpoints, func(i, j int) bool {
		if endpoints[i].pattern != endpoints[j].pattern {
			return endpoints[i].pattern < endpoints[j].pattern
		}
		return endpoints[i].method < endpoints[j].method
	})
	endpointIDs := make(map[endpointKey]int, len(endpoints))
	for i, k := range endpoints {
		endpointIDs[k] = i + 1
		if _, err := tx.Exec(`INSERT INTO api_endpoints(id, method, pattern, source_file) VALUES (?, ?, ?, ?)`, i+1, k.method, k.pattern, apiSource[k.pattern]); err != nil {
			return fmt.Errorf("insert api endpoint %s %s: %w", k.method, k.pattern, err)
		}
	}
	for i, tc := range ir.Tests {
		for _, c := range tc.APICalls {
			if _, err := tx.Exec(`INSERT INTO test_api_calls(test_id, endpoint_id, calls) VALUES (?, ?, ?)`, i+1, endpointIDs[endpointKey{c.Pattern, c.Method}], c.Count); err != nil {
				return fmt.Errorf("insert test api call: %w", err)
			}
		}
	}

	if _, err := tx.Exec(`INSERT INTO test_search(test_search) VALUES ('optimize')`); err != nil {
		return fmt.Errorf("optimize test_search: %w", err)
	}
	return nil
}
