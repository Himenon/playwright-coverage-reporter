// Package covdb builds and queries the coverage map: a single SQLite file that stores
// which test case executed which function, which screen (route) it opened and which API it called.
package covdb

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	// Pure-Go SQLite driver (no cgo) so the 6 prebuilt platform binaries keep building with CGO_ENABLED=0.
	_ "modernc.org/sqlite"
)

// SchemaVersion is the coverage map schema version stored in `PRAGMA user_version`.
const SchemaVersion = 1

// applicationID marks a SQLite file as a pwcov coverage map (`PRAGMA application_id`, ASCII "pwcv").
const applicationID = 0x70776376

// Granularity values for `pwcov db build --granularity`.
const (
	GranularityFunction = "function"
)

// Origin of an execution record.
const (
	OriginBrowser = "browser"
	OriginServer  = "server"
)

// Confidence of a test case ↔ function association.
const (
	// ConfidenceExact: browser-side coverage delimited by the start and end of one test case.
	ConfidenceExact = "exact"
	// ConfidenceEstimated: server-side coverage assigned by a time window shared with other test cases.
	ConfidenceEstimated = "estimated"
	// ConfidenceUnknown: executed, but no test case can be identified (e.g. server coverage flushed once at exit).
	ConfidenceUnknown = "unknown"
)

const schemaSQL = `
CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE snapshots (
  id                INTEGER PRIMARY KEY,
  app_commit        TEXT NOT NULL,
  tests_commit      TEXT NOT NULL,
  created_at        TEXT NOT NULL,
  tool_version      TEXT NOT NULL,
  include_globs     TEXT NOT NULL,
  exclude_globs     TEXT NOT NULL,
  collection        TEXT NOT NULL,
  shards            TEXT NOT NULL,
  shard_total       INTEGER NOT NULL,
  missing_shards    TEXT NOT NULL,
  is_complete       INTEGER NOT NULL
);

CREATE TABLE source_files (
  id                INTEGER PRIMARY KEY,
  path              TEXT NOT NULL UNIQUE,
  workspace_project TEXT NOT NULL,
  source_hash       TEXT NOT NULL,
  lines_total       INTEGER NOT NULL
);

CREATE TABLE functions (
  id          INTEGER PRIMARY KEY,
  file_id     INTEGER NOT NULL REFERENCES source_files(id),
  name        TEXT NOT NULL,
  start_line  INTEGER NOT NULL,
  start_col   INTEGER NOT NULL,
  end_line    INTEGER NOT NULL,
  end_col     INTEGER NOT NULL,
  csr_hits    INTEGER NOT NULL,
  ssr_hits    INTEGER NOT NULL,
  test_count  INTEGER NOT NULL,
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id)
);
CREATE INDEX idx_functions_file ON functions(file_id, start_line);
CREATE INDEX idx_functions_name ON functions(name);

CREATE TABLE tests (
  id               INTEGER PRIMARY KEY,
  stable_id        TEXT NOT NULL UNIQUE,
  spec_file        TEXT NOT NULL,
  line             INTEGER NOT NULL,
  column_no        INTEGER NOT NULL,
  title            TEXT NOT NULL,
  title_path       TEXT NOT NULL,
  title_text       TEXT NOT NULL,
  project          TEXT NOT NULL,
  tags             TEXT NOT NULL,
  annotations      TEXT NOT NULL,
  measured         INTEGER NOT NULL,
  last_snapshot_id INTEGER NOT NULL REFERENCES snapshots(id)
);
CREATE INDEX idx_tests_spec ON tests(spec_file, line);

CREATE TABLE test_results (
  test_id     INTEGER NOT NULL REFERENCES tests(id),
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id),
  status      TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  retries     INTEGER NOT NULL,
  PRIMARY KEY (test_id, snapshot_id)
) WITHOUT ROWID;

CREATE TABLE test_function_hits (
  test_id     INTEGER NOT NULL REFERENCES tests(id),
  function_id INTEGER NOT NULL REFERENCES functions(id),
  origin      TEXT NOT NULL,
  hits        INTEGER NOT NULL,
  confidence  TEXT NOT NULL,
  PRIMARY KEY (test_id, function_id, origin)
) WITHOUT ROWID;
CREATE INDEX idx_test_function_hits_function ON test_function_hits(function_id, test_id);

CREATE TABLE routes (
  id          INTEGER PRIMARY KEY,
  pattern     TEXT NOT NULL UNIQUE,
  source_file TEXT NOT NULL
);

CREATE TABLE test_routes (
  test_id  INTEGER NOT NULL REFERENCES tests(id),
  route_id INTEGER NOT NULL REFERENCES routes(id),
  visits   INTEGER NOT NULL,
  PRIMARY KEY (test_id, route_id)
) WITHOUT ROWID;
CREATE INDEX idx_test_routes_route ON test_routes(route_id, test_id);

CREATE TABLE api_endpoints (
  id          INTEGER PRIMARY KEY,
  method      TEXT NOT NULL,
  pattern     TEXT NOT NULL,
  source_file TEXT NOT NULL,
  UNIQUE (method, pattern)
);

CREATE TABLE test_api_calls (
  test_id     INTEGER NOT NULL REFERENCES tests(id),
  endpoint_id INTEGER NOT NULL REFERENCES api_endpoints(id),
  calls       INTEGER NOT NULL,
  PRIMARY KEY (test_id, endpoint_id)
) WITHOUT ROWID;
CREATE INDEX idx_test_api_calls_endpoint ON test_api_calls(endpoint_id, test_id);

CREATE TABLE coverage_totals (
  snapshot_id       INTEGER NOT NULL REFERENCES snapshots(id),
  file_id           INTEGER NOT NULL REFERENCES source_files(id),
  lines_total       INTEGER NOT NULL,
  lines_covered     INTEGER NOT NULL,
  functions_total   INTEGER NOT NULL,
  functions_covered INTEGER NOT NULL,
  branches_total    INTEGER NOT NULL,
  branches_covered  INTEGER NOT NULL,
  PRIMARY KEY (snapshot_id, file_id)
) WITHOUT ROWID;

CREATE VIRTUAL TABLE test_search USING fts5(title, spec_file, tags, tokenize = 'trigram');

CREATE VIEW v_function_tests AS
SELECT
  sf.path        AS file,
  f.id           AS function_id,
  f.name         AS function_name,
  f.start_line   AS start_line,
  f.end_line     AS end_line,
  t.stable_id    AS test_id,
  t.title_text   AS test_title,
  t.spec_file    AS spec_file,
  t.line         AS spec_line,
  t.project      AS project,
  h.origin       AS origin,
  h.hits         AS hits,
  h.confidence   AS confidence
FROM test_function_hits h
JOIN functions f     ON f.id = h.function_id
JOIN source_files sf ON sf.id = f.file_id
JOIN tests t         ON t.id = h.test_id;

CREATE VIEW v_route_tests AS
SELECT
  r.pattern      AS route,
  r.source_file  AS route_source_file,
  t.stable_id    AS test_id,
  t.title_text   AS test_title,
  t.spec_file    AS spec_file,
  t.line         AS spec_line,
  t.project      AS project,
  tr.visits      AS visits
FROM test_routes tr
JOIN routes r ON r.id = tr.route_id
JOIN tests t  ON t.id = tr.test_id;

CREATE VIEW v_api_tests AS
SELECT
  e.method       AS method,
  e.pattern      AS api,
  e.source_file  AS api_source_file,
  t.stable_id    AS test_id,
  t.title_text   AS test_title,
  t.spec_file    AS spec_file,
  t.line         AS spec_line,
  t.project      AS project,
  c.calls        AS calls
FROM test_api_calls c
JOIN api_endpoints e ON e.id = c.endpoint_id
JOIN tests t         ON t.id = c.test_id;

CREATE VIEW v_test_summary AS
SELECT
  t.stable_id    AS test_id,
  t.title_text   AS test_title,
  t.spec_file    AS spec_file,
  t.line         AS spec_line,
  t.project      AS project,
  t.tags         AS tags,
  t.measured     AS measured,
  t.last_snapshot_id AS last_snapshot_id,
  COALESCE(r.status, '')      AS status,
  COALESCE(r.duration_ms, 0)  AS duration_ms,
  COALESCE(r.retries, 0)      AS retries,
  (SELECT COUNT(DISTINCT h.function_id) FROM test_function_hits h WHERE h.test_id = t.id) AS function_count,
  (SELECT COUNT(*) FROM test_routes tr WHERE tr.test_id = t.id)                          AS route_count,
  (SELECT COUNT(*) FROM test_api_calls c WHERE c.test_id = t.id)                         AS api_endpoint_count
FROM tests t
LEFT JOIN test_results r ON r.test_id = t.id AND r.snapshot_id = t.last_snapshot_id;

CREATE VIEW v_uncovered_functions AS
SELECT
  sf.path       AS file,
  f.id          AS function_id,
  f.name        AS function_name,
  f.start_line  AS start_line,
  f.end_line    AS end_line
FROM functions f
JOIN source_files sf ON sf.id = f.file_id
WHERE f.csr_hits = 0 AND f.ssr_hits = 0;
`

