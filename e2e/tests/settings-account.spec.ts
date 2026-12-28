import { test, expect, type Page } from '@playwright/test'

// Settings → Account. A failed read of the 2FA state drew "Not Configured"
// and an Enable button for an account that has it on; turning 2FA off took a
// confirmation and two prompts in a row; and the password checks were toasts
// that left the field unmarked. Mocked API, standalone node.
test.use({ viewport: { width: 1280, height: 900 }, locale: 'en-US' })

type Sent = { disable: unknown[]; change: unknown[] }

async function mock(page: Page, { statusFails = () => false, on = true } = {}): Promise<Sent> {
  const sent: Sent = { disable: [], change: [] }
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path.endsWith('/auth/2fa/status') && statusFails()) {
      await route.fulfill({ status: 500, json: { success: false, error: { code: 'INTERNAL_ERROR', message: 'database is locked' } } })
      return
    }
    let data: unknown = {}
    if (path.endsWith('/auth/setup-status')) data = { setup_required: false }
    else if (path.endsWith('/cluster/status')) data = { enabled: false }
    else if (path.endsWith('/auth/2fa/status')) data = { enabled: on }
    else if (path.endsWith('/auth/2fa/setup')) data = { secret: 'FIXTUREKEY234567', url: 'otpauth://totp/SFPanel:admin?secret=FIXTUREKEY234567&issuer=SFPanel' }
    else if (path.endsWith('/auth/2fa/verify')) {
      if (req.postDataJSON().code !== '123456') { await route.fulfill({ status: 400, json: { success: false, error: { code: 'INVALID_TOTP', message: 'Invalid 2FA code' } } }); return }
      data = { message: 'ok' }
    }
    else if (path.endsWith('/recovery/regenerate') || path.endsWith('/auth/2fa/recovery') && req.method() === 'POST') data = { codes: Array.from({ length: 10 }, (_, i) => `code${i}-fixtr`) }
    else if (path.endsWith('/auth/2fa/recovery/status')) data = { generated: true, remaining: 8 }
    else if (path.endsWith('/auth/2fa') && req.method() === 'DELETE') { sent.disable.push(req.postDataJSON()); data = { message: 'ok' } }
    else if (path.endsWith('/auth/change-password') && req.postDataJSON().current_password === 'wrong-password-x') { await route.fulfill({ status: 401, json: { success: false, error: { code: 'INVALID_PASSWORD', message: 'Current password is incorrect' } } }); return }
    else if (path.endsWith('/auth/change-password')) { sent.change.push(req.postDataJSON()); data = { message: 'ok' } }
    await route.fulfill({ json: { success: true, data } })
  })
  return sent
}

