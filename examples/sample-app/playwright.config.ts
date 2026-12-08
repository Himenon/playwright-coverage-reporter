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
      appRoot: 'examples/sample-app',
      include: ['examples/sample-app/src/**/*.{ts,tsx}'],
      server: {
        v8CoverageDir: '.pwcov/v8-server',
      },
      outputDir: './coverage',
      reports: ['html', 'markdown', 'json', 'lcov', 'cobertura'],
    }),
  ],
  use: {
    baseURL: 'http://127.0.0.1:43210',
  },
  webServer: {
    command: 'PORT=43210 NODE_V8_COVERAGE=.pwcov/v8-server node src/server.mjs',
    port: 43210,
    reuseExistingServer: !process.env.CI,
    stdout: 'pipe',
    stderr: 'pipe',
  },
});
