'use strict';

/**
 * Preload helper for Node.js server processes collecting `NODE_V8_COVERAGE`.
 *
 * Usage:
 *   NODE_V8_COVERAGE=.pwcov/v8-server node --require @himenon/playwright-coverage-reporter/register server.js
 *   NODE_V8_COVERAGE=.pwcov/v8-server NODE_OPTIONS="--require @himenon/playwright-coverage-reporter/register" tsx server.ts
 *
 * Set `PWCOV_REGISTER_DEBUG=1` to log load, signal reception (signal name, listener count,
 * and whether `process.exit(0)` was called or deferred to other listeners), and process exit
 * code to stderr (one line per event) for troubleshooting CI server shutdowns.
 */
const SIGNALS = ['SIGTERM', 'SIGINT', 'SIGHUP', 'SIGUSR2'];
const rawDebug = process.env.PWCOV_REGISTER_DEBUG;
const debug = Boolean(rawDebug && rawDebug !== '0' && rawDebug !== 'false');
let exiting = false;

function logDebug(message) {
  if (!debug) {
    return;
  }
  process.stderr.write(`[pwcov:register] ${message}\n`);
}

logDebug(
  `loaded pid=${process.pid} ppid=${process.ppid} argv=${JSON.stringify(process.argv)} NODE_V8_COVERAGE=${process.env.NODE_V8_COVERAGE || ''}`,
);

if (debug) {
  process.on('exit', (code) => {
    logDebug(`exit pid=${process.pid} code=${code}`);
  });
}

for (const sig of SIGNALS) {
  process.on(sig, () => {
    const listeners = process.listenerCount(sig);
    if (exiting) {
      logDebug(
        `signal ${sig} pid=${process.pid} listeners=${listeners} action=ignored (already exiting)`,
      );
      return;
    }
    // Defer to application-owned signal handlers if any are registered.
    if (listeners > 1) {
      logDebug(
        `signal ${sig} pid=${process.pid} listeners=${listeners} action=deferred (other listeners registered; process.exit(0) not called)`,
      );
      return;
    }
    exiting = true;
    logDebug(`signal ${sig} pid=${process.pid} listeners=${listeners} action=exit(0)`);
    process.exit(0);
  });
}
