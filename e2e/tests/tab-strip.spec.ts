import { test, expect, type Locator, type Page } from '@playwright/test'

// Every row of tabs is one strip with one raised thumb behind the open tab,
// whether its tabs are addresses (Docker's) or a state of the page
// (Settings'). The thumb is placed from the open tab's own box, so it has to
// follow a tab the page did not render again for, and the button of a menu
// that holds the rarer pages. Mocked API, standalone node.

async function mock(page: Page, language = 'en') {
  await page.addInitScript((language) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', language)
  }, language)
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data: unknown = {}
    if (path.endsWith('/auth/setup-status')) data = { setup_required: false }
    else if (path.endsWith('/cluster/status')) data = { enabled: false }
    else if (path.endsWith('/alerts/history')) data = { items: [], total: 0 }
    else if (path.endsWith('/alerts/channels') || path.endsWith('/alerts/rules')) data = []
    else if (path.endsWith('/audit/logs')) data = { logs: [], total: 0 }
    else if (path.endsWith('/appstore/categories') || path.endsWith('/appstore/apps')) data = []
    else if (/\/docker\/(compose|containers|images|volumes|networks)$/.test(path)) data = []
    await route.fulfill({ json: { success: true, data } })
  })
}

const box = (target: Locator) => target.evaluate(el => {
  const r = el.getBoundingClientRect()
  return { x: Math.round(r.x), y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height) }
})
// The thumb comes to rest on the open tab: polled, since it slides there.
const thumbIsOn = async (thumb: Locator, open: Locator) => {
  await expect.poll(async () => box(thumb)).toEqual(await box(open))
  await expect(thumb).toHaveCSS('opacity', '1')
}

test.describe('on a desk', () => {
  test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

  test('tabs that are addresses: the thumb is the open tab\'s box and goes with it', async ({ page }) => {
    await mock(page)
    await page.goto('/docker/containers')
    const strip = page.getByRole('navigation', { name: 'Docker' })
    const thumb = strip.locator('[data-tab-thumb]')
    const open = strip.locator('a[aria-current="page"]')
    await expect(open).toHaveText('Containers')
    await expect(thumb).toHaveCount(1)
    await thumbIsOn(thumb, open)
    // The tab draws no fill of its own: the thumb under it is the fill.
    expect(await open.evaluate(el => getComputedStyle(el).backgroundColor)).toBe('rgba(0, 0, 0, 0)')

    await strip.getByRole('link', { name: 'App Store' }).click()
    await expect(open).toHaveText('App Store')
    await thumbIsOn(thumb, open)
    // The strip is as wide as its tabs, not the page: it ends at its last tab.
    const [stripBox, lastBox] = [await box(strip), await box(strip.getByRole('link').last())]
    expect(stripBox.x + stripBox.width).toBe(lastBox.x + lastBox.width + 4)
  })

  test('tabs that are a state of the page: the thumb follows the tab the library opened', async ({ page }) => {
    await mock(page)
    await page.goto('/settings')
    const list = page.getByRole('tablist')
    const thumb = list.locator('[data-tab-thumb]')
    const open = list.locator('[role="tab"][data-state="active"]')
    await expect(open).toHaveText('Account')
    await thumbIsOn(thumb, open)

    await list.getByRole('tab', { name: 'Language & Theme' }).click()
    await expect(open).toHaveText('Language & Theme')
    await thumbIsOn(thumb, open)
    expect(await open.evaluate(el => getComputedStyle(el).backgroundColor)).toBe('rgba(0, 0, 0, 0)')
  })
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true })

  // Six tabs took two rows here, 44px of the first screen on every Docker page.
  test('Docker\'s tabs are one row, with the rarer pages behind a menu that names the open one', async ({ page }) => {
    await mock(page)
    await page.goto('/docker/containers')
    const strip = page.getByRole('navigation', { name: 'Docker' })
    await expect(strip.getByRole('link')).toHaveText(['Stacks', 'Containers', 'App Store'])
    const rows = () => strip.locator('a, button').evaluateAll(els => [...new Set(els.map(el => Math.round(el.getBoundingClientRect().y)))])
    expect(await rows()).toHaveLength(1)
    // The icons are a desk's: here they cost the row a tab.
    await expect(strip.locator('a svg').first()).toBeHidden()

    const thumb = strip.locator('[data-tab-thumb]')
    await thumbIsOn(thumb, strip.locator('a[aria-current="page"]'))
    const menu = strip.getByRole('button', { name: 'Resources', exact: true })
    // A tab is 40px under the finger, the menu's button too.
    expect((await box(menu)).height).toBe(40)
    await menu.tap()
    await expect(page.getByRole('menuitem')).toHaveText(['Images', 'Volumes', 'Networks'])
    await page.getByRole('menuitem', { name: 'Networks' }).tap()
    await expect(page).toHaveURL(/\/docker\/networks$/)
    const lit = strip.locator('[aria-current="page"]')
    await expect(lit).toHaveText('Resources: Networks')
    await thumbIsOn(thumb, lit)
    expect(await rows()).toHaveLength(1)
  })
})

