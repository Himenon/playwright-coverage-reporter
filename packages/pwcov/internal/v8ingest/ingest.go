package v8ingest

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// StreamRecord is a single JSONL line emitted by the Playwright TypeScript adapter
// or the Go CDP collector.
type StreamRecord struct {
	PlaywrightProject string                    `json:"playwrightProject"`
	Env               model.RuntimeEnv          `json:"env"`
	Scripts           []merger.V8ScriptCoverage `json:"scripts"`
	// Per-test fields (only written by the adapter when per-test recording is enabled).
	Test        *StreamTest        `json:"test,omitempty"`
	Navigations []StreamNavigation `json:"navigations,omitempty"`
	Requests    []StreamRequest    `json:"requests,omitempty"`
}

// NodeSourceMapCacheEntry mirrors an entry in Node.js NODE_V8_COVERAGE `source-map-cache`.
type NodeSourceMapCacheEntry struct {
	LineLengths []int           `json:"lineLengths,omitempty"`
	Data        json.RawMessage `json:"data,omitempty"`
	URL         string          `json:"url,omitempty"`
}

// NodeV8CoverageFile matches Node.js NODE_V8_COVERAGE JSON file structure,
// including optional `source-map-cache` emitted for runtime-transpiled code (e.g. tsx).
type NodeV8CoverageFile struct {
	Result         []merger.V8ScriptCoverage          `json:"result"`
	SourceMapCache map[string]NodeSourceMapCacheEntry `json:"source-map-cache,omitempty"`
}

var reNodeV8Filename = regexp.MustCompile(`^coverage-(\d+)-\d+-\d+\.json$`)

// IngestStreamFile reads a JSONL (or multi-member gzipped JSONL) file written by
// @himenon/playwright-coverage-reporter or `pwcov collect-cdp` and feeds scripts into cm
// without any fixed line-length cap.
func IngestStreamFile(path string, cm *merger.ChunkMerger) (int, error) {
	return IngestStreamFileWithTests(path, cm, nil)
}

// IngestStreamFileWithTests behaves like IngestStreamFile and additionally attributes each
// record's function executions to its test case when tests is non-nil.
func IngestStreamFileWithTests(path string, cm *merger.ChunkMerger, tests *TestCollector) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	buf := bufio.NewReaderSize(f, 256*1024)
	var src io.Reader = buf
	// Transparently detect gzip magic bytes (0x1f 0x8b) so both .jsonl and concatenated .jsonl.gz work.
	if magic, peekErr := buf.Peek(2); peekErr == nil && len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gzErr := gzip.NewReader(buf)
		if gzErr != nil {
			return 0, gzErr
		}
		defer gz.Close()
		src = gz
	}

	reader := bufio.NewReaderSize(src, 256*1024)
	count := 0
	for {
		rawLine, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return count, readErr
		}
		line := strings.TrimSpace(string(rawLine))
		if line != "" {
			var rec StreamRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				return count, err
			}
			env := rec.Env
			if env == "" {
				env = model.EnvCSR
			}
			proj := rec.PlaywrightProject
			if proj == "" {
				proj = "default"
			}
			testIndex := tests.Observe(rec)
			for _, sc := range rec.Scripts {
				if merger.IsOwnPluginScriptURL(sc.URL) {
					continue
				}
				cm.AddScriptForTest(proj, env, testIndex, sc)
				count++
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	return count, nil
}

// IngestNodeV8Dir reads NODE_V8_COVERAGE JSON files from dir into cm as SSR coverage.
// Any file whose PID matches skipPIDs (e.g. a PID already collected via CDP --inspect)
// is skipped to prevent double counting (PID Deduplication).
func IngestNodeV8Dir(dir string, playwrightProject string, skipPIDs map[int]bool, cm *merger.ChunkMerger) (int, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	if playwrightProject == "" {
		playwrightProject = "[Server (SSR/ISR)]"
	}

	ingested := 0
	skipped := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if m := reNodeV8Filename.FindStringSubmatch(entry.Name()); m != nil {
			if pid, err := strconv.Atoi(m[1]); err == nil && skipPIDs[pid] {
				skipped++
				continue
			}
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var file NodeV8CoverageFile
		if err := json.Unmarshal(data, &file); err != nil {
			continue
		}
		for _, sc := range file.Result {
			if merger.IsOwnPluginScriptURL(sc.URL) {
				continue
			}
			if cacheEntry, ok := file.SourceMapCache[sc.URL]; ok {
				if len(cacheEntry.Data) > 0 && string(cacheEntry.Data) != "null" && sc.SourceMapRaw == "" {
					sc.SourceMapRaw = string(cacheEntry.Data)
				}
				if len(cacheEntry.LineLengths) > 0 && len(sc.LineLengths) == 0 {
					sc.LineLengths = cacheEntry.LineLengths
				}
				if cacheEntry.URL != "" && sc.SourceMapURL == "" {
					sc.SourceMapURL = cacheEntry.URL
				}
			}
			cm.AddScript(playwrightProject, model.EnvSSR, sc)
			ingested++
		}
	}
	return ingested, skipped, nil
}
