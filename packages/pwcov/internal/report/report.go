package report

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
)

// Options controls report generation.
type Options struct {
	OutputDir         string
	SourceRoot        string // Optional: used to embed source code lines in the HTML viewer
	Formats           []string
	GitHubStepSummary string // Optional path (e.g. $GITHUB_STEP_SUMMARY) to append Markdown summary
}

// SummaryPayload is the machine-readable coverage-summary.json structure.
type SummaryPayload struct {
	Overall             model.SummaryMetrics                         `json:"overall"`
	ByWorkspaceProject  map[string]model.SummaryMetrics              `json:"byWorkspaceProject"`
	ByPlaywrightProject map[string]model.SummaryMetrics              `json:"byPlaywrightProject"`
	Matrix              map[string]map[string]model.SummaryMetrics   `json:"matrix"` // [workspaceProject][playwrightProject]
	Files               map[string]FileSummaryEntry                  `json:"files"`
}

// FileSummaryEntry holds per-file metrics and WorkspaceProject ownership.
type FileSummaryEntry struct {
	WorkspaceProject string               `json:"workspaceProject"`
	Metrics          model.SummaryMetrics `json:"metrics"`
}

// Generate writes all requested report formats to opts.OutputDir.
func Generate(ir *model.CoverageIR, opts Options) error {
	if opts.OutputDir == "" {
		opts.OutputDir = "./coverage"
	}
	if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
		return err
	}

	formats := opts.Formats
	if len(formats) == 0 {
		formats = []string{"html", "markdown", "json", "lcov", "cobertura"}
	}

	for _, rawFmt := range formats {
		switch strings.ToLower(strings.TrimSpace(rawFmt)) {
		case "json":
			if err := WriteJSON(ir, opts.OutputDir); err != nil {
				return err
			}
		case "markdown", "md":
			md := RenderMarkdown(ir)
			if err := os.WriteFile(filepath.Join(opts.OutputDir, "coverage-summary.md"), []byte(md), 0o644); err != nil {
				return err
			}
			if opts.GitHubStepSummary != "" {
				f, err := os.OpenFile(opts.GitHubStepSummary, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
				if err == nil {
					_, _ = f.WriteString(md + "\n")
					_ = f.Close()
				}
			}
		case "lcov":
			lcov := RenderLCOV(ir)
			if err := os.WriteFile(filepath.Join(opts.OutputDir, "lcov.info"), []byte(lcov), 0o644); err != nil {
				return err
			}
		case "cobertura":
			xmlBytes, err := RenderCobertura(ir)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(opts.OutputDir, "cobertura-coverage.xml"), xmlBytes, 0o644); err != nil {
				return err
			}
		case "html":
			htmlStr, err := RenderHTML(ir, opts.SourceRoot)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(opts.OutputDir, "index.html"), []byte(htmlStr), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// BuildSummary computes overall, per-workspace-project, per-playwright-project, matrix, and per-file metrics.
func BuildSummary(ir *model.CoverageIR) SummaryPayload {
	payload := SummaryPayload{
		Overall:             ir.Summarize("", "", model.EnvAll),
		ByWorkspaceProject:  make(map[string]model.SummaryMetrics),
		ByPlaywrightProject: make(map[string]model.SummaryMetrics),
		Matrix:              make(map[string]map[string]model.SummaryMetrics),
		Files:               make(map[string]FileSummaryEntry, len(ir.Files)),
	}

	wsIDs := collectWorkspaceIDs(ir)
	for _, ws := range wsIDs {
		payload.ByWorkspaceProject[ws] = ir.Summarize(ws, "", model.EnvAll)
		payload.Matrix[ws] = make(map[string]model.SummaryMetrics)
		for _, pp := range ir.PlaywrightProjects {
			payload.Matrix[ws][pp] = ir.Summarize(ws, pp, model.EnvAll)
		}
	}
	for _, pp := range ir.PlaywrightProjects {
		payload.ByPlaywrightProject[pp] = ir.Summarize("", pp, model.EnvAll)
	}
	for _, path := range ir.SortedFilePaths() {
		fc := ir.Files[path]
		payload.Files[path] = FileSummaryEntry{
			WorkspaceProject: fc.WorkspaceProject,
			Metrics:          model.FileSummary(fc, "", model.EnvAll),
		}
	}
	return payload
}

// WriteJSON writes coverage-summary.json and coverage-final.json.
func WriteJSON(ir *model.CoverageIR, outDir string) error {
	summary := BuildSummary(ir)
	sumBytes, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "coverage-summary.json"), sumBytes, 0o644); err != nil {
		return err
	}
	irBytes, err := json.MarshalIndent(ir, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "coverage-final.json"), irBytes, 0o644)
}

