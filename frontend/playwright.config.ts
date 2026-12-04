import { defineConfig, devices } from '@playwright/test'

// End-to-end checks of the acceptance behaviour (statement Section 13, cases A-H) through the UI.
// Builds the app and serves it with vite preview on the in-browser adapter, so it needs no backend; set E2E_BASE_URL to test a running stack,
// for example E2E_BASE_URL=http://localhost:8080 npm run e2e
const external = process.env.E2E_BASE_URL

export default defineConfig({
  testDir: './e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? 'github' : 'list',
  use: {
    baseURL: external ?? 'http://localhost:4173',
    trace: 'retain-on-failure',
    timezoneId: 'Asia/Dhaka',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } }],
  webServer: external
    ? undefined
    : {
        command: 'npx vite build --logLevel warn && npx vite preview --port 4173 --strictPort',
        env: { VITE_API_MODE: 'preview' },
        url: 'http://localhost:4173',
        reuseExistingServer: !process.env.CI,
        timeout: 60_000,
      },
})