// dsn builds a modernc.org/sqlite `file:` URI for path with the given query parameters.
func dsn(path string, params url.Values) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	slashed := filepath.ToSlash(abs)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // Windows drive paths: file:///C:/dir/map.db
	}
	u := url.URL{Scheme: "file", Path: slashed, RawQuery: params.Encode()}
	return u.String(), nil
}

// OpenReadOnly opens an existing coverage map for querying and verifies that its schema version
// matches this binary. Writes are rejected by SQLite itself (`mode=ro` + `query_only`).
func OpenReadOnly(path string) (*sql.DB, error) {
	params := url.Values{}
	params.Set("mode", "ro")
	params.Add("_pragma", "query_only(1)")
	uri, err := dsn(path, params)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := checkSchema(db, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func checkSchema(db *sql.DB, path string) error {
	var appID, userVersion int
	if err := db.QueryRow(`PRAGMA application_id`).Scan(&appID); err != nil {
		return fmt.Errorf("open coverage map %s: %w", path, err)
	}
	if appID != applicationID {
		return fmt.Errorf("%s is not a pwcov coverage map (application_id=%#x, expected %#x). Create one with `pwcov db build --inputs \"<.cov.gz glob>\" --out %s`", path, appID, applicationID, path)
	}
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&userVersion); err != nil {
		return fmt.Errorf("open coverage map %s: %w", path, err)
	}
	if userVersion != SchemaVersion {
		return fmt.Errorf("coverage map %s has schema version %d but this pwcov binary reads schema version %d. Rebuild the coverage map with `pwcov db build --inputs \"<.cov.gz glob>\" --out %s` using this pwcov version", path, userVersion, SchemaVersion, path)
	}
	return nil
}
