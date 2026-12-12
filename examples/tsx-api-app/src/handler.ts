export type Mode = 'a' | 'b';

export function handleMode(mode: Mode): { mode: Mode; label: string } {
  if (mode === 'a') {
    return { mode, label: 'alpha' };
  }
  return { mode, label: 'beta' };
}

export function unusedHelper(): string {
  return 'never-called';
}
