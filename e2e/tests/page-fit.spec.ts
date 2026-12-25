import { test, expect, type Locator, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

// What a page holds has to fit the width it is given: on the panels these were
// measured on, one long process name pushed CPU, memory and the kill button
// 8,000px off the table, a tablet stacked the partition note one letter per
// line, and a phone cut every service's name to "accounts-…". REST is a
// fixture; each test names the width it was seen at.
test.use({ locale: 'ko-KR' })

const answers: Record<string, unknown> = {
  '/auth/setup-status': { setup_required: false },
  '/cluster/status': { enabled: false },
  '/system/processes/list': {
    processes: [{
      pid: 4100, ppid: 1, name: `chrome-headless-shell --type=renderer ${'--field-trial-handle=3,i,1 '.repeat(60)}`,
      cpu: 12, memory: 1, rss: 1 << 20, nice: 0, status: 'sleep', user: 'root', command: 'x',
    }],
    total: 1,
  },
  '/system/services': {
    services: [{ name: 'accounts-daemon.service', description: 'Accounts Service', load_state: 'loaded', active_state: 'active', sub_state: 'running', enabled: 'enabled' }],
    total: 1,
  },
  '/disks/overview': [{
    name: 'sda', size: 512110190592, type: 'disk', fstype: '', mountpoint: '', model: 'Example SSD', serial: 'X1',
    rotational: false, readonly: false, transport: 'sata', state: 'live', vendor: '',
    children: [{ name: 'sda1', size: 1073741824, type: 'part', fstype: 'vfat', mountpoint: '/boot/efi', parttype_name: 'EFI System' }],
  }],
  '/disks/iostat': [],
  '/docker/volumes': [],
  '/filesystems': [
    { source: '/dev/sda2', fstype: 'ext4', size: 501809635328, used: 326846283776, available: 149434339328, use_percent: 69, mount_point: '/' },
    { source: 'none', fstype: 'tmpfs', size: 1048576, used: 0, available: 1048576, use_percent: 0, mount_point: '/run/credentials/systemd-journald.service' },
  ],
  '/files': [{ name: 'notes.txt', path: '/notes.txt', size: 1, mode: '-rw-r--r--', mod_time: '2026-01-01T00:00:00Z', is_dir: false, owner: 'root', group: 'root' }],
  '/cron': [],
  '/firewall/status': { active: false, rules: [] },
  '/network/status': { dns: { servers: [], search: [] }, routes: [], bonds: [], interfaces: [{
    name: 'enp2s0', type: 'ethernet', state: 'up', mac_address: '02:42:ac:11:00:02', mtu: 1500, speed: 1000, is_default: true,
    addresses: [{ address: '192.0.2.10', prefix: 24, family: 'ipv4' }], tx_bytes: 1, rx_bytes: 1,
  }] },
}

async function open(page: Page, path: string, width: number, height = 900) {
  await page.setViewportSize({ width, height })
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'ko')
    localStorage.setItem('sfpanel_language', 'ko')
  })
  await page.route('**/api/v1/**', async (route) => {
    const at = new URL(route.request().url()).pathname.replace('/api/v1', '')
    await route.fulfill({ json: { success: true, data: answers[at] ?? {} } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto(path)
}

const box = async (of: Locator) => (await of.boundingBox())!

test('a program that writes its whole command line into its name keeps its CPU column in sight', async ({ page }) => {
  await open(page, '/processes', 1440)
  const cpu = await box(page.getByRole('columnheader', { name: 'CPU', exact: true }))
  expect(cpu.x + cpu.width).toBeLessThan(1440)
})

test('a phone shows the whole name of a service, and its state on one line', async ({ page }) => {
  await open(page, '/services', 360, 740)
  const row = page.locator('[data-row="accounts-daemon.service"]')
  await expect(row).toContainText('accounts-daemon.service')
  expect((await box(row)).height).toBeLessThan(100)
  await expect(row.locator('.line-clamp-2').first()).toHaveText('accounts-daemon.service')
  expect(await row.locator('.line-clamp-2').first().evaluate((el) => el.scrollHeight - el.clientHeight)).toBeLessThanOrEqual(0)
})

for (const width of [360, 820]) {
  test(`the partition note reads as a line, not a column of letters, at ${width}px`, async ({ page }) => {
    await open(page, '/disk/partitions', width)
    expect((await box(page.getByRole('row', { name: /sda1/ }))).height).toBeLessThan(80)
  })

  test(`a file system is two lines at ${width}px`, async ({ page }) => {
    await open(page, '/disk/overview', width)
    expect((await box(page.getByRole('link', { name: /sda2/ }))).height).toBeLessThan(110)
  })
}

// Each page wrote its own head, in five orders, and its first line began
// anywhere from 180 to 600px down a phone. The frame draws one: a row of 44px
// whether or not the page has a button in it, the tabs where there are some,
// and 16px under them the page.
test('every page begins at the same place under its head on a phone', async ({ page }) => {
  test.setTimeout(90000)
  await open(page, '/services', 360, 740)
  for (const [path, tabbed] of [
    ['/services', true], ['/cron', true], ['/firewall/rules', true], ['/disk/overview', true], ['/network/interfaces', true],
    ['/files', false], ['/settings', false],
  ] as const) {
    // Judged with its answers drawn, not in the moment before they come.
    await page.goto(path, { waitUntil: 'networkidle' })
    const head = page.getByRole('main').locator('header').first()
    await expect(head.getByRole('heading', { level: 1 })).toBeVisible()
    await expect(head.locator('[data-tab-thumb]')).toHaveCount(tabbed ? 1 : 0)
    const row = await box(head.locator('> div').first())
    expect(row.height, path).toBe(44)
    const under = await box(page.locator('main header + *'))
    expect(under.y - row.y, path).toBe(tabbed ? 44 + 16 + 48 + 16 : 44 + 16)
  }
})

test('the tabs past the edge of a phone are hinted at, and the hint goes at the end', async ({ page }) => {
  await open(page, '/services', 320, 740)
  const strip = page.getByRole('main').locator('header nav, header nav > *').filter({ has: page.getByRole('link') }).last()
  await expect(strip).toHaveAttribute('data-more', 'end')
  await strip.evaluate((el) => { el.scrollLeft = el.scrollWidth })
  await expect(strip).toHaveAttribute('data-more', 'start')
})

test.describe('touch', () => {
  test.use({ hasTouch: true, isMobile: true })
  test('both halves of the upload button are the same height', async ({ page }) => {
    await open(page, '/files', 360, 740)
    const upload = await box(page.getByRole('button', { name: '업로드', exact: true }))
    const more = await box(page.getByRole('button', { name: '새로 만들기' }))
    expect(more.height).toBe(upload.height)
  })
})

test('an interface keeps its name beside its badges on a tablet', async ({ page }) => {
  await open(page, '/network/interfaces', 820)
  const name = page.getByText('enp2s0', { exact: true })
  await expect(name).toBeVisible()
  expect(await name.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0)
})

// The Android app adds a style of its own (panel.js), with a floor of 48px for
// every button and tab. The pages fit in a browser and did not in the app: the
// six tabs of settings stood on top of one another, and the boxes to tick in
// the file list were empty squares as large as a button.
test.describe('in the app', () => {
  test.use({ hasTouch: true, isMobile: true })
  const inApp = async (page: Page, path: string, width: number) => {
    await open(page, path, width)
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await page.evaluate(readFileSync(resolve(__dirname, '../../android/app/src/main/assets/panel.js'), 'utf8'))
  }
  for (const width of [360, 412]) {
    test(`no word stands on another in a strip of tabs at ${width}px`, async ({ page }) => {
      for (const path of ['/settings', '/disk/overview', '/packages', '/firewall/rules']) {
        await inApp(page, path, width)
        const strip = page.getByRole('main').locator('[data-tab-thumb]').locator('..').first()
        await expect(strip).toBeVisible()
        const over = await strip.evaluate((el) => {
          const words = [...el.querySelectorAll<HTMLElement>('a,button')].map((tab) => {
            const range = document.createRange()
            range.selectNodeContents(tab)
            const { left, right } = range.getBoundingClientRect()
            return { text: tab.innerText, left, right }
          })
          return words.slice(1).filter((w, i) => w.left < words[i].right).map((w) => w.text)
        })
        expect(over, path).toEqual([])
      }
    })
  }

  test('a box to tick keeps its size, with room for a finger around it', async ({ page }) => {
    await inApp(page, '/files', 390)
    const tick = page.getByRole('main').getByRole('checkbox').first()
    const { width, height } = await box(tick)
    expect([Math.round(width), Math.round(height)]).toEqual([16, 16])
    // 12px beside the box is still the box.
    const { x, y } = await box(tick)
    expect(await page.evaluate(([px, py]) => document.elementFromPoint(px, py)?.closest('[role=checkbox]') !== null, [x + width + 10, y + height / 2] as const)).toBe(true)
  })
})

// Beside the menu a tablet has less room than its window is wide: the table was
// drawn all the same, and the buttons at the end of its rows were past the edge.
test('the buttons of a stack are in sight on a tablet', async ({ page }) => {
  for (const width of [820, 1024, 1280]) {
    await open(page, '/logs', width)
    // After the fixture's own answers, so that this one is asked first.
    await page.route('**/api/v1/docker/containers', (route) => route.fulfill({ json: { success: true, data: [
      { Id: 'a'.repeat(64), Names: ['/shop-web-1'], Image: 'nginx', State: 'running', Status: 'Up 1 hour', Ports: [], Labels: { 'com.docker.compose.project': 'shop' }, Created: 1 },
    ] } }))
    await page.route('**/api/v1/docker/compose', (route) => route.fulfill({ json: { success: true, data: [] } }))
    await page.goto('/docker/containers')
    // Opened once: it is still open at the next width.
    const stack = page.getByRole('main').getByRole('button', { name: /^shop \d/ })
    await expect(stack).toBeVisible()
    if (await stack.getAttribute('aria-expanded') === 'false') await stack.click()
    const restart = page.getByRole('main').getByRole('button', { name: /재시작/ }).filter({ visible: true }).first()
    await expect(restart).toBeVisible()
    const { x, width: w } = await box(restart)
    expect(x + w, String(width)).toBeLessThanOrEqual(width - 16)
  }
})
