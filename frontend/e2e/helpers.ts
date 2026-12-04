import { expect, type Page } from '@playwright/test'

export type Role = 'sre' | 'platform' | 'owner' | 'manager'

/** Start from a clean demo state, acting as the given role. */
export async function start(page: Page, role: Role = 'sre') {
  await page.goto('/')
  await page.evaluate((r) => {
    localStorage.clear()
    localStorage.setItem('chabagan.role', r)
  }, role)
}

/** Inject a scenario from the Scenario Lab and land on its incident. */
export async function inject(page: Page, title: string) {
  await page.goto('/lab')
  await page.getByRole('article').filter({ hasText: title }).getByRole('button', { name: 'Inject' }).click()
  await page.waitForURL(/\/incidents\/INC-\d+/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(title)
}

export const badges = (page: Page) => page.getByTestId('incident-badges')

export async function openTab(page: Page, name: RegExp) {
  await page.getByRole('tab', { name }).click()
}

/** Wait for a toast whose text matches, newest first. */
export async function expectToast(page: Page, text: string | RegExp) {
  await expect(page.locator('[data-sonner-toast]').filter({ hasText: text }).first()).toBeVisible()
}
