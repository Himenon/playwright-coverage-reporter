package v8ingest

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
)

// StreamRecord is a single JSONL line emitted by the Playwright TypeScript adapter.
type StreamRecord struct {
	PlaywrightProject string                    `json:"playwrightProject"`
	Env               model.RuntimeEnv          `json:"env"`
	Scripts           []merger.V8ScriptCoverage `json:"scripts"`
}

// NodeV8CoverageFile matches Node.js NODE_V8_COVERAGE JSON file structure.
type NodeV8CoverageFile struct {
	Result []merger.V8ScriptCoverage `json:"result"`
}

var reNodeV8Filename = regexp.MustCompile(`^coverage-(\d+)-\d+-\d+\.json$`)

// IngestStreamFile reads a JSONL file written by @pwcov/playwright and feeds scripts into cm.
func IngestStreamFile(path string, cm *merger.ChunkMerger) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	// Allow large V8 coverage lines (up to 64MB).
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)

	count := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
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
		for _, sc := range rec.Scripts {
			cm.AddScript(proj, env, sc)
			count++
		}
	}
	return count, scanner.Err()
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
			cm.AddScript(playwrightProject, model.EnvSSR, sc)
			ingested++
		}
	}
	return ingested, skipped, nil
}