// RenderMarkdown produces a GitHub Actions Job Summary / PR comment Markdown report.
func RenderMarkdown(ir *model.CoverageIR) string {
	summary := BuildSummary(ir)
	var b strings.Builder

	b.WriteString("## E2E Coverage Report\n\n")
	b.WriteString("### Overall Summary\n\n")
	b.WriteString("| Metric | Covered | Total | Coverage |\n")
	b.WriteString("| :--- | ---: | ---: | ---: |\n")
	b.WriteString(fmt.Sprintf("| **Lines** | %d | %d | %s **%.2f%%** |\n", summary.Overall.Lines.Covered, summary.Overall.Lines.Total, badgeEmoji(summary.Overall.Lines.Pct), summary.Overall.Lines.Pct))
	b.WriteString(fmt.Sprintf("| **Functions** | %d | %d | %s **%.2f%%** |\n", summary.Overall.Functions.Covered, summary.Overall.Functions.Total, badgeEmoji(summary.Overall.Functions.Pct), summary.Overall.Functions.Pct))
	b.WriteString(fmt.Sprintf("| **Branches** | %d | %d | %s **%.2f%%** |\n", summary.Overall.Branches.Covered, summary.Overall.Branches.Total, badgeEmoji(summary.Overall.Branches.Pct), summary.Overall.Branches.Pct))
	b.WriteString(fmt.Sprintf("\nFiles: **%d** total (**%d** untouched at 0%%)\n\n", summary.Overall.Files, summary.Overall.UntouchedFiles))

	wsIDs := collectWorkspaceIDs(ir)
	if len(wsIDs) > 0 {
		b.WriteString("### By Workspace Project\n\n")
		b.WriteString("| Workspace Project | Files (0%) | Lines | Functions | Branches |\n")
		b.WriteString("| :--- | ---: | ---: | ---: | ---: |\n")
		for _, ws := range wsIDs {
			m := summary.ByWorkspaceProject[ws]
			b.WriteString(fmt.Sprintf("| `%s` | %d (%d) | %.2f%% (%d/%d) | %.2f%% (%d/%d) | %.2f%% (%d/%d) |\n",
				ws, m.Files, m.UntouchedFiles,
				m.Lines.Pct, m.Lines.Covered, m.Lines.Total,
				m.Functions.Pct, m.Functions.Covered, m.Functions.Total,
				m.Branches.Pct, m.Branches.Covered, m.Branches.Total,
			))
		}
		b.WriteString("\n")
	}

	if len(ir.PlaywrightProjects) > 0 {
		b.WriteString("### By Playwright Project\n\n")
		b.WriteString("| Playwright Project | Lines | Functions | Branches |\n")
		b.WriteString("| :--- | ---: | ---: | ---: |\n")
		for _, pp := range ir.PlaywrightProjects {
			m := summary.ByPlaywrightProject[pp]
			b.WriteString(fmt.Sprintf("| `%s` | %.2f%% (%d/%d) | %.2f%% (%d/%d) | %.2f%% (%d/%d) |\n",
				pp,
				m.Lines.Pct, m.Lines.Covered, m.Lines.Total,
				m.Functions.Pct, m.Functions.Covered, m.Functions.Total,
				m.Branches.Pct, m.Branches.Covered, m.Branches.Total,
			))
		}
		b.WriteString("\n")
	}

	// Collapsible lowest coverage / untouched files section.
	type fileRank struct {
		path string
		m    model.SummaryMetrics
	}
	ranked := make([]fileRank, 0, len(ir.Files))
	for _, p := range ir.SortedFilePaths() {
		ranked = append(ranked, fileRank{path: p, m: summary.Files[p].Metrics})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].m.Lines.Pct != ranked[j].m.Lines.Pct {
			return ranked[i].m.Lines.Pct < ranked[j].m.Lines.Pct
		}
		return ranked[i].path < ranked[j].path
	})
	limit := len(ranked)
	if limit > 20 {
		limit = 20
	}
	if limit > 0 {
		b.WriteString("<details>\n<summary>Lowest Coverage Files (top 20)</summary>\n\n")
		b.WriteString("| File | Lines | Functions | Branches |\n")
		b.WriteString("| :--- | ---: | ---: | ---: |\n")
		for _, r := range ranked[:limit] {
			b.WriteString(fmt.Sprintf("| `%s` | %.1f%% (%d/%d) | %.1f%% (%d/%d) | %.1f%% (%d/%d) |\n",
				r.path,
				r.m.Lines.Pct, r.m.Lines.Covered, r.m.Lines.Total,
				r.m.Functions.Pct, r.m.Functions.Covered, r.m.Functions.Total,
				r.m.Branches.Pct, r.m.Branches.Covered, r.m.Branches.Total,
			))
		}
		b.WriteString("\n</details>\n")
	}

	return b.String()
}

