package v8ingest

import (
	"bytes"
	"compress/gzip"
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

func TestIngestStreamFileMultiMemberGzip(t *testing.T) {
	// Verifies concatenated gzip members (as appended by concurrent Playwright workers)
	// are decoded seamlessly by IngestStreamFile.
	dir := t.TempDir()
	gzPath := filepath.Join(dir, "csr-shard-1.jsonl.gz")

	var buf bytes.Buffer
	writeMember := func(line string) {
		w := gzip.NewWriter(&buf)
		_, _ = w.Write([]byte(line + "\n"))
		_ = w.Close()
	}
	writeMember(`{"playwrightProject":"chromium","env":"csr","scripts":[{"scriptId":"1","url":"http://localhost:3000/a.js","functions":[{"functionName":"f","ranges":[{"startOffset":0,"endOffset":10,"count":1}]}]}]}`)
	writeMember(`{"playwrightProject":"chromium","env":"csr","scripts":[{"scriptId":"2","url":"http://localhost:3000/b.js","functions":[{"functionName":"g","ranges":[{"startOffset":0,"endOffset":10,"count":2}]}]}]}`)

	if err := os.WriteFile(gzPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	cm := merger.NewChunkMerger()
	n, err := IngestStreamFile(gzPath, cm)
	if err != nil {
		t.Fatalf("IngestStreamFile(gz) failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 scripts from multi-member gzip JSONL, got %d", n)
	}
	if len(cm.Finalize()) != 2 {
		t.Fatalf("expected 2 merged chunks, got %d", len(cm.Finalize()))
	}
}

func TestIngestNodeV8DirExcludesOwnPluginRegisterCjs(t *testing.T) {
	// v0.3.0 Feedback #3: plugin's own `register.cjs` / `pwcov.mjs` / package files must be
	// excluded from ingestion even when loaded outside `node_modules/` (e.g. workspace/source build).
	dir := t.TempDir()
	payload := `{
  "result": [
    {
      "scriptId": "1",
      "url": "file:///Users/dev/browser-e2e-coverage-reporter/packages/playwright/bin/register.cjs",
      "functions": [{ "functionName": "", "ranges": [{ "startOffset": 0, "endOffset": 100, "count": 1 }] }]
    },
    {
      "scriptId": "2",
      "url": "file:///opt/playwright-coverage-reporter/bin/register.cjs",
      "functions": [{ "functionName": "", "ranges": [{ "startOffset": 0, "endOffset": 100, "count": 1 }] }]
    },
    {
      "scriptId": "3",
      "url": "file:///repo/apps/api/src/server.ts",
      "functions": [{ "functionName": "main", "ranges": [{ "startOffset": 0, "endOffset": 40, "count": 1 }] }]
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, "coverage-999-1000-0.json"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	cm := merger.NewChunkMerger()
	ingested, _, err := IngestNodeV8Dir(dir, "[Server]", nil, cm)
	if err != nil {
		t.Fatalf("IngestNodeV8Dir failed: %v", err)
	}
	if ingested != 1 {
		t.Fatalf("expected only 1 user script ingested (excluding register.cjs), got %d", ingested)
	}
	chunks := cm.Finalize()
	if len(chunks) != 1 || chunks[0].URL != "file:///repo/apps/api/src/server.ts" {
		t.Fatalf("expected only user server.ts chunk, got %+v", chunks)
	}
}
