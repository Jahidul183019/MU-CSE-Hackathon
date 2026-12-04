import { expect, test } from '@playwright/test'
import { badges, expectToast, inject, openTab, start } from './helpers'

test.describe('Part I scenarios (corrected readings)', () => {
  test('A: attribute, refuse the agent, approve, replay once, verify, then close', async ({ page }) => {
    await start(page, 'platform')
    await inject(page, 'Connection pool collapsed')
    await expect(badges(page)).toContainText('SEV-1')
    await expect(page.getByRole('main')).toContainText('142x')

    await openTab(page, /^Attribute/)
    await expect(page.getByRole('main')).toContainText('DestinationRule/ledger-service')
    await expect(page.getByRole('main')).toContainText('a41f9c2')
    await expect(page.getByRole('main')).toContainText('envoy_cluster_upstream_rq_pending_overflow')

    await openTab(page, /^Decide/)
    // The target was changed by a human 9 minutes ago: the agent may not act on its own.
    await page.getByRole('button', { name: 'Let the agent try to execute' }).click()
    await expectToast(page, 'RECENT_HUMAN_CHANGE')
    await expect(badges(page)).toContainText('Awaiting approval')

    await page.getByRole('button', { name: 'Approve' }).first().click()
    await expect(badges(page)).toContainText('Verifying')

    // Same action again: the stored outcome is returned and nothing runs twice.
    await page.getByRole('button', { name: 'Submit the same action again' }).click()
    await expectToast(page, 'Replay suppressed')

    await openTab(page, /^Verify/)
    await page.getByRole('button', { name: 'Close incident' }).click()
    await expectToast(page, 'VERIFICATION_MISSING')
    await expect(badges(page)).toContainText('Verifying')

    await page.getByRole('button', { name: 'Run verification' }).click()
    await expectToast(page, 'Recovery verified')
    await page.getByLabel('Closure note').fill('Pool limits restored; edge SLI back inside the objective')
    await page.getByRole('button', { name: 'Close incident' }).click()
    await expect(badges(page)).toContainText('Resolved')

    await page.goto('/audit')
    await expect(page.getByRole('main')).toContainText('action_replayed')
  })

  test('B: a failing canary does not page and is not blamed on the service', async ({ page }) => {
    await start(page)
    await inject(page, 'Canary is failing')
    await expect(badges(page)).not.toContainText('SEV-1')
    await expect(page.getByRole('main')).toContainText('0.70x')
    await expect(page.getByRole('main')).toContainText(/canary/i)
  })

  test('C: shed requests are excluded, counted and reported as a shed rate', async ({ page }) => {
    await start(page)
    await inject(page, 'Mesh is shedding')
    await expect(page.getByRole('main')).toContainText('9,000')
    await expect(page.getByRole('main')).toContainText('Shed rate')
    await expect(page.getByRole('main')).toContainText('5.00x')
  })

  test('D: retries are not counted as new requests; amplification is shown with its counters', async ({ page }) => {
    await start(page)
    await inject(page, 'Retries amplified it')
    await expect(page.getByRole('main')).toContainText('40.0x')
    await expect(page.getByRole('main')).toContainText('1.08x')
    await openTab(page, /^Attribute/)
    await expect(page.getByRole('main')).toContainText('envoy_cluster_upstream_rq_retry')
    await expect(page.getByRole('main')).toContainText('envoy_cluster_upstream_rq_total')
  })

  test('E: one crashed pod is SEV-2, named, and the service is not the cause', async ({ page }) => {
    await start(page)
    await inject(page, 'One pod crashed')
    await expect(badges(page)).toContainText('SEV-2')
    await openTab(page, /^Attribute/)
    await expect(page.getByRole('main')).toContainText('Pod/')
    await expect(page.getByRole('main')).toContainText('The service is not the cause')
  })

  test('F: a recent human change holds the rollback for approval', async ({ page }) => {
    await start(page)
    await inject(page, 'A human just changed it')
    await expect(badges(page)).toContainText('Awaiting approval')
    await openTab(page, /^Decide/)
    await page.getByRole('button', { name: 'Let the agent try to execute' }).click()
    await expectToast(page, 'RECENT_HUMAN_CHANGE')
  })

  test('G: a self-healing controller owns the target, so the platform refuses and escalates', async ({ page }) => {
    await start(page, 'platform')
    await inject(page, 'A self-healing controller fights back')
    await expect(badges(page)).toContainText('Escalated')
    await openTab(page, /^Decide/)
    await expect(page.getByRole('main')).toContainText('Refused by code')
    await expect(page.getByRole('main')).toContainText('self_heal=true')
  })

  test('H: a failed recovery escalates instead of retrying', async ({ page }) => {
    await start(page, 'platform')
    await inject(page, 'The remediation fails')
    await openTab(page, /^Decide/)
    await page.getByRole('button', { name: 'Approve' }).first().click()
    await openTab(page, /^Verify/)
    await page.getByRole('button', { name: 'Run verification' }).click()
    await expect(badges(page)).toContainText('Escalated')
    // History stays readable while the monitored service is down.
    await openTab(page, /^History/)
    await expect(page.getByRole('main')).toContainText(/escalat/i)
  })
})

test.describe('Platform controls', () => {
  test('only a Platform Engineer may approve: other roles get 403', async ({ page }) => {
    await start(page, 'sre')
    await inject(page, 'Connection pool collapsed')
    await openTab(page, /^Decide/)
    await page.getByRole('button', { name: 'Approve' }).first().click()
    await expectToast(page, 'FORBIDDEN')
    await expect(badges(page)).toContainText('Awaiting approval')
  })

  test('the kill switch drops everything to L0 and says so', async ({ page }) => {
    await start(page)
    await page.goto('/overview')
    await page.getByRole('switch', { name: /Kill switch/ }).click()
    await expect(page.getByRole('status').filter({ hasText: 'Kill switch is on' })).toBeVisible()
    await expect(page.getByLabel('Autonomy')).toBeDisabled()
  })

  test('changing the objective recomputes burn from the same data', async ({ page }) => {
    await start(page)
    await inject(page, 'Connection pool collapsed')
    await expect(page.getByRole('main')).toContainText('142x')
    await page.goto('/slo')
    await page.getByLabel('Objective (%)').fill('99')
    await page.getByRole('button', { name: 'Save and recompute' }).click()
    await expectToast(page, /recomput|saved|updated/i)
    await page.goto('/incidents')
    await page.getByRole('link', { name: /Connection pool collapsed/ }).first().click()
    await expect(page.getByRole('main')).toContainText('14.2x')
  })

  test('an unknown address shows not found, never another page', async ({ page }) => {
    await page.goto('/incidents/INC-999')
    await expect(page.getByRole('main')).toContainText(/not found/i)
    await page.goto('/no-such-screen')
    await expect(page.getByRole('main')).toContainText('Page not found')
  })
})

test.describe('Front door', () => {
  test('the landing page opens the console as the chosen role, or runs scenario A directly', async ({ page }) => {
    await start(page)
    await page.goto('/')
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('CHA-BAGAN OPS AI')
    await expect(page.getByText('Find the change.')).toBeVisible()
    await expect(page.getByRole('contentinfo')).toContainText(/Photo: .+ CC BY/)
    await page.getByRole('button', { name: 'Run scenario A' }).click()
    await page.waitForURL(/\/incidents\/INC-\d+/)
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Connection pool collapsed')
    await page.goto('/')
    await page.getByRole('button', { name: 'Open console' }).click()
    await page.waitForURL(/\/overview$/)
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Overview')
  })
})
