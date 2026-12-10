import { useEffect, useState } from 'react';
import { countFor, envLabel, fileMetrics, pct, projectBreakdown, tier } from '../lib/metrics';
import { serializeHash } from '../router';
import type { FileCoverage, RouteState } from '../types';

interface CodeViewerProps {
  filePath: string;
  fileCoverage: FileCoverage;
  sourceCode: string;
  route: RouteState;
}

export function CodeViewer({ filePath, fileCoverage, sourceCode, route }: CodeViewerProps) {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (route.line === null) return;
    const row = document.getElementById(`L${route.line}`);
    if (row) {
      row.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
  }, [filePath, route.line]);

  const metrics = fileMetrics(fileCoverage, route.pw, route.env);
  const linePct = pct(metrics.lCov, metrics.lTot);
  const sourceLines = sourceCode ? sourceCode.split('\n') : [];
  const lineMap = fileCoverage.lines ?? {};
  const maxTrackedLine = Math.max(
    sourceLines.length,
    ...Object.keys(lineMap).map((k) => Number.parseInt(k, 10) || 0),
    0,
  );

  const backHref = serializeHash({
    ...route,
    selectedFile: null,
    line: null,
  });

  const handleCopyUrl = async () => {
    try {
      await navigator.clipboard.writeText(window.location.href);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      // Clipboard API may be unavailable in restricted contexts.
    }
  };

  return (
    <div className="code-panel">
      <div className="code-header">
        <div className="code-header-left">
          <strong className="file-link" style={{ cursor: 'default' }}>
            {filePath}
          </strong>
          {fileCoverage.workspaceProject && (
            <span className="pill">{fileCoverage.workspaceProject}</span>
          )}
          <span className={`pill ${tier(linePct)}`}>
            Lines {linePct.toFixed(1)}% ({metrics.lCov}/{metrics.lTot})
          </span>
        </div>
        <div className="code-header-actions">
          <button type="button" className="btn" onClick={handleCopyUrl}>
            {copied ? 'Copied!' : 'Copy Link'}
          </button>
          <a className="btn" href={backHref}>
            ← Back to list
          </a>
        </div>
      </div>

      <div className="code-scroll">
        <table className="code-table">
          <tbody>
            {Array.from({ length: maxTrackedLine }, (_, idx) => {
              const ln = idx + 1;
              const pc = lineMap[String(ln)];
              const hasTrack = pc !== undefined;
              const cnt = hasTrack ? countFor(pc, route.pw, route.env) : 0;
              const badge = hasTrack ? envLabel(pc, route.pw) : '';
              const breakdown = hasTrack ? projectBreakdown(pc, route.env) : '';
              const rowClass = [
                hasTrack ? (cnt > 0 ? 'line-hit' : 'line-miss') : '',
                route.line === ln ? 'line-selected' : '',
              ]
                .filter(Boolean)
                .join(' ');
              const lineHref = serializeHash({
                ...route,
                selectedFile: filePath,
                line: ln,
              });

              return (
                <tr key={ln} id={`L${ln}`} className={rowClass || undefined}>
                  <td className="ln">
                    <a href={lineHref}>{ln}</a>
                  </td>
                  <td className="hits" title={breakdown || undefined}>
                    {hasTrack && (
                      <>
                        <span>{cnt}x</span>
                        {badge && <span className="env-badge">{badge}</span>}
                      </>
                    )}
                  </td>
                  <td>{sourceLines[idx] ?? ''}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}
