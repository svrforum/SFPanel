import { test, expect } from '@playwright/test'

// Covers the default-port change 19443 → 3628 (the 9xxx/19xxx range collided
// with common homeserver workloads). The Connect page (Tauri / web bootstrap
// URL picker) shows the current default port in its placeholder so
// new users try the right port first.

test.describe('Connect page port default', () => {
  test('placeholder advertises port 3628', async ({ page }) => {
    await page.addInitScript(() => { (window as unknown as Record<string, unknown>).__TAURI_INTERNALS__ = {} })
    await page.goto('/connect')
    await page.waitForLoadState('networkidle')

    const input = page.locator('input#server-url')
    await expect(input).toBeVisible()
    const placeholder = await input.getAttribute('placeholder')
    expect(placeholder).toContain(':3628')
    expect(placeholder).not.toContain(':19443')
    expect(placeholder).not.toContain(':8443')
  })

  // A panel answers no other address's pages: there is nothing to pick in a browser.
  test('a browser is sent to the panel it is on', async ({ page }) => {
    await page.route('**/api/v1/**', (route) => route.fulfill({ json: { success: true, data: { setup_required: false } } }))
    await page.goto('/connect')
    await expect(page).toHaveURL(/\/login$/)
  })
})
