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
    else if (p === '/docker/volumes' || p === '/docker/containers' || p === '/docker/images') data = []
    else if (p === '/network/tailscale/status') data = { installed: false }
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
