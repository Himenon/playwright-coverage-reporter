import type { CoverageReportData } from '../types';

export async function loadCoverageData(): Promise<CoverageReportData> {
  if (window.PWCOV_DATA?.ir) {
    return window.PWCOV_DATA;
  }

  const res = await fetch('./coverage-data.json', { cache: 'no-store' });
  if (!res.ok) {
    throw new Error(`Failed to load coverage-data.json (HTTP ${res.status})`);
  }
  const data = (await res.json()) as CoverageReportData;
  if (!data?.ir) {
    throw new Error('Invalid coverage-data.json payload: missing "ir" field');
  }
  return data;
}
