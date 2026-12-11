export interface EnvCount {
  csr?: number;
  ssr?: number;
}

export type ProjectCounts = Record<string, EnvCount>;

export interface WorkspaceProject {
  id: string;
  name: string;
  root: string;
}

export interface FunctionCoverage {
  name: string;
  startLine: number;
  startCol?: number;
  endLine: number;
  endCol?: number;
  counts?: ProjectCounts;
}

export interface BranchCoverage {
  id: number;
  arm: number;
  startLine: number;
  startCol?: number;
  endLine: number;
  endCol?: number;
  counts?: ProjectCounts;
}

export interface FileCoverage {
  path?: string;
  workspaceProject?: string;
  sourceHash?: string;
  lines?: Record<string, ProjectCounts>;
  functions?: FunctionCoverage[];
  branches?: BranchCoverage[];
}

export interface CoverageIR {
  schemaVersion: number;
  monorepoRoot?: string;
  gitCommit?: string;
  workspaceProjects?: WorkspaceProject[];
  playwrightProjects?: string[];
  files?: Record<string, FileCoverage>;
}

export interface CoverageReportData {
  ir: CoverageIR;
  sources?: Record<string, string>;
}

export type RuntimeEnv = 'all' | 'csr' | 'ssr';
export type CoverageFilter = 'all' | 'untouched' | 'low' | 'below80';
export type TreeSort = 'name' | 'coverage-asc';

export interface RouteState {
  /** Currently open file path, or null when viewing a directory/root */
  selectedFile: string | null;
  /** Currently focused directory path ('' means repository root) */
  selectedDir: string;
  /** Active Playwright project filter ('' means all) */
  pw: string;
  /** Active runtime environment filter */
  env: RuntimeEnv;
  /** File tree / list search query */
  search: string;
  /** Coverage band filter */
  covFilter: CoverageFilter;
  /** Tree / list sort mode */
  sort: TreeSort;
  /** Highlighted 1-based line number in CodeViewer */
  line: number | null;
}

declare global {
  interface Window {
    PWCOV_DATA?: CoverageReportData;
  }
}
