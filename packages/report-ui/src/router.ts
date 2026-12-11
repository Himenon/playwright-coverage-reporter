import type { CoverageFilter, RouteState, RuntimeEnv, TreeSort } from './types';

export const DEFAULT_ROUTE_STATE: RouteState = {
  selectedFile: null,
  selectedDir: '',
  pw: '',
  env: 'all',
  search: '',
  covFilter: 'all',
  sort: 'name',
  line: null,
};

export function parseEnv(raw: string | null): RuntimeEnv {
  if (raw === 'csr' || raw === 'ssr' || raw === 'all') return raw;
  return 'all';
}

export function parseCoverageFilter(raw: string | null): CoverageFilter {
  if (raw === 'untouched' || raw === 'low' || raw === 'below80' || raw === 'all') return raw;
  return 'all';
}

export function parseTreeSort(raw: string | null): TreeSort {
  if (raw === 'coverage-asc' || raw === 'name') return raw;
  return 'name';
}

function encodePathSegments(targetPath: string): string {
  return targetPath
    .split('/')
    .filter(Boolean)
    .map((seg) => encodeURIComponent(seg))
    .join('/');
}

function decodePathSegments(raw: string): string {
  return raw
    .split('/')
    .filter(Boolean)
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

  const pw = params.get('pw') ?? '';
  const env = parseEnv(params.get('env'));
  const search = params.get('q') ?? '';
  const covFilter = parseCoverageFilter(
    params.get('cov') ?? (params.get('untouched') === '1' ? 'untouched' : null),
  );
  const sort = parseTreeSort(params.get('sort'));

  const rawLine = params.get('line');
  const parsedLine = rawLine ? Number.parseInt(rawLine, 10) : Number.NaN;
  const line = Number.isInteger(parsedLine) && parsedLine > 0 ? parsedLine : null;

  if (normalizedPath.startsWith('file/')) {
    const filePart = decodePathSegments(normalizedPath.slice('file/'.length));
    if (filePart.length > 0) {
      const lastSlash = filePart.lastIndexOf('/');
      return {
        selectedFile: filePart,
        selectedDir: lastSlash >= 0 ? filePart.slice(0, lastSlash) : '',
        pw,
        env,
        search,
        covFilter,
        sort,
        line,
      };
    }
  }

  if (normalizedPath.startsWith('dir/')) {
    const dirPart = decodePathSegments(normalizedPath.slice('dir/'.length));
    return {
      selectedFile: null,
      selectedDir: dirPart,
      pw,
      env,
      search,
      covFilter,
      sort,
      line: null,
    };
  }

  return {
    selectedFile: null,
    selectedDir: '',
    pw,
    env,
    search,
    covFilter,
    sort,
    line: null,
  };
}

export function serializeHash(state: RouteState): string {
  const params = new URLSearchParams();
  if (state.pw) params.set('pw', state.pw);
  if (state.env !== 'all') params.set('env', state.env);
  if (state.search) params.set('q', state.search);
  if (state.covFilter !== 'all') params.set('cov', state.covFilter);
  if (state.sort !== 'name') params.set('sort', state.sort);

  let routePath: string;
  if (state.selectedFile) {
    routePath = `/file/${encodePathSegments(state.selectedFile)}`;
    if (state.line !== null && state.line > 0) {
      params.set('line', String(state.line));
    }
  } else if (state.selectedDir) {
    routePath = `/dir/${encodePathSegments(state.selectedDir)}`;
  } else {
    routePath = '/';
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
