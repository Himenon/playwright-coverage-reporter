export function incrementCounter(current: number): number {
  if (current < 0) {
    return 0;
  }
  return current + 1;
}

export function attachCounterButton(): void {
  const btn = document.getElementById('counter-btn');
  const out = document.getElementById('counter-val');
  if (!btn || !out) return;
  let count = 0;
  btn.addEventListener('click', () => {
    count = incrementCounter(count);
    out.textContent = String(count);
  });
}
