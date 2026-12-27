import { test, expect, type Page } from '@playwright/test'

// The file manager's keyboard, deletes, failures and directory links. REST is
// a fixture: nothing here reads or changes a real filesystem.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const owner = { uid: 1000, gid: 1000, user: 'tester', group: 'tester' }
const entry = (dir: string, name: string, extra: Record<string, unknown> = {}) => ({
  name, path: `${dir}/${name}`, isDir: false, size: 120, modTime: '2026-01-01T00:00:00Z', mode: '-rw-r--r--', kind: 'text', owner, ...extra,
})
const LISTINGS: Record<string, unknown[]> = {
  '/srv': [
    entry('/srv', 'data', { isDir: true, size: 4096, mode: 'drwxr-xr-x' }),
    // A link to a directory, as /bin is on a merged-/usr system.
    entry('/srv', 'web', { size: 8, mode: 'lrwxrwxrwx', linkTarget: '/opt/web', targetIsDir: true }),
    entry('/srv', 'notes.txt'),
    entry('/srv', 'mounted.txt'),
  ],
  '/srv/data': [entry('/srv/data', 'inside.txt')],
  '/srv/web': [entry('/srv/web', 'compose.yml')],
  '/srv/pack': [entry('/srv/pack', 'app.tar.gz', { kind: 'archive' })],
}

