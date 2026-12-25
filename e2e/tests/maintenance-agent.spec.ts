import { test, expect, type Page } from '@playwright/test'

// Backup and restore under Settings → System, with a cluster node selected.
// The screen warned every node of Raft state an agent does not hold, never
// said that a manager's backup is refused on an agent (and carries the
// cluster's JWT key there), showed that refusal in English, restored a
// scheduled backup without the cluster question and without waiting, and
// after an upload restore of another node reloaded as soon as this manager
// answered. Mocked API: a cluster of m-1 (this manager), m-2 and agent-1.
test.use({ viewport: { width: 1400, height: 1000 }, locale: 'en-US' })

const base = { status: 'online', joined_at: '2026-01-01T00:00:00Z', last_seen: new Date().toISOString() }
const nodes = [
  { ...base, id: 'm-1', name: 'm-1', kind: 'manager', role: 'voter', grpc_address: '192.0.2.1:3629', api_address: '192.0.2.1:3628' },
  { ...base, id: 'm-2', name: 'm-2', kind: 'manager', role: 'voter', grpc_address: '192.0.2.2:3629', api_address: '192.0.2.2:3628' },
  { ...base, id: 'agent-1', name: 'agent-1', kind: 'agent', role: '', grpc_address: '198.51.100.1:3629', api_address: '198.51.100.1:3628' },
]

const archive = 'sfpanel-backup-2026-10-30-0300.tar.gz'
const restored = { status: 200, json: { success: true, data: { message: 'Backup restored. Service restarting...' } } }
type Reply = { status: number; json: unknown }

interface Mock {
  /** Restore POSTs, path and ?node= (null = this manager). */
  restores: { path: string; node: string | null }[]
  /** /system/info?node= values asked after the restore. */
  infoAfter: (string | null)[]
  /** Whether the selected node answers /system/info. */
  setDown: (down: boolean) => void
}

