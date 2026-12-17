import { defineConfig, devices } from '@playwright/test';
import { baseURL } from './support/env';

/** The specs that need an API portal. */
const portalSpecs = /(portal-add|portal-events|mcp-listing|agent-listing)\.spec\.ts$/;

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
    { name: 'chromium', use: { ...devices['Desktop Chrome'] }, testIgnore: portalSpecs },
    // They all register the one portal of PORTAL_URL, which an organization can do only once.
    { name: 'portal', use: { ...devices['Desktop Chrome'] }, testMatch: portalSpecs, workers: 1 },
  ],
});