test('a 2FA state that could not be read says so, instead of offering to turn it on', async ({ page }) => {
  let fail = true
  await mock(page, { statusFails: () => fail })
  await page.goto('/settings')
  await expect(page.getByText('Could not load the 2FA status')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Turn on' })).toHaveCount(0)

  fail = false
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(page.getByText('On · 8 recovery codes left')).toBeVisible()
})

test('turning 2FA off asks for the password and the code in one dialog', async ({ page }) => {
  const sent = await mock(page)
  await page.goto('/settings')
  await page.getByRole('button', { name: 'More for 2FA' }).click()
  await page.getByRole('menuitem', { name: 'Turn off 2FA' }).click()
  const dialog = page.getByRole('dialog', { name: 'Turn off 2FA' })
  await dialog.getByLabel('Current Password').fill('a-password-here')
  const code = dialog.getByLabel('Verification Code')
  await expect(code).toHaveAttribute('inputmode', 'numeric')
  await code.fill('123')
  await dialog.getByRole('button', { name: 'Turn off 2FA' }).click()
  // Short: refused beside the field, nothing sent.
  await expect(code).toHaveAttribute('aria-invalid', 'true')
  await expect(code).toBeFocused()
  await expect(dialog.getByText('Please enter a valid 6-digit code')).toBeVisible()
  expect(sent.disable).toEqual([])

  await code.fill('123456')
  await dialog.getByRole('button', { name: 'Turn off 2FA' }).click()
  await expect(dialog).toBeHidden()
  expect(sent.disable).toEqual([{ password: 'a-password-here', totp_code: '123456' }])
})

test('a new password under 12 characters is refused beside its field', async ({ page }) => {
  const sent = await mock(page)
  await page.goto('/settings')
  await page.getByRole('button', { name: 'Change', exact: true }).click()
  await expect(page.getByRole('dialog')).toContainText('signs out every other device')
  await page.getByLabel('Current Password').fill('old-password-here')
  const next = page.getByLabel('New Password', { exact: true })
  await next.fill('short-pass')
  await page.getByLabel('Confirm New Password').fill('short-pass')
  await expect(page.getByText('Use at least 12 characters')).toBeVisible()
  await page.getByRole('button', { name: 'Change Password' }).click()
  await expect(next).toHaveAttribute('aria-invalid', 'true')
  await expect(next).toBeFocused()
  await expect(page.getByText('Password must be at least 12 characters')).toBeVisible()
  expect(sent.change).toEqual([])
})

test('a wrong current password is said under its field, and what was typed stays', async ({ page }) => {
  await mock(page)
  await page.goto('/settings')
  await page.getByRole('button', { name: 'Change', exact: true }).click()
  const current = page.getByLabel('Current Password')
  await current.fill('wrong-password-x')
  await page.getByLabel('New Password', { exact: true }).fill('a-new-password-1')
  await page.getByLabel('Confirm New Password').fill('a-new-password-1')
  await page.getByRole('button', { name: 'Change Password' }).click()
  await expect(current).toHaveAccessibleDescription('The current password is not right')
  await expect(current).toBeFocused()
  await expect(page.getByLabel('New Password', { exact: true })).toHaveValue('a-new-password-1')
})

// The codes stood on a card of their own, to be noticed; whoever did not and
// lost the phone was locked out.
test('turning 2FA on hands over the recovery codes, which close by their own button', async ({ page }) => {
  await mock(page, { on: false })
  await page.goto('/settings')
  await expect(page.getByText('Off. Anyone who knows the password')).toBeVisible()
  await page.getByRole('button', { name: 'Turn on' }).click()
  const setup = page.getByRole('dialog', { name: 'Turn on 2FA' })
  await expect(setup.getByText('FIXTUREKEY234567')).toBeVisible()
  const code = setup.getByLabel('Verification Code')
  await code.fill('000000')
  await setup.getByRole('button', { name: 'Turn on' }).click()
  await expect(code).toHaveAccessibleDescription(/The code is not right/)
  await code.fill('123 456')
  await setup.getByRole('button', { name: 'Turn on' }).click()
  const codes = page.getByRole('dialog', { name: 'Save your recovery codes' })
  await expect(codes.getByRole('listitem')).toHaveCount(10)
  await page.keyboard.press('Escape')
  await expect(codes).toBeVisible()
  await codes.getByRole('button', { name: 'Saved' }).click()
  await expect(codes).toHaveCount(0)
  await expect(page.getByText('On · 10 recovery codes left')).toBeVisible()
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true })
  test('the key goes to an app on this phone by a link; the picture is for another device', async ({ page }) => {
    await mock(page, { on: false })
    await page.goto('/settings')
    const turnOn = page.getByRole('button', { name: 'Turn on' })
    await expect(turnOn).toBeInViewport()
    await turnOn.tap()
    const setup = page.getByRole('dialog', { name: 'Turn on 2FA' })
    await expect(setup.getByRole('link', { name: 'Add to the authenticator on this phone' })).toHaveAttribute('href', /^otpauth:\/\/totp\//)
    await expect(setup.getByRole('button', { name: 'Copy the key' })).toBeVisible()
    await expect(setup.locator('svg[height="200"]')).toBeHidden()
    await setup.getByText('Scan with another device').tap()
    await expect(setup.locator('svg[height="200"]')).toBeVisible()
    expect(await setup.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
  })
})

// Losing a phone left one way to shut it out: change the password, and sign
// in again everywhere. The list signs one device out, on the manager the page
// came from whichever server is selected.
test.describe('signed-in devices', () => {
  const iphone = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1'
  const windows = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36'
  const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString()

  async function withDevices(page: Page) {
    let list = [
      { id: 'phone', user_agent: iphone, ip: '192.0.2.7', signed_in_at: ago(9000), last_seen_at: ago(180), current: false },
      { id: 'here', user_agent: windows, ip: '192.0.2.5', signed_in_at: ago(60), last_seen_at: ago(0), current: true },
      { id: 'old', user_agent: '', ip: '', last_seen_at: ago(2 * 24 * 60), current: false },
    ]
    const sent: string[] = []
    await mock(page)
    await page.addInitScript(() => localStorage.setItem('sfpanel_current_node', 'node-b'))
    await page.route('**/api/v1/auth/sessions**', async route => {
      const url = new URL(route.request().url())
      if (route.request().method() === 'DELETE') {
        sent.push(url.pathname.replace('/api/v1', '') + url.search)
        const id = url.pathname.split('/')[5]
        list = list.filter((d) => (id ? d.id !== id : d.current))
      }
      await route.fulfill({ json: { success: true, data: list } })
    })
    await page.goto('/settings')
    return sent
  }

  test('one is signed out by its row, and this one has no such button', async ({ page }) => {
    const sent = await withDevices(page)
    const rows = page.getByRole('region', { name: 'Signed-in devices' }).getByRole('listitem')
    await expect(rows).toHaveCount(3)
    await expect(rows.nth(0)).toContainText('Chrome · Windows')
    await expect(rows.nth(0)).toContainText('This device · 192.0.2.5')
    await expect(rows.nth(0).getByRole('button')).toHaveCount(0)
    await expect(rows.nth(1)).toContainText('Used 3 hours ago · 192.0.2.7')
    await expect(rows.nth(2)).toContainText('Unknown device')
    await page.getByRole('button', { name: 'Sign out Safari · iPhone' }).click()
    await expect(rows).toHaveCount(2)
    expect(sent).toEqual(['/auth/sessions/phone'])
  })

  test('all the others are signed out at once, after asking', async ({ page }) => {
    const sent = await withDevices(page)
    await page.getByRole('button', { name: 'Sign out all others' }).click()
    await page.getByRole('alertdialog').or(page.getByRole('dialog')).getByRole('button', { name: 'Sign out all others' }).click()
    await expect(page.getByRole('region', { name: 'Signed-in devices' }).getByRole('listitem')).toHaveCount(1)
    expect(sent).toEqual(['/auth/sessions'])
  })
})
