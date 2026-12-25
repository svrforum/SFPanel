import { test, expect, type Page } from '@playwright/test'

// How the shell moves between pages: one tint slides to the open entry of the
// menu, one bar to the open tab of the phone's bottom bar, a new section
// rises into place from the top of the view, and none of it moves for a
// reader who asked the system for less motion. Mocked API, standalone node.

async function mock(page: Page) {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'en')
    // What the view was asked to do, as it was asked: an entrance is over in
    // a fifth of a second, sooner than a test can look for it running.
    const asked: unknown[] = []
    ;(window as unknown as { __viewAsked: unknown[] }).__viewAsked = asked
    const animate = Element.prototype.animate
    Element.prototype.animate = function (frames, options) {
      if (this.hasAttribute('data-view')) asked.push({ frames, options })
      return animate.call(this, frames, options)
    }
  })
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data: unknown = {}
    if (path.endsWith('/auth/setup-status')) data = { setup_required: false }
    else if (path.endsWith('/cluster/status')) data = { enabled: false }
    else if (path.endsWith('/alerts/history')) data = { items: [], total: 0 }
    else if (path.endsWith('/alerts/channels') || path.endsWith('/alerts/rules')) data = []
    else if (path.endsWith('/audit/logs')) data = { logs: [], total: 0 }
    else if (path.endsWith('/docker/compose') || path.endsWith('/docker/containers') || path.endsWith('/docker/images')) data = []
    await route.fulfill({ json: { success: true, data } })
  })
}

const menu = (page: Page) => page.getByRole('navigation', { name: 'Main menu' })
const asked = (page: Page) => page.evaluate(() => (window as unknown as { __viewAsked: unknown[] }).__viewAsked)
const box = async (page: Page, selector: string) => page.locator(selector).evaluate(el => {
  const r = el.getBoundingClientRect()
  return { x: Math.round(r.x), y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height) }
})
const openEntry = 'nav[aria-label="Main menu"] a[aria-current="page"]'
// How far the tint is from the open entry, both at one moment: the group the
// last page was in folds as it is left, and the list moves.
const apart = (page: Page) => page.evaluate((entry) => {
  const [tint, open] = ['[data-nav-pill]', entry].map((s) => document.querySelector(s)!.getBoundingClientRect())
  return [tint.x - open.x, tint.y - open.y, tint.width - open.width, tint.height - open.height].map((d) => Math.abs(Math.round(d)))
}, openEntry)

