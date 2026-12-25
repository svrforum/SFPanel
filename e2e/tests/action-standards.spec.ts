import { test, expect, type Page } from '@playwright/test'

// What an action answers with, the same on every screen: a page that is
// waiting shows the shape of what is coming, not a spinner in an empty page,
// and a list with nothing in it says so in one sentence beside the one button
// that puts something there. REST is a fixture.
test.use({ locale: 'en-US' })

async function open(page: Page, path: string, opts: { width?: number; hold?: (p: string, method: string) => boolean } = {}) {
  let release = () => {}
  const held = new Promise<void>((resolve) => { release = resolve })
  await page.setViewportSize({ width: opts.width ?? 1280, height: 900 })
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname.replace('/api/v1', '')
    if (opts.hold?.(p, route.request().method())) await held
    let data: unknown = {}
    if (p === '/auth/setup-status') data = { setup_required: false }
    else if (p === '/cluster/status') data = { enabled: false }
    else if (p === '/docker/volumes' || p === '/docker/containers' || p === '/docker/compose' || p === '/docker/images') data = []
    else if (p === '/network/tailscale/status') data = { installed: false }
    else if (p === '/logs/sources') data = [{ id: 'syslog', name: 'System Log', path: '/var/log/syslog', size: 64, exists: true, custom: false }]
    else if (p === '/logs/read') data = { lines: ['Dec 24 12:00:00 web-01 cron[1]: done'], total_lines: 1 }
    else if (p === '/system/services') data = []
    else if (p === '/system/processes/list') data = { processes: [], total: 0 }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.goto(path)
  return { release }
}

test('a page that is waiting shows the shape of what is coming, and no spinner', async ({ page }) => {
  const { release } = await open(page, '/network/tailscale', { hold: (p) => p.startsWith('/network/tailscale') })
  const main = page.locator('#main-content')
  const block = main.locator('[data-loading]')
  await expect(block).toBeVisible()
  // One status region says so; the grey shapes are not read out.
  await expect(block).toHaveRole('status')
  await expect(block).toHaveText('Loading…')
  expect(await block.locator('[data-slot="skeleton"]').count()).toBeGreaterThan(2)
  await expect(main.locator('.animate-spin')).toHaveCount(0)
  release()
  await expect(block).toHaveCount(0)
})

test('an empty list on a phone says so beside the button that fills it', async ({ page }) => {
  await open(page, '/docker/volumes', { width: 390 })
  const empty = page.locator('[data-empty]').filter({ visible: true })
  await expect(empty).toHaveCount(1)
  await expect(empty.locator('p')).toHaveCount(1)
  await expect(empty.getByRole('button')).toHaveCount(1)
  await empty.getByRole('button', { name: 'Create Volume' }).click()
  await expect(page.getByRole('dialog')).toBeVisible()
})

test('a button that is working keeps its width and its name, with a spinner in place of the label', async ({ page }) => {
  const { release } = await open(page, '/docker/volumes', { hold: (p, method) => p === '/docker/volumes' && method === 'POST' })
  await page.getByRole('button', { name: 'Create Volume' }).first().click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('textbox').first().fill('data')
  const create = dialog.getByRole('button', { name: 'Create', exact: true })
  // Measured once the dialog has stopped opening: it scales as it comes in.
  await expect.poll(() => dialog.evaluate((el) => el.getAnimations({ subtree: true }).length)).toBe(0)
  const before = (await create.boundingBox())!.width
  await create.click()
  await expect(create).toHaveAttribute('aria-busy', 'true')
  await expect(create).toBeDisabled()
  await expect(create.locator('[data-busy]')).toBeVisible()
  expect((await create.boundingBox())!.width).toBe(before)
  release()
  await expect(dialog).toHaveCount(0)
})

