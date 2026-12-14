package shard

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// WriteIR serializes a CoverageIR into a gzip-compressed (.cov.gz) artifact file.
func WriteIR(path string, ir *model.CoverageIR) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(gz)
	if err := enc.Encode(ir); err != nil {
		_ = gz.Close()
		return err
	}
	return gz.Close()
}

// ReadIR reads a gzip-compressed (.cov.gz) or plain JSON CoverageIR file.
func ReadIR(path string) (*model.CoverageIR, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var magic [2]byte
	if _, err := f.Read(magic[:]); err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, err
	}

	var ir model.CoverageIR
	if magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		if err := json.NewDecoder(gz).Decode(&ir); err != nil {
			return nil, err
		}
	} else {
		if err := json.NewDecoder(f).Decode(&ir); err != nil {
			return nil, err
		}
	}

	if ir.SchemaVersion != model.SchemaVersion {
		return nil, fmt.Errorf("IR schema version %d is not supported by this pwcov (version %d): every shard must be written by the same @himenon/playwright-coverage-reporter version, so re-run the tests that wrote it", ir.SchemaVersion, model.SchemaVersion)
	}
	if ir.Files == nil {
		ir.Files = make(map[string]*model.FileCoverage)
	}
	return &ir, nil
}

// MergeIRs combines multiple shard CoverageIRs into one deterministic CoverageIR.
// The operation is commutative and associative: Merge(A, B) == Merge(B, A).
func MergeIRs(shards []*model.CoverageIR) (*model.CoverageIR, error) {
	if len(shards) == 0 {
		return model.NewCoverageIR(""), nil
	}

	merged := model.NewCoverageIR(shards[0].MonorepoRoot)
	merged.GitCommit = shards[0].GitCommit

	wsSeen := make(map[string]bool)

	// Per-test records: the merged test table is the ID-sorted union of all shards, and each
	// shard-local test index in FunctionCoverage.TestHits is rewritten to the merged index.
	mergedTests, testRemaps := mergeTestTables(shards)
	merged.Tests = mergedTests

	for shardIdx, sh := range shards {
		if sh == nil {
			continue
		}
		merged.RouteDefs = model.MergeRouteDefs(merged.RouteDefs, sh.RouteDefs)
		merged.Meta = mergeMeta(merged.Meta, sh.Meta)
		if merged.MonorepoRoot == "" && sh.MonorepoRoot != "" {
			merged.MonorepoRoot = sh.MonorepoRoot
		}
		if merged.GitCommit == "" && sh.GitCommit != "" {
			merged.GitCommit = sh.GitCommit
		}
		for _, wp := range sh.WorkspaceProjects {
			if !wsSeen[wp.ID] {
				wsSeen[wp.ID] = true
				merged.WorkspaceProjects = append(merged.WorkspaceProjects, wp)
			}
		}
		for _, pp := range sh.PlaywrightProjects {
			merged.RegisterPlaywrightProject(pp)
		}

		for relPath, fc := range sh.Files {
			dst, ok := merged.Files[relPath]
			if !ok {
				dst = model.NewFileCoverage(relPath, fc.WorkspaceProject, fc.SourceHash)
				merged.Files[relPath] = dst
			}
			mergeFileCoverage(dst, fc, testRemaps[shardIdx])
		}
	}

	// Deterministic ordering for WorkspaceProjects and PlaywrightProjects.
	sort.Slice(merged.WorkspaceProjects, func(i, j int) bool {
		return merged.WorkspaceProjects[i].ID < merged.WorkspaceProjects[j].ID
	})
	sort.Strings(merged.PlaywrightProjects)
	return merged, nil
}

