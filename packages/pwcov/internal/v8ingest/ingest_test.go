package v8ingest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/merger"
)

func TestIngestNodeV8DirPIDDeduplication(t *testing.T) {
	dir := t.TempDir()

	// Main PID 4242 (already captured via CDP --inspect) -> must be skipped!
	mainJSON := `{"result":[{"scriptId":"1","url":"file:///repo/apps/web/.next/server/app/page.js","functions":[{"functionName":"Page","ranges":[{"startOffset":0,"endOffset":20,"count":5}]}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "coverage-4242-1700000000-0.json"), []byte(mainJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// Child render worker PID 5001 (NOT captured via CDP) -> must be ingested!
	workerJSON := `{"result":[{"scriptId":"2","url":"file:///repo/apps/web/.next/server/app/api.js","functions":[{"functionName":"GET","ranges":[{"startOffset":0,"endOffset":30,"count":2}]}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "coverage-5001-1700000001-0.json"), []byte(workerJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	cm := merger.NewChunkMerger()
	ingested, skipped, err := IngestNodeV8Dir(dir, "[Server (SSR/ISR)]", map[int]bool{4242: true}, cm)
	if err != nil {
		t.Fatalf("IngestNodeV8Dir failed: %v", err)
	}
	if skipped != 1 || ingested != 1 {
		t.Fatalf("expected skipped=1, ingested=1, got skipped=%d ingested=%d", skipped, ingested)
	}

	chunks := cm.Finalize()
	if len(chunks) != 1 || chunks[0].URL != "file:///repo/apps/web/.next/server/app/api.js" {
		t.Fatalf("expected only child worker script, got %+v", chunks)
	}
}
