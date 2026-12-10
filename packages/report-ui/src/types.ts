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

export type ReportTab = 'files' | 'workspace' | 'matrix';
export type RuntimeEnv = 'all' | 'csr' | 'ssr';

export interface RouteState {
  tab: ReportTab;
  selectedFile: string | null;
  ws: string;
  pw: string;
  env: RuntimeEnv;
  search: string;
  untouchedOnly: boolean;
  line: number | null;
}

declare global {
  interface Window {
    PWCOV_DATA?: CoverageReportData;
  }
}
