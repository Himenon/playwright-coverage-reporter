package covdb

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/routes"
)

// QuerySchemaVersion is the version of the JSON documents printed by `pwcov query` / `pwcov db info`.
const QuerySchemaVersion = 1

// commonFunctionMinTests is the minimum number of measured test cases before functions executed by
// most test cases are folded: with fewer test cases every function would count as "common".
const commonFunctionMinTests = 5

// ErrNoCondition is returned when `query covers` receives no search condition.
var ErrNoCondition = errors.New("at least one of --route, --file, --symbol, --api or --text is required")

// SnapshotView is the snapshot a query result was computed from.
type SnapshotView struct {
	ID            int      `json:"id"`
	AppCommit     string   `json:"appCommit"`
	TestsCommit   string   `json:"testsCommit"`
	CreatedAt     string   `json:"createdAt"`
	ToolVersion   string   `json:"toolVersion"`
	Granularity   string   `json:"granularity"`
	Complete      bool     `json:"complete"`
	ShardTotal    int      `json:"shardTotal"`
	MissingShards []int    `json:"missingShards"`
	Include       []string `json:"include"`
	Exclude       []string `json:"exclude"`
}

// Freshness tells whether the snapshot still matches the application repository.
type Freshness struct {
	// Checked is true when the snapshot commit was compared with a repository (`--repo`).
	Checked       bool     `json:"checked"`
	HeadCommit    string   `json:"headCommit,omitempty"`
	CommitsBehind *int     `json:"commitsBehind"`
	Stale         bool     `json:"stale"`
	Warnings      []string `json:"warnings"`
}

// Envelope is the common JSON document of every query command. Snapshot and freshness come first
// so a reader can detect a stale coverage map before reading the results.
type Envelope struct {
	SchemaVersion int            `json:"schemaVersion"`
	Command       string         `json:"command"`
	Snapshot      SnapshotView   `json:"snapshot"`
	Freshness     Freshness      `json:"freshness"`
	Query         map[string]any `json:"query,omitempty"`
	Summary       any            `json:"summary,omitempty"`
	Total         int            `json:"total"`
	Limit         int            `json:"limit"`
	Truncated     bool           `json:"truncated"`
	Results       any            `json:"results"`
}

// TestRef identifies one test case in query results.
type TestRef struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	TitlePath        []string `json:"titlePath"`
	SpecFile         string   `json:"specFile"`
	Line             int      `json:"line"`
	Project          string   `json:"project"`
	Tags             []string `json:"tags"`
	Status           string   `json:"status"`
	Measured         bool     `json:"measured"`
	MeasuredSnapshot int      `json:"measuredSnapshot"`

	rowID      int
	durationMs int64
	retries    int
	hasResult  bool
	annotJSON  string
}

// FunctionRef identifies one function in query results.
type FunctionRef struct {
	File      string `json:"file"`
	Name      string `json:"name"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Hits      int64  `json:"hits"`
	// TestCount is the number of test cases that executed this function.
	TestCount int `json:"testCount"`
}

// LoadSnapshot reads the snapshot row of the coverage map.
func LoadSnapshot(db *sql.DB) (SnapshotView, error) {
	var v SnapshotView
	var includeJSON, excludeJSON, missingJSON string
	var complete int
	err := db.QueryRow(`SELECT id, app_commit, tests_commit, created_at, tool_version, include_globs, exclude_globs, shard_total, missing_shards, is_complete FROM snapshots ORDER BY id DESC LIMIT 1`).
		Scan(&v.ID, &v.AppCommit, &v.TestsCommit, &v.CreatedAt, &v.ToolVersion, &includeJSON, &excludeJSON, &v.ShardTotal, &missingJSON, &complete)
	if err != nil {
		return v, fmt.Errorf("read snapshot: %w", err)
	}
	v.Complete = complete == 1
	_ = json.Unmarshal([]byte(includeJSON), &v.Include)
	_ = json.Unmarshal([]byte(excludeJSON), &v.Exclude)
	_ = json.Unmarshal([]byte(missingJSON), &v.MissingShards)
	if v.Include == nil {
		v.Include = []string{}
	}
	if v.Exclude == nil {
		v.Exclude = []string{}
	}
	if v.MissingShards == nil {
		v.MissingShards = []int{}
	}
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'granularity'`).Scan(&v.Granularity); err != nil {
		return v, fmt.Errorf("read granularity: %w", err)
	}
	return v, nil
}

