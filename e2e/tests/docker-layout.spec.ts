import { test, expect, type Page } from '@playwright/test'
import { moreAction } from './helpers'

// Reported on the forum: on the Docker pages a long container name ran on over
// the image and status columns and the row buttons over the date; one long
// image name pushed the size, date and delete button out of the images card;
// and every stack opened at once. REST is a fixture.
test.use({ locale: 'en-US' })

const longImage = 'registry.example.com/a-very-long-organization-name/some-really-long-image-repository-name:2026.10.11-build-1234567890abcdef'

const container = (i: number, project: string, image: string) => ({
  Id: `c${i}`.padEnd(64, '0'),
  Names: [`/${project}-service-number-${i}-with-a-long-name`],
  Image: image,
  State: 'running',
  Status: 'Up 3 days (healthy)',
  Created: 1760000000 - i * 3600,
  Ports: [{ PrivatePort: 8080, PublicPort: 18000 + i, Type: 'tcp', IP: '0.0.0.0' }, { PrivatePort: 443, PublicPort: 8443 + i, Type: 'tcp', IP: '::' }],
  Labels: { 'com.docker.compose.project': project, 'com.docker.compose.service': `service-${i}-with-a-rather-long-service-name` },
  cpu_avg_1h: 1.2,
})

const containers = [
  container(1, 'monitoring', longImage),
  container(2, 'monitoring', 'grafana/grafana:11.2.0'),
  container(7, 'media', longImage),
  container(8, 'media', 'jellyfin/jellyfin:10.10.0'),
  { ...container(9, 'alerts', 'nginx:latest'), Status: 'Up 1 hour (unhealthy)' },
]

const images = [
  { Id: 'sha256:' + 'a'.repeat(64), RepoTags: [longImage], Size: 812345678, Created: 1760000000, in_use: true, used_by: ['monitoring-service-number-1-with-a-long-name'] },
  { Id: 'sha256:' + 'b'.repeat(64), RepoTags: ['grafana/grafana:11.2.0'], Size: 412345678, Created: 1750000000, in_use: true, used_by: ['monitoring-service-number-2'] },
]

// An anonymous volume is named by a 64-character hash.
const longVolume = 'f'.repeat(64)
const volumes = [
  { Name: longVolume, Driver: 'local', Mountpoint: `/var/lib/docker/volumes/${longVolume}/_data`, CreatedAt: '2026-09-01T00:00:00Z', in_use: false, used_by: [], size_bytes: 1000 },
  { Name: 'database-data', Driver: 'local', Mountpoint: '/var/lib/docker/volumes/database-data/_data', CreatedAt: '2026-09-01T00:00:00Z', in_use: true, used_by: ['monitoring-service-number-1-with-a-long-name'], size_bytes: 900000000 },
]

async function open(page: Page, path: string, width: number) {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const p = new URL(route.request().url()).pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (p === '/auth/setup-status') data = { setup_required: false }
    else if (p === '/cluster/status') data = { enabled: false }
    else if (p === '/docker/containers') data = containers
    else if (p === '/docker/containers/stats/batch') data = {}
    else if (p === '/docker/images') data = images
    else if (p === '/docker/volumes') data = volumes
    else if (p.startsWith('/docker/compose')) data = []
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto(path)
}

// A container's own line, by its name.
const named = (page: Page, n: number, project = 'media') =>
  page.getByRole('button', { name: `${project}-service-number-${n}-with-a-long-name`, exact: true })
const line = (page: Page, n: number) => page.locator('main li').filter({ has: named(page, n) })
const stackRow = (page: Page, name: string) => page.locator('main').getByRole('button', { name: new RegExp(`^${name} \\d`) })

// What of a line stands outside it, or over another part of it.
function spilling(page: Page) {
  return page.evaluate(() => [...document.querySelectorAll('main li')].flatMap((li) => {
    const card = li.getBoundingClientRect()
    const parts = [...li.children].map((el) => el.getBoundingClientRect()).filter((r) => r.width > 0 && r.height > 0)
    const out = [...li.querySelectorAll('button, a')].some((el) => {
      const r = el.getBoundingClientRect()
      return r.width > 0 && (r.left < card.left - 1 || r.right > card.right + 1)
    })
    const over = parts.some((p, i) => parts.some((q, j) => j > i && p.left < q.right - 1 && q.left < p.right - 1 && p.top < q.bottom - 1 && q.top < p.bottom - 1))
    return out || over ? [(li as HTMLElement).innerText.trim().slice(0, 40)] : []
  }))
}

