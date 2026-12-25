import { defineConfig } from '@playwright/test'

// On a machine busy with other work a page can take longer to draw than a spec
// waits for it, and fails for no fault of its own: PW_PATIENCE=4 waits four
// times as long.
const patience = Number(process.env.PW_PATIENCE) || 1

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  // One test in a thousand that lost a race on a busy runner held a whole
  // release back. It is run again there, and listed as flaky at the end of the
  // log: read that list, it has been a real fault more than once.
  retries: process.env.CI ? 1 : 0,
  workers: 1,
  reporter: 'list',
  timeout: 30_000 * patience,
  expect: { timeout: 5_000 * patience },
  use: {
    baseURL: process.env.PLAYWRIGHT_BASE_URL || 'http://localhost:3628',
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    // A panel with server.tls.enabled serves a certificate from its own local
    // CA, which Chromium has no reason to trust. Without this every request
    // fails at the handshake and the whole suite reports as a connection
    // error rather than as anything about the app. Safe here: the tests only
    // ever target a panel the runner started or was pointed at explicitly.
    ignoreHTTPSErrors: true,
  },
  projects: [
    {
      name: 'chromium',
      use: { browserName: 'chromium' },
    },
  ],
})
