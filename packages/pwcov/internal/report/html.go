package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
)

type htmlReportData struct {
	IR      *model.CoverageIR `json:"ir"`
	Sources map[string]string `json:"sources"`
}

// RenderHTML generates a self-contained, zero-dependency interactive SPA HTML coverage report.
func RenderHTML(ir *model.CoverageIR, sourceRoot string) (string, error) {
	sources := make(map[string]string)
	if sourceRoot != "" {
		for _, relPath := range ir.SortedFilePaths() {
			full := filepath.Join(sourceRoot, filepath.FromSlash(relPath))
			if data, err := os.ReadFile(full); err == nil {
				sources[relPath] = string(data)
			}
		}
	}

	payload, err := json.Marshal(htmlReportData{
		IR:      ir,
		Sources: sources,
	})
	if err != nil {
		return "", err
	}
	// Prevent accidental </script> termination inside embedded JSON.
	safeJSON := strings.ReplaceAll(string(payload), "</", `<\/`)

	return strings.Replace(htmlTemplate, "__PWCOV_DATA__", safeJSON, 1), nil
}

const htmlTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>pwcov — E2E Coverage Report</title>
<style>
  :root {
    --bg: #0d1117; --panel: #161b22; --border: #30363d; --text: #e6edf3; --muted: #8b949e;
    --green: #2ea043; --green-bg: rgba(46,160,67,0.16);
    --yellow: #d29922; --yellow-bg: rgba(210,153,34,0.16);
    --red: #f85149; --red-bg: rgba(248,81,73,0.16);
    --accent: #58a6ff;
  }
  * { box-sizing: border-box; }
  body { margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; background: var(--bg); color: var(--text); }
  header { padding: 16px 24px; border-bottom: 1px solid var(--border); background: var(--panel); display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; }
  header h1 { margin: 0; font-size: 18px; letter-spacing: -0.01em; }
  .filters { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
  select, input[type="search"] { background: var(--bg); color: var(--text); border: 1px solid var(--border); border-radius: 6px; padding: 6px 10px; font-size: 13px; }
  main { max-width: 1320px; margin: 0 auto; padding: 20px 24px; }
  .cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 14px; margin-bottom: 20px; }
  .card { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; padding: 14px 16px; }
  .card .label { font-size: 12px; color: var(--muted); text-transform: uppercase; letter-spacing: 0.04em; }
  .card .value { font-size: 26px; font-weight: 700; margin: 4px 0; }
  .card .sub { font-size: 12px; color: var(--muted); }
  .bar { height: 6px; border-radius: 3px; background: #21262d; overflow: hidden; margin-top: 8px; }
  .bar > span { display: block; height: 100%; }
  .high { color: var(--green); } .bar-high { background: var(--green); }
  .med { color: var(--yellow); } .bar-med { background: var(--yellow); }
  .low { color: var(--red); } .bar-low { background: var(--red); }
  .tabs { display: flex; gap: 8px; border-bottom: 1px solid var(--border); margin-bottom: 16px; }
  .tab { background: transparent; border: none; color: var(--muted); padding: 10px 14px; cursor: pointer; font-size: 14px; border-bottom: 2px solid transparent; }
  .tab.active { color: var(--text); border-bottom-color: var(--accent); font-weight: 600; }
  .toolbar { display: flex; flex-wrap: wrap; gap: 12px; align-items: center; margin-bottom: 12px; }
  .toolbar label { font-size: 13px; color: var(--muted); display: flex; align-items: center; gap: 6px; cursor: pointer; }
  table { width: 100%; border-collapse: collapse; background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; font-size: 13px; }
  th, td { padding: 10px 12px; text-align: left; border-bottom: 1px solid var(--border); }
  th { color: var(--muted); font-weight: 600; background: #1c2128; }
  tr:hover td { background: rgba(88,166,255,0.06); }
  .num { text-align: right; font-variant-numeric: tabular-nums; }
  .file-link { color: var(--accent); cursor: pointer; text-decoration: none; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  .file-link:hover { text-decoration: underline; }
  .pill { display: inline-block; padding: 2px 7px; border-radius: 999px; font-size: 11px; font-weight: 600; background: #21262d; color: var(--muted); }
  .code-panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
  .code-header { padding: 12px 16px; border-bottom: 1px solid var(--border); display: flex; justify-content: space-between; align-items: center; }
  .back-btn { background: #21262d; color: var(--text); border: 1px solid var(--border); border-radius: 6px; padding: 5px 10px; cursor: pointer; font-size: 12px; }
  .code-table { width: 100%; border-collapse: collapse; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
  .code-table td { padding: 2px 8px; border-bottom: none; white-space: pre; }
  .ln { color: var(--muted); text-align: right; width: 48px; user-select: none; border-right: 1px solid var(--border); }
  .hits { width: 92px; text-align: right; user-select: none; border-right: 1px solid var(--border); font-size: 11px; }
  .line-hit { background: var(--green-bg); }
  .line-miss { background: var(--red-bg); }
  .env-badge { font-size: 10px; padding: 1px 4px; border-radius: 4px; margin-left: 4px; background: #21262d; color: var(--accent); }
</style>
</head>
<body>
<header>
  <h1>pwcov — E2E Coverage Report</h1>
  <div class="filters">
    <select id="wsFilter"></select>
    <select id="pwFilter"></select>
    <select id="envFilter">
      <option value="all">Runtime: All (CSR + SSR)</option>
      <option value="csr">Runtime: CSR Only</option>
      <option value="ssr">Runtime: SSR Only</option>
    </select>
  </div>
</header>
<main>
  <section class="cards" id="cards"></section>
  <div class="tabs">
    <button class="tab active" data-tab="files">Files</button>
    <button class="tab" data-tab="workspace">Workspace Projects</button>
    <button class="tab" data-tab="matrix">Playwright Projects Matrix</button>
  </div>
  <section id="view"></section>
</main>
<script>
const DATA = __PWCOV_DATA__;
const IR = DATA.ir;
const SOURCES = DATA.sources || {};

const state = { ws: "", pw: "", env: "all", tab: "files", search: "", untouchedOnly: false, selectedFile: null };

function countFor(pc, pw, env) {
  if (!pc) return 0;
  const pick = (c) => !c ? 0 : (env === "csr" ? (c.csr || 0) : env === "ssr" ? (c.ssr || 0) : (c.csr || 0) + (c.ssr || 0));
  if (pw) return pick(pc[pw]);
  let sum = 0;
  for (const k of Object.keys(pc)) sum += pick(pc[k]);
  return sum;
}

function envLabel(pc, pw) {
  if (!pc) return "";
  let csr = 0, ssr = 0;
  const keys = pw ? [pw] : Object.keys(pc);
  for (const k of keys) {
    if (pc[k]) { csr += pc[k].csr || 0; ssr += pc[k].ssr || 0; }
  }
  if (csr > 0 && ssr > 0) return "C+S";
  if (csr > 0) return "CSR";
  if (ssr > 0) return "SSR";
  return "";
}

function fileMetrics(fc, pw, env) {
  const lines = fc.lines || {};
  const lineKeys = Object.keys(lines);
  let lCov = 0;
  for (const k of lineKeys) if (countFor(lines[k], pw, env) > 0) lCov++;
  const funcs = fc.functions || [];
  let fCov = 0;
  for (const fn of funcs) if (countFor(fn.counts, pw, env) > 0) fCov++;
  const branches = fc.branches || [];
  let bCov = 0;
  for (const br of branches) if (countFor(br.counts, pw, env) > 0) bCov++;
  const untouched = (lCov === 0 && fCov === 0 && bCov === 0 && (lineKeys.length + funcs.length + branches.length > 0)) ? 1 : 0;
  return {
    lines: { covered: lCov, total: lineKeys.length, pct: lineKeys.length ? lCov / lineKeys.length * 100 : 100 },
    functions: { covered: fCov, total: funcs.length, pct: funcs.length ? fCov / funcs.length * 100 : 100 },
    branches: { covered: bCov, total: branches.length, pct: branches.length ? bCov / branches.length * 100 : 100 },
    untouched
  };
}

function aggregate(ws, pw, env) {
  let lC = 0, lT = 0, fC = 0, fT = 0, bC = 0, bT = 0, files = 0, untouched = 0;
  for (const p of Object.keys(IR.files || {})) {
    const fc = IR.files[p];
    if (ws && fc.workspaceProject !== ws) continue;
    const m = fileMetrics(fc, pw, env);
    lC += m.lines.covered; lT += m.lines.total;
    fC += m.functions.covered; fT += m.functions.total;
    bC += m.branches.covered; bT += m.branches.total;
    files++; untouched += m.untouched;
  }
  return {
    lines: { covered: lC, total: lT, pct: lT ? lC / lT * 100 : 100 },
    functions: { covered: fC, total: fT, pct: fT ? fC / fT * 100 : 100 },
    branches: { covered: bC, total: bT, pct: bT ? bC / bT * 100 : 100 },
    files, untouched
  };
}

function tier(pct) { return pct >= 80 ? "high" : pct >= 50 ? "med" : "low"; }
function esc(s) { return String(s).replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/>/g,"&gt;").replace(/"/g,"&quot;"); }

function getWorkspaceList() {
  const set = new Set((IR.workspaceProjects || []).map(w => w.id));
  for (const p of Object.keys(IR.files || {})) set.add(IR.files[p].workspaceProject || "root");
  return Array.from(set).sort();
}

function initFilters() {
  const wsSel = document.getElementById("wsFilter");
  const wsList = getWorkspaceList();
  wsSel.innerHTML = '<option value="">Workspace: All Projects</option>' + wsList.map(w => '<option value="'+esc(w)+'">Workspace: '+esc(w)+'</option>').join("");
  wsSel.onchange = () => { state.ws = wsSel.value; state.selectedFile = null; render(); };

  const pwSel = document.getElementById("pwFilter");
  const pwList = IR.playwrightProjects || [];
  pwSel.innerHTML = '<option value="">Playwright: All Projects</option>' + pwList.map(p => '<option value="'+esc(p)+'">Playwright: '+esc(p)+'</option>').join("");
  pwSel.onchange = () => { state.pw = pwSel.value; render(); };

  const envSel = document.getElementById("envFilter");
  envSel.onchange = () => { state.env = envSel.value; render(); };

  document.querySelectorAll(".tab").forEach(btn => {
    btn.onclick = () => {
      document.querySelectorAll(".tab").forEach(b => b.classList.remove("active"));
      btn.classList.add("active");
      state.tab = btn.dataset.tab;
      state.selectedFile = null;
      render();
    };
  });
}

function renderCards() {
  const m = aggregate(state.ws, state.pw, state.env);
  const mkCard = (label, metric) => {
    const t = tier(metric.pct);
    return '<div class="card"><div class="label">'+label+'</div><div class="value '+t+'">'+metric.pct.toFixed(2)+'%</div><div class="sub">'+metric.covered+' / '+metric.total+'</div><div class="bar"><span class="bar-'+t+'" style="width:'+metric.pct.toFixed(1)+'%"></span></div></div>';
  };
  document.getElementById("cards").innerHTML =
    mkCard("Lines", m.lines) +
    mkCard("Functions", m.functions) +
    mkCard("Branches", m.branches) +
    '<div class="card"><div class="label">Files</div><div class="value">'+m.files+'</div><div class="sub">'+m.untouched+' untouched (0%)</div></div>';
}

function renderFileDetail(path) {
  const fc = IR.files[path];
  const src = SOURCES[path];
  const lines = src ? src.split("\n") : [];
  const lineMap = fc.lines || {};
  const maxLine = Math.max(lines.length, ...Object.keys(lineMap).map(Number), 0);

  let rows = "";
  for (let i = 1; i <= maxLine; i++) {
    const pc = lineMap[String(i)];
    const hasExec = pc !== undefined;
    const hits = hasExec ? countFor(pc, state.pw, state.env) : 0;
    const cls = !hasExec ? "" : (hits > 0 ? "line-hit" : "line-miss");
    const badge = hasExec && hits > 0 ? '<span class="env-badge">'+envLabel(pc, state.pw)+'</span>' : "";
    const tip = hasExec ? Object.keys(pc).map(k => k+': CSR='+pc[k].csr+', SSR='+pc[k].ssr).join(" | ") : "";
    const codeText = lines[i - 1] !== undefined ? lines[i - 1] : "";
    rows += '<tr class="'+cls+'" title="'+esc(tip)+'"><td class="ln">'+i+'</td><td class="hits">'+(hasExec ? hits+'x'+badge : '')+'</td><td>'+esc(codeText)+'</td></tr>';
  }

  document.getElementById("view").innerHTML =
    '<div class="code-panel"><div class="code-header"><div><strong>'+esc(path)+'</strong> <span class="pill">'+esc(fc.workspaceProject)+'</span></div><button class="back-btn" id="backBtn">Back to Files</button></div><table class="code-table">'+rows+'</table></div>';
  document.getElementById("backBtn").onclick = () => { state.selectedFile = null; render(); };
}

function render() {
  renderCards();
  if (state.selectedFile) { renderFileDetail(state.selectedFile); return; }

  const view = document.getElementById("view");
  if (state.tab === "files") {
    const paths = Object.keys(IR.files || {}).sort().filter(p => {
      const fc = IR.files[p];
      if (state.ws && fc.workspaceProject !== state.ws) return false;
      if (state.search && !p.toLowerCase().includes(state.search.toLowerCase())) return false;
      if (state.untouchedOnly && fileMetrics(fc, state.pw, state.env).untouched === 0) return false;
      return true;
    });

    const rows = paths.map(p => {
      const fc = IR.files[p];
      const m = fileMetrics(fc, state.pw, state.env);
      return '<tr><td><a class="file-link" data-file="'+esc(p)+'">'+esc(p)+'</a></td><td><span class="pill">'+esc(fc.workspaceProject)+'</span></td>' +
        '<td class="num '+tier(m.lines.pct)+'">'+m.lines.pct.toFixed(1)+'% ('+m.lines.covered+'/'+m.lines.total+')</td>' +
        '<td class="num '+tier(m.functions.pct)+'">'+m.functions.pct.toFixed(1)+'% ('+m.functions.covered+'/'+m.functions.total+')</td>' +
        '<td class="num '+tier(m.branches.pct)+'">'+m.branches.pct.toFixed(1)+'% ('+m.branches.covered+'/'+m.branches.total+')</td></tr>';
    }).join("");

    view.innerHTML =
      '<div class="toolbar"><input type="search" id="searchInput" placeholder="Filter files..." value="'+esc(state.search)+'" /><label><input type="checkbox" id="untouchedChk" '+(state.untouchedOnly?'checked':'')+' /> Untouched (0%) only</label></div>' +
      '<table><thead><tr><th>File</th><th>Workspace Project</th><th class="num">Lines</th><th class="num">Functions</th><th class="num">Branches</th></tr></thead><tbody>'+(rows || '<tr><td colspan="5" style="text-align:center;color:var(--muted)">No matching files</td></tr>')+'</tbody></table>';

    document.getElementById("searchInput").oninput = (e) => { state.search = e.target.value; render(); };
    document.getElementById("untouchedChk").onchange = (e) => { state.untouchedOnly = e.target.checked; render(); };
    view.querySelectorAll(".file-link").forEach(a => { a.onclick = () => { state.selectedFile = a.dataset.file; render(); }; });
  } else if (state.tab === "workspace") {
    const wsList = getWorkspaceList();
    const rows = wsList.map(ws => {
      const m = aggregate(ws, state.pw, state.env);
      return '<tr><td><strong>'+esc(ws)+'</strong></td><td class="num">'+m.files+' ('+m.untouched+' at 0%)</td>' +
        '<td class="num '+tier(m.lines.pct)+'">'+m.lines.pct.toFixed(2)+'% ('+m.lines.covered+'/'+m.lines.total+')</td>' +
        '<td class="num '+tier(m.functions.pct)+'">'+m.functions.pct.toFixed(2)+'% ('+m.functions.covered+'/'+m.functions.total+')</td>' +
        '<td class="num '+tier(m.branches.pct)+'">'+m.branches.pct.toFixed(2)+'% ('+m.branches.covered+'/'+m.branches.total+')</td></tr>';
    }).join("");
    view.innerHTML = '<table><thead><tr><th>Workspace Project</th><th class="num">Files</th><th class="num">Lines</th><th class="num">Functions</th><th class="num">Branches</th></tr></thead><tbody>'+rows+'</tbody></table>';
  } else {
    const wsList = getWorkspaceList();
    const pwList = IR.playwrightProjects || [];
    const header = '<tr><th>Workspace Project \\ Playwright Project</th>' + pwList.map(p => '<th class="num">'+esc(p)+'</th>').join("") + '<th class="num">All Projects</th></tr>';
    const rows = wsList.map(ws => {
      const cols = pwList.map(pw => {
        const m = aggregate(ws, pw, state.env);
        return '<td class="num '+tier(m.lines.pct)+'">'+m.lines.pct.toFixed(1)+'%</td>';
      }).join("");
      const allM = aggregate(ws, "", state.env);
      return '<tr><td><strong>'+esc(ws)+'</strong></td>'+cols+'<td class="num '+tier(allM.lines.pct)+'"><strong>'+allM.lines.pct.toFixed(1)+'%</strong></td></tr>';
    }).join("");
    view.innerHTML = '<table><thead>'+header+'</thead><tbody>'+rows+'</tbody></table>';
  }
}

initFilters();
render();
</script>
</body>
</html>
`
