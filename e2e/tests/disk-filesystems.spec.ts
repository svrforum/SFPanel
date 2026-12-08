import { test, expect } from '@playwright/test'

// #107. Docker mounts an overlay per container, and on a busy host they buried
// the disks in the filesystem list. REST is a fixture.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const overlay = (id: string) => ({ source: 'overlay', fstype: 'overlay', size: 1, used: 1, available: 0, use_percent: 50, mount_point: `/var/lib/docker/rootfs/overlayfs/${id}` })

test('Docker overlays stay hidden until asked for', async ({ page }) => {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/filesystems') data = [
      { source: '/dev/vda2', fstype: 'ext4', size: 100, used: 40, available: 60, use_percent: 40, mount_point: '/' },
      overlay('a1'), overlay('b2'), overlay('c3'),
    ]
    else if (path === '/disks/overview' || path === '/disks/iostat' || path === '/docker/volumes') data = []
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/disk/filesystems')
  await expect(page.getByRole('cell', { name: '/dev/vda2' })).toBeVisible()
  await expect(page.getByText(/rootfs\/overlayfs/)).toHaveCount(0)
  await page.getByRole('button', { name: 'Show 3 Docker overlays' }).click()
  await expect(page.getByText(/rootfs\/overlayfs/)).toHaveCount(3)
})

// The mount worked but the fstab line could not be written: the server says
// so in `persisted: false`, and the page used to answer "Mounted
// successfully" all the same — the disk then vanished at the next boot.
test('a mount that could not be kept across a reboot says so', async ({ page }) => {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/filesystems') data = [{ source: '/dev/vda2', fstype: 'ext4', size: 100, used: 40, available: 60, use_percent: 40, mount_point: '/' }]
    else if (path === '/filesystems/mount') data = { message: '/dev/sdb1 mounted at /mnt/data, but it will not survive a reboot: read fstab: permission denied', persisted: false }
    else if (path === '/disks/overview' || path === '/disks/iostat' || path === '/docker/volumes') data = []
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/disk/filesystems')
  await page.getByRole('button', { name: 'Mount', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.locator('#mount-device').fill('/dev/sdb1')
  await dialog.locator('#mount-point').fill('/mnt/data')
  // "Keep it after a reboot" is on by default.
  await dialog.getByRole('button', { name: 'Mount', exact: true }).click()
  await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'will not come back after a reboot' })).toBeVisible()
  await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'Mounted successfully' })).toHaveCount(0)
})
