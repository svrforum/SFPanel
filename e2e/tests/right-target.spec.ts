import { test, expect, type Page, type WebSocketRoute } from '@playwright/test'
import { moreAction } from './helpers'

// What is pressed has to act on what was on screen when it was pressed. A
// delete dialog left open while the folder changed removed a file of the same
// name elsewhere; a cron job was deleted by its line number whatever job stood
// on that line by then; a log that answered late was shown under another log's
// name. REST is a fixture.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

type Answer = (path: string, query: URLSearchParams, method: string) => unknown

async function start(page: Page, answer: Answer) {
  const sent: string[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.replace('/api/v1', '')
    if (req.method() !== 'GET') sent.push(`${req.method()} ${path}${decodeURIComponent(url.search)}`)
    let data: unknown = await answer(path, url.searchParams, req.method())
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    await route.fulfill({ json: { success: true, data: data ?? {} } })
  })
  return sent
}

const file = (path: string) => ({ name: path.split('/').pop(), path, size: 1, mode: '-rw-r--r--', modTime: '2026-01-01T00:00:00Z', isDir: false, kind: 'text' })

test('a delete confirmed after Back removes the file the dialog named', async ({ page }) => {
  const sent = await start(page, (path, q, method) => {
    if (path === '/files' && method === 'DELETE') return { trashed: true }
    if (path !== '/files') return undefined
    const dir = q.get('path') || '/'
    return dir === '/srv'
      ? [{ ...file('/srv/data'), isDir: true, mode: 'drwxr-xr-x', kind: 'dir' }, file('/srv/docker-compose.yml')]
      : [file(`${dir}/docker-compose.yml`)]
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/files?path=/srv')
  await page.getByRole('row', { name: /data/ }).getByText('data', { exact: true }).dblclick()
  await expect(page).toHaveURL(/path=%2Fsrv%2Fdata|path=\/srv\/data/)
  await page.getByRole('row', { name: /docker-compose\.yml/ }).getByRole('button', { name: 'Actions' }).click()
  await page.getByRole('menuitem', { name: 'Delete' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('/srv/data/docker-compose.yml')).toBeVisible()
  await page.goBack()
  await dialog.getByRole('button', { name: 'Delete' }).click()
  await expect.poll(() => sent.filter((s) => s.startsWith('DELETE'))).toEqual(['DELETE /files?path=/srv/data/docker-compose.yml'])
})

test('a cron job is deleted by the line the page showed', async ({ page }) => {
  const sent = await start(page, (path) => path === '/cron'
    ? [{ id: 1, schedule: '0 2 * * *', command: 'old-report', enabled: true, raw: '0 2 * * * old-report', type: 'job' }]
    : undefined)
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/cron')
  await page.getByRole('row', { name: /old-report/ }).getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await expect.poll(() => sent).toContain('DELETE /cron/1?expected_raw=0 2 * * * old-report')
})

const sources = ['syslog', 'auth'].map((id) => ({ id, name: `${id} log`, path: `/var/log/${id}`, size: 1, exists: true, custom: false }))

test('a log that answers late is not shown under another name', async ({ page }) => {
  let releaseSyslog = () => {}
  const held = new Promise<void>((done) => { releaseSyslog = done })
  await start(page, async (path, q) => {
    if (path === '/logs/sources') return sources
    if (path !== '/logs/read') return undefined
    const source = q.get('source')
    if (source === 'syslog') await held
    return { source, lines: [`a line of ${source}`], total_lines: 1 }
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/logs?source=syslog')
  await page.getByRole('button', { name: /auth log/ }).click()
  await expect(page.getByText('a line of auth')).toBeVisible()
  releaseSyslog()
  await page.waitForTimeout(300)
  await expect(page.getByText('a line of auth')).toBeVisible()
  await expect(page.getByText('a line of syslog')).toHaveCount(0)
})

test('Live shows a line that is JSON, and each line once', async ({ page }) => {
  let read = ['one', 'two']
  let socket: WebSocketRoute | undefined
  await start(page, (path) => {
    if (path === '/logs/sources') return sources
    return path === '/logs/read' ? { source: 'syslog', lines: read, total_lines: read.length } : undefined
  })
  await page.routeWebSocket(/\/ws\/logs/, (ws) => { socket = ws; ws.send('three') })
  await page.goto('/logs?source=syslog')
  await expect(page.getByText('two', { exact: true })).toBeVisible()
  read = ['one', 'two', 'three']
  await moreAction(page, 'Live')
  await expect(page.getByText('three', { exact: true })).toHaveCount(1)
  await expect.poll(() => !!socket).toBe(true)
  socket!.send('{"level":"ERROR","line":42,"msg":"disk full"}')
  await expect(page.getByText(/disk full/)).toBeVisible()
  await expect(page.getByText('two', { exact: true })).toHaveCount(1)
})
