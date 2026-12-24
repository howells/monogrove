import { defineConfig, devices } from "@playwright/test";

// oxlint-disable-next-line no-restricted-properties -- Playwright config runs before the app env schema exists; CI is the runner's standard process flag.
const isCI = process.env.CI !== undefined;

export default defineConfig({
  forbidOnly: isCI,
  fullyParallel: true,
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
  ],
  reporter: [["list"], ["html", { open: "never" }]],
  retries: isCI ? 2 : 0,
  testDir: "./tests",
  use: {
    baseURL: "http://127.0.0.1:3118",
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
  // test:e2e performs the production build first. CI has an explicit build
  // gate, so test:e2e:ci starts exactly that artifact without rebuilding it.
  webServer: {
    command: "pnpm start --port 3118",
    reuseExistingServer: !isCI,
    timeout: 120_000,
    url: "http://127.0.0.1:3118",
  },
  workers: isCI ? 1 : undefined,
});
