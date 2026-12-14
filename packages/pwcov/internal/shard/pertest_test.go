package shard

import (
	"encoding/json"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

func perTestShard(index int, testID string, csr uint64, createdAt string) *model.CoverageIR {
	ir := model.NewCoverageIR("/repo")
	ir.Shard = &model.ShardInfo{Index: index, Total: 2}
	ir.GitCommit = "app-commit"
	ir.Meta = &model.SnapshotMeta{CreatedAt: createdAt, ToolVersion: "0.6.0", Include: []string{"src/**"}}
	ir.RouteDefs = []model.RouteDef{{Kind: model.RouteKindPage, Pattern: "/items/[id]", SourceFile: "src/app/items/[id]/page.tsx"}}
	ir.Tests = []model.TestCase{{
		ID:        testID,
		File:      "e2e/" + testID + ".spec.ts",
		TitlePath: []string{testID},
		Project:   "Desktop Chrome",
		Measured:  true,
		Result:    &model.TestResult{Status: model.TestStatusPassed, DurationMs: 10},
		Routes:    []model.TestRouteVisit{{Pattern: "/items/[id]", Visits: 1}},
	}}
	fc := model.NewFileCoverage("src/items.ts", "root", "sha256:aaa")
	fc.Functions = []model.FunctionCoverage{{
		Name: "loadItem", StartLine: 1, EndLine: 3,
		Counts:   model.ProjectCounts{"Desktop Chrome": {CSR: csr}},
		TestHits: []model.TestHit{{Test: 0, CSR: csr}},
	}}
	ir.Files[fc.Path] = fc
	return ir
}

func TestMergeIRsKeepsPerTestRecords(t *testing.T) {
	t.Run("2 つの shard を結合する順を入れ替えても、テストケースの一覧と関数の実行記録は同じになる", func(t *testing.T) {
		var forward, backward *model.CoverageIR
		var err error
		forward, err = MergeIRs([]*model.CoverageIR{perTestShard(1, "bbb", 2, "2026-12-01T00:00:00Z"), perTestShard(2, "aaa", 5, "2026-12-02T00:00:00Z")})
		testutil.NoError(t, err, "shard 1 → shard 2 の順の結合")
		backward, err = MergeIRs([]*model.CoverageIR{perTestShard(2, "aaa", 5, "2026-12-02T00:00:00Z"), perTestShard(1, "bbb", 2, "2026-12-01T00:00:00Z")})
		testutil.NoError(t, err, "shard 2 → shard 1 の順の結合")

		var forwardJSON, backwardJSON []byte
		forwardJSON, err = json.Marshal(forward)
		testutil.NoError(t, err, "結合結果の JSON への変換")
		backwardJSON, err = json.Marshal(backward)
		testutil.NoError(t, err, "結合結果の JSON への変換")
		testutil.Equal(t, string(forwardJSON), string(backwardJSON), "順を入れ替えた 2 つの結合結果")
	})

	t.Run("shard ごとに振ったテストケースの番号は、結合した一覧での番号へ振り直される", func(t *testing.T) {
		var merged *model.CoverageIR
		var err error
		merged, err = MergeIRs([]*model.CoverageIR{perTestShard(1, "bbb", 2, "2026-12-01T00:00:00Z"), perTestShard(2, "aaa", 5, "2026-12-02T00:00:00Z")})
		testutil.NoError(t, err, "2 つの shard の結合")

		testutil.Equal(t, merged.Tests[0].ID, "aaa", "結合した一覧の 0 番のテストケース")
		testutil.Equal(t, merged.Tests[1].ID, "bbb", "結合した一覧の 1 番のテストケース")
		testutil.DeepEqual(t, merged.Files["src/items.ts"].Functions[0].TestHits, []model.TestHit{{Test: 0, CSR: 5}, {Test: 1, CSR: 2}}, "結合した関数の実行記録")
		testutil.Equal(t, merged.Meta.CreatedAt, "2026-12-02T00:00:00Z", "結合したスナップショットの計測日時")
	})
}