// A strip wider than a phone fades where there is more of it, over 32px. The
// open tab was scrolled only until its edge met the strip's edge, so the tab
// one had come for lay half under the fade.
test.describe('at 360px, in Korean', () => {
  test.use({ viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true, locale: 'ko-KR' })

  for (const path of ['/packages', '/disk/swap', '/network/tailscale', '/settings?tab=alerts']) {
    test(`the open tab of ${path} stands clear of the fading edge`, async ({ page }) => {
      await mock(page, 'ko')
      await page.goto(path)
      const strip = page.getByRole('main').locator('[data-tab-thumb]').locator('..')
      const open = strip.locator('[aria-current="page"], [role="tab"][data-state="active"]')
      await expect(open).toBeVisible()
      await expect.poll(async () => strip.evaluate((el) => {
        const row = el.getBoundingClientRect()
        const tab = el.querySelector('[aria-current="page"], [role="tab"][data-state="active"]')!.getBoundingClientRect()
        const more = el.getAttribute('data-more')
        const under = []
        if ((more === 'start' || more === 'both') && tab.left - row.left < 32) under.push(`left ${Math.round(tab.left - row.left)}`)
        if ((more === 'end' || more === 'both') && row.right - tab.right < 32) under.push(`right ${Math.round(row.right - tab.right)}`)
        return under
      })).toEqual([])
    })
  }
  // The typeface lands late and changes the tabs' widths, which nothing on the
  // strip says: that it did is told here, for widths a style changes.
  const widen = (page: Page, px: number) => page.evaluate((spacing) => {
    document.documentElement.style.setProperty('--fixture-spacing', `${spacing}px`)
    document.fonts.dispatchEvent(new Event('loadingdone'))
  }, px)
  const strip = async (page: Page, path: string) => {
    await mock(page, 'ko')
    await page.goto(path)
    const el = page.getByRole('main').locator('[data-tab-thumb]').locator('..')
    await expect(el.locator('[aria-current="page"]')).toBeVisible()
    await page.addStyleTag({ content: '[data-tab-thumb] ~ * { letter-spacing: var(--fixture-spacing, 0) }' })
    return el
  }

  // It was scrolled once, by the widths of the fallback typeface.
  test('the open tab is brought back in sight when the tabs grow', async ({ page }) => {
    const row = await strip(page, '/packages')
    await widen(page, 6)
    await expect.poll(() => row.evaluate((el) => el.getBoundingClientRect().right - el.querySelector('[aria-current="page"]')!.getBoundingClientRect().right)).toBeGreaterThanOrEqual(32)
  })

  // It was measured with the thumb still on its way from where the tab was:
  // the edge stayed faded, over the open tab, with nothing past it.
  test('the edge is not faded once the tabs shrink to fit', async ({ page }) => {
    const row = await strip(page, '/network/tailscale')
    await widen(page, 12)
    await expect(row).toHaveAttribute('data-more')
    await row.evaluate((el) => { el.scrollLeft = 0 })
    await page.waitForTimeout(300)
    await widen(page, 0)
    await expect(row).not.toHaveAttribute('data-more')
  })
})
