import type { CoverageReportData } from '../types';

function isCoverageReportData(value: unknown): value is CoverageReportData {
  return typeof value === 'object' && value !== null && 'ir' in value && value.ir !== undefined;
}

export async function loadCoverageData(): Promise<CoverageReportData> {
  if (window.PWCOV_DATA?.ir) {
    return window.PWCOV_DATA;
  }

  const res = await fetch('./coverage-data.json', { cache: 'no-store' });
  if (!res.ok) {
    throw new Error(`Failed to load coverage-data.json (HTTP ${res.status})`);
  }
  const data: unknown = await res.json();
  if (!isCoverageReportData(data)) {
    throw new Error('Invalid coverage-data.json payload: missing "ir" field');
  }
  return data;
}
