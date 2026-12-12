# tsx API Server Example (`@himenon/tsx-api-app`)

Minimal example demonstrating server-side `NODE_V8_COVERAGE` collection for a TypeScript API server executed directly with `tsx`, using `@himenon/playwright-coverage-reporter/register` to flush V8 coverage cleanly on `SIGTERM`.

## Run

```bash
pnpm --filter @himenon/tsx-api-app run test:e2e
```
