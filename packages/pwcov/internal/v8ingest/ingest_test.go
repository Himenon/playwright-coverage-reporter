package v8ingest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/merger"
)

func TestIngestNodeV8DirReadsSourceMapCache(t *testing.T) {
	dir := t.TempDir()
	payload := `{
  "result": [
    {
      "scriptId": "1",
      "url": "file:///repo/apps/api/src/server.ts",
      "functions": [
        {
          "functionName": "handler",
          "ranges": [{ "startOffset": 0, "endOffset": 20, "count": 2 }],
          "isBlockCoverage": true
        }
      ]
    }
  ],
  "source-map-cache": {
    "file:///repo/apps/api/src/server.ts": {
      "lineLengths": [15, 20],
      "data": {
        "version": 3,
        "sources": ["server.ts"],
        "mappings": "AAAA;AACA"
      },
      "url": "server.ts.map"
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "coverage-12345-1000-0.json"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	cm := merger.NewChunkMerger()
	ingested, skipped, err := IngestNodeV8Dir(dir, "[Server]", nil, cm)
	if err != nil {
		t.Fatalf("IngestNodeV8Dir failed: %v", err)
	}
	if ingested != 1 || skipped != 0 {
		t.Fatalf("expected ingested=1 skipped=0, got %d/%d", ingested, skipped)
	}
	chunks := cm.Finalize()
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	if chunks[0].SourceMapRaw == "" {
		t.Fatalf("expected SourceMapRaw to be populated from source-map-cache")
	}
	if len(chunks[0].LineLengths) != 2 || chunks[0].LineLengths[0] != 15 || chunks[0].LineLengths[1] != 20 {
		t.Fatalf("expected LineLengths [15 20], got %+v", chunks[0].LineLengths)
	}
}