async function mock(page: Page, selected: string, restore: Reply = restored): Promise<Mock> {
  const restores: Mock['restores'] = []
  const infoAfter: Mock['infoAfter'] = []
  let down = false
  await page.addInitScript((node) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_current_node', node)
  }, selected)
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    if (path === '/system/restore' || path === '/system/restore/file') {
      restores.push({ path, node: url.searchParams.get('node') })
      await route.fulfill({ status: restore.status, json: restore.json })
      return
    }
    if (path === '/system/info' && restores.length > 0) {
      infoAfter.push(url.searchParams.get('node'))
      if (down) {
        await route.fulfill({ status: 502, json: { success: false, error: { code: 'CLUSTER_PROXY_FAILED', message: 'node unreachable' } } })
        return
      }
    }
    let body: unknown = {}
    if (path === '/auth/setup-status') body = { setup_required: false }
    else if (path === '/cluster/status') body = { enabled: true, name: 'lab', node_count: 3, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/nodes') body = { nodes, local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/overview') body = { name: 'lab', node_count: 3, leader_id: 'm-1', nodes, metrics: [] }
    else if (path === '/cluster/events') body = { events: [] }
    else if (path === '/system/info') body = { host: { hostname: 'host-a', kernel: '6.8', uptime: 60 }, metrics: {}, version: '0.79.4' }
    else if (path === '/system/backup/schedule') body = {
      schedule: { enabled: true, interval_hours: 24, retention: 7 },
      files: [{ name: archive, size: 2048, mod_time: '2026-10-30T03:00:00Z' }],
    }
    await route.fulfill({ json: { success: true, data: body } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  return { restores, infoAfter, setDown: (d) => { down = d } }
}

const agentNote = "This node is an agent: only its own backups restore here. A manager's backup is refused, and it holds the cluster's JWT key — do not upload one."
const managerWarn = /The cluster's server list and keys do not go back with it/

async function openSystem(page: Page) {
  await page.goto('/settings?scope=node&tab=system')
  await expect(page.getByRole('heading', { name: 'Backups', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: /^More for the backup of/ })).toBeVisible()
}

async function upload(page: Page) {
  await page.setInputFiles('[data-restore-file]', { name: 'backup.tar.gz', mimeType: 'application/gzip', buffer: Buffer.from('not really an archive') })
}

const row = (page: Page) => page.getByRole('button', { name: /^More for the backup of/ })
const confirmDialog = (page: Page) => page.getByRole('dialog')

test('an agent says which backups restore on it, and asks nothing about Raft', async ({ page }) => {
  const m = await mock(page, 'agent-1')
  await openSystem(page)
  await page.getByText('Restore from a file…').click()
  await expect(page.getByText(agentNote)).toBeVisible()

  await upload(page)
  // One question, which says what is replaced and nothing of a manager.
  await expect(confirmDialog(page)).toContainText('Its link to the cluster stays.')
  await expect(confirmDialog(page)).toContainText("Stacks' compose files and .env are overwritten")
  await expect(confirmDialog(page).getByText(managerWarn)).toHaveCount(0)
  await confirmDialog(page).getByRole('button', { name: 'Restore', exact: true }).click()
  await expect.poll(() => m.restores.length).toBe(1)
  expect(m.restores[0]).toEqual({ path: '/system/restore', node: 'agent-1' })
})

test('a manager shows no agent note', async ({ page }) => {
  await mock(page, 'm-2')
  await openSystem(page)
  await page.getByText('Restore from a file…').click()
  await expect(page.getByRole('button', { name: 'Select Backup File' })).toBeVisible()
  await expect(page.getByText(agentNote)).toHaveCount(0)
})

test("a manager's backup refused on an agent is worded", async ({ page }) => {
  // The role refusal answers 400, the status every other bad archive gets.
  await mock(page, 'agent-1', { status: 400, json: { success: false, error: {
    code: 'RESTORE_MANAGER_BACKUP_ON_AGENT',
    message: "Refusing to restore: this backup is a cluster manager's. It holds the cluster's admin account and JWT key, which an agent must not hold — restore it on a manager",
  } } })
  await openSystem(page)
  // The node list says agent-1 is an agent; before it, the screen asks as for a manager.
  await page.getByText('Restore from a file…').click()
  await expect(page.getByText(agentNote)).toBeVisible()
  await upload(page)
  await confirmDialog(page).getByRole('button', { name: 'Restore', exact: true }).click()
  await expect(page.getByText("A manager's backup holds the cluster's secrets and does not go on an agent.")).toBeVisible()
  await expect(page.getByText(/Refusing to restore/)).toHaveCount(0)
  // Nothing restarts after a refusal: the button comes back. It used to stay
  // on "Restoring..." until a reload.
  await expect(page.getByRole('button', { name: 'Select Backup File' })).toBeEnabled()
})

test('a scheduled backup restore asks the cluster question and waits for the node', async ({ page }) => {
  await page.clock.install()
  const m = await mock(page, 'm-2')
  await openSystem(page)
  await row(page).click()
  await page.getByRole('menuitem', { name: 'Restore this backup…' }).click()
  // The same question the upload path asks, before anything is sent.
  await expect(confirmDialog(page).getByText(managerWarn)).toBeVisible()
  await expect(confirmDialog(page)).toContainText('The present state is backed up first')
  expect(m.restores).toHaveLength(0)
  m.setDown(true)
  await confirmDialog(page).getByRole('button', { name: 'Restore', exact: true }).click()
  await expect.poll(() => m.restores.length).toBe(1)
  expect(m.restores[0]).toEqual({ path: '/system/restore/file', node: 'm-2' })
  await page.evaluate(() => { (window as unknown as { before: boolean }).before = true })

  // m-2 is restarting; this manager answers its own probe all along.
  await page.clock.runFor(3100)
  await page.clock.runFor(2100)
  await page.clock.runFor(2100)
  await expect.poll(() => m.infoAfter.length).toBeGreaterThan(1)
  expect(m.infoAfter.every((n) => n === 'm-2')).toBe(true)
  expect(await page.evaluate(() => (window as unknown as { before?: boolean }).before)).toBe(true)

  m.setDown(false)
  await page.clock.runFor(2100)
  // A read the reload cuts short throws, and a poll does not retry a throw:
  // count it as not reloaded yet and read the new page next time.
  await expect.poll(() => page.evaluate(() => (window as unknown as { before?: boolean }).before).catch(() => 'reloading')).toBeUndefined()
})

test('an upload restore waits for the selected node, not this one', async ({ page }) => {
  await page.clock.install()
  const m = await mock(page, 'm-2')
  await openSystem(page)
  await upload(page)
  await confirmDialog(page).getByText(managerWarn).waitFor()
  m.setDown(true)
  await confirmDialog(page).getByRole('button', { name: 'Restore', exact: true }).click()
  await expect.poll(() => m.restores.length).toBe(1)
  await page.evaluate(() => { (window as unknown as { before: boolean }).before = true })

  await page.clock.runFor(3100)
  await page.clock.runFor(2100)
  await page.clock.runFor(2100)
  await expect.poll(() => m.infoAfter.length).toBeGreaterThan(1)
  expect(await page.evaluate(() => (window as unknown as { before?: boolean }).before)).toBe(true)

  m.setDown(false)
  await page.clock.runFor(2100)
  // A read the reload cuts short throws, and a poll does not retry a throw:
  // count it as not reloaded yet and read the new page next time.
  await expect.poll(() => page.evaluate(() => (window as unknown as { before?: boolean }).before).catch(() => 'reloading')).toBeUndefined()
})

test("a manager's backup download says it holds the cluster's JWT key", async ({ page }) => {
  await mock(page, 'm-2')
  await openSystem(page)
  await row(page).click()
  await page.getByRole('menuitem', { name: 'Download' }).click()
  await expect(confirmDialog(page).getByText("A manager's backup holds the cluster's JWT key (config.yaml) and the admin account. Keep it somewhere safe.")).toBeVisible()
})

// On a phone the three buttons of a backup row went past the clipped edge of
// the page and squeezed the archive's name to nothing.
test.describe('a phone', () => {
  test.use({ viewport: { width: 320, height: 640 }, hasTouch: true })
  test('a backup is one row: when it was made, how large, and a menu', async ({ page }) => {
    await mock(page, 'm-2')
    await openSystem(page)
    const line = page.getByRole('list', { name: 'Backups' }).getByRole('listitem')
    await expect(line).toHaveCount(1)
    await expect(line).toContainText('2.0 KB')
    const box = (await row(page).boundingBox())!
    expect(box.x + box.width).toBeLessThanOrEqual(320)
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(40)
    expect(await page.evaluate(() => document.querySelector('main')!.scrollWidth <= document.querySelector('main')!.clientWidth)).toBe(true)
  })
})

// It read "last run … Success" in green over a schedule that was off, and
// turning it on took a tick, a scroll and a save.
test('the first line says whether backups are made, and one press turns them on', async ({ page }) => {
  await mock(page, 'm-1')
  let schedule: Record<string, unknown> = { enabled: false, interval_hours: 12, retention: 5, last_run: null, last_status: '', last_error: '' }
  const sent: unknown[] = []
  await page.route('**/api/v1/system/backup/schedule*', async (route) => {
    if (route.request().method() === 'PUT') {
      sent.push(route.request().postDataJSON())
      schedule = { ...schedule, enabled: true }
      await route.fulfill({ json: { success: true, data: {} } })
      return
    }
    await route.fulfill({ json: { success: true, data: { schedule, files: [], dir: '/srv/backups' } } })
  })
  await page.goto('/settings?tab=system')
  await expect(page.getByText('Scheduled backups are off, and there is none yet.')).toBeVisible()
  await expect(page.getByText('Kept on this server (/srv/backups)')).toBeVisible()
  await page.getByRole('button', { name: 'Turn on scheduled backups' }).click()
  await expect(page.getByText('the first is made within 10 minutes')).toBeVisible()
  expect(sent).toEqual([expect.objectContaining({ enabled: true, interval_hours: 12, retention: 5 })])
  schedule = { ...schedule, last_run: new Date(Date.now() - 3_600_000).toISOString(), last_status: 'error', last_error: 'no space left on device' }
  await page.reload()
  await expect(page.getByText('The last backup failed · 1 hour ago')).toBeVisible()
  await expect(page.getByText('no space left on device')).toBeVisible()
})

// No room for the backup that comes first, or a database too broken to copy:
// asked once more with what going on costs, and sent again without it.
test('a restore whose first step fails is asked again', async ({ page }) => {
  await mock(page, 'agent-1')
  const asked: string[] = []
  await page.route('**/api/v1/system/restore?**', async (route) => {
    const q = new URL(route.request().url()).searchParams
    asked.push(q.get('save_first') ?? 'yes')
    await route.fulfill(q.get('save_first') === '0'
      ? { status: 200, json: { success: true, data: { message: 'ok', saved: '' } } }
      : { status: 409, json: { success: false, error: { code: 'RESTORE_SAVE_FIRST_FAILED', message: 'x', details: { reason: 'no space left on device' } } } })
  })
  await openSystem(page)
  await upload(page)
  await confirmDialog(page).getByRole('button', { name: 'Restore', exact: true }).click()
  await expect(confirmDialog(page)).toContainText('no space left on device')
  await confirmDialog(page).getByRole('button', { name: 'Restore anyway' }).click()
  await expect.poll(() => asked).toEqual(['yes', '0'])
})
