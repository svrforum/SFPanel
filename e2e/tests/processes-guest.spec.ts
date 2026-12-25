import { test, expect, type Page } from '@playwright/test'
import { comeBack } from './helpers'

// On a Proxmox VE host a VM is a QEMU process: TERM to it is a power cut. The
// list names the VM, and the kill dialog offers only Resume for it (the server
// refuses the rest with PROCESS_IS_GUEST). REST is a fixture.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const proc = (pid: number, name: string, extra: Record<string, unknown> = {}) => ({
  pid, ppid: 1, name, cpu: 1, memory: 1, rss: 1 << 20, nice: 0, status: 'sleep', user: 'root', command: name, ...extra,
})
const processes = [
  proc(4100, 'kvm', { command: '/usr/bin/kvm -id 100 -name vm100', vmid: 100 }),
  proc(4200, 'nginx'),
]

async function open(page: Page) {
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
    else if (path === '/system/processes/list') data = { processes, total: processes.length }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/processes')
}

test('a VM process is named as the VM and can only be resumed', async ({ page }) => {
  await open(page)
  const vmRow = page.getByRole('row', { name: /kvm/ })
  await expect(vmRow.getByText('VM 100', { exact: true })).toBeVisible()
  await expect(page.getByRole('row', { name: /nginx/ }).getByText(/^VM /)).toHaveCount(0)

  await vmRow.getByRole('button', { name: 'More actions for kvm' }).click()
  await page.getByRole('menuitem', { name: 'End…' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText(/This process is VM 100: killing it is pulling its power/)).toBeVisible()
  for (const name of ['End', 'Force end', 'Pause']) {
    await expect(dialog.getByRole('button', { name, exact: true })).toBeDisabled()
  }
  await expect(dialog.getByRole('button', { name: 'Resume' })).toBeEnabled()
})

// The tmux server holds every terminal session of an account: ending it ends
// them all. A program inside a session is an ordinary process.
test('the process that holds the terminal sessions is not offered to kill', async ({ page }) => {
  processes.push(proc(4300, 'tmux: server', { user: 'alice', holds_sessions: true }), proc(4301, 'node', { user: 'alice' }))
  await open(page)
  const row = page.getByRole('row', { name: /tmux: server/ })
  await expect(row.getByText('Terminal sessions', { exact: true })).toBeVisible()
  await expect(page.getByRole('row', { name: /node/ }).getByText('Terminal sessions')).toHaveCount(0)

  await row.getByRole('button', { name: 'More actions for tmux: server' }).click()
  await page.getByRole('menuitem', { name: 'End…' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText(/killing it would end them at once/)).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'End', exact: true })).toBeDisabled()
})

// A read that failed was a toast every fifteen seconds over a list that said
// nothing of its age.
test('a process list that could not be read again is kept, and says so above it', async ({ page }) => {
  await open(page)
  await expect(page.getByRole('row', { name: /nginx/ })).toBeVisible()
  let down = true
  await page.route('**/api/v1/system/processes/list', (route) => down
    ? route.fulfill({ status: 500, json: { success: false, error: { code: 'INTERNAL_ERROR', message: 'too many open files' } } })
    : route.fallback())
  await comeBack(page)
  const note = page.getByRole('main').getByRole('status').filter({ hasText: 'Could not refresh' })
  await expect(note).toContainText('too many open files')
  await expect(page.getByRole('row', { name: /nginx/ })).toBeVisible()
  await expect(page.locator('[data-sonner-toast]')).toHaveCount(0)
  down = false
  await note.getByRole('button', { name: 'Retry' }).click()
  await expect(note).toHaveCount(0)
})

// "node" and "MainThread" said nothing of what they are part of, and ending one
// inside a container only had Docker start it again.
test('a process says what it belongs to, and the way to stop that', async ({ page }) => {
  const id = 'ab'.repeat(32)
  processes.push(proc(4400, 'postgres', { container: id }), proc(4401, 'cupsd', { service: 'cups.service' }), proc(4402, 'vim', { service: 'sfpanel-ai-1000.service' }))
  await open(page)
  await page.route('**/api/v1/docker/containers', (route) => route.fulfill({ json: { success: true, data: [{ Id: id, Names: ['/shop-db'], State: 'running' }] } }))
  await page.reload()
  const row = (name: string) => page.getByRole('row', { name: new RegExp(name) })
  await expect(row('postgres').getByRole('link', { name: 'Container shop-db' })).toHaveAttribute('href', `/docker/containers?container=${id}`)
  await expect(row('cupsd').getByRole('link', { name: 'Service cups' })).toHaveAttribute('href', '/services?service=cups.service')
  await expect(row('vim').getByRole('link', { name: 'Terminal session' })).toBeVisible()
  await row('postgres').getByRole('button', { name: /^More actions/ }).click()
  await page.getByRole('menuitem', { name: 'End…' }).click()
  await expect(page.getByRole('dialog', { name: 'End postgres?' })).toContainText('Stop the container instead.')
})

test('on a phone the processes come first', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await open(page)
  await page.getByRole('button', { name: 'Memory', exact: true }).click()
  const card = page.getByText('nginx', { exact: true }).first()
  await expect(card).toBeVisible()
  expect((await card.boundingBox())!.y).toBeLessThan(500)
  await expect(page.getByText('1.0 MB').first()).toBeVisible()
  await expect(page.getByRole('button', { name: 'PID' })).toBeHidden()
})
