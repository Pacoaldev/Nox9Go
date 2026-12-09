/**
 * A paired phone holds a read-only credential, not a login.
 *
 * The server gate has always refused that credential outside the panel reads
 * (`internal/middleware/dashboard_auth.go`), but the SPA collapsed "has a device
 * token" into "is logged in", so a browser that had once paired a phone drew the
 * whole dashboard. Every refused read surfaced as a card body instead of data:
 * the Quota Tracker printed `Forbidden: a device token is read-only` on all of
 * its connection cards and showed no quota at all.
 *
 * The two halves of the rule are asserted here, because only the DOM can see
 * them: a device credential lands on the panel and never on an admin view, and
 * the dashboard password still opens the full dashboard from that same browser.
 * The Go unit tests cannot see either — they assert the HTTP refusals, which
 * were never the bug.
 */
import { afterAll, beforeAll, describe, expect, test } from 'bun:test'
import { PASSWORD, startDashboard, type Dashboard } from './harness'

const PORT = 20483
const DEVICE_COOKIE = 'nox9go_device'
const DEVICE_STORAGE_KEY = 'nox9go_device_token'

let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(PORT)
}, 120_000)

afterAll(async () => {
  await app.stop()
})

/** Mints a device token through the operator session, the way the panel does. */
async function mintDeviceToken(): Promise<string> {
  const res = await app.page.request.post(`${app.baseURL}/api/device-tokens`, {
    data: { name: 'e2e-phone' },
  })
  expect(res.ok()).toBe(true)
  const body = (await res.json()) as { token?: string }
  expect(typeof body.token).toBe('string')
  return body.token as string
}

/**
 * A browser that looks like a paired phone: the token in local storage (what the
 * SPA sends as a header) and in its cookie (what a page navigation can carry,
 * since a navigation cannot set a header).
 */
async function openAsPairedPhone(token: string) {
  const browser = app.page.context().browser()
  if (!browser) throw new Error('the harness browser is gone')
  const context = await browser.newContext({ viewport: { width: 390, height: 844 } })
  await context.addCookies([{ name: DEVICE_COOKIE, value: token, url: app.baseURL }])
  const page = await context.newPage()
  await page.goto(`${app.baseURL}/login`)
  // `page.evaluate` runs in the browser, so a module-scope constant is not an
  // identifier there: referencing DEVICE_STORAGE_KEY inside the callback threw
  // `ReferenceError: DEVICE_STORAGE_KEY is not defined` and failed both tests in
  // this file before either could assert anything. The key travels as data.
  await page.evaluate(([key, value]) => localStorage.setItem(key, value), [DEVICE_STORAGE_KEY, token] as const)
  return { context, page }
}

describe('a paired phone', () => {
  test('lands on the panel instead of an admin view it cannot read', async () => {
    const token = await mintDeviceToken()
    const { context, page } = await openAsPairedPhone(token)
    try {
      // The deep link the operator would bookmark, and the one this bug was
      // reported from.
      await page.goto(`${app.baseURL}/dashboard/quota`)
      await page.waitForURL('**/dashboard/panel', { timeout: 10_000 })

      // The panel is what it gets, and the refusal that used to be drawn in
      // place of the quota is nowhere on the page. The banner is awaited first:
      // it renders inside the same shell branch as the sidebar, so its presence
      // is what makes the two absences below meaningful instead of vacuous.
      const banner = page.getByText('Read-only device mode')
      await banner.waitFor({ timeout: 10_000 })
      expect(await banner.count()).toBe(1)
      expect(await page.getByText('Forbidden: a device token is read-only').count()).toBe(0)

      await page.getByRole('heading', { name: 'Phone panel' }).waitFor({ timeout: 10_000 })

      // Navigation to the admin views is gone with the reads behind it.
      expect(await page.getByRole('link', { name: 'Quota Tracker' }).count()).toBe(0)
      expect(await page.getByRole('link', { name: 'Phone panel' }).count()).toBe(0)
    } finally {
      await context.close()
    }
  }, 60_000)

  test('becomes an operator dashboard once the password is given', async () => {
    const token = await mintDeviceToken()
    const { context, page } = await openAsPairedPhone(token)
    try {
      await page.goto(`${app.baseURL}/dashboard/quota`)
      await page.waitForURL('**/dashboard/panel', { timeout: 10_000 })

      // The password is the way in — the device token never was.
      await page.getByRole('button', { name: 'Sign in with the dashboard password' }).click()
      await page.locator('#login-password').fill(PASSWORD)
      await page.getByRole('button', { name: 'Login', exact: true }).click()
      await page.waitForURL('**/dashboard/**', { timeout: 15_000 })

      // At this phone viewport the sidebar is a drawer, so the entry is in the
      // DOM but off screen and a click can never land on it. Assert it is
      // offered, then take the route it names — the way mobileApiKeys.test.ts
      // navigates.
      expect(await page.getByRole('link', { name: 'Quota Tracker' }).count()).toBe(1)
      await page.goto(`${app.baseURL}/dashboard/quota`)
      await page.waitForURL('**/dashboard/quota', { timeout: 10_000 })
      await page.getByRole('heading', { name: 'Quota Tracker' }).waitFor({ timeout: 10_000 })
      expect(await page.getByText('Forbidden: a device token is read-only').count()).toBe(0)
    } finally {
      await context.close()
    }
  }, 60_000)
})
