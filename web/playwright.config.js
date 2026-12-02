// @ts-check
import { defineConfig, devices } from "@playwright/test";

/**
 * Browser smoke tests against a running server (the Docker image in CI).
 *   BASE_URL    server to test (default http://localhost:8080)
 *   PW_CHANNEL  optional installed browser channel, e.g. "msedge" or "chrome"
 */
const channel = process.env.PW_CHANNEL || undefined;

export default defineConfig({
  testDir: "./tests",
  outputDir: "./test-results",
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: 0,
  reporter: process.env.CI
    ? [["list"], ["html", { open: "never", outputFolder: "playwright-report" }]]
    : [["list"]],
  use: {
    baseURL: process.env.BASE_URL || "http://localhost:8080",
    acceptDownloads: true,
    viewport: { width: 1360, height: 900 },
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"], viewport: { width: 1360, height: 900 }, channel },
    },
  ],
});
