import { test, expect, type Page } from '@playwright/test'

// A list is seen to change: a row that takes another place slides there from
// where it was, and one that was not in the list before fades in. With less
// motion asked for nothing moves. REST is a fixture; the page's own calls to
// Element.animate are recorded, so a movement is read as what was asked for
// and not caught mid-flight.
test.use({ locale: 'en-US', viewport: { width: 1280, height: 900 } })

const volume = (name: string) => ({
  Name: name, Driver: 'local', Mountpoint: `/var/lib/docker/volumes/${name}/_data`,
  CreatedAt: '2026-09-01T00:00:00Z', in_use: false, used_by: [], size_bytes: 1,
})

interface Move { row: string; from: string; opacity: string }

async function open(page: Page) {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
    const moves: unknown[] = []
    ;(window as unknown as { __moves: unknown[] }).__moves = moves
    const animate = Element.prototype.animate
    Element.prototype.animate = function (this: Element, keyframes: Keyframe[], options) {
      const row = (this as HTMLElement).dataset?.row
      if (row && (this as HTMLElement).getBoundingClientRect().height > 0) {
        moves.push({ row, from: String(keyframes[0]?.translate ?? ''), opacity: String(keyframes[0]?.opacity ?? '') })
      }
      return animate.call(this, keyframes, options)
    } as typeof animate
  })
  await page.route('**/api/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (p === '/auth/setup-status') data = { setup_required: false }
    else if (p === '/cluster/status') data = { enabled: false }
    else if (p === '/docker/volumes') data = [volume('alpha'), volume('bravo'), volume('charlie')]
    await route.fulfill({ json: { success: true, data } })
  })
  await page.goto('/docker/volumes')
  await expect(page.locator('tbody [data-row="charlie"]')).toBeVisible()
}

const moves = (page: Page) => page.evaluate(() => (window as unknown as { __moves: Move[] }).__moves)

test('a row that takes another place slides there, and one that comes back fades in', async ({ page }) => {
  await open(page)
  // The first draw moves nothing.
  expect(await moves(page)).toEqual([])
  const search = page.getByRole('searchbox').or(page.getByRole('textbox')).first()
  await search.fill('charlie')
  await expect(page.locator('tbody [data-row="alpha"]')).toHaveCount(0)
  // charlie was the third row and is now the first: it starts two rows down.
  const up = await moves(page)
  expect(up).toHaveLength(1)
  expect(up[0].row).toBe('charlie')
  expect(up[0].from).toMatch(/^0px \d+(\.\d+)?px$/)
  expect(parseFloat(up[0].from.split(' ')[1])).toBeGreaterThan(40)

  await search.fill('')
  await expect(page.locator('tbody [data-row="alpha"]')).toBeVisible()
  const back = (await moves(page)).slice(1)
  expect(back.filter((m) => m.opacity === '0').map((m) => m.row).sort()).toEqual(['alpha', 'bravo'])
  expect(back.find((m) => m.row === 'charlie')?.from).toMatch(/^0px -\d/)
})

test('with less motion asked for no row moves', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await open(page)
  await page.getByRole('searchbox').or(page.getByRole('textbox')).first().fill('charlie')
  await expect(page.locator('tbody [data-row="alpha"]')).toHaveCount(0)
  expect(await moves(page)).toEqual([])
})