// Every list on a phone was searched in a box of its own making: some closed
// the word in with the browser's own small cross, most had no way to empty it
// but the backspace key.
test('a search box is emptied in place and takes the next word at once', async ({ page }) => {
  await open(page, '/docker/containers', { width: 390 })
  const search = page.getByRole('searchbox', { name: 'Search name, image or port' })
  await expect(search).toHaveAttribute('enterkeyhint', 'search')
  const clear = page.getByRole('main').getByRole('button', { name: 'Clear search', exact: true })
  await expect(clear).toHaveCount(0)
  await search.fill('nginx')
  const field = (await search.boundingBox())!
  const button = (await clear.boundingBox())!
  expect(field.height).toBeGreaterThanOrEqual(44)
  expect(button.height).toBeGreaterThanOrEqual(44)
  expect(button.width).toBeGreaterThanOrEqual(44)
  // Inside the box, where the word it empties is.
  expect(button.x + button.width).toBeLessThanOrEqual(field.x + field.width)
  await clear.click()
  await expect(search).toHaveValue('')
  await expect(search).toBeFocused()
  await expect(clear).toHaveCount(0)
})

// A switch that is on was drawn as the filled blue button, which is the look of
// the one thing a screen is for: Logs had three of them in one row and no main
// action at all.
test('a switch that is on is tinted; the filled look is left to the main button', async ({ page }) => {
  await page.routeWebSocket(/\/ws\//, () => {})
  await open(page, '/logs')
  const pressed = page.getByRole('main').locator('[data-slot="button"][aria-pressed="true"]')
  const looks = () => pressed.evaluateAll((els) => {
    const probe = document.body.appendChild(document.createElement('i'))
    probe.style.color = 'var(--primary)'
    const primary = getComputedStyle(probe).color
    probe.remove()
    return [...new Set(els.map((el) => {
      const s = getComputedStyle(el)
      return `${s.color === primary ? 'primary text' : s.color} on ${s.backgroundColor === primary ? 'a primary fill' : s.backgroundColor}`
    }))]
  })
  const tints = new Set<string>()
  for (const [path, atLeast] of [['/docker/containers', 1], ['/services', 1], ['/processes', 2], ['/settings?tab=browser', 2]] as const) {
    await page.goto(path)
    await expect.poll(() => pressed.count(), path).toBeGreaterThanOrEqual(atLeast)
    // A colour still on its way is neither look: they are read once at rest.
    await expect.poll(async () => (await looks()).length, path).toBe(1)
    tints.add((await looks())[0])
  }
  expect([...tints]).toHaveLength(1)
  expect([...tints][0]).toMatch(/^primary text on (?!a primary fill)/)
})

// The toaster kept clear of the tab bar up to 600px and the bar shows to 768:
// on a phone held sideways "created" lay across the tabs.
for (const [name, width, height, gap] of [['upright', 390, 844, 12], ['held sideways', 740, 360, 24]] as const) {
  test(`what was just done is said above the tab bar of a phone ${name}`, async ({ page }) => {
    await open(page, '/docker/volumes')
    await page.setViewportSize({ width, height })
    await page.locator('[data-empty]').filter({ visible: true }).getByRole('button', { name: 'Create Volume' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByRole('textbox').first().fill('data')
    await dialog.getByRole('button', { name: 'Create', exact: true }).click()
    const toast = page.locator('[data-sonner-toast]')
    await expect(toast).toBeVisible()
    const bar = (await page.locator('nav.fixed').boundingBox())!
    // Once it has stopped rising.
    await expect.poll(async () => { const t = await toast.boundingBox(); return t ? Math.round(bar.y - (t.y + t.height)) : null }).toBe(gap)
  })
}

// Menu entries are drawn outside the page, where the 44px rule for a finger did
// not reach: Remove stood 32px high, a finger's slip from Rename.
test('the entries of a menu are a finger high on a phone, and a mouse high on a desk', async ({ page }) => {
  await open(page, '/docker/containers', { width: 390 })
  await page.getByRole('button', { name: 'More actions' }).click()
  const entry = page.getByRole('menuitem', { name: 'Clean up…' })
  // offsetHeight: the menu grows as it opens, and a box is measured mid-way.
  expect(await entry.evaluate((el: HTMLElement) => el.offsetHeight)).toBeGreaterThanOrEqual(44)
  await page.keyboard.press('Escape')
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.getByRole('button', { name: 'More actions' }).click()
  expect(await entry.evaluate((el: HTMLElement) => el.offsetHeight)).toBeLessThan(40)
})
