import { test, expect, type Page } from '@playwright/test'

// On a phone a dialog is a sheet across the bottom edge, where the thumb is:
// in the middle of the screen its buttons were a reach, and with the keyboard
// up its lower half lay under the keys. The sheet stands on the keyboard —
// on the window the keyboard leaves, which the shell keeps in --app-h. On a
// wider screen it is the window in the middle it always was. Mocked API,
// standalone node; the dialog is Docker's "create network".

async function mock(page: Page) {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data: unknown = {}
    if (path.endsWith('/auth/setup-status')) data = { setup_required: false }
    else if (path.endsWith('/cluster/status')) data = { enabled: false }
    else if (/\/docker\/(compose|containers|images|volumes|networks)$/.test(path)) data = []
    await route.fulfill({ json: { success: true, data } })
  })
}

async function openCreate(page: Page) {
  await mock(page)
  await page.goto('/docker/networks')
  await page.getByRole('button', { name: 'Create Network' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Create Network' })
  await expect(dialog).toBeVisible()
  // At rest: it has stopped rising or growing.
  await expect.poll(() => dialog.evaluate(el => el.getAnimations().length)).toBe(0)
  return dialog
}

const rect = (page: Page, selector: string) => page.locator(selector).evaluate(el => {
  const r = el.getBoundingClientRect()
  return { x: Math.round(r.x), y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height), bottom: Math.round(r.bottom) }
})

// The shade went first, and a press in between reached the page under it.
async function shadeGoesWithIt(page: Page) {
  await openCreate(page)
  // Closing stands still, to be looked at.
  await page.addStyleTag({ content: '[data-state="closed"] { animation-play-state: paused !important; }' })
  await page.keyboard.press('Escape')
  const lasts = (slot: string) => page.locator(`[data-slot="${slot}"][data-state="closed"]`)
    .evaluate(el => parseFloat(getComputedStyle(el).animationDuration))
  expect(await lasts('dialog-content')).toBeGreaterThan(0)
  expect(await lasts('dialog-overlay')).toBe(await lasts('dialog-content'))
}

test('the shade behind a dialog goes when it does, not before', async ({ page }) => shadeGoesWithIt(page))

test.describe('on a phone', () => {
  test('the shade behind a dialog goes when it does here too', async ({ page }) => shadeGoesWithIt(page))

  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true })

  test('a dialog is a sheet across the bottom edge, its buttons side by side under the thumb', async ({ page }) => {
    const dialog = await openCreate(page)
    const sheet = await rect(page, '[data-slot="dialog-content"]')
    expect(sheet.x).toBe(0)
    expect(sheet.width).toBe(390)
    expect(sheet.bottom).toBe(844)
    // The top corners are round and the bottom ones, on the edge, are not.
    expect(await dialog.evaluate(el => {
      const s = getComputedStyle(el)
      return [s.borderTopLeftRadius, s.borderTopRightRadius, s.borderBottomLeftRadius, s.borderBottomRightRadius]
    })).toEqual(['24px', '24px', '0px', '0px'])

    const buttons = dialog.locator('[data-slot="dialog-footer"] > button')
    await expect(buttons).toHaveCount(2)
    const boxes = await buttons.evaluateAll(els => els.map(el => {
      const r = el.getBoundingClientRect()
      return { y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height) }
    }))
    // One row, the same width, 48px tall; cancel on the left as on a desk.
    expect(boxes[0].y).toBe(boxes[1].y)
    expect(boxes[0].width).toBe(boxes[1].width)
    expect(boxes.map(b => b.height)).toEqual([48, 48])
    await expect(buttons.first()).toHaveText('Cancel')
  })

  // The sheet gave way to the keyboard and the editor in it did not: it was
  // taller than the sheet, and Save lay under it.
  test('what fills a sheet gives way to the keyboard too: the file editor keeps Save in view', async ({ page }) => {
    await mock(page)
    await page.route('**/api/v1/files**', (route) => {
      const path = new URL(route.request().url()).pathname
      const file = { name: 'app.conf', path: '/srv/app.conf', isDir: false, size: 12, modTime: '2026-01-01T00:00:00Z', mode: '-rw-r--r--', kind: 'text', owner: { uid: 0, gid: 0, user: 'root', group: 'root' } }
      return route.fulfill({ json: { success: true, data: path.endsWith('/files/read') ? { content: 'port = 8080\n', modTime: file.modTime } : path.endsWith('/files') ? [file] : {} } })
    })
    await page.goto('/files?path=%2Fsrv')
    await page.locator('[data-row-open]').filter({ hasText: 'app.conf', visible: true }).click()
    const dialog = page.getByRole('dialog')
    const save = dialog.getByRole('button', { name: 'Save', exact: true })
    await expect(dialog.locator('.view-lines')).toContainText('port')
    await page.waitForTimeout(1300)
    await page.evaluate(() => document.documentElement.style.setProperty('--app-h', '460px'))
    await expect.poll(async () => (await rect(page, '[data-slot="dialog-content"]')).bottom).toBe(460)
    await expect.poll(async () => { const b = (await save.boundingBox())!; return b.y + b.height }).toBeLessThanOrEqual(460)
    await expect(dialog.locator('.view-lines')).toBeInViewport()
  })

  test('the sheet stands on the keyboard: on the window the keyboard leaves, and no taller than it', async ({ page }) => {
    const dialog = await openCreate(page)
    // The shell reads the visual viewport for a second after a load; then the
    // keyboard comes up and leaves 420px of the window.
    await page.waitForTimeout(1300)
    await page.evaluate(() => document.documentElement.style.setProperty('--app-h', '420px'))
    await expect.poll(async () => (await rect(page, '[data-slot="dialog-content"]')).bottom).toBe(420)
    const sheet = await rect(page, '[data-slot="dialog-content"]')
    expect(sheet.y).toBeGreaterThanOrEqual(24)
    expect(sheet.height).toBeLessThanOrEqual(420 - 24)
    // Its buttons are in what is left, or reached by scrolling the sheet itself.
    await dialog.getByRole('button', { name: 'Cancel' }).scrollIntoViewIfNeeded()
    const cancel = await dialog.getByRole('button', { name: 'Cancel' }).evaluate(el => Math.round(el.getBoundingClientRect().bottom))
    expect(cancel).toBeLessThanOrEqual(420)
  })
})

