import { expect, test } from '@playwright/test'
import { start } from './helpers'

test.skip(!process.env.E2E_BASE_URL, 'Needs a local stack with the Go API and fixture data')

test('Scenario A replays the approved action and closes with server-measured recovery', async ({ page }) => {
  await start(page, 'platform')
  await page.goto('/lab')
  await page.getByRole('button', { name: 'Inject scenario A', exact: true }).click()
  await page.getByRole('link', { name: /Open incident INC-/ }).click()
  await page.getByRole('button', { name: 'Analyze proxy logs' }).click()
  await page.getByRole('button', { name: 'Confirm attribution' }).click()
  await page.getByRole('button', { name: 'Propose simulated rollback' }).click()
  await expect(page.getByText('Recovery ladder', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Approve rollback' }).click()
  await page.getByRole('button', { name: 'Run simulated rollback' }).click()

  const replay = page.getByRole('button', { name: 'Replay same action' })
  await expect(replay).toBeVisible()
  const response = page.waitForResponse((r) => r.url().endsWith('/actions') && r.request().method() === 'POST')
  await replay.click()
  expect(await (await response).json()).toMatchObject({ replayed: true })

  await page.getByRole('button', { name: 'Run recovery verification' }).click()
  await expect(page.getByText('Simulated SLI after', { exact: true })).toBeVisible()
  await page.getByLabel('Recovery note').fill('The verification shows the simulated SLI recovered.')
  await page.getByRole('button', { name: 'Close incident' }).click()
  await expect(page.getByText('Resolved', { exact: true }).first()).toBeVisible()
  await expect(page.getByText(/4,260 failures/).first()).toBeVisible()
})
