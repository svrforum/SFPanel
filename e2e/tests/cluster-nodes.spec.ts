import { test, expect, type Page } from '@playwright/test'
import { agent, choose, chooseForCluster, fail, manager, mockCluster, row, rows, type MockNode } from './cluster-mock'

// The server list, which is what the cluster page is: a line for each server
// that opens it, what can be done to it in its menu, and what can be done to
// the cluster beside the heading. Mocked API.
test.use({ viewport: { width: 1400, height: 1000 }, locale: 'en-US' })

// Three managers (one an older record with no kind) and forty agents.
const OFFLINE = new Set([5, 17, 29])
const groupOf = (i: number) => (i % 3 === 0 ? 'db' : i % 3 === 1 ? 'web' : '')
const many: MockNode[] = [
  ...Array.from({ length: 40 }, (_, k) => {
    const i = k + 1
    const group = groupOf(i)
    return agent(i, `agent-${i}`, {
      status: OFFLINE.has(i) ? 'offline' : 'online',
      labels: group ? { group, zone: 'a' } : { zone: 'b' },
      // One that never answered: Go's zero time.
      ...(OFFLINE.has(i) ? { last_seen: '0001-01-01T00:00:00Z' } : {}),
    })
  }).reverse(),
  { ...manager(3, 'm-3'), kind: undefined },
  manager(2, 'm-2', { role: 'nonvoter' }),
  manager(1, 'm-1'),
]
const manyVersions = { 'm-2': '0.79.3', 'a-4': '0.79.3', 'a-5': '0.79.3' }
const names = (page: Page) => rows(page).locator('[data-node-name]').allInnerTexts()
const changedCount = (page: Page) => page.evaluate(() => (window as unknown as { clusterChanged: number }).clusterChanged)

/** The items a row's menu offers, read with the menu open and closed again. */
async function menuOf(page: Page, name: string) {
  await row(page, name).getByRole('button', { name: `Node actions for ${name}` }).click()
  const menu = page.getByRole('menu')
  await expect(menu).toBeVisible()
  const items = (await menu.getByRole('menuitem').allInnerTexts()).map((s) => s.trim())
  await page.keyboard.press('Escape')
  await expect(menu).toHaveCount(0)
  return items
}

test('shows managers and agents in one table, never with an empty kind', async ({ page }) => {
  await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes')
  await expect(rows(page)).toHaveCount(43)
  await expect(row(page, 'm-1')).toContainText('Leader')
  await expect(row(page, 'm-2')).toContainText('Manager (not voting)')
  await expect(row(page, 'm-3')).toContainText('Manager')
  await expect(row(page, 'agent-7')).toContainText('Agent')
  const kinds = await rows(page).locator('td:nth-child(2)').allInnerTexts()
  expect(kinds.filter((k) => k.trim() === '')).toEqual([])
})

// The leader was listed first, so the rows changed places with every update.
test('sorts managers before agents and each by name, whoever leads', async ({ page }) => {
  await mockCluster(page, { nodes: many, leaderId: 'm-3' })
  await page.goto('/cluster/nodes')
  await expect(rows(page)).toHaveCount(43)
  const order = await names(page)
  expect(order.slice(0, 3)).toEqual(['m-1', 'm-2', 'm-3'])
  expect(order.indexOf('agent-2')).toBeLessThan(order.indexOf('agent-10'))
  expect(order.at(-1)).toBe('agent-40')
})