/** `slow` holds the listings that answer late, with the delay in ms. */
async function openFiles(page: Page, path = '/srv', slow: Record<string, number> = {}) {
  const deleted: string[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const url = new URL(req.url())
    const p = url.pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (p === '/auth/setup-status') data = { setup_required: false }
    else if (p === '/cluster/status') data = { enabled: false }
    else if (p === '/files/trash') data = { entries: [], retentionDays: 7 }
    else if (p === '/files' && req.method() === 'DELETE') {
      const target = url.searchParams.get('path') ?? ''
      deleted.push(target)
      // The trash is on another filesystem than this one.
      data = { path: target, trashed: !target.endsWith('mounted.txt') }
    } else if (p === '/files') {
      const delay = slow[url.searchParams.get('path') ?? '/']
      if (delay) await new Promise((resolve) => setTimeout(resolve, delay))
      const listing = LISTINGS[url.searchParams.get('path') ?? '/']
      if (!listing) {
        await route.fulfill({ status: 403, json: { success: false, error: { code: 'PERMISSION_DENIED', message: 'permission denied' } } })
        return
      }
      data = listing
    }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto(`/files?path=${encodeURIComponent(path)}`)
  const table = page.locator('table')
  return { table, deleted, nameOf: (i: number) => table.locator(`[data-row-index="${i}"] [data-row-open]`) }
}

test('the arrows move the focus between rows, and Enter elsewhere presses what has it', async ({ page }) => {
  const f = await openFiles(page)
  await expect(f.nameOf(0)).toHaveText('data')
  await f.nameOf(0).focus()
  await page.keyboard.press('ArrowDown')
  await expect(f.nameOf(1)).toBeFocused()
  await page.keyboard.press('End')
  await expect(f.nameOf(3)).toBeFocused()
  // Enter on a button used to open the row the arrows had reached.
  await page.getByRole('button', { name: 'New', exact: true }).focus()
  await page.keyboard.press('Enter')
  await page.getByRole('menuitem', { name: 'New Folder' }).press('Enter')
  await expect(page.getByRole('dialog', { name: 'Create New Folder' })).toBeVisible()
  expect(new URL(page.url()).searchParams.get('path')).toBe('/srv')
  await page.keyboard.press('Escape')
  // Enter on a row's name opens it, as the button does.
  await f.nameOf(0).focus()
  await page.keyboard.press('Enter')
  await expect.poll(() => new URL(page.url()).searchParams.get('path')).toBe('/srv/data')
  // Backspace from the listing goes back up. From the new listing: a name
  // focused in the one being replaced goes with it, and the key with it.
  await expect(f.nameOf(0)).toHaveText('inside.txt')
  await f.nameOf(0).focus()
  await page.keyboard.press('Backspace')
  await expect.poll(() => new URL(page.url()).searchParams.get('path')).toBe('/srv')
})

test('keys pressed in a dialog stay in the dialog', async ({ page }) => {
  const f = await openFiles(page)
  await f.nameOf(2).focus()
  await page.keyboard.press('ArrowDown')
  await page.locator('[data-row-index="2"]').getByRole('button', { name: 'Actions' }).click()
  await page.getByRole('menuitem', { name: 'Permissions' }).click()
  const dialog = page.getByRole('dialog', { name: 'Permissions' })
  const box = dialog.getByRole('checkbox', { name: 'Everyone Write' })
  await expect(box).not.toBeChecked()
  await box.focus()
  await page.keyboard.press('Space')
  // The box ticked, and no row behind the dialog was selected.
  await expect(box).toBeChecked()
  await expect(page.getByText(/\d+ selected/)).toHaveCount(0)
  await page.keyboard.press('Backspace')
  expect(new URL(page.url()).searchParams.get('path')).toBe('/srv')
  await expect(dialog).toBeVisible()
  await expect(dialog.getByRole('textbox', { name: 'Owner' })).toHaveValue('tester')
})

const remove = async (page: Page, row: number) => {
  await page.locator(`table [data-row-index="${row}"]`).getByRole('button', { name: 'Actions' }).click()
  await page.getByRole('menuitem', { name: 'Delete' }).click()
}

test('a delete says it went to the trash, or that it could not', async ({ page }) => {
  const f = await openFiles(page)
  // Not on the row: behind the menu, last and behind a line.
  await expect(page.locator('[data-row-index]').getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0)
  await remove(page, 3)
  const confirm = page.getByRole('dialog', { name: 'Delete "notes.txt"?' })
  await expect(confirm).toContainText('It moves to the trash')
  await confirm.getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(page.getByText('"notes.txt" moved to the trash')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Open trash' })).toBeVisible()
  await remove(page, 2)
  await page.getByRole('dialog', { name: 'Delete "mounted.txt"?' }).getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(page.getByText('"mounted.txt" was on another disk than the trash and has been deleted permanently')).toBeVisible()
  expect(f.deleted).toEqual(['/srv/notes.txt', '/srv/mounted.txt'])
})

test('a folder that cannot be listed says why, with a retry, not that it is empty', async ({ page }) => {
  await openFiles(page, '/srv/locked')
  await expect(page.getByText('Could not load this folder')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible()
  await expect(page.getByText('This folder is empty')).toHaveCount(0)
})

// A listing that answers after the folder changed belongs to the folder left
// behind: leaving a folder still loading showed its entries under /srv.
test('a listing that answers after the folder changed is dropped', async ({ page }) => {
  const f = await openFiles(page, '/srv', { '/srv/data': 1500 })
  const crumbs = page.getByRole('navigation', { name: 'Current path' })
  const here = crumbs.locator('[aria-current="page"]')
  const late = page.waitForResponse((r) => new URL(r.url()).searchParams.get('path') === '/srv/data')
  await f.nameOf(0).click()
  await expect(here).toHaveText('data')
  await crumbs.getByRole('button', { name: 'srv', exact: true }).click()
  await expect(here).toHaveText('srv')
  await expect(f.nameOf(0)).toHaveText('data')
  await late
  await page.waitForTimeout(500)
  await expect(f.nameOf(0)).toHaveText('data')
  await expect(page.getByText('inside.txt')).toHaveCount(0)
})

test('a link to a directory is a folder: no editor, and a click goes into it', async ({ page }) => {
  const f = await openFiles(page)
  await expect(f.nameOf(1)).toContainText('web')
  await expect(page.locator('table [data-row-index="1"]').getByRole('button', { name: 'Download' })).toHaveCount(0)
  await f.nameOf(1).click()
  await expect.poll(() => new URL(page.url()).searchParams.get('path')).toBe('/srv/web')
  await expect(f.nameOf(0)).toHaveText('compose.yml')
})

test('the folder on screen and each folder row offer a terminal opened there', async ({ page }) => {
  await page.addInitScript(() => { const push = history.pushState.bind(history); (window as any).__pushed = []; history.pushState = (s, u, url) => { (window as any).__pushed.push(String(url)); push(s, u, url) } })
  const { table } = await openFiles(page)
  await page.getByRole('button', { name: 'More actions' }).click()
  await expect(page.getByRole('menuitem', { name: 'Open a terminal here' })).toHaveAttribute('href', '/terminal?dir=%2Fsrv')
  await page.keyboard.press('Escape')
  await table.getByRole('row', { name: /notes\.txt/ }).getByRole('button', { name: 'Actions' }).click()
  await expect(page.getByRole('menuitem', { name: 'Open a terminal here' })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await table.getByRole('row', { name: /\bdata\b/ }).getByRole('button', { name: 'Actions' }).click()
  await page.getByRole('menuitem', { name: 'Open a terminal here' }).click()
  await expect.poll(() => page.evaluate(() => (window as any).__pushed)).toContain('/terminal?dir=%2Fsrv%2Fdata')
})

// The toolbar is wider than a laptop's window once a sidebar is beside it. It
// is meant to wrap; it did not, and its buttons were drawn over the search box.
test('at a laptop width the toolbar wraps instead of covering the search box', async ({ page }) => {
  await openFiles(page)
  const search = page.getByRole('searchbox', { name: 'Search this folder' })
  await expect(search).toBeVisible()
  // The controls whose boxes fall on the search box's, other than its own.
  const covered = await search.evaluate((input) => {
    const r = input.getBoundingClientRect()
    return [...document.querySelectorAll('button, a')]
      .filter((el) => !input.parentElement!.contains(el))
      .filter((el) => {
        const b = el.getBoundingClientRect()
        return b.width > 0 && b.left < r.right && b.right > r.left && b.top < r.bottom && b.bottom > r.top
      })
      .map((el) => el.getAttribute('aria-label') || el.textContent?.trim() || el.tagName)
  })
  expect(covered).toEqual([])
})

test('extracting over files that are there asks first, by name, and writes nothing until told', async ({ page }) => {
  await openFiles(page, '/srv/pack')
  const asked: Record<string, unknown>[] = []
  await page.route('**/api/v1/files/extract*', async route => {
    const body = route.request().postDataJSON() as Record<string, unknown>
    asked.push(body)
    await route.fulfill(body.overwrite
      ? { json: { success: true, data: { dest: '/srv/pack/app', entries: 12, skipped: 0 } } }
      : { status: 409, json: { success: false, error: { code: 'DESTINATION_EXISTS', message: '5 files of the archive are already in /srv/pack/app', details: { count: '5', names: 'compose.yml\n.env\nconf/app.conf' } } } })
  })
  const extract = async () => {
    await page.locator('table [data-row-index="0"]').getByRole('button', { name: 'Actions' }).click()
    await page.getByRole('menuitem', { name: 'Extract archive' }).click()
    await page.getByRole('dialog', { name: 'Extract archive' }).getByRole('button', { name: 'Extract', exact: true }).click()
  }
  const question = page.getByRole('alertdialog', { name: 'Replace 5 files?' }).or(page.getByRole('dialog', { name: 'Replace 5 files?' }))

  await extract()
  await expect(question).toContainText('compose.yml, .env, conf/app.conf and 2 more')
  await question.getByRole('button', { name: 'Cancel' }).click()
  await expect(question).toBeHidden()
  expect(asked).toEqual([{ path: '/srv/pack/app.tar.gz', dest: '/srv/pack/app' }])

  await extract()
  await question.getByRole('button', { name: 'Replace' }).click()
  await expect(page.getByText('Extracted 12 entries')).toBeVisible()
  expect(asked[2]).toEqual({ path: '/srv/pack/app.tar.gz', dest: '/srv/pack/app', overwrite: true })
})

// A search of a large folder takes a while. Emptied before it answered, the
// box went back to the folder and the answer then replaced the list anyway,
// under an empty box.
test('a search given up before it answers does not come back over the folder', async ({ page }) => {
  await openFiles(page)
  let answered = 0
  await page.route('**/api/v1/files/search**', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 1200))
    await route.fulfill({ json: { success: true, data: { results: [entry('/srv/data', 'inside.txt')], count: 1, truncated: false } } })
    answered++
  })
  const search = page.getByRole('searchbox', { name: 'Search this folder' })
  await search.fill('inside')
  await search.press('Enter')
  await page.getByRole('button', { name: 'Clear search' }).click()
  // The folder is there at once, not when the search is done with it.
  await expect(page.locator('table').getByText('notes.txt')).toBeVisible({ timeout: 1000 })
  await expect.poll(() => answered).toBe(1)
  await page.waitForTimeout(300)
  await expect(page.locator('table').getByText('notes.txt')).toBeVisible()
  await expect(page.locator('table').getByText('inside.txt')).toHaveCount(0)
})

// Every visit to the same stack's folder began at /.
test('a bare address opens the folder this server was last left in, and the root once that is gone', async ({ page }) => {
  await openFiles(page, '/srv/data')
  await expect(page.locator('table').getByText('inside.txt')).toBeVisible()
  await page.goto('/files')
  await expect(page).toHaveURL(/\/files\?path=%2Fsrv%2Fdata$/)
  await expect(page.locator('table').getByText('inside.txt')).toBeVisible()
  // Another server's folder is its own.
  expect(await page.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith('sfpanel-files-last')))).toEqual(['sfpanel-files-last:local'])
  await page.evaluate(() => localStorage.setItem('sfpanel-files-last:local', '/srv/gone'))
  await page.route('**/api/v1/files?path=%2Fsrv%2Fgone', (route) => route.fulfill({ status: 404, json: { success: false, error: { code: 'NOT_FOUND', message: 'Directory not found' } } }))
  await page.route('**/api/v1/files?path=%2F', (route) => route.fulfill({ json: { success: true, data: [entry('', 'srv', { isDir: true })] } }))
  const asked: string[] = []
  page.on('request', (r) => { const u = new URL(r.url()); if (u.pathname === '/api/v1/files') asked.push(u.searchParams.get('path') ?? '/') })
  await page.goto('/files')
  await expect(page.locator('table').getByText('srv', { exact: true })).toBeVisible()
  await expect(page).toHaveURL(/\/files$/)
  // The folder that is gone is never gone back to: asked for a second time, its
  // refusal was no longer the arrival's and stayed on screen.
  await page.waitForTimeout(500)
  expect(asked).toEqual(['/srv/gone', '/'])
})

