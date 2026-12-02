import { defineConfig, devices } from '@playwright/test';
import { baseURL } from './support/env';

// The journeys that register an API portal.
const PORTAL_JOURNEYS = /portal-.*\.spec\.ts$/;

// Runs against a stack that is already up (`make up`): the console is served
// by the API, so the API's address is the base URL.
export default defineConfig({
  testDir: './tests',
  outputDir: './test-results',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: process.env.CI ? 2 : undefined,
  timeout: 90_000,
  expect: { timeout: 15_000 },
  reporter: [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }]],
  globalSetup: './support/global-setup.ts',
  use: {
    baseURL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    video: 'off',
    actionTimeout: 15_000,
    navigationTimeout: 30_000,
  },
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'] }, testIgnore: PORTAL_JOURNEYS },
    // Every API portal journey registers the same portal (PORTAL_URL), which an organization
    // can register only once: they run one at a time.
    { name: 'api-portals', use: { ...devices['Desktop Chrome'] }, testMatch: PORTAL_JOURNEYS, workers: 1 },
  ],
});