// mergeTestTables builds the ID-sorted union of every shard's test cases and, per shard,
// the mapping from the shard-local test index to the merged index.
func mergeTestTables(shards []*model.CoverageIR) ([]model.TestCase, [][]int) {
	byID := make(map[string]model.TestCase)
	for _, sh := range shards {
		if sh == nil {
			continue
		}
		for _, tc := range sh.Tests {
			if cur, ok := byID[tc.ID]; ok {
				byID[tc.ID] = model.MergeTestCase(cur, tc)
			} else {
				byID[tc.ID] = model.MergeTestCase(model.TestCase{ID: tc.ID}, tc)
			}
		}
	}
	remaps := make([][]int, len(shards))
	if len(byID) == 0 {
		return nil, remaps
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	index := make(map[string]int, len(ids))
	tests := make([]model.TestCase, 0, len(ids))
	for i, id := range ids {
		index[id] = i
		tests = append(tests, byID[id])
	}
	for i, sh := range shards {
		if sh == nil {
			continue
		}
		remap := make([]int, len(sh.Tests))
		for j, tc := range sh.Tests {
			remap[j] = index[tc.ID]
		}
		remaps[i] = remap
	}
	return tests, remaps
}

// mergeMeta combines snapshot metadata commutatively: the later createdAt wins, the other
// fields take the lexicographically larger non-empty value, and glob lists are unioned.
func mergeMeta(a, b *model.SnapshotMeta) *model.SnapshotMeta {
	if b == nil {
		return a
	}
	if a == nil {
		cp := *b
		cp.Include = sortedUnion(nil, b.Include)
		cp.Exclude = sortedUnion(nil, b.Exclude)
		cp.Collection = unionStringMap(nil, b.Collection)
		return &cp
	}
	out := &model.SnapshotMeta{
		CreatedAt:      maxString(a.CreatedAt, b.CreatedAt),
		ToolVersion:    maxString(a.ToolVersion, b.ToolVersion),
		TestsGitCommit: maxString(a.TestsGitCommit, b.TestsGitCommit),
		Include:        sortedUnion(a.Include, b.Include),
		Exclude:        sortedUnion(a.Exclude, b.Exclude),
		Collection:     unionStringMap(a.Collection, b.Collection),
	}
	return out
}

func maxString(a, b string) string {
	if b > a {
		return b
	}
	return a
}

func sortedUnion(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, s := range list {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func unionStringMap(a, b map[string]string) map[string]string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make(map[string]string, len(a)+len(b))
	for _, m := range []map[string]string{a, b} {
		for k, v := range m {
			if cur, ok := out[k]; !ok || v > cur {
				out[k] = v
			}
		}
	}
	return out
}

func remapTestHits(hits []model.TestHit, remap []int) []model.TestHit {
	if len(hits) == 0 {
		return nil
	}
	out := make([]model.TestHit, 0, len(hits))
	for _, h := range hits {
		if h.Test < 0 || h.Test >= len(remap) {
			continue
		}
		out = append(out, model.TestHit{Test: remap[h.Test], CSR: h.CSR, SSR: h.SSR})
	}
	return out
}

func mergeFileCoverage(dst, src *model.FileCoverage, testRemap []int) {
	if dst.WorkspaceProject == "" {
		dst.WorkspaceProject = src.WorkspaceProject
	}
	if dst.SourceHash == "" {
		dst.SourceHash = src.SourceHash
	}

	for lineNum, pc := range src.Lines {
		if dst.Lines[lineNum] == nil {
			dst.Lines[lineNum] = model.ProjectCounts{}
		}
		dst.Lines[lineNum].Merge(pc)
	}

	// Merge Functions by (Name, StartLine, StartCol, EndLine, EndCol).
	type fnKey struct {
		name                             string
		startLine, startCol, endLine, endCol int
	}
	fnIndex := make(map[fnKey]int, len(dst.Functions))
	for i, fn := range dst.Functions {
		fnIndex[fnKey{fn.Name, fn.StartLine, fn.StartCol, fn.EndLine, fn.EndCol}] = i
	}
	for _, fn := range src.Functions {
		k := fnKey{fn.Name, fn.StartLine, fn.StartCol, fn.EndLine, fn.EndCol}
		if idx, ok := fnIndex[k]; ok {
			if dst.Functions[idx].Counts == nil {
				dst.Functions[idx].Counts = model.ProjectCounts{}
			}
			dst.Functions[idx].DeclLine = dst.Functions[idx].DeclLine || fn.DeclLine
			dst.Functions[idx].Counts.Merge(fn.Counts)
			if len(fn.TestHits) > 0 {
				dst.Functions[idx].TestHits = model.MergeTestHits(dst.Functions[idx].TestHits, remapTestHits(fn.TestHits, testRemap))
			}
		} else {
			fnIndex[k] = len(dst.Functions)
			dst.Functions = append(dst.Functions, model.FunctionCoverage{
				Name:      fn.Name,
				StartLine: fn.StartLine,
				StartCol:  fn.StartCol,
				EndLine:   fn.EndLine,
				EndCol:    fn.EndCol,
				DeclLine:  fn.DeclLine,
				Counts:    fn.Counts.Clone(),
				TestHits:  model.CompactTestHits(remapTestHits(fn.TestHits, testRemap)),
			})
		}
	}
	sort.Slice(dst.Functions, func(i, j int) bool {
		if dst.Functions[i].StartLine != dst.Functions[j].StartLine {
			return dst.Functions[i].StartLine < dst.Functions[j].StartLine
		}
		if dst.Functions[i].StartCol != dst.Functions[j].StartCol {
			return dst.Functions[i].StartCol < dst.Functions[j].StartCol
		}
		return dst.Functions[i].Name < dst.Functions[j].Name
	})

	// Merge Branches by (ID, Arm, StartLine, StartCol, EndLine, EndCol).
	type brKey struct {
		id, arm, startLine, startCol, endLine, endCol int
	}
	brIndex := make(map[brKey]int, len(dst.Branches))
	for i, br := range dst.Branches {
		brIndex[brKey{br.ID, br.Arm, br.StartLine, br.StartCol, br.EndLine, br.EndCol}] = i
	}
	for _, br := range src.Branches {
		k := brKey{br.ID, br.Arm, br.StartLine, br.StartCol, br.EndLine, br.EndCol}
		if idx, ok := brIndex[k]; ok {
			if dst.Branches[idx].Counts == nil {
				dst.Branches[idx].Counts = model.ProjectCounts{}
			}
			dst.Branches[idx].Counts.Merge(br.Counts)
		} else {
			brIndex[k] = len(dst.Branches)
			dst.Branches = append(dst.Branches, model.BranchCoverage{
				ID:        br.ID,
				Arm:       br.Arm,
				StartLine: br.StartLine,
				StartCol:  br.StartCol,
				EndLine:   br.EndLine,
				EndCol:    br.EndCol,
				Counts:    br.Counts.Clone(),
			})
		}
	}
	sort.Slice(dst.Branches, func(i, j int) bool {
		if dst.Branches[i].StartLine != dst.Branches[j].StartLine {
			return dst.Branches[i].StartLine < dst.Branches[j].StartLine
		}
		if dst.Branches[i].ID != dst.Branches[j].ID {
			return dst.Branches[i].ID < dst.Branches[j].ID
		}
		return dst.Branches[i].Arm < dst.Branches[j].Arm
	})
}

// ReadGlob loads all shard IR files matching patterns in sorted path order.
func ReadGlob(patterns []string) ([]*model.CoverageIR, []string, error) {
	var paths []string
	for _, pat := range patterns {
		matches, err := filepath.Glob(pat)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid glob %q: %w", pat, err)
		}
		for _, m := range matches {
			if !slices.Contains(paths, m) {
				paths = append(paths, m)
			}
		}
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, nil, fmt.Errorf("no shard files matched patterns %v", patterns)
	}

	shards := make([]*model.CoverageIR, 0, len(paths))
	for _, p := range paths {
		ir, err := ReadIR(p)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read shard %q: %w", p, err)
		}
		shards = append(shards, ir)
	}
	return shards, paths, nil
}

// MergeGlob loads all matching shard IR files and merges them deterministically.
func MergeGlob(patterns []string) (*model.CoverageIR, error) {
	shards, _, err := ReadGlob(patterns)
	if err != nil {
		return nil, err
	}
	return MergeIRs(shards)
}
