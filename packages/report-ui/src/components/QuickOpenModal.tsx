import { useEffect, useMemo, useRef, useState } from 'react';
import { fileMetrics, pct, tier } from '../lib/metrics';
import type { CoverageIR, RouteState } from '../types';

interface QuickOpenModalProps {
  open: boolean;
  ir: CoverageIR;
  route: RouteState;
  onSelectFile: (filePath: string) => void;
  onClose: () => void;
}

const MAX_RESULTS = 100;

interface Candidate {
  path: string;
  workspaceProject: string;
  linePct: number;
  lCov: number;
  lTot: number;
}

function highlightMatch(text: string, terms: string[]) {
  if (terms.length === 0) return text;
  const lower = text.toLowerCase();
  const marks = Array.from({ length: text.length }, () => false);
  for (const term of terms) {
    if (!term) continue;
    let start = 0;
    while (start < lower.length) {
      const idx = lower.indexOf(term, start);
      if (idx < 0) break;
      for (let i = idx; i < idx + term.length; i++) {
        marks[i] = true;
      }
      start = idx + term.length;
    }
  }

  const parts: Array<{ text: string; hit: boolean }> = [];
  for (let i = 0; i < text.length; i++) {
    const hit = marks[i] ?? false;
    const ch = text[i] ?? '';
    const last = parts[parts.length - 1];
    if (last && last.hit === hit) {
      last.text += ch;
    } else {
      parts.push({ text: ch, hit });
    }
  }

  return parts.map((p, idx) =>
    p.hit ? (
      <mark key={idx} className="quick-open-mark">
        {p.text}
      </mark>
    ) : (
      <span key={idx}>{p.text}</span>
    ),
  );
}

export function QuickOpenModal({ open, ir, route, onSelectFile, onClose }: QuickOpenModalProps) {
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const activeItemRef = useRef<HTMLButtonElement | null>(null);

  const allCandidates = useMemo<Candidate[]>(() => {
    const files = ir.files ?? {};
    return Object.keys(files)
      .toSorted()
      .flatMap((filePath) => {
        const fc = files[filePath];
        if (!fc) return [];
        if (route.ws && fc.workspaceProject !== route.ws) return [];
        const m = fileMetrics(fc, route.pw, route.env);
        return [
          {
            path: filePath,
            workspaceProject: fc.workspaceProject || 'root',
            linePct: pct(m.lCov, m.lTot),
            lCov: m.lCov,
            lTot: m.lTot,
          },
        ];
      });
  }, [ir, route.ws, route.pw, route.env]);

  const terms = useMemo(() => query.trim().toLowerCase().split(/\s+/).filter(Boolean), [query]);

  const { visible, totalMatched } = useMemo(() => {
    const matched =
      terms.length === 0
        ? allCandidates
        : allCandidates.filter((c) => {
            const lower = c.path.toLowerCase();
            return terms.every((t) => lower.includes(t));
          });
    return {
      visible: matched.slice(0, MAX_RESULTS),
      totalMatched: matched.length,
    };
  }, [allCandidates, terms]);

  useEffect(() => {
    if (open) {
      setQuery('');
      setActiveIndex(0);
      requestAnimationFrame(() => inputRef.current?.focus());
    }
  }, [open]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  useEffect(() => {
    if (activeItemRef.current) {
      activeItemRef.current.scrollIntoView({ block: 'nearest' });
    }
  }, [activeIndex]);

  if (!open) return null;

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (visible.length > 0) {
        setActiveIndex((prev) => (prev + 1) % visible.length);
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (visible.length > 0) {
        setActiveIndex((prev) => (prev - 1 + visible.length) % visible.length);
      }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const target = visible[activeIndex];
      if (target) {
        onSelectFile(target.path);
        onClose();
      }
    }
  };

  return (
    <div
      className="quick-open-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="Quick Open file"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="quick-open-dialog">
        <div className="quick-open-input-row">
          <input
            ref={inputRef}
            type="text"
            className="quick-open-input"
            placeholder="Type a file path to open (partial match, space-separated)..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={handleKeyDown}
          />
          <span className="quick-open-count">
            {totalMatched > MAX_RESULTS
              ? `${MAX_RESULTS} / ${totalMatched}`
              : `${totalMatched} files`}
          </span>
        </div>

        <div className="quick-open-list" role="listbox">
          {visible.length === 0 ? (
            <div className="quick-open-empty">No files matching "{query}"</div>
          ) : (
            visible.map((item, idx) => {
              const isSelected = idx === activeIndex;
              const t = tier(item.linePct);
              return (
                <button
                  key={item.path}
                  ref={isSelected ? activeItemRef : undefined}
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  className={`quick-open-item${isSelected ? ' active' : ''}`}
                  onMouseEnter={() => setActiveIndex(idx)}
                  onClick={() => {
                    onSelectFile(item.path);
                    onClose();
                  }}
                >
                  <span className="quick-open-path">{highlightMatch(item.path, terms)}</span>
                  <span className="quick-open-meta">
                    <span className="pill">{item.workspaceProject}</span>
                    <span className={`quick-open-score ${t}`}>
                      {item.linePct.toFixed(1)}% ({item.lCov}/{item.lTot})
                    </span>
                  </span>
                </button>
              );
            })
          )}
        </div>

        <div className="quick-open-footer">
          <span>↑↓ Navigate</span>
          <span>↵ Open</span>
          <span>Esc Close</span>
        </div>
      </div>
    </div>
  );
}