test('filters by kind, status and group, and searches', async ({ page }) => {
  await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes')
  await expect(rows(page)).toHaveCount(43)

  const kind = page.getByRole('group', { name: 'Kind' })
  const status = page.getByRole('group', { name: 'Status' })
  // Three "All" buttons in a row: each group is captioned on screen too, as
  // the group select is, not only for a screen reader.
  for (const [group, caption] of [[kind, 'Kind'], [status, 'Status']] as const) {
    await expect(group.locator('xpath=preceding-sibling::*[1]')).toHaveText(caption)
  }

  await kind.getByRole('button', { name: 'Agents' }).click()
  await expect(rows(page)).toHaveCount(40)
  await expect(page.getByText('40 of 43', { exact: true })).toBeVisible()
  await kind.getByRole('button', { name: 'Managers' }).click()
  await expect(rows(page)).toHaveCount(3)
  await kind.getByRole('button', { name: 'All' }).click()

  await status.getByRole('button', { name: 'Offline' }).click()
  await expect(rows(page)).toHaveCount(3)
  expect(await names(page)).toEqual(['agent-5', 'agent-17', 'agent-29'])
  // No date in year 1 for one that never answered.
  await expect(row(page, 'agent-5')).toContainText('Never answered')
  await status.getByRole('button', { name: 'All' }).click()

  await page.getByRole('combobox', { name: 'Group' }).click()
  await page.getByRole('option', { name: 'db', exact: true }).click()
  await expect(rows(page)).toHaveCount(13)
  // The group and the labels stand under the name; the group is not among the labels too.
  await expect(row(page, 'agent-3')).toContainText('db')
  await expect(row(page, 'agent-3')).toContainText('zone=a')
  await expect(row(page, 'agent-3')).not.toContainText('group=')

  await page.getByRole('combobox', { name: 'Group' }).click()
  await page.getByRole('option', { name: 'No group' }).click()
  await expect(rows(page)).toHaveCount(3 + 13)

  await page.getByRole('combobox', { name: 'Group' }).click()
  await page.getByRole('option', { name: 'All' }).click()
  const search = page.getByRole('searchbox', { name: 'Search name, address or label' })
  await search.fill('agent-37')
  await expect(rows(page)).toHaveCount(1)
  await expect(page.getByText('1 of 43', { exact: true })).toBeVisible()

  await search.fill('nothing-like-this')
  await expect(page.getByText('No node matches these filters.')).toBeVisible()
  // An empty result offers the way back to every node.
  await page.getByRole('button', { name: 'Clear search and filters' }).click()
  await expect(rows(page)).toHaveCount(43)
  await expect(search).toHaveValue('')
})

test('a few servers have no search in front of them, unless a link brought a filter', async ({ page }) => {
  await mockCluster(page, { nodes: [manager(1, 'node-a'), manager(2, 'node-b'), agent(1, 'agent-1', { status: 'offline' })] })
  await page.goto('/cluster/nodes')
  await expect(rows(page)).toHaveCount(3)
  await expect(page.getByRole('searchbox')).toHaveCount(0)

  await page.goto('/cluster/nodes?status=offline')
  await expect(rows(page)).toHaveCount(1)
  await expect(page.getByRole('group', { name: 'Status' }).getByRole('button', { name: 'Offline' })).toHaveAttribute('aria-pressed', 'true')
  await page.getByRole('group', { name: 'Status' }).getByRole('button', { name: 'All' }).click()
  await expect(rows(page)).toHaveCount(3)
})

test('starts from the filter in the address', async ({ page }) => {
  await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes?kind=agent&status=offline')
  await expect(rows(page)).toHaveCount(3)
  await expect(page.getByRole('group', { name: 'Kind' }).getByRole('button', { name: 'Agents' })).toHaveAttribute('aria-pressed', 'true')
})

test('marks a server that is behind, but not one the update would leave out', async ({ page }) => {
  await mockCluster(page, { nodes: many, versions: manyVersions, latest: '0.80.0' })
  await page.goto('/cluster/nodes')
  const outdated = row(page, 'm-2').getByText('Outdated')
  await expect(outdated).toBeVisible()
  await expect(outdated).toHaveAttribute('title', 'Latest: 0.80.0')
  await expect(row(page, 'm-1')).toContainText('0.80.0')
  // agent-5 is behind too, and offline: the line above counts it out, and so do the marks.
  await expect(page.getByText('2 nodes to update to 0.80.0')).toBeVisible()
  await expect(rows(page).getByText('Outdated')).toHaveCount(2)
  await expect(row(page, 'agent-5')).toContainText('0.79.3')
})

test('keeps the last list when a read fails, and asks again', async ({ page }) => {
  await page.clock.install()
  const { cluster } = await mockCluster(page)
  await page.goto('/cluster/nodes')
  await expect(rows(page)).toHaveCount(3)

  cluster.listRefused = fail(500, 'INTERNAL_ERROR', 'the leader did not say why')
  await page.clock.runFor(15_100)
  const line = page.getByRole('status').filter({ hasText: 'Could not refresh the node list. Showing the last one.' })
  await expect(line).toContainText('the leader did not say why')
  await expect(rows(page)).toHaveCount(3)

  cluster.listRefused = undefined
  await line.getByRole('button', { name: 'Retry' }).click()
  await expect(line).toHaveCount(0)
})