// RenderLCOV outputs standard LCOV tracefile format across all files (CSR+SSR merged).
func RenderLCOV(ir *model.CoverageIR) string {
	var b strings.Builder
	for _, path := range ir.SortedFilePaths() {
		fc := ir.Files[path]
		b.WriteString("TN:\n")
		b.WriteString("SF:" + path + "\n")

		fnHit := 0
		for _, fn := range fc.Functions {
			b.WriteString(fmt.Sprintf("FN:%d,%s\n", fn.StartLine, fn.Name))
		}
		for _, fn := range fc.Functions {
			c := fn.Counts.CountFor("", model.EnvAll)
			if c > 0 {
				fnHit++
			}
			b.WriteString(fmt.Sprintf("FNDA:%d,%s\n", c, fn.Name))
		}
		b.WriteString(fmt.Sprintf("FNF:%d\n", len(fc.Functions)))
		b.WriteString(fmt.Sprintf("FNH:%d\n", fnHit))

		brHit := 0
		for _, br := range fc.Branches {
			c := br.Counts.CountFor("", model.EnvAll)
			if c > 0 {
				brHit++
			}
			b.WriteString(fmt.Sprintf("BRDA:%d,%d,%d,%d\n", br.StartLine, br.ID, br.Arm, c))
		}
		b.WriteString(fmt.Sprintf("BRF:%d\n", len(fc.Branches)))
		b.WriteString(fmt.Sprintf("BRH:%d\n", brHit))

		lineNums := make([]int, 0, len(fc.Lines))
		for ln := range fc.Lines {
			lineNums = append(lineNums, ln)
		}
		sort.Ints(lineNums)
		lineHit := 0
		for _, ln := range lineNums {
			c := fc.Lines[ln].CountFor("", model.EnvAll)
			if c > 0 {
				lineHit++
			}
			b.WriteString(fmt.Sprintf("DA:%d,%d\n", ln, c))
		}
		b.WriteString(fmt.Sprintf("LF:%d\n", len(lineNums)))
		b.WriteString(fmt.Sprintf("LH:%d\n", lineHit))
		b.WriteString("end_of_record\n")
	}
	return b.String()
}