test.describe('on a desk', () => {
  test.use({ viewport: { width: 1280, height: 520 }, locale: 'en-US' })

  test('the tint behind the open menu entry is the entry\'s own box, and goes with it', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster')
    const open = page.locator(openEntry)
    await expect(open).toHaveText('Cluster')
    await expect.poll(() => apart(page)).toEqual([0, 0, 0, 0])

    await menu(page).getByRole('link', { name: 'Settings', exact: true }).click()
    await expect(open).toHaveText('Settings')
    await expect.poll(() => apart(page)).toEqual([0, 0, 0, 0])
    // One tint, and the entry draws none of its own under it.
    await expect(page.locator('[data-nav-pill]')).toHaveCount(1)
    await expect(page.locator('[data-nav-pill]')).toHaveCSS('opacity', '1')
    expect(await open.evaluate(el => getComputedStyle(el).backgroundColor)).toBe('rgba(0, 0, 0, 0)')

    // An address of no entry: nothing is lit, and the tint is not shown.
    await page.goto('/no-such-page')
    await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible()
    await expect(page.locator('[data-nav-pill]')).toHaveCSS('opacity', '0')
  })

  test('a section opens from the top of the view, whatever the last one was scrolled to', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster')
    await expect(page.getByRole('heading', { name: 'Cluster' }).first()).toBeVisible()
    // Every page is made longer than the view: with nothing to list, the next
    // one would be too short to have kept an offset at all.
    await page.addStyleTag({ content: 'main > :last-child { min-height: 2000px }' })
    const main = page.locator('main')
    await expect.poll(() => main.evaluate(el => el.scrollHeight - el.clientHeight)).toBeGreaterThan(200)
    await main.evaluate(el => { el.scrollTop = 200 })
    expect(await main.evaluate(el => el.scrollTop)).toBe(200)

    await menu(page).getByRole('link', { name: 'Settings', exact: true }).click()
    await expect(page).toHaveTitle('Settings · SFPanel')
    // The next page is long enough to have kept the offset.
    expect(await main.evaluate(el => el.scrollHeight - el.clientHeight)).toBeGreaterThan(200)
    expect(await main.evaluate(el => el.scrollTop)).toBe(0)
  })

  test('a section rises into place; a first load and a tab inside a section are there at once', async ({ page }) => {
    await mock(page)
    await page.goto('/docker/containers')
    await expect(page.getByRole('link', { name: 'Containers' })).toBeVisible()
    expect(await asked(page)).toEqual([])

    await page.getByRole('link', { name: 'Stacks', exact: true }).click()
    await expect(page).toHaveURL(/\/docker\/stacks$/)
    expect(await asked(page)).toEqual([])

    await menu(page).getByRole('link', { name: 'Settings', exact: true }).click()
    await expect(page).toHaveTitle('Settings · SFPanel')
    expect(await asked(page)).toEqual([{
      frames: [{ opacity: 0, translate: '0 8px' }, { opacity: 1, translate: '0 0' }],
      options: { duration: 220, easing: 'cubic-bezier(0.2, 0, 0, 1)' },
    }])
    // It comes to rest with no style of its own left on it.
    const view = page.locator('[data-view]')
    await expect.poll(() => view.evaluate(el => el.getAnimations().length)).toBe(0)
    await expect(view).toHaveCSS('opacity', '1')
    await expect(view).toHaveCSS('translate', 'none')
  })

  test.describe('with less motion asked for', () => {
    test.use({ contextOptions: { reducedMotion: 'reduce' } })

    test('a section is there at once, and the tint is behind it without a slide', async ({ page }) => {
      await mock(page)
      await page.goto('/cluster')
      await expect(page.getByRole('heading', { name: 'Cluster' }).first()).toBeVisible()
      await menu(page).getByRole('link', { name: 'Settings', exact: true }).click()
      await expect(page).toHaveTitle('Settings · SFPanel')
      expect(await asked(page)).toEqual([])
      // The stylesheet leaves a transition a hundredth of a millisecond.
      expect(parseFloat(await page.locator('[data-nav-pill]').evaluate(el => getComputedStyle(el).transitionDuration))).toBeLessThan(0.001)
      await expect.poll(() => apart(page)).toEqual([0, 0, 0, 0])
    })
  })
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 440, height: 956 }, isMobile: true, hasTouch: true })

  test('one bar sits over the open tab, and over More for a page of its drawer', async ({ page }) => {
    await mock(page)
    await page.goto('/home')
    const more = page.getByRole('button', { name: 'More', exact: true })
    await expect(more).toBeVisible()
    const bar = page.getByRole('navigation').filter({ has: more })
    const mark = page.locator('[data-tab-bar]')
    await expect(mark).toHaveCount(1)
    const centre = (target: ReturnType<Page['locator']>) => target.evaluate(el => {
      const r = el.getBoundingClientRect()
      return Math.round(r.x + r.width / 2)
    })
    const open = bar.locator('a[aria-current="page"]')
    await expect(open).toHaveText('Home')
    await expect.poll(async () => centre(mark)).toBe(await centre(open))

    await bar.getByRole('link', { name: 'Logs' }).click()
    await expect(open).toHaveText('Logs')
    await expect.poll(async () => centre(mark)).toBe(await centre(open))
    await expect(mark).toHaveCSS('opacity', '1')

    // Files is reached from More: no tab is open, and the bar is over More.
    await page.goto('/files')
    await expect(more).toBeVisible()
    await expect(open).toHaveCount(0)
    await expect(more).toHaveAttribute('aria-current', 'true')
    await expect.poll(async () => centre(mark)).toBe(await centre(more))
  })
})