test('a first load that fails says so and offers a retry, not "not enabled"', async ({ page }) => {
  const { cluster } = await mockCluster(page, { listRefused: fail(500, 'INTERNAL_ERROR', 'leader unreachable') })
  await page.goto('/cluster/nodes')
  await expect(page.getByText('Could not load the node list.')).toBeVisible()
  await expect(page.getByText('Cluster not enabled')).toHaveCount(0)
  cluster.listRefused = undefined
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(rows(page)).toHaveCount(3)
})

// With no leader both reads answer 503 and the page was one red box, at the
// moment it is opened for. A manager's own copy still says who is in the
// cluster; it hears nobody, so it calls every other server offline.
test('without a leader the servers are still there, their states are not claimed, and it says what is missing', async ({ page }) => {
  const agents = [agent(1, 'agent-1')]
  const { cluster, push } = await mockCluster(page, {
    leaderId: '', localId: 'm-2', listRefused: fail(503, 'INTERNAL_ERROR', 'leader unreachable: no leader'),
    nodes: [manager(1, 'node-a', { status: 'offline' }), manager(2, 'node-b'), manager(3, 'node-c', { status: 'offline' }), ...agents.map((a) => ({ ...a, status: 'offline' }))],
  })
  await page.goto('/cluster/nodes')
  await push({ stale: true, leader_id: '' })
  await expect(rows(page)).toHaveCount(4)
  await expect(page.getByRole('alert')).toHaveText('There is no leader, so the state of the servers is not known. 2 of the 3 managers must be up.')
  for (const name of ['node-a', 'node-c', 'agent-1']) await expect(row(page, name)).toContainText('Unknown')
  // This one answers: the page is open on it.
  await expect(row(page, 'node-b')).toContainText('Online')
  await expect(rows(page).getByText('Offline')).toHaveCount(0)
  // Nothing can be written: no menus but this server's, which can still leave.
  await expect(row(page, 'node-a').getByRole('button')).toHaveCount(0)
  expect(await menuOf(page, 'node-b')).toEqual(['Leave cluster…'])
  await page.getByRole('button', { name: 'Cluster actions' }).click()
  await expect(page.getByRole('menuitem')).toHaveText(['Key Rotation', 'Disband Cluster…'])
  await page.keyboard.press('Escape')

  // One is elected: the states are the leader's word again.
  cluster.leaderId = 'm-1'
  cluster.listRefused = undefined
  cluster.nodes = cluster.nodes.map((n) => ({ ...n, status: 'online' }))
  await push()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(row(page, 'agent-1')).toContainText('Online')
  await expect(row(page, 'node-a').getByRole('button')).toHaveCount(1)
})

test('a leader that is not reached leaves the last list it gave', async ({ page }) => {
  const { push } = await mockCluster(page, { localId: 'm-2' })
  await page.goto('/cluster/nodes')
  await push()
  await expect(row(page, 'node-c')).toContainText('Online')
  await push({ stale: true, metrics: [], nodes: [manager(1, 'node-a', { status: 'offline' }), manager(2, 'node-b'), manager(3, 'node-c', { status: 'offline' })] })
  await expect(page.getByText('The leader cannot be reached: this is the last list received.')).toBeVisible()
  await expect(row(page, 'node-c')).toContainText('Online')
  await expect(row(page, 'node-c')).toContainText('0.80.0')
})

test('waits for the first answer before saying anything about cluster mode', async ({ page }) => {
  await mockCluster(page)
  let release = () => {}
  const held = new Promise<void>((resolve) => { release = resolve })
  await page.route('**/api/v1/cluster/**', async (route) => { await held; await route.fallback() })
  await page.goto('/cluster/nodes')
  // The list's own placeholder rows, where the page used to say "not enabled".
  await expect(page.locator('main [data-slot="skeleton"]').first()).toBeVisible()
  await expect(page.getByText('Cluster not enabled')).toHaveCount(0)
  release()
  await expect(rows(page)).toHaveCount(3)
})

