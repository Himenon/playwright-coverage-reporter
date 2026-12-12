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

	for _, sh := range shards {
		if sh == nil {
			continue
		}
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
			mergeFileCoverage(dst, fc)
		}
	}

	// Deterministic ordering for WorkspaceProjects and PlaywrightProjects.
	sort.Slice(merged.WorkspaceProjects, func(i, j int) bool {
		return merged.WorkspaceProjects[i].ID < merged.WorkspaceProjects[j].ID
	})
	sort.Strings(merged.PlaywrightProjects)
	return merged, nil
}

func mergeFileCoverage(dst, src *model.FileCoverage) {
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

// MergeGlob loads all matching shard IR files and merges them deterministically.
func MergeGlob(patterns []string) (*model.CoverageIR, error) {
	var paths []string
	for _, pat := range patterns {
		matches, err := filepath.Glob(pat)
		if err != nil {
			return nil, fmt.Errorf("invalid glob %q: %w", pat, err)
		}
		for _, m := range matches {
			if !slices.Contains(paths, m) {
				paths = append(paths, m)
			}
		}
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, fmt.Errorf("no shard files matched patterns %v", patterns)
	}

	shards := make([]*model.CoverageIR, 0, len(paths))
	for _, p := range paths {
		ir, err := ReadIR(p)
		if err != nil {
			return nil, fmt.Errorf("failed to read shard %q: %w", p, err)
		}
		shards = append(shards, ir)
	}
	return MergeIRs(shards)
}
