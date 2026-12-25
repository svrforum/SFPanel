import { test, expect, type Page } from '@playwright/test'

// The first setup: the form for the one account, what an address that may not
// make it can do instead, and no form at all once there is an account.
test.use({ viewport: { width: 390, height: 844 }, locale: 'en-US' })

async function mock(page: Page, status: object) {
  const sent: unknown[] = []
  await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'en'))
  await page.route('**/api/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/auth/setup')) {
      sent.push(route.request().postDataJSON())
      await route.fulfill({ status: 400, json: { success: false, error: { code: 'WEAK_PASSWORD', message: 'Password is too common' } } })
      return
    }
    await route.fulfill({ json: { success: true, data: path.endsWith('/auth/setup-status') ? status : {} } })
  })
  return sent
}

test('a panel that has its account shows the sign-in, not a form that will be refused', async ({ page }) => {
  await mock(page, { setup_required: false })
  await page.goto('/setup')
  await expect(page).toHaveURL(/\/login$/)
})

test('the cursor is in the password, and one that cannot be used is said in place', async ({ page }) => {
  const sent = await mock(page, { setup_required: true, setup_allowed_from_here: true })
  await page.goto('/setup')
  await expect(page.getByLabel('Username')).toHaveValue('admin')
  const password = page.getByLabel('Password', { exact: true })
  await expect(password).toBeFocused()
  await password.fill('가'.repeat(25))
  await page.getByLabel('Confirm Password').fill('가'.repeat(25))
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page.getByRole('alert')).toContainText('72 Latin letters or 24 Korean')
  expect(sent).toEqual([])
  await password.fill('password1234')
  await page.getByLabel('Confirm Password').fill('password1234')
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page.getByRole('alert')).toContainText('that is not too common')
})

// It said to open http:// on a panel that serves HTTPS, and to reload a page
// the server would judge by the same address again.
test('from an address that may not, it gives the command and the address that work', async ({ page }) => {
  await mock(page, { setup_required: true, setup_allowed_from_here: false })
  await page.goto('/setup')
  const port = new URL(page.url()).port
  await expect(page.getByText(`ssh -L ${port}:127.0.0.1:${port} <user>@localhost`)).toBeVisible()
  await expect(page.getByRole('link', { name: `http://127.0.0.1:${port}/setup` })).toHaveAttribute('href', `http://127.0.0.1:${port}/setup`)
  await expect(page.getByLabel('Username')).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
