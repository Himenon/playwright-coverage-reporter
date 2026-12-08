package shard

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
)

func TestShardRoundTripAndOrderIndependentMerge(t *testing.T) {
	tmp := t.TempDir()

	shard1 := model.NewCoverageIR("/repo")
	shard1.Shard = &model.ShardInfo{Index: 1, Total: 2}
	shard1.WorkspaceProjects = []model.WorkspaceProject{{ID: "@acme/web", Name: "@acme/web", Root: "apps/web"}}
	shard1.RegisterPlaywrightProject("Desktop Chrome")
	f1 := model.NewFileCoverage("apps/web/src/page.tsx", "@acme/web", "sha256:aaa")
	f1.Lines[1] = model.ProjectCounts{"Desktop Chrome": {CSR: 2, SSR: 1}}
	f1.Lines[2] = model.ProjectCounts{}
	f1.Functions = []model.FunctionCoverage{{
		Name: "Page", StartLine: 1, EndLine: 2,
		Counts: model.ProjectCounts{"Desktop Chrome": {CSR: 2, SSR: 1}},
	}}
	shard1.Files[f1.Path] = f1

	shard2 := model.NewCoverageIR("/repo")
	shard2.Shard = &model.ShardInfo{Index: 2, Total: 2}
	shard2.WorkspaceProjects = []model.WorkspaceProject{
		{ID: "@acme/web", Name: "@acme/web", Root: "apps/web"},
		{ID: "@acme/ui", Name: "@acme/ui", Root: "packages/ui"},
	}
	shard2.RegisterPlaywrightProject("Mobile Chrome")
	f2 := model.NewFileCoverage("apps/web/src/page.tsx", "@acme/web", "sha256:aaa")
	f2.Lines[1] = model.ProjectCounts{"Mobile Chrome": {CSR: 3, SSR: 1}}
	f2.Lines[2] = model.ProjectCounts{"Mobile Chrome": {CSR: 1, SSR: 0}}
	f2.Functions = []model.FunctionCoverage{{
		Name: "Page", StartLine: 1, EndLine: 2,
		Counts: model.ProjectCounts{"Mobile Chrome": {CSR: 3, SSR: 1}},
	}}
	shard2.Files[f2.Path] = f2

	// Untouched 0% file in shard 2
	untouched := model.NewFileCoverage("packages/ui/src/Unused.tsx", "@acme/ui", "sha256:bbb")
	untouched.Lines[1] = model.ProjectCounts{}
	shard2.Files[untouched.Path] = untouched

	p1 := filepath.Join(tmp, "shard-1-of-2.cov.gz")
	p2 := filepath.Join(tmp, "shard-2-of-2.cov.gz")
	if err := WriteIR(p1, shard1); err != nil {
		t.Fatal(err)
	}
	if err := WriteIR(p2, shard2); err != nil {
		t.Fatal(err)
	}

	r1, err := ReadIR(p1)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := ReadIR(p2)
	if err != nil {
		t.Fatal(err)
	}

	mAB, err := MergeIRs([]*model.CoverageIR{r1, r2})
	if err != nil {
		t.Fatal(err)
	}
	mBA, err := MergeIRs([]*model.CoverageIR{r2, r1})
	if err != nil {
		t.Fatal(err)
	}

	// Verify commutativity & determinism: JSON serialization must be byte-for-byte identical.
	bAB, _ := json.Marshal(mAB)
	bBA, _ := json.Marshal(mBA)
	if string(bAB) != string(bBA) {
		t.Fatalf("MergeIRs is not order-independent!\nAB=%s\nBA=%s", string(bAB), string(bBA))
	}

	// Verify combined scores include untouched 0% file:
	// apps/web/src/page.tsx: 2/2 lines covered; packages/ui/src/Unused.tsx: 0/1 lines covered => 2/3 overall.
	overall := mAB.Summarize("", "", model.EnvAll)
	if overall.Lines.Covered != 2 || overall.Lines.Total != 3 || overall.UntouchedFiles != 1 {
		t.Fatalf("unexpected merged summary: %+v", overall)
	}
}