test('offers only what a node of that kind can do', async ({ page }) => {
  await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes')
  await expect(rows(page)).toHaveCount(43)
  // An agent cannot lead (the server answered 404) and its address is the one
  // its certificate names: neither is offered. It can become a manager.
  expect(await menuOf(page, 'agent-7')).toEqual(['Edit group and labels…', 'Promote to manager…', 'Remove node…'])
  // An agent that does not answer cannot be promoted.
  expect(await menuOf(page, 'agent-5')).toEqual(['Edit group and labels…', 'Remove node…'])
  // Only a voting manager takes the leadership: not a non-voter.
  expect(await menuOf(page, 'm-2')).toEqual(['Edit group and labels…', 'Edit address…', 'Convert to agent…', 'Remove node…'])
  // An older record with no kind is a voting manager.
  expect(await menuOf(page, 'm-3')).toEqual(['Edit group and labels…', 'Edit address…', 'Make this the leader', 'Convert to agent…', 'Remove node…'])
  // The leader already leads and is this server, which leaves instead of being
  // removed; its conversion is shown but held back (cluster-convert.spec.ts).
  expect(await menuOf(page, 'm-1')).toEqual(['Edit group and labels…', 'Edit address…', 'Convert to agent…', 'Leave cluster…'])
})

test('a server\'s name opens it', async ({ page }) => {
  await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes')
  await page.getByRole('link', { name: 'agent-7', exact: true }).click()
  await expect(page).toHaveURL(/\/dashboard\?node=a-7$/)
  await expect.poll(() => page.evaluate(() => localStorage.getItem('sfpanel_current_node'))).toBe('a-7')
})

test('edits the group as the group label', async ({ page }) => {
  const { calls } = await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes')
  await choose(page, 'agent-8', 'Edit group and labels')
  const dialog = page.getByRole('dialog')
  // The group is the dialog's first field: its title names it.
  await expect(dialog.getByRole('heading')).toHaveText(/^Edit group and labels for /)
  await expect(dialog.getByText('Nodes with the same group are listed together.')).toBeVisible()
  await dialog.getByRole('textbox', { name: 'Group' }).fill('  web  ')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect.poll(() => calls.find((c) => c.path === '/cluster/nodes/a-8/labels')?.body)
    .toEqual({ labels: { zone: 'b', group: 'web' } })
  await expect.poll(() => changedCount(page)).toBe(1)
})

test('a cleared group removes the label, and the list leaves it to the group field', async ({ page }) => {
  const { calls } = await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes')
  await choose(page, 'agent-7', 'Edit group and labels')
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('textbox', { name: 'Group' })).toHaveValue('web')
  await expect(dialog.getByText('zone = a')).toBeVisible()
  await expect(dialog.getByText('group = web')).toHaveCount(0)
  await dialog.getByRole('textbox', { name: 'Group' }).fill('   ')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect.poll(() => calls.find((c) => c.path === '/cluster/nodes/a-7/labels')?.body)
    .toEqual({ labels: { zone: 'a' } })
})

test('tells how to reset an agent it removes, and to rotate what a manager took with it', async ({ page }) => {
  const { cluster, calls } = await mockCluster(page, { nodes: many })
  await page.goto('/cluster/nodes')
  await choose(page, 'agent-7', 'Remove node')
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading', { name: 'Remove node agent-7 from the cluster?' })).toBeVisible()
  await expect(dialog).toContainText('sudo sfpanel agent reset --yes')
  await dialog.getByRole('button', { name: 'Remove node' }).click()
  await expect.poll(() => calls.find((c) => c.method === 'DELETE')?.path).toBe('/cluster/nodes/a-7')
  await expect.poll(() => changedCount(page)).toBe(1)
  const advice = page.getByText("m-2 is removed. It held the cluster's secrets: rotate them.")
  await expect(advice).toHaveCount(0)

  // A manager keeps the cluster's secrets. The question said so and was gone
  // with the answer; the advice stays until it is closed.
  await choose(page, 'm-2', 'Remove node')
  await expect(dialog).toContainText('rotate them under Nodes, ⋯, Key Rotation')
  cluster.nodes = cluster.nodes.filter((n) => n.id !== 'm-2')
  await dialog.getByRole('button', { name: 'Remove node' }).click()
  await expect(advice).toBeVisible()
  await expect(page.getByRole('link', { name: 'Rotate secrets' })).toHaveAttribute('href', '/cluster/security')
  await page.getByRole('status').filter({ has: advice }).getByRole('button', { name: 'Close' }).click()
  await expect(advice).toHaveCount(0)
})