func loadTests(db *sql.DB) (map[int]*TestRef, error) {
	rows, err := db.Query(`
		SELECT t.id, t.stable_id, t.title, t.title_path, t.spec_file, t.line, t.project, t.tags, t.annotations, t.measured, t.last_snapshot_id,
		       r.status, r.duration_ms, r.retries
		FROM tests t
		LEFT JOIN test_results r ON r.test_id = t.id AND r.snapshot_id = t.last_snapshot_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int]*TestRef)
	for rows.Next() {
		var (
			ref                   TestRef
			titlePathJSON, tagsJS string
			measured              int
			status                sql.NullString
			duration, retries     sql.NullInt64
		)
		if err := rows.Scan(&ref.rowID, &ref.ID, &ref.Title, &titlePathJSON, &ref.SpecFile, &ref.Line, &ref.Project, &tagsJS, &ref.annotJSON, &measured, &ref.MeasuredSnapshot, &status, &duration, &retries); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(titlePathJSON), &ref.TitlePath)
		_ = json.Unmarshal([]byte(tagsJS), &ref.Tags)
		if ref.TitlePath == nil {
			ref.TitlePath = []string{}
		}
		if ref.Tags == nil {
			ref.Tags = []string{}
		}
		ref.Measured = measured == 1
		if status.Valid {
			ref.Status = status.String
			ref.durationMs = duration.Int64
			ref.retries = int(retries.Int64)
			ref.hasResult = true
		}
		out[ref.rowID] = &ref
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// fileCondition builds the SQL condition on `sf.path` for a --file value:
// a glob when it contains `*` or `?`, a directory prefix when it ends with `/`,
// otherwise the exact path or a path suffix.
func fileCondition(file string) (string, []any) {
	file = strings.TrimPrefix(strings.ReplaceAll(file, "\\", "/"), "./")
	switch {
	case strings.ContainsAny(file, "*?"):
		return `sf.path GLOB ?`, []any{file}
	case strings.HasSuffix(file, "/"):
		return `sf.path LIKE ? ESCAPE '\'`, []any{escapeLike(file) + "%"}
	default:
		return `(sf.path = ? OR sf.path LIKE ? ESCAPE '\')`, []any{file, "%/" + escapeLike(file)}
	}
}

