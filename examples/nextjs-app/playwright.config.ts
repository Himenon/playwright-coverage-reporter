import { defineConfig, devices } from '@playwright/test';
import { withCoverageReporter } from '@himenon/browser-e2e-coverage-reporter';

export default defineConfig({
  testDir: './e2e',
  fullyParallel: true,
  projects: [
    { name: 'Desktop Chrome', use: { ...devices['Desktop Chrome'] } },
    { name: 'Mobile Chrome', use: { ...devices['Pixel 7'] } },
  ],
  reporter: [
    ['list'],
    withCoverageReporter({
      rootDir: '../..',
      appRoot: 'examples/nextjs-app',
      include: ['examples/nextjs-app/src/**/*.{ts,tsx}'],
      server: {
        v8CoverageDir: '.pwcov/v8-server',
        buildDir: '.next',
      },
      outputDir: './coverage',
      reports: ['html', 'markdown', 'json', 'lcov', 'cobertura'],
    }),
  ],
  use: {
    baseURL: 'http://127.0.0.1:43211',
  },
  webServer: {
    command: 'NODE_V8_COVERAGE=.pwcov/v8-server pnpm exec next start -H 127.0.0.1 -p 43211',
    port: 43211,
    reuseExistingServer: !process.env.CI,
    stdout: 'pipe',
    stderr: 'pipe',
  },
});