// Table cells whose content paints outside their column. A clipped cell
// (ellipsis) stays inside it.
function spillingCells(page: Page) {
  return page.evaluate(() => [...document.querySelectorAll('table tbody td')]
    .filter((td) => {
      if (getComputedStyle(td).overflow !== 'visible') return false
      const cell = td.getBoundingClientRect()
      return td.scrollWidth > td.clientWidth + 1 || [...td.querySelectorAll('*')].some((el) => {
        const box = el.getBoundingClientRect()
        return box.width > 0 && (box.left < cell.left - 1 || box.right > cell.right + 1)
      })
    })
    .map((td) => (td as HTMLElement).innerText.trim().slice(0, 40) || 'row buttons'))
}

test('stacks start collapsed, open on demand, and stay open after a reload', async ({ page }) => {
  await open(page, '/docker/containers', 1280)
  await expect(stackRow(page, 'media')).toBeVisible()
  await expect(named(page, 7)).toHaveCount(0)
  await moreAction(page, 'Expand all')
  await expect(named(page, 7)).toBeVisible()
  await page.reload()
  await expect(named(page, 7)).toBeVisible()
})

// Collapsing by default must not hide a container that needs attention: it
// stands above the stacks, with the reason, and its name opens its log.
test('what needs attention stands first, says why, and opens on its log', async ({ page }) => {
  await open(page, '/docker/containers', 390)
  const first = page.locator('main li').first()
  await expect(first).toContainText('alerts-service-number-9')
  await expect(first).toContainText('Failing its health check.')
  await expect(first.getByRole('button', { name: 'Restart', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Needs attention 1' })).toBeVisible()
  await named(page, 9, 'alerts').click()
  await expect(page.getByRole('dialog').getByRole('tab', { name: 'Logs' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByRole('dialog')).toContainText('Failing its health check.')
})

test('a search shows what it found inside a collapsed stack, by name or by port', async ({ page }) => {
  await open(page, '/docker/containers', 1280)
  const search = page.getByRole('searchbox', { name: 'Search name, image or port' })
  await search.fill('jellyfin')
  await expect(named(page, 8)).toBeVisible()
  await search.fill(String(containers[2].Ports[0].PublicPort))
  await expect(named(page, 7)).toBeVisible()
  await search.fill('65001')
  await expect(page.getByText('No containers match your search')).toBeVisible()
})

test('a stack can still be closed during a search', async ({ page }) => {
  await open(page, '/docker/containers', 1280)
  await page.getByRole('searchbox').fill('service-number')
  await expect(named(page, 7)).toBeVisible()
  await stackRow(page, 'media').click()
  await expect(named(page, 7)).toHaveCount(0)
  await expect(named(page, 1, 'monitoring')).toBeVisible()
})

for (const width of [1440, 1100, 820, 360]) {
  test(`at ${width}px a container's line keeps to itself and its buttons are on screen`, async ({ page }) => {
    await open(page, '/docker/containers', width)
    await moreAction(page, 'Expand all')
    await expect(named(page, 7)).toBeVisible()
    expect(await spilling(page)).toEqual([])
    const more = await line(page, 7).getByRole('button', { name: /^More actions/ }).boundingBox()
    expect(more!.x + more!.width).toBeLessThanOrEqual(width)
  })
}

test('a long image name leaves the other columns and the delete button in view', async ({ page }) => {
  await open(page, '/docker/images', 1100)
  await expect(page.locator('table').getByTitle('grafana/grafana:11.2.0', { exact: true })).toBeVisible()
  expect(await spillingCells(page)).toEqual([])
  const del = await page.locator('table tbody tr').filter({ has: page.getByTitle(longImage, { exact: true }) }).getByRole('button', { name: 'Delete' }).boundingBox()
  const card = await page.locator('table').locator('..').boundingBox()
  expect(del!.x + del!.width).toBeLessThanOrEqual(card!.x + card!.width)
})

// A hash-named volume widened its column until the size, date and delete
// button sat past the card's right edge, with no sign of them.
test('a long volume name leaves the delete button in view', async ({ page }) => {
  await open(page, '/docker/volumes', 1280)
  await expect(page.locator('table').getByTitle(longVolume, { exact: true })).toBeVisible()
  const del = await page.locator('table tbody tr').filter({ has: page.getByTitle(longVolume, { exact: true }) }).getByRole('button', { name: 'Delete' }).boundingBox()
  const card = await page.locator('table').locator('..').boundingBox()
  expect(del!.x + del!.width).toBeLessThanOrEqual(card!.x + card!.width)
})

// A touch screen raises every icon button to a 44px target (index.css), so
// the line's buttons take more of it there.
test.describe('on a touch screen', () => {
  test.use({ hasTouch: true })

  test('the larger buttons still fit the line', async ({ page }) => {
    await open(page, '/docker/containers', 1100)
    expect(await page.evaluate(() => matchMedia('(pointer: coarse)').matches)).toBe(true)
    await moreAction(page, 'Expand all')
    await expect(named(page, 7)).toBeVisible()
    expect(await spilling(page)).toEqual([])
  })
})
