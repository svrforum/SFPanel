import { test, expect, type Page } from '@playwright/test'

// The panel draws in Pretendard and serves it itself. Its stylesheet used to
// come from a CDN, so a panel on a network with no route out drew in whatever
// the device had. Mocked API, Korean, so the Hangul slices are asked for too.

async function mock(page: Page) {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'ko')
  })
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data: unknown = {}
    if (path.endsWith('/auth/setup-status')) data = { setup_required: false }
    else if (path.endsWith('/cluster/status')) data = { enabled: false }
    await route.fulfill({ json: { success: true, data } })
  })
}

test('the typeface comes from the panel and from nowhere else', async ({ page }) => {
  const fonts: { url: string; status: number }[] = []
  const stylesAndFonts: string[] = []
  page.on('request', req => {
    if (['font', 'stylesheet'].includes(req.resourceType())) stylesAndFonts.push(req.url())
  })
  page.on('response', res => {
    if (res.request().resourceType() === 'font') fonts.push({ url: res.url(), status: res.status() })
  })
  await mock(page)
  await page.goto('/cluster')
  await expect(page.getByRole('link', { name: '대시보드' }).first()).toBeVisible()
  await page.evaluate(() => document.fonts.ready)

  const origin = new URL(page.url()).origin
  // Nothing that styles the page is asked of another host.
  expect(stylesAndFonts.filter(url => new URL(url).origin !== origin)).toEqual([])
  // The slices this page's text needs were fetched, and each arrived.
  expect(fonts.length).toBeGreaterThan(0)
  expect(fonts.filter(f => f.status !== 200)).toEqual([])
  // Latin and Hangul are both drawn in it: a loaded slice covers each.
  const covers = await page.evaluate(async () => {
    const loaded = [...document.fonts].filter(f => f.status === 'loaded' && f.family.replace(/["']/g, '') === 'Pretendard Variable')
    const has = (ch: string) => loaded.some(f => f.unicodeRange.split(',').some(range => {
      const [lo, hi = lo] = range.trim().replace(/^U\+/i, '').split('-').map(h => parseInt(h, 16))
      const cp = ch.codePointAt(0)!
      return cp >= lo && cp <= hi
    }))
    return { latin: has('a'), hangul: has('대') }
  })
  expect(covers).toEqual({ latin: true, hangul: true })
  expect(await page.evaluate(() => getComputedStyle(document.body).fontFamily)).toMatch(/^"?Pretendard Variable/)
})
