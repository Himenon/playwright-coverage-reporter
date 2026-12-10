import type { ReportTab, RouteState, RuntimeEnv } from './types';

export const DEFAULT_ROUTE_STATE: RouteState = {
  tab: 'files',
  selectedFile: null,
  ws: '',
  pw: '',
  env: 'all',
  search: '',
  untouchedOnly: false,
  line: null,
};

export function parseEnv(raw: string | null): RuntimeEnv {
  if (raw === 'csr' || raw === 'ssr' || raw === 'all') return raw;
  return 'all';
}

function parseTab(segment: string): ReportTab {
  if (segment === 'workspace' || segment === 'matrix' || segment === 'files') {
    return segment;
  }
  return 'files';
}

function encodeFilePath(filePath: string): string {
  return filePath
    .split('/')
    .map((seg) => encodeURIComponent(seg))
    .join('/');
}

function decodeFilePath(raw: string): string {
  return raw
    .split('/')
    .map((seg) => {
      try {
        return decodeURIComponent(seg);
      } catch {
        return seg;
      }
    })
    .join('/');
}

export function parseHash(hash: string): RouteState {
  const cleaned = hash.startsWith('#') ? hash.slice(1) : hash;
  const [rawPath = '', rawQuery = ''] = cleaned.split('?');
  const normalizedPath = rawPath.replace(/^\/+/, '');
  const params = new URLSearchParams(rawQuery);

  const ws = params.get('ws') ?? '';
  const pw = params.get('pw') ?? '';
  const env = parseEnv(params.get('env'));
  const search = params.get('q') ?? '';
  const untouchedOnly = params.get('untouched') === '1';

  const rawLine = params.get('line');
  const parsedLine = rawLine ? Number.parseInt(rawLine, 10) : Number.NaN;
  const line = Number.isInteger(parsedLine) && parsedLine > 0 ? parsedLine : null;

  if (normalizedPath.startsWith('file/')) {
    const filePart = normalizedPath.slice('file/'.length);
    if (filePart.length > 0) {
      return {
        tab: 'files',
        selectedFile: decodeFilePath(filePart),
        ws,
        pw,
        env,
        search,
        untouchedOnly,
        line,
      };
    }
  }

  return {
    tab: parseTab(normalizedPath),
    selectedFile: null,
    ws,
    pw,
    env,
    search,
    untouchedOnly,
    line: null,
  };
}

export function serializeHash(state: RouteState): string {
  const params = new URLSearchParams();
  if (state.ws) params.set('ws', state.ws);
  if (state.pw) params.set('pw', state.pw);
  if (state.env !== 'all') params.set('env', state.env);

  let routePath: string;
  if (state.selectedFile) {
    routePath = `/file/${encodeFilePath(state.selectedFile)}`;
    if (state.line !== null && state.line > 0) {
      params.set('line', String(state.line));
    }
  } else {
    routePath = `/${state.tab}`;
    if (state.tab === 'files') {
      if (state.search) params.set('q', state.search);
      if (state.untouchedOnly) params.set('untouched', '1');
    }
  }

  const qs = params.toString();
  return qs ? `#${routePath}?${qs}` : `#${routePath}`;
}

export function navigateHash(state: RouteState, options?: { replace?: boolean }): void {
  const nextHash = serializeHash(state);
  if (window.location.hash === nextHash) return;
  if (options?.replace) {
    window.history.replaceState(null, '', nextHash);
  } else {
    window.location.hash = nextHash;
  }
}