type coberturaRoot struct {
	XMLName      xml.Name           `xml:"coverage"`
	LineRate     string             `xml:"line-rate,attr"`
	BranchRate   string             `xml:"branch-rate,attr"`
	LinesValid   int                `xml:"lines-valid,attr"`
	LinesCovered int                `xml:"lines-covered,attr"`
	BranchesVal  int                `xml:"branches-valid,attr"`
	BranchesCov  int                `xml:"branches-covered,attr"`
	Packages     []coberturaPackage `xml:"packages>package"`
}

type coberturaPackage struct {
	Name       string           `xml:"name,attr"`
	LineRate   string           `xml:"line-rate,attr"`
	BranchRate string           `xml:"branch-rate,attr"`
	Classes    []coberturaClass `xml:"classes>class"`
}

type coberturaClass struct {
	Name       string          `xml:"name,attr"`
	Filename   string          `xml:"filename,attr"`
	LineRate   string          `xml:"line-rate,attr"`
	BranchRate string          `xml:"branch-rate,attr"`
	Lines      []coberturaLine `xml:"lines>line"`
}

type coberturaLine struct {
	Number int    `xml:"number,attr"`
	Hits   uint64 `xml:"hits,attr"`
}

// RenderCobertura outputs Cobertura XML grouped by WorkspaceProject.
func RenderCobertura(ir *model.CoverageIR) ([]byte, error) {
	overall := ir.Summarize("", "", model.EnvAll)
	wsIDs := collectWorkspaceIDs(ir)

	pkgs := make([]coberturaPackage, 0, len(wsIDs))
	for _, ws := range wsIDs {
		wsSum := ir.Summarize(ws, "", model.EnvAll)
		pkg := coberturaPackage{
			Name:       ws,
			LineRate:   fmt.Sprintf("%.4f", wsSum.Lines.Pct/100.0),
			BranchRate: fmt.Sprintf("%.4f", wsSum.Branches.Pct/100.0),
		}
		for _, p := range ir.SortedFilePaths() {
			fc := ir.Files[p]
			if fc.WorkspaceProject != ws {
				continue
			}
			fs := model.FileSummary(fc, "", model.EnvAll)
			lineNums := make([]int, 0, len(fc.Lines))
			for ln := range fc.Lines {
				lineNums = append(lineNums, ln)
			}
			sort.Ints(lineNums)
			lines := make([]coberturaLine, 0, len(lineNums))
			for _, ln := range lineNums {
				lines = append(lines, coberturaLine{
					Number: ln,
					Hits:   fc.Lines[ln].CountFor("", model.EnvAll),
				})
			}
			pkg.Classes = append(pkg.Classes, coberturaClass{
				Name:       filepath.Base(p),
				Filename:   p,
				LineRate:   fmt.Sprintf("%.4f", fs.Lines.Pct/100.0),
				BranchRate: fmt.Sprintf("%.4f", fs.Branches.Pct/100.0),
				Lines:      lines,
			})
		}
		pkgs = append(pkgs, pkg)
	}

	root := coberturaRoot{
		LineRate:     fmt.Sprintf("%.4f", overall.Lines.Pct/100.0),
		BranchRate:   fmt.Sprintf("%.4f", overall.Branches.Pct/100.0),
		LinesValid:   overall.Lines.Total,
		LinesCovered: overall.Lines.Covered,
		BranchesVal:  overall.Branches.Total,
		BranchesCov:  overall.Branches.Covered,
		Packages:     pkgs,
	}

	body, err := xml.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), body...), nil
}

func collectWorkspaceIDs(ir *model.CoverageIR) []string {
	seen := make(map[string]bool)
	var ids []string
	for _, wp := range ir.WorkspaceProjects {
		if !seen[wp.ID] {
			seen[wp.ID] = true
			ids = append(ids, wp.ID)
		}
	}
	for _, fc := range ir.Files {
		id := fc.WorkspaceProject
		if id == "" {
			id = "root"
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func badgeEmoji(pct float64) string {
	switch {
	case pct >= 80:
		return "🟢"
	case pct >= 50:
		return "🟡"
	default:
		return "🔴"
	}
}
