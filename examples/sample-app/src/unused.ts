// Intentionally never imported or executed during E2E tests
// to verify 0% (Untouched Files) detection in pwcov.
export function legacyUnusedFeature(flag: boolean): string {
  if (flag) {
    return 'legacy-on';
  }
  return 'legacy-off';
}
