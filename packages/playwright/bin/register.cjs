'use strict';

/**
 * Preload helper for Node.js server processes collecting `NODE_V8_COVERAGE`.
 *
 * Usage:
 *   NODE_V8_COVERAGE=.pwcov/v8-server node --require @himenon/playwright-coverage-reporter/register server.js
 *   NODE_V8_COVERAGE=.pwcov/v8-server NODE_OPTIONS="--require @himenon/playwright-coverage-reporter/register" tsx server.ts
 *
 * Node.js only flushes NODE_V8_COVERAGE on graceful exit (`process.exit()` or natural end).
 * Unhandled SIGTERM/SIGINT/SIGHUP/SIGUSR2 (e.g. nodemon's SIGUSR2) terminate the process
 * without flushing V8 coverage, or abort an in-progress flush.
 *
 * This preload installs a lightweight handler that calls `process.exit(0)` if no other
 * user listener is registered for the signal, and ignores duplicate signals once exit begins.
 */
const SIGNALS = ['SIGTERM', 'SIGINT', 'SIGHUP', 'SIGUSR2'];
let exiting = false;

for (const sig of SIGNALS) {
  process.on(sig, () => {
    if (exiting) {
      return;
    }
    // Defer to application-owned signal handlers if any are registered.
    if (process.listenerCount(sig) > 1) {
      return;
    }
    exiting = true;
    process.exit(0);
  });
}