// functionCondition builds the WHERE clause selecting the functions targeted by --file / --symbol.
// It returns how the symbol was matched: "exact", "substring" or "" when no symbol was given.
func functionCondition(db *sql.DB, file, symbol string) (string, []any, string, error) {
	var conds []string
	var args []any
	if file != "" {
		c, a := fileCondition(file)
		conds = append(conds, c)
		args = append(args, a...)
	}
	symbolMatch := ""
	if symbol != "" {
		exactConds := append(append([]string{}, conds...), `f.name = ?`)
		exactArgs := append(append([]any{}, args...), symbol)
		var n int
		q := `SELECT COUNT(*) FROM functions f JOIN source_files sf ON sf.id = f.file_id WHERE ` + strings.Join(exactConds, " AND ")
		if err := db.QueryRow(q, exactArgs...).Scan(&n); err != nil {
			return "", nil, "", err
		}
		if n > 0 {
			conds, args, symbolMatch = exactConds, exactArgs, "exact"
		} else {
			conds = append(conds, `f.name LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(symbol)+"%")
			symbolMatch = "substring"
		}
	}
	return strings.Join(conds, " AND "), args, symbolMatch, nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func intArgs(ids []int) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// resolveRouteIDs finds the screens matching a --route value: the exact pattern first, otherwise the
// value is treated as a concrete path (e.g. "/items/123") and resolved against the stored patterns.
func resolveRouteIDs(db *sql.DB, input string) ([]int, []string, error) {
	rows, err := db.Query(`SELECT id, pattern, source_file FROM routes ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	idByPattern := make(map[string]int)
	var defs []model.RouteDef
	for rows.Next() {
		var id int
		var pattern, src string
		if err := rows.Scan(&id, &pattern, &src); err != nil {
			return nil, nil, err
		}
		idByPattern[pattern] = id
		defs = append(defs, model.RouteDef{Kind: model.RouteKindPage, Pattern: pattern, SourceFile: src})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	pattern := routes.CleanPath(input)
	if id, ok := idByPattern[pattern]; ok {
		return []int{id}, []string{pattern}, nil
	}
	resolved, _ := routes.NewMatcher(defs, model.RouteKindPage).Resolve(pattern)
	if id, ok := idByPattern[resolved]; ok {
		return []int{id}, []string{resolved}, nil
	}
	return nil, nil, nil
}

// resolveEndpointIDs finds the API endpoints matching a --api value ("POST /api/items" or "/api/items").
func resolveEndpointIDs(db *sql.DB, input string) ([]int, []string, error) {
	method := ""
	path := strings.TrimSpace(input)
	if sp := strings.IndexAny(path, " \t"); sp > 0 && !strings.HasPrefix(path, "/") {
		method = strings.ToUpper(strings.TrimSpace(path[:sp]))
		path = strings.TrimSpace(path[sp+1:])
	}
	rows, err := db.Query(`SELECT id, method, pattern, source_file FROM api_endpoints ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	type endpoint struct {
		id              int
		method, pattern string
	}
	var endpoints []endpoint
	var defs []model.RouteDef
	known := make(map[string]bool)
	for rows.Next() {
		var e endpoint
		var src string
		if err := rows.Scan(&e.id, &e.method, &e.pattern, &src); err != nil {
			return nil, nil, err
		}
		endpoints = append(endpoints, e)
		if !known[e.pattern] {
			known[e.pattern] = true
			defs = append(defs, model.RouteDef{Kind: model.RouteKindAPI, Pattern: e.pattern, SourceFile: src})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	pattern := routes.CleanPath(path)
	if !known[pattern] {
		pattern, _ = routes.NewMatcher(defs, model.RouteKindAPI).Resolve(pattern)
	}
	var ids []int
	var labels []string
	for _, e := range endpoints {
		if e.pattern != pattern {
			continue
		}
		if method != "" && e.method != method {
			continue
		}
		ids = append(ids, e.id)
		labels = append(labels, e.method+" "+e.pattern)
	}
	return ids, labels, nil
}

// searchTestIDs runs the --text search over title hierarchy, spec path and tags.
// Keywords of 3 or more characters use the FTS5 trigram index; shorter ones fall back to LIKE.
func searchTestIDs(db *sql.DB, text string) (map[int]bool, error) {
	var matchParts []string
	var likeConds []string
	var likeArgs []any
	for _, tok := range strings.Fields(text) {
		if utf8.RuneCountInString(tok) >= 3 {
			matchParts = append(matchParts, `"`+strings.ReplaceAll(tok, `"`, `""`)+`"`)
			continue
		}
		p := "%" + escapeLike(tok) + "%"
		likeConds = append(likeConds, `(title LIKE ? ESCAPE '\' OR spec_file LIKE ? ESCAPE '\' OR tags LIKE ? ESCAPE '\')`)
		likeArgs = append(likeArgs, p, p, p)
	}
	var conds []string
	var args []any
	if len(matchParts) > 0 {
		conds = append(conds, `test_search MATCH ?`)
		args = append(args, strings.Join(matchParts, " AND "))
	}
	conds = append(conds, likeConds...)
	args = append(args, likeArgs...)
	out := make(map[int]bool)
	if len(conds) == 0 {
		return out, nil
	}
	rows, err := db.Query(`SELECT rowid FROM test_search WHERE `+strings.Join(conds, " AND "), args...)
	if err != nil {
		return nil, fmt.Errorf("text search: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// CoversQuery is the input of `pwcov query covers`. Conditions are combined with AND.
type CoversQuery struct {
	Route  string
	File   string
	Symbol string
	API    string
	Text   string
	Limit  int
}

// CoversFunctionMatch reports how much of the targeted functions one test case executed.
type CoversFunctionMatch struct {
	Count    int           `json:"count"`
	Hits     int64         `json:"hits"`
	Examples []FunctionRef `json:"examples"`
}

// CoversItem is one test case that passes through the queried target.
type CoversItem struct {
	Test TestRef `json:"test"`
	// Specificity is higher when fewer other test cases share the matched functions
	// (sum of 1 / testCount) and when the test case concentrates on the matched screen / API.
	Specificity float64              `json:"specificity"`
	Confidence  string               `json:"confidence"`
	Functions   *CoversFunctionMatch `json:"functions,omitempty"`
	RouteVisits *int                 `json:"routeVisits,omitempty"`
	APICalls    *int                 `json:"apiCalls,omitempty"`
}

// CoversFunctionTargets summarizes the functions selected by --file / --symbol.
type CoversFunctionTargets struct {
	Matched int `json:"matched"`
	// ExecutedByTests: functions with at least one identified test case.
	ExecutedByTests int `json:"executedByTests"`
	// ExecutedWithoutTest: executed (e.g. server-side) but no test case could be identified (confidence "unknown").
	ExecutedWithoutTest int `json:"executedWithoutTest"`
	NotExecuted         int `json:"notExecuted"`
}

// CoversSummary is appended to the `query covers` result.
type CoversSummary struct {
	// Tests is the number of test cases that pass through the target.
	Tests     int                    `json:"tests"`
	Functions *CoversFunctionTargets `json:"functions,omitempty"`
	Routes    []string               `json:"routes,omitempty"`
	APIs      []string               `json:"apis,omitempty"`
	// Assertions is "not-recorded": this coverage map does not store assertions yet,
	// so a test case listed here may only pass through the target without verifying it.
	Assertions string `json:"assertions"`
}

type coversAgg struct {
	score      float64
	confidence int
	fnCount    int
	fnHits     int64
	hasFn      bool
	route      *int
	api        *int
}

var confidenceByRank = []string{ConfidenceExact, ConfidenceEstimated, ConfidenceUnknown}

// Covers lists the test cases passing through the given screen, file, function, API or keyword.
func Covers(db *sql.DB, q CoversQuery) ([]CoversItem, CoversSummary, map[string]any, int, error) {
	summary := CoversSummary{Assertions: "not-recorded"}
	echo := map[string]any{}
	if q.Route == "" && q.File == "" && q.Symbol == "" && q.API == "" && q.Text == "" {
		return nil, summary, echo, 0, ErrNoCondition
	}
	tests, err := loadTests(db)
	if err != nil {
		return nil, summary, echo, 0, err
	}

	var sets []map[int]bool
	aggs := make(map[int]*coversAgg)
	agg := func(id int) *coversAgg {
		a, ok := aggs[id]
		if !ok {
			a = &coversAgg{}
			aggs[id] = a
		}
		return a
	}

	fnWhere := ""
	var fnArgs []any
	if q.File != "" || q.Symbol != "" {
		where, args, symbolMatch, err := functionCondition(db, q.File, q.Symbol)
		if err != nil {
			return nil, summary, echo, 0, err
		}
		fnWhere, fnArgs = where, args
		if q.File != "" {
			echo["file"] = q.File
		}
		if q.Symbol != "" {
			echo["symbol"] = q.Symbol
			echo["symbolMatch"] = symbolMatch
		}

		targets := &CoversFunctionTargets{}
		var withTests, withoutTests, notExecuted sql.NullInt64
		if err := db.QueryRow(`
			SELECT COUNT(*),
			       SUM(f.test_count > 0),
			       SUM(f.test_count = 0 AND (f.csr_hits + f.ssr_hits) > 0),
			       SUM((f.csr_hits + f.ssr_hits) = 0)
			FROM functions f JOIN source_files sf ON sf.id = f.file_id WHERE `+fnWhere, fnArgs...).
			Scan(&targets.Matched, &withTests, &withoutTests, &notExecuted); err != nil {
			return nil, summary, echo, 0, err
		}
		targets.ExecutedByTests = int(withTests.Int64)
		targets.ExecutedWithoutTest = int(withoutTests.Int64)
		targets.NotExecuted = int(notExecuted.Int64)
		summary.Functions = targets

		rows, err := db.Query(`
			SELECT h.test_id, COUNT(DISTINCT h.function_id), SUM(h.hits), SUM(1.0 / f.test_count),
			       MIN(CASE h.confidence WHEN 'exact' THEN 0 WHEN 'estimated' THEN 1 ELSE 2 END)
			FROM test_function_hits h
			JOIN functions f     ON f.id = h.function_id
			JOIN source_files sf ON sf.id = f.file_id
			WHERE `+fnWhere+` GROUP BY h.test_id`, fnArgs...)
		if err != nil {
			return nil, summary, echo, 0, err
		}
		set := make(map[int]bool)
		for rows.Next() {
			var id, count, conf int
			var hits int64
			var score float64
			if err := rows.Scan(&id, &count, &hits, &score, &conf); err != nil {
				rows.Close()
				return nil, summary, echo, 0, err
			}
			set[id] = true
			a := agg(id)
			a.hasFn = true
			a.fnCount = count
			a.fnHits = hits
			a.score += score
			a.confidence = max(a.confidence, conf)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, summary, echo, 0, err
		}
		sets = append(sets, set)
	}

	if q.Route != "" {
		echo["route"] = q.Route
		ids, patterns, err := resolveRouteIDs(db, q.Route)
		if err != nil {
			return nil, summary, echo, 0, err
		}
		summary.Routes = patterns
		set := make(map[int]bool)
		if len(ids) > 0 {
			rows, err := db.Query(`
				SELECT tr.test_id, SUM(tr.visits),
				       (SELECT SUM(visits) FROM test_routes all_tr WHERE all_tr.test_id = tr.test_id)
				FROM test_routes tr WHERE tr.route_id IN (`+placeholders(len(ids))+`) GROUP BY tr.test_id`, intArgs(ids)...)
			if err != nil {
				return nil, summary, echo, 0, err
			}
			for rows.Next() {
				var id, visits, total int
				if err := rows.Scan(&id, &visits, &total); err != nil {
					rows.Close()
					return nil, summary, echo, 0, err
				}
				set[id] = true
				a := agg(id)
				v := visits
				a.route = &v
				if total > 0 {
					a.score += float64(visits) / float64(total)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, summary, echo, 0, err
			}
		}
		sets = append(sets, set)
	}

	if q.API != "" {
		echo["api"] = q.API
		ids, labels, err := resolveEndpointIDs(db, q.API)
		if err != nil {
			return nil, summary, echo, 0, err
		}
		summary.APIs = labels
		set := make(map[int]bool)
		if len(ids) > 0 {
			rows, err := db.Query(`
				SELECT c.test_id, SUM(c.calls),
				       (SELECT SUM(calls) FROM test_api_calls all_c WHERE all_c.test_id = c.test_id)
				FROM test_api_calls c WHERE c.endpoint_id IN (`+placeholders(len(ids))+`) GROUP BY c.test_id`, intArgs(ids)...)
			if err != nil {
				return nil, summary, echo, 0, err
			}
			for rows.Next() {
				var id, calls, total int
				if err := rows.Scan(&id, &calls, &total); err != nil {
					rows.Close()
					return nil, summary, echo, 0, err
				}
				set[id] = true
				a := agg(id)
				c := calls
				a.api = &c
				if total > 0 {
					a.score += float64(calls) / float64(total)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, summary, echo, 0, err
			}
		}
		sets = append(sets, set)
	}

	if q.Text != "" {
		echo["text"] = q.Text
		set, err := searchTestIDs(db, q.Text)
		if err != nil {
			return nil, summary, echo, 0, err
		}
		sets = append(sets, set)
	}

	// AND: keep the test cases present in every condition's set.
	var matched []int
	for id := range sets[0] {
		inAll := true
		for _, s := range sets[1:] {
			if !s[id] {
				inAll = false
				break
			}
		}
		if inAll && tests[id] != nil {
			matched = append(matched, id)
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		a, b := aggs[matched[i]], aggs[matched[j]]
		var sa, sb float64
		if a != nil {
			sa = a.score
		}
		if b != nil {
			sb = b.score
		}
		if sa != sb {
			return sa > sb
		}
		ta, tb := tests[matched[i]], tests[matched[j]]
		if ta.SpecFile != tb.SpecFile {
			return ta.SpecFile < tb.SpecFile
		}
		if ta.Line != tb.Line {
			return ta.Line < tb.Line
		}
		return ta.ID < tb.ID
	})

	total := len(matched)
	summary.Tests = total
	if q.Limit > 0 && len(matched) > q.Limit {
		matched = matched[:q.Limit]
	}

	items := make([]CoversItem, 0, len(matched))
	for _, id := range matched {
		item := CoversItem{Test: *tests[id], Confidence: ConfidenceExact}
		if a := aggs[id]; a != nil {
			item.Specificity = math.Round(a.score*1e6) / 1e6
			item.Confidence = confidenceByRank[a.confidence]
			item.RouteVisits = a.route
			item.APICalls = a.api
			if a.hasFn {
				examples, err := functionExamples(db, id, fnWhere, fnArgs, 5)
				if err != nil {
					return nil, summary, echo, 0, err
				}
				item.Functions = &CoversFunctionMatch{Count: a.fnCount, Hits: a.fnHits, Examples: examples}
			}
		}
		items = append(items, item)
	}
	return items, summary, echo, total, nil
}

func functionExamples(db *sql.DB, testRowID int, where string, args []any, limit int) ([]FunctionRef, error) {
	rows, err := db.Query(`
		SELECT sf.path, f.name, f.start_line, f.end_line, SUM(h.hits), f.test_count
		FROM test_function_hits h
		JOIN functions f     ON f.id = h.function_id
		JOIN source_files sf ON sf.id = f.file_id
		WHERE h.test_id = ? AND `+where+`
		GROUP BY f.id
		ORDER BY f.test_count ASC, sf.path ASC, f.start_line ASC, f.id ASC LIMIT ?`,
		append(append([]any{testRowID}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FunctionRef{}
	for rows.Next() {
		var ref FunctionRef
		if err := rows.Scan(&ref.File, &ref.Name, &ref.StartLine, &ref.EndLine, &ref.Hits, &ref.TestCount); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// TestResultView is the outcome of a test case in the snapshot that measured it.
type TestResultView struct {
	Status     string `json:"status"`
	DurationMs int64  `json:"durationMs"`
	Retries    int    `json:"retries"`
}

// TestRouteView is one screen opened by a test case.
type TestRouteView struct {
	Pattern    string `json:"pattern"`
	SourceFile string `json:"sourceFile"`
	Visits     int    `json:"visits"`
}

// TestAPIView is one API endpoint called by a test case.
type TestAPIView struct {
	Method  string `json:"method"`
	Pattern string `json:"pattern"`
	Calls   int    `json:"calls"`
}

// TestFileView counts the functions a test case executed in one source file.
type TestFileView struct {
	Path      string `json:"path"`
	Functions int    `json:"functions"`
}

// TestFunctionsView lists the functions a test case executed.
type TestFunctionsView struct {
	// Total is the number of functions the test case executed.
	Total int `json:"total"`
	// Unique is the number of functions executed by this test case only.
	Unique int `json:"unique"`
	// CommonFolded is the number of functions omitted from Listed because most test cases execute them.
	CommonFolded int           `json:"commonFolded"`
	Listed       []FunctionRef `json:"listed"`
	Truncated    bool          `json:"truncated"`
}

// TestDetail is the forward lookup of one test case: where it ran and what it touched.
type TestDetail struct {
	Test        TestRef                `json:"test"`
	Result      *TestResultView        `json:"result"`
	Annotations []model.TestAnnotation `json:"annotations"`
	Confidence  string                 `json:"confidence"`
	Routes      []TestRouteView        `json:"routes"`
	APICalls    []TestAPIView          `json:"apiCalls"`
	Files       []TestFileView         `json:"files"`
	Functions   TestFunctionsView      `json:"functions"`
}

// TestQuery is the input of `pwcov query test`.
type TestQuery struct {
	Test            string
	Limit           int
	FunctionLimit   int
	CommonThreshold float64
	ShowCommon      bool
}

// Test resolves --test (stable ID, ID prefix, or part of the title / spec path) and returns
// the executed files and functions, opened screens and called APIs of each matching test case.
func Test(db *sql.DB, q TestQuery) ([]TestDetail, int, error) {
	tests, err := loadTests(db)
	if err != nil {
		return nil, 0, err
	}
	needle := strings.TrimSpace(q.Test)
	lower := strings.ToLower(needle)
	var matched []*TestRef
	for _, ref := range tests {
		if ref.ID == needle {
			matched = []*TestRef{ref}
			break
		}
	}
	if len(matched) == 0 {
		for _, ref := range tests {
			idPrefix := len(needle) >= 4 && strings.HasPrefix(ref.ID, lower)
			titleText := strings.ToLower(strings.Join(ref.TitlePath, model.TitleSeparator))
			if idPrefix || strings.Contains(titleText, lower) || strings.Contains(strings.ToLower(ref.SpecFile), lower) {
				matched = append(matched, ref)
			}
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].SpecFile != matched[j].SpecFile {
			return matched[i].SpecFile < matched[j].SpecFile
		}
		if matched[i].Line != matched[j].Line {
			return matched[i].Line < matched[j].Line
		}
		return matched[i].ID < matched[j].ID
	})
	total := len(matched)
	if q.Limit > 0 && len(matched) > q.Limit {
		matched = matched[:q.Limit]
	}

	measuredTests := 0
	for _, ref := range tests {
		if ref.Measured {
			measuredTests++
		}
	}
	commonMin := math.MaxInt
	if !q.ShowCommon && measuredTests >= commonFunctionMinTests && q.CommonThreshold > 0 {
		commonMin = int(math.Ceil(q.CommonThreshold * float64(measuredTests)))
	}

	out := make([]TestDetail, 0, len(matched))
	for _, ref := range matched {
		detail := TestDetail{Test: *ref, Confidence: ConfidenceExact, Annotations: []model.TestAnnotation{}, Routes: []TestRouteView{}, APICalls: []TestAPIView{}, Files: []TestFileView{}}
		_ = json.Unmarshal([]byte(ref.annotJSON), &detail.Annotations)
		if ref.hasResult {
			detail.Result = &TestResultView{Status: ref.Status, DurationMs: ref.durationMs, Retries: ref.retries}
		}

		rows, err := db.Query(`SELECT r.pattern, r.source_file, tr.visits FROM test_routes tr JOIN routes r ON r.id = tr.route_id WHERE tr.test_id = ? ORDER BY r.pattern`, ref.rowID)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			var v TestRouteView
			if err := rows.Scan(&v.Pattern, &v.SourceFile, &v.Visits); err != nil {
				rows.Close()
				return nil, 0, err
			}
			detail.Routes = append(detail.Routes, v)
		}
		rows.Close()

		rows, err = db.Query(`SELECT e.method, e.pattern, c.calls FROM test_api_calls c JOIN api_endpoints e ON e.id = c.endpoint_id WHERE c.test_id = ? ORDER BY e.pattern, e.method`, ref.rowID)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			var v TestAPIView
			if err := rows.Scan(&v.Method, &v.Pattern, &v.Calls); err != nil {
				rows.Close()
				return nil, 0, err
			}
			detail.APICalls = append(detail.APICalls, v)
		}
		rows.Close()

		rows, err = db.Query(`
			SELECT sf.path, f.name, f.start_line, f.end_line, SUM(h.hits), f.test_count,
			       MAX(CASE h.confidence WHEN 'exact' THEN 0 WHEN 'estimated' THEN 1 ELSE 2 END)
			FROM test_function_hits h
			JOIN functions f     ON f.id = h.function_id
			JOIN source_files sf ON sf.id = f.file_id
			WHERE h.test_id = ?
			GROUP BY f.id
			ORDER BY f.test_count ASC, sf.path ASC, f.start_line ASC, f.id ASC`, ref.rowID)
		if err != nil {
			return nil, 0, err
		}
		fileCounts := make(map[string]int)
		worstConfidence := 0
		detail.Functions.Listed = []FunctionRef{}
		for rows.Next() {
			var fn FunctionRef
			var conf int
			if err := rows.Scan(&fn.File, &fn.Name, &fn.StartLine, &fn.EndLine, &fn.Hits, &fn.TestCount, &conf); err != nil {
				rows.Close()
				return nil, 0, err
			}
			worstConfidence = max(worstConfidence, conf)
			detail.Functions.Total++
			fileCounts[fn.File]++
			if fn.TestCount <= 1 {
				detail.Functions.Unique++
			}
			if fn.TestCount >= commonMin {
				detail.Functions.CommonFolded++
				continue
			}
			if q.FunctionLimit > 0 && len(detail.Functions.Listed) >= q.FunctionLimit {
				detail.Functions.Truncated = true
				continue
			}
			detail.Functions.Listed = append(detail.Functions.Listed, fn)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, 0, err
		}
		detail.Confidence = confidenceByRank[worstConfidence]
		for path, n := range fileCounts {
			detail.Files = append(detail.Files, TestFileView{Path: path, Functions: n})
		}
		sort.Slice(detail.Files, func(i, j int) bool { return detail.Files[i].Path < detail.Files[j].Path })
		out = append(out, detail)
	}
	return out, total, nil
}

// SymbolTestHit is one test case that executed a function.
type SymbolTestHit struct {
	Test       TestRef `json:"test"`
	Hits       int64   `json:"hits"`
	Origin     string  `json:"origin"`
	Confidence string  `json:"confidence"`
}

// UnattributedHits are executions that no test case could be identified for (confidence "unknown"),
// e.g. server-side coverage flushed once when the server process exits.
type UnattributedHits struct {
	BrowserHits int64  `json:"browserHits"`
	ServerHits  int64  `json:"serverHits"`
	Confidence  string `json:"confidence"`
}

// SymbolResult is the reverse lookup of one function: which test cases executed it.
type SymbolResult struct {
	Function       FunctionRef       `json:"function"`
	BrowserHits    int64             `json:"browserHits"`
	ServerHits     int64             `json:"serverHits"`
	Unattributed   *UnattributedHits `json:"unattributed"`
	Tests          []SymbolTestHit   `json:"tests"`
	TestsTruncated bool              `json:"testsTruncated"`
}

// SymbolQuery is the input of `pwcov query symbol`.
type SymbolQuery struct {
	File      string
	Symbol    string
	Limit     int
	TestLimit int
}

// Symbol returns the test cases that executed the functions selected by --file / --symbol.
func Symbol(db *sql.DB, q SymbolQuery) ([]SymbolResult, map[string]any, int, error) {
	echo := map[string]any{}
	if q.File == "" && q.Symbol == "" {
		return nil, echo, 0, errors.New("--symbol or --file is required")
	}
	where, args, symbolMatch, err := functionCondition(db, q.File, q.Symbol)
	if err != nil {
		return nil, echo, 0, err
	}
	if q.File != "" {
		echo["file"] = q.File
	}
	if q.Symbol != "" {
		echo["symbol"] = q.Symbol
		echo["symbolMatch"] = symbolMatch
	}
	tests, err := loadTests(db)
	if err != nil {
		return nil, echo, 0, err
	}

	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM functions f JOIN source_files sf ON sf.id = f.file_id WHERE `+where, args...).Scan(&total); err != nil {
		return nil, echo, 0, err
	}
	limitClause := ""
	queryArgs := append([]any{}, args...)
	if q.Limit > 0 {
		limitClause = ` LIMIT ?`
		queryArgs = append(queryArgs, q.Limit)
	}
	rows, err := db.Query(`
		SELECT f.id, sf.path, f.name, f.start_line, f.end_line, f.csr_hits, f.ssr_hits, f.test_count
		FROM functions f JOIN source_files sf ON sf.id = f.file_id
		WHERE `+where+` ORDER BY sf.path ASC, f.start_line ASC, f.id ASC`+limitClause, queryArgs...)
	if err != nil {
		return nil, echo, 0, err
	}
	type fnRow struct {
		id     int
		result SymbolResult
	}
	var fns []fnRow
	for rows.Next() {
		var r fnRow
		if err := rows.Scan(&r.id, &r.result.Function.File, &r.result.Function.Name, &r.result.Function.StartLine, &r.result.Function.EndLine, &r.result.BrowserHits, &r.result.ServerHits, &r.result.Function.TestCount); err != nil {
			rows.Close()
			return nil, echo, 0, err
		}
		r.result.Function.Hits = r.result.BrowserHits + r.result.ServerHits
		fns = append(fns, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, echo, 0, err
	}

	out := make([]SymbolResult, 0, len(fns))
	for _, r := range fns {
		res := r.result
		res.Tests = []SymbolTestHit{}
		hitRows, err := db.Query(`SELECT test_id, origin, hits, confidence FROM test_function_hits WHERE function_id = ? ORDER BY hits DESC, test_id ASC, origin ASC`, r.id)
		if err != nil {
			return nil, echo, 0, err
		}
		var attributedBrowser, attributedServer int64
		for hitRows.Next() {
			var testID int
			var hit SymbolTestHit
			if err := hitRows.Scan(&testID, &hit.Origin, &hit.Hits, &hit.Confidence); err != nil {
				hitRows.Close()
				return nil, echo, 0, err
			}
			if hit.Origin == OriginServer {
				attributedServer += hit.Hits
			} else {
				attributedBrowser += hit.Hits
			}
			ref := tests[testID]
			if ref == nil {
				continue
			}
			if q.TestLimit > 0 && len(res.Tests) >= q.TestLimit {
				res.TestsTruncated = true
				continue
			}
			hit.Test = *ref
			res.Tests = append(res.Tests, hit)
		}
		hitRows.Close()
		if err := hitRows.Err(); err != nil {
			return nil, echo, 0, err
		}
		browserRest := max(res.BrowserHits-attributedBrowser, 0)
		serverRest := max(res.ServerHits-attributedServer, 0)
		if browserRest > 0 || serverRest > 0 {
			res.Unattributed = &UnattributedHits{BrowserHits: browserRest, ServerHits: serverRest, Confidence: ConfidenceUnknown}
		}
		out = append(out, res)
	}
	return out, echo, total, nil
}

// Info is the output of `pwcov db info`.
type Info struct {
	SchemaVersion int          `json:"schemaVersion"`
	Command       string       `json:"command"`
	Snapshot      SnapshotView `json:"snapshot"`
	Freshness     Freshness    `json:"freshness"`
	SizeBytes     int64        `json:"sizeBytes"`
	Counts        InfoCounts   `json:"counts"`
	// TestsBySnapshot is the freshness distribution: how many test cases were last measured in each snapshot.
	TestsBySnapshot []SnapshotTestCount `json:"testsBySnapshot"`
}

// InfoCounts holds row counts of the coverage map.
type InfoCounts struct {
	Tests              int `json:"tests"`
	MeasuredTests      int `json:"measuredTests"`
	SourceFiles        int `json:"sourceFiles"`
	Functions          int `json:"functions"`
	FunctionsWithTests int `json:"functionsWithTests"`
	TestFunctionHits   int `json:"testFunctionHits"`
	Routes             int `json:"routes"`
	APIEndpoints       int `json:"apiEndpoints"`
}

// SnapshotTestCount is the number of test cases last measured in one snapshot.
type SnapshotTestCount struct {
	SnapshotID int    `json:"snapshotId"`
	AppCommit  string `json:"appCommit"`
	CreatedAt  string `json:"createdAt"`
	Tests      int    `json:"tests"`
}

// LoadInfoCounts reads the row counts and the per-snapshot test distribution.
func LoadInfoCounts(db *sql.DB) (InfoCounts, []SnapshotTestCount, error) {
	var c InfoCounts
	queries := []struct {
		dst *int
		sql string
	}{
		{&c.Tests, `SELECT COUNT(*) FROM tests`},
		{&c.MeasuredTests, `SELECT COUNT(*) FROM tests WHERE measured = 1`},
		{&c.SourceFiles, `SELECT COUNT(*) FROM source_files`},
		{&c.Functions, `SELECT COUNT(*) FROM functions`},
		{&c.FunctionsWithTests, `SELECT COUNT(*) FROM functions WHERE test_count > 0`},
		{&c.TestFunctionHits, `SELECT COUNT(*) FROM test_function_hits`},
		{&c.Routes, `SELECT COUNT(*) FROM routes`},
		{&c.APIEndpoints, `SELECT COUNT(*) FROM api_endpoints`},
	}
	for _, q := range queries {
		if err := db.QueryRow(q.sql).Scan(q.dst); err != nil {
			return c, nil, err
		}
	}
	rows, err := db.Query(`SELECT s.id, s.app_commit, s.created_at, COUNT(t.id) FROM snapshots s LEFT JOIN tests t ON t.last_snapshot_id = s.id GROUP BY s.id ORDER BY s.id`)
	if err != nil {
		return c, nil, err
	}
	defer rows.Close()
	dist := []SnapshotTestCount{}
	for rows.Next() {
		var d SnapshotTestCount
		if err := rows.Scan(&d.SnapshotID, &d.AppCommit, &d.CreatedAt, &d.Tests); err != nil {
			return c, nil, err
		}
		dist = append(dist, d)
	}
	return c, dist, rows.Err()
}
