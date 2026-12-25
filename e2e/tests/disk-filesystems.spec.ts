import { test, expect, type Page } from '@playwright/test'

// The overview of the disks: how full each is, fullest first, the network
// drives among them. REST is a fixture; `sent` is what was asked to change.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const GB = 1024 ** 3
const fs = (mount_point: string, use_percent: number, extra: Record<string, unknown> = {}) => ({ source: `/dev/${mount_point.replace(/\W/g, '') || 'vda2'}`, fstype: 'ext4', size: 100 * GB, used: use_percent * GB, available: (100 - use_percent) * GB, use_percent, mount_point, ...extra })
const overlay = (id: string) => fs(`/var/lib/docker/rootfs/overlayfs/${id}`, 100, { source: 'overlay', fstype: 'overlay' })
const drive = (mount_point: string, extra: Record<string, unknown> = {}) => ({ type: 'cifs', source: `//nas.example.com${mount_point}`, server: 'nas.example.com', share: 'x', mount_point, options: '', managed: true, mounted: true, has_credentials: true, ...extra })
const BASE: Record<string, unknown> = {
  '/auth/setup-status': { setup_required: false }, '/cluster/status': { enabled: false },
  '/filesystems': [fs('/', 40, { protected: true }), fs('/data', 91), overlay('a1'), overlay('b2')],
  '/disks/overview': [], '/disks/network-shares': { shares: [] }, '/files/trash': { entries: [] },
  '/docker/images': [], '/docker/containers': [],
}

async function open(page: Page, path: string, extra: Record<string, unknown> = {}) {
  const sent: string[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const p = new URL(req.url()).pathname.replace('/api/v1', '')
    if (req.method() !== 'GET') sent.push(`${req.method()} ${p} ${req.postData() ?? ''}`.trim())
    const data = { ...BASE, ...extra }[p] ?? {}
    if (data === 'fails') return route.fulfill({ status: 500, json: { success: false, error: { code: 'FS_ERROR', message: 'df failed' } } })
    await route.fulfill({ json: { success: true, data: typeof data === 'function' ? data(req.postDataJSON()) : data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto(path)
  return sent
}
const lines = (page: Page) => page.locator('main ul').first().getByRole('listitem')

test('the fullest disk is first, and what the system mounts waits until asked for', async ({ page }) => {
  await open(page, '/disk/overview')
  await expect(lines(page)).toHaveCount(2)
  await expect(lines(page).first()).toContainText('/data91%91.0 GB of 100.0 GB used · 9.0 GB free')
  await expect(lines(page).first().getByRole('link')).toHaveAttribute('href', '/disk/usage?path=%2Fdata')
  await expect(page.getByText(/rootfs\/overlayfs/)).toHaveCount(0)
  await page.getByRole('button', { name: 'Show 2 used by the system' }).click()
  await expect(page.getByText(/rootfs\/overlayfs/)).toHaveCount(2)
})

// Unmount was offered for / too, and the server refused it.
test('only what can be unmounted offers it', async ({ page }) => {
  await open(page, '/disk/overview')
  await expect(page.getByRole('button', { name: 'More actions for /', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'More actions for /data' }).click()
  await expect(page.getByRole('menuitem')).toHaveText(['Unmount'])
})

test('a network drive that is not there comes first, and connects from its line', async ({ page }) => {
  const sent = await open(page, '/disk/overview', {
    '/filesystems': [fs('/', 40), fs('/mnt/well', 20, { source: '//nas.example.com/mnt/well', fstype: 'cifs' }), { ...fs('/mnt/quiet', 0, { source: '//nas.example.com/mnt/quiet', fstype: 'cifs', unresponsive: true }), size: 0, used: 0 }],
    '/disks/network-shares': { shares: [drive('/mnt/well', { managed: false }), drive('/mnt/quiet', { unresponsive: true }), drive('/mnt/off', { mounted: false })] },
  })
  await expect(lines(page)).toHaveCount(4)
  await expect(lines(page).nth(0)).toContainText('/mnt/offNot connected')
  await expect(lines(page).nth(1)).toContainText('/mnt/quietserver not responding')
  // One written into fstab by hand is not the panel's to remove.
  await expect(lines(page).nth(3)).toContainText('Written by hand in /etc/fstab')
  await page.getByRole('button', { name: 'More actions for /mnt/well' }).click()
  await expect(page.getByRole('menuitem')).toHaveText(['Disconnect'])
  await page.keyboard.press('Escape')
  await lines(page).nth(0).getByRole('button', { name: 'Connect' }).click()
  await expect.poll(() => sent).toEqual(['POST /disks/network-shares/mount {"mount_point":"/mnt/off"}'])
})

// A list that could not be read was drawn as "nothing there".
test('a list that cannot be read says so and hides none of the others', async ({ page }) => {
  await open(page, '/disk/overview', { '/disks/network-shares': 'fails', '/disks/overview': 'fails' })
  await expect(lines(page)).toHaveCount(2)
  await expect(page.getByRole('alert')).toHaveCount(2)
  await expect(page.getByText('No disks found')).toHaveCount(0)
})

// The mount worked but the fstab line could not be written: the server says
// so in `persisted: false`, and the page used to answer "Mounted
// successfully" all the same — the disk then vanished at the next boot.
test('a disk is picked, given a place, and one that is not kept across a reboot says so', async ({ page }) => {
  const part = (name: string, extra: Record<string, unknown>) => ({ name, size: 4 * GB, type: 'part', fstype: '', mountpoint: '', model: '', ...extra })
  const sent = await open(page, '/disk/overview', {
    '/disks/overview': [{ ...part('sdb', {}), type: 'disk', model: 'Example HDD', children: [part('sdb1', { fstype: 'ext4', label: 'My Photos' }), part('sdb2', { fstype: 'LVM2_member' }), part('sdb3', {})] }],
    '/filesystems/mount': { message: 'mounted, but it will not survive a reboot', persisted: false },
  })
  await page.getByRole('button', { name: 'Attach' }).click()
  await page.getByRole('menuitem', { name: 'Disk', exact: true }).click()
  const dialog = page.getByRole('dialog')
  // Only what holds a file system: not a volume group's member, not an empty one.
  await expect(dialog.getByLabel('Device').getByRole('option')).toHaveText(['Pick a device', /^sdb1 /, 'A device that is not listed…'])
  await dialog.getByLabel('Device').selectOption('sdb1')
  await expect(dialog.locator('#mount-point')).toHaveValue('/mnt/my-photos')
  // "Keep it after a reboot" is on by default.
  await dialog.getByRole('button', { name: 'Mount', exact: true }).click()
  await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'will not come back after a reboot' })).toBeVisible()
  await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'Mounted successfully' })).toHaveCount(0)
  expect(JSON.parse(sent[0].split(' ').slice(2).join(' '))).toMatchObject({ mount_point: '/mnt/my-photos' })
})

