'use strict';

/**
 * Preload helper for Node.js server processes collecting `NODE_V8_COVERAGE`.
 *
 * Usage:
 *   NODE_V8_COVERAGE=.pwcov/v8-server node --require @himenon/playwright-coverage-reporter/register server.js
 *   NODE_V8_COVERAGE=.pwcov/v8-server NODE_OPTIONS="--require @himenon/playwright-coverage-reporter/register" tsx server.ts
 *
 * Environment variables:
 * - `PWCOV_REGISTER_FORCE_EXIT=1`: Calls `process.exit(0)` immediately on the first signal
 *   regardless of whether other signal listeners (e.g. `tsx --inspect` or app handlers) are
 *   registered, prioritizing `NODE_V8_COVERAGE` flush in test environments.
 * - `PWCOV_REGISTER_DEBUG=1`: Logs preload load, signal reception (signal name, listener count,
 *   and action taken), and exit code to stderr (one line per event).
 */
const SIGNALS = ['SIGTERM', 'SIGINT', 'SIGHUP', 'SIGUSR2'];
const rawDebug = process.env.PWCOV_REGISTER_DEBUG;
const debug = Boolean(rawDebug && rawDebug !== '0' && rawDebug !== 'false');
const rawForceExit = process.env.PWCOV_REGISTER_FORCE_EXIT;
const forceExit = Boolean(rawForceExit && rawForceExit !== '0' && rawForceExit !== 'false');
let exiting = false;

function logDebug(message) {
  if (!debug) {
    return;
  }
  process.stderr.write(`[pwcov:register] ${message}\n`);
}

logDebug(
  `loaded pid=${process.pid} ppid=${process.ppid} forceExit=${forceExit} argv=${JSON.stringify(process.argv)} NODE_V8_COVERAGE=${process.env.NODE_V8_COVERAGE || ''}`,
);

if (debug) {
  process.on('exit', (code) => {
    logDebug(`exit pid=${process.pid} code=${code}`);
  });
}

for (const sig of SIGNALS) {
  const handler = () => {
    const listeners = process.listenerCount(sig);
    if (exiting) {
      logDebug(
        `signal ${sig} pid=${process.pid} listeners=${listeners} action=ignored (already exiting)`,
      );
      return;
    }
    // Defer to application/runtime signal handlers unless PWCOV_REGISTER_FORCE_EXIT=1 is set.
    if (!forceExit && listeners > 1) {
      logDebug(
        `signal ${sig} pid=${process.pid} listeners=${listeners} action=deferred (other listeners registered; process.exit(0) not called)`,
      );
      return;
    }
    exiting = true;
    const suffix = forceExit && listeners > 1 ? ' (PWCOV_REGISTER_FORCE_EXIT)' : '';
    logDebug(`signal ${sig} pid=${process.pid} listeners=${listeners} action=exit(0)${suffix}`);
    process.exit(0);
  };

  if (forceExit && typeof process.prependListener === 'function') {
    process.prependListener(sig, handler);
  } else {
    process.on(sig, handler);
  }
}
