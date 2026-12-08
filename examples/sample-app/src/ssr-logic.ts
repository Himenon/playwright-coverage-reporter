export function formatGreeting(name: string, isMobile: boolean): string {
  if (isMobile) {
    return `Hi ${name} (Mobile)`;
  }
  return `Hello ${name} (Desktop)`;
}

export function unusedServerHelper(x: number): number {
  return x * 2;
}