test('the usage page opens the fullest disk, and offers what can be freed on the one it is on', async ({ page }) => {
  await open(page, '/disk/usage', {
    '/files/trash': { entries: [{ id: '1', originalPath: '/a', name: 'a', deletedAt: '', size: 2 * GB, isDir: false }] },
    '/docker/containers': [{ Id: 'x', Names: ['/old'], State: 'exited' }],
    '/disks/usage': (body: { path: string }) => ({ path: body.path, size: 91 * GB, children: [{ path: '/data/small', size: GB }, { path: '/data/big', size: 80 * GB }] }),
  })
  await expect(page.getByRole('button', { name: '/data 91%' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('button', { name: /^(big|small)/ })).toHaveText([/big/, /small/])
  // The trash and Docker's files are under /var/lib, on the other disk.
  await expect(page.getByText('What can be freed now')).toHaveCount(0)
  await page.getByRole('button', { name: '/ 40%' }).click()
  await expect(page.getByText('Trash, 2.0 GB')).toBeVisible()
  await expect(page.getByText('Unused Docker images and stopped containers')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open in Files' })).toHaveAttribute('href', '/files?path=%2F')
})

// One scan of all of / outlasted the wait of any browser.
test('the folders of / are measured one by one, without other disks and the machine itself', async ({ page }) => {
  const sent = await open(page, '/disk/usage?path=%2F', {
    '/files': ['bin', 'data', 'opt', 'proc', 'var'].map((name) => ({ name, path: `/${name}`, isDir: true, size: 0, mode: '', modTime: '' })),
    '/disks/usage': (body: { path: string }) => ({ path: body.path, size: { '/var': 30, '/opt': 5, '/bin': 1 }[body.path]! * GB, children: [] }),
  })
  await expect(page.getByRole('button', { name: /^var/ })).toHaveCount(0)
  await page.getByRole('button', { name: 'Find the largest folders' }).click()
  await expect(page.getByRole('button', { name: /^(var|opt|bin|data|proc)/ })).toHaveText([/var.*30\.0 GB/, /opt.*5\.0 GB/, /bin.*1\.0 GB/])
  expect(sent.map((s) => JSON.parse(s.split(' ').slice(2).join(' ')).path).sort()).toEqual(['/bin', '/opt', '/var'])
})