test.describe('on a desk', () => {
  test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

  test('a dialog is a window in the middle, round on every corner', async ({ page }) => {
    const dialog = await openCreate(page)
    const box = await rect(page, '[data-slot="dialog-content"]')
    expect(box.width).toBeLessThanOrEqual(512)
    expect(Math.abs(box.x + box.width / 2 - 640)).toBeLessThanOrEqual(1)
    expect(Math.abs(box.y + box.height / 2 - 400)).toBeLessThanOrEqual(1)
    expect(await dialog.evaluate(el => {
      const s = getComputedStyle(el)
      return [s.borderTopLeftRadius, s.borderBottomRightRadius]
    })).toEqual(['20px', '20px'])
    // Its buttons are as wide as their labels, at the right.
    const buttons = dialog.locator('[data-slot="dialog-footer"] > button')
    const last = await buttons.last().evaluate(el => Math.round(el.getBoundingClientRect().right))
    // 24px of padding, inside the 1px edge forced colours draw.
    expect(last).toBe(box.x + box.width - 24 - 1)
  })

  test('a dialog given a wide limit stays inside a window narrower than the limit', async ({ page }) => {
    await page.setViewportSize({ width: 700, height: 800 })
    await mock(page)
    await page.goto('/docker/stacks')
    await page.getByRole('button', { name: /Create Stack|New Stack/ }).first().click()
    const content = page.locator('[data-slot="dialog-content"]')
    await expect(content).toBeVisible()
    await expect.poll(() => content.evaluate(el => el.getAnimations().length)).toBe(0)
    const box = await rect(page, '[data-slot="dialog-content"]')
    // 672px was asked for (max-w-2xl); the window has 700 less a margin each side.
    expect(box.width).toBe(700 - 32)
    expect(box.x).toBe(16)
  })
})