// The editor: opened as the file it is, a link by the file it leads to.
async function editor(page: Page) {
  const writes: { path: string; content: string; expect_mod_time?: string }[] = []
  let stale = false
  await openFiles(page)
  await page.route('**/api/v1/files/search**', (route) => route.fulfill({ json: { success: true, data: { count: 1, truncated: true, timed_out: true, results: [entry('/srv/web', 'site.conf', { linkTarget: '../data/site.conf', linkPath: '/srv/data/site.conf', mode: 'lrwxrwxrwx' })] } } }))
  await page.route('**/api/v1/files/read**', (route) => route.fulfill({ json: { success: true, data: { content: 'listen 80', size: 9, kind: 'text', modTime: '2026-01-01T00:00:00Z' } } }))
  await page.route('**/api/v1/files/write', (route) => {
    writes.push(route.request().postDataJSON())
    if (stale) return route.fulfill({ status: 409, json: { success: false, error: { code: 'STALE_WRITE', message: 'x' } } })
    return route.fulfill({ json: { success: true, data: { path: 'x', modTime: `2026-01-01T00:00:0${writes.length}Z` } } })
  })
  const search = page.getByRole('searchbox', { name: 'Search this folder' })
  await search.fill('site')
  await search.press('Enter')
  await page.locator('table [data-row-open]').filter({ hasText: 'site.conf' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.locator('.view-lines')).toContainText('listen')
  const type = async (text: string) => {
    await dialog.locator('.monaco-editor').click()
    await page.keyboard.press('Control+a')
    await page.keyboard.insertText(text)
    await expect(dialog.getByRole('status')).toHaveText('unsaved')
  }
  return { writes, dialog, type, becomeStale: () => { stale = true } }
}

test('a file found by a search opens there, saves, and a save is taken back', async ({ page }) => {
  const { writes, dialog, type } = await editor(page)
  await expect(page.getByText('The search stopped after 10 seconds.')).toBeAttached()
  await type('listen 81')
  // Ctrl+S saves and stays; the next one is held against the time it got.
  await page.keyboard.press('Control+s')
  await expect(dialog.getByRole('status')).toHaveText('saved')
  await type('listen 82')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  expect(writes.map((w) => [w.path, w.content, w.expect_mod_time])).toEqual([
    ['/srv/data/site.conf', 'listen 81', '2026-01-01T00:00:00Z'],
    ['/srv/data/site.conf', 'listen 82', '2026-01-01T00:00:01Z'],
  ])
  // What was found is still there behind it.
  await expect(page.locator('table [data-row-open]')).toContainText('site.conf')
  await page.getByRole('button', { name: 'Undo', exact: true }).click()
  await expect(page.getByText('Put back as it was before the save')).toBeVisible()
  expect(writes.at(-1)).toMatchObject({ content: 'listen 80', expect_mod_time: '2026-01-01T00:00:02Z' })
})

test('a save is not taken back over somebody else\'s', async ({ page }) => {
  const { dialog, type, becomeStale } = await editor(page)
  await type('listen 81')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  becomeStale()
  await page.getByRole('button', { name: 'Undo', exact: true }).click()
  await expect(page.getByText('The file changed since, so it was not put back')).toBeVisible()
})

test('dotfiles are announced where the list ends, and a name is made as it was typed', async ({ page }) => {
  LISTINGS['/srv/app'] = [entry('/srv/app', '.env'), entry('/srv/app', 'compose.yml')]
  await openFiles(page, '/srv/app')
  await expect(page.locator('table').getByText('compose.yml')).toBeVisible()
  await expect(page.locator('table').getByText('.env')).toHaveCount(0)
  await page.getByRole('button', { name: 'Show 1 dotfile', exact: true }).click()
  await expect(page.locator('table').getByText('.env')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Hide dotfiles', exact: true })).toBeVisible()

  const made = page.waitForRequest((r) => r.url().includes('/files/write'))
  await page.getByRole('button', { name: 'New', exact: true }).click()
  await page.getByRole('menuitem', { name: 'New File' }).click()
  await page.getByRole('dialog').getByRole('textbox').fill('Dockerfile')
  await page.keyboard.press('Enter')
  expect((await made).postDataJSON()).toMatchObject({ path: '/srv/app/Dockerfile', create_only: true })
})

test('on a phone the list begins on the first screen, two lines a file', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await openFiles(page)
  const first = page.locator('[data-row-index="0"]:visible')
  const box = (await first.boundingBox())!
  expect(box.y).toBeLessThan(260)
  expect(box.height).toBeLessThanOrEqual(64)
})
