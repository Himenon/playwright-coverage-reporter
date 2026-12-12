import { defineConfig } from '@playwright/test';
import { withCoverageReporter } from '@himenon/playwright-coverage-reporter';

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  workers: 1,
  globalSetup: './global-setup.ts',
  use: {
    baseURL: 'http://127.0.0.1:43220',
  },
  reporter: [
    ['list'],
    withCoverageReporter({
      rootDir: '../..',
      include: ['examples/tsx-api-app/src/**/*.ts'],
      server: {
        v8CoverageDir: '.pwcov/v8-server',
        projectLabel: '[Server: tsx-api]',
      },
      outputDir: './coverage',
      reports: ['html', 'markdown', 'json', 'lcov'],
      failOnEmpty: true,
    }),
  ],
  projects: [{ name: 'API' }],
});