// The refusal was an English sentence about ?force=true, with nothing on the
// page that could act on it.
test('removing one of the last two managers is asked about a second time', async ({ page }) => {
  const { calls } = await mockCluster(page, {
    nodes: [manager(1, 'node-a'), manager(2, 'node-b')],
    replies: { 'DELETE /cluster/nodes/m-2': [fail(409, 'CLUSTER_QUORUM', 'removing voter "m-2" … pass ?force=true to confirm'), fail(409, 'CLUSTER_QUORUM', 'again'), { status: 200, body: { success: true, data: { removed: 'm-2' } } }] },
  })
  await page.goto('/cluster/nodes')
  const dialog = page.getByRole('dialog')
  await choose(page, 'node-b', 'Remove node')
  await dialog.getByRole('button', { name: 'Remove node' }).click()
  await expect(dialog).toContainText('One manager would be left')
  await expect(dialog).toContainText('If it stops, the cluster cannot be changed. Remove node-b anyway?')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)
  expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/cluster/nodes/m-2'])

  await choose(page, 'node-b', 'Remove node')
  await dialog.getByRole('button', { name: 'Remove node' }).click()
  await dialog.getByRole('button', { name: 'Remove anyway' }).click()
  await expect(page.getByText("node-b is removed. It held the cluster's secrets: rotate them.")).toBeVisible()
  expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path).at(-1)).toBe('/cluster/nodes/m-2?force=true')
})

test('renames the cluster from the menu beside the heading, where its name stands', async ({ page }) => {
  const { calls } = await mockCluster(page)
  await page.goto('/cluster/nodes')
  await page.getByRole('button', { name: 'Cluster actions' }).click()
  await expect(page.getByRole('menuitem')).toHaveText(['Update the panel…', /^Rename….*lab$/, 'Key Rotation', 'Disband Cluster…'])
  await page.keyboard.press('Escape')
  await chooseForCluster(page, 'Rename')
  await page.getByRole('dialog').getByRole('textbox').fill('  lab-2  ')
  await page.getByRole('dialog').getByRole('button', { name: 'Rename' }).click()
  await expect.poll(() => calls.find((c) => c.path === '/cluster/name')?.body).toEqual({ name: 'lab-2' })
  await page.getByRole('button', { name: 'Cluster actions' }).click()
  await expect(page.getByRole('menuitem', { name: 'Rename' })).toContainText('lab-2')
})

test('folds what happened lately under the servers, one line for each thing that did', async ({ page }) => {
  const at = (min: number) => new Date(Date.now() - min * 60_000).toISOString()
  await mockCluster(page, {
    events: [
      { id: 5, type: 'node_left', node_id: 'a-9', node_name: 'agent-9', timestamp: at(2) },
      { id: 4, type: 'node_online', node_id: 'a-1', node_name: 'agent-1', timestamp: at(10) },
      { id: 3, type: 'node_offline', node_id: 'a-1', node_name: 'agent-1', timestamp: at(20) },
      { id: 2, type: 'node_suspect', node_id: 'a-1', node_name: 'agent-1', timestamp: at(23) },
      { id: 1, type: 'leader_changed', node_id: 'm-1', node_name: 'node-a', timestamp: at(60) },
    ],
  })
  await page.goto('/cluster/nodes')
  const fold = page.getByRole('button', { name: 'Recent events 4' })
  await expect(fold).toHaveAttribute('aria-expanded', 'false')
  await expect(page.getByText('became the leader')).toHaveCount(0)
  await fold.click()
  await expect(page.locator('main li')).toHaveText([/agent-9 was removed from the cluster/, /agent-1 answers again/, /agent-1 stopped answering/, /node-a became the leader/])
})

test('adding a server is the one thing to do only while there is a single one', async ({ page }) => {
  const { cluster, push } = await mockCluster(page, { nodes: [manager(1, 'node-a')] })
  await page.goto('/cluster/nodes')
  const add = page.getByRole('button', { name: 'Add server' })
  await expect(add).toHaveClass(/(^| )bg-primary/)
  cluster.nodes = [...cluster.nodes, agent(1, 'agent-1')]
  await push()
  await expect(rows(page)).toHaveCount(2)
  await expect(add).not.toHaveClass(/(^| )bg-primary/)
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 }, hasTouch: true })
  const card = (page: Page, name: string) => page.getByTestId('node-card').filter({ has: page.getByText(name, { exact: true }) })

  test('each server is two lines that open it, with its menu beside them', async ({ page }) => {
    const seen = new Date(Date.now() - 12 * 60_000).toISOString()
    await mockCluster(page, {
      nodes: [manager(1, 'node-a'), agent(1, 'agent-1', { labels: { group: 'web' } }), agent(2, 'agent-2', { status: 'offline', silent_since: seen, last_seen: seen })],
      versions: { 'a-1': '0.79.0' }, latest: '0.80.0',
    })
    await page.goto('/cluster/nodes')
    await expect(page.getByRole('table')).toBeHidden()
    // No port, and no state while all is well.
    await expect(card(page, 'node-a')).toContainText('Leader0.80.0192.0.2.1')
    await expect(card(page, 'node-a')).not.toContainText(':3628')
    await expect(card(page, 'agent-1')).toContainText('Agent')
    await expect(card(page, 'agent-1')).toContainText('web')
    await expect(card(page, 'agent-1')).toContainText('Outdated')
    // A silent one says since when, first.
    await expect(card(page, 'agent-2').getByRole('link')).toContainText('Offlinelast seen 12 minutes agoAgent198.51.100.2')

    const menu = card(page, 'agent-1').getByRole('button', { name: 'Node actions for agent-1' })
    const box = (await menu.boundingBox())!
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44)
    await menu.click()
    const item = page.getByRole('menuitem', { name: 'Remove node' })
    // Once it has grown to its size: it opens from a little smaller.
    await expect.poll(async () => (await item.boundingBox())!.height).toBeGreaterThanOrEqual(44)
    await page.keyboard.press('Escape')
    await card(page, 'agent-1').getByRole('link').click()
    await expect(page).toHaveURL(/\/dashboard\?node=a-1$/)
  })

  // The names run to sixty characters; a card clips what sticks out of it.
  test('a long name wraps inside its row at 320px', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 740 })
    const long = 'backup-server-with-a-name-that-goes-on-for-a-while-longer'
    await mockCluster(page, { nodes: [manager(1, 'node-a'), agent(1, long, { labels: { group: 'a-group-with-a-long-name' } })] })
    await page.goto('/cluster/nodes')
    const at = (await card(page, long).getByRole('button').boundingBox())!
    expect(at.x + at.width).toBeLessThanOrEqual(300)
    const name = (await card(page, long).locator('[data-node-name]').boundingBox())!
    expect(name.x + name.width).toBeLessThanOrEqual(at.x + 1)
  })
})

// Used about once a year, so it is behind the list's ⋯ and not a tab beside it.
test('key rotation is opened from the list and leads back to it, with the focus on the page', async ({ page }) => {
  await mockCluster(page, { nodes: [manager(1, 'node-a'), manager(2, 'node-b'), agent(1, 'agent-1')] })
  await page.route('**/api/v1/cluster/rotation', (route) => route.fulfill({ json: { success: true, data: {
    jwt: { generation: 1, managers: [] }, proxy: { generation: 1, managers: [] }, agent_keys: { generation: 1, pending: 0, agents: [] }, ca: { current_pin: 'c'.repeat(64), raft_tls: true },
  } } }))
  await page.goto('/cluster/nodes')
  await expect(page.getByRole('heading', { level: 1, name: 'Nodes' })).toBeVisible()
  await chooseForCluster(page, 'Key Rotation')
  await expect(page).toHaveURL(/\/cluster\/security$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Key Rotation' })).toBeVisible()
  // The menu it was picked in is gone with its page: the new view has the focus.
  await expect.poll(() => page.evaluate(() => document.activeElement?.id)).toBe('main-content')
  await page.getByRole('link', { name: 'Back to Nodes' }).click()
  await expect(page).toHaveURL(/\/cluster\/nodes$/)
})
