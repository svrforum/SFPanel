import { test, expect, type Page } from '@playwright/test'
import { agent, chooseForCluster, fail, manager, mockCluster, row, sse, type Cluster } from './cluster-mock'

// Updating the panel from the server list: one line that says how many servers
// are behind, one button, one choice, and what is known of an update under way
// — never more than that. It had two buttons and a number field, spoke English
// on a Korean panel, and called a run finished whose stream had broken off.
// Mocked API: two managers, four agents, agent-03 offline and behind.
test.use({ viewport: { width: 1400, height: 1000 }, locale: 'en-US' })

const nodes = [
  agent(1, 'agent-01'), agent(2, 'agent-02'), agent(3, 'agent-03', { status: 'offline' }), agent(4, 'agent-04'), manager(1, 'node-a'), manager(2, 'node-b'),
]
const behind: Partial<Cluster> = { nodes, versions: { 'm-2': '0.79.4', 'a-1': '0.79.4', 'a-2': '0.79.4', 'a-3': '0.79.0' }, latest: '0.80.0' }
const stream = (...events: unknown[]) => ({ 'POST /cluster/update': { status: 200, body: sse(...events) } })
const step = (id: string, name: string, s: string, over: Record<string, unknown> = {}) => ({ node_id: id, node_name: name, step: s, ...over })
const started = { overall: 'started', mode: 'rolling', total_nodes: 4, waves: 3, target: 'v0.80.0' }

const dialog = (page: Page) => page.getByRole('dialog')
const line = (page: Page) => page.getByTestId('cluster-update')
const todo = (page: Page) => page.getByTestId('cluster-behind')
async function start(page: Page) {
  // The page behind answers to its names while the dialog is still leaving.
  await expect(dialog(page)).toHaveCount(0)
  await todo(page).getByRole('button', { name: 'Update' }).click()
  await dialog(page).getByRole('button', { name: 'Update' }).click()
}
/** To a page that has nothing to do with the cluster, the way a link goes there. */
async function goElsewhere(page: Page) {
  await page.evaluate(() => { history.pushState({}, '', '/settings?tab=account'); dispatchEvent(new PopStateEvent('popstate')) })
  await expect(page.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible()
}

test('says how many servers are behind, and nothing when none is', async ({ page }) => {
  const { cluster, push } = await mockCluster(page, behind)
  await page.goto('/cluster/nodes')
  // agent-03 is behind too: it does not answer, and is not counted.
  await expect(todo(page)).toContainText('3 nodes to update to 0.80.0')
  // A push replaces the list: the release it names has to come along.
  cluster.latest = '0.80.1'
  await push()
  await expect(todo(page)).toContainText('5 nodes to update to 0.80.1')
  cluster.latest = '0.80.0'
  cluster.versions = { 'a-3': '0.79.0' }
  await push()
  await expect(todo(page)).toHaveCount(0)
})

test('says what it will do, whom it leaves out, and asks one thing', async ({ page }) => {
  const { calls } = await mockCluster(page, { ...behind, replies: stream(started, { overall: 'complete', updated: 3, failed: 0 }) })
  await page.goto('/cluster/nodes')
  await todo(page).getByRole('button', { name: 'Update' }).click()
  await expect(dialog(page).getByRole('heading')).toHaveText('Update to 0.80.0')
  await expect(dialog(page)).toContainText('Updates 3 nodes: agents, then managers, the leader last. It stops at the first failure.')
  await expect(dialog(page)).toContainText('Skips nodes that do not answer: agent-03')
  // Two agents are behind: one at a time, or both.
  const at = dialog(page).getByRole('combobox', { name: 'Agents at a time' })
  await expect(at).toHaveText('1')
  await at.click()
  await expect(page.getByRole('option')).toHaveText(['1', 'All'])
  await page.getByRole('option', { name: 'All' }).click()
  await dialog(page).getByRole('button', { name: 'Update' }).click()
  // All is every agent there is: a newer release may find more of them behind.
  await expect.poll(() => calls.find((c) => c.path === '/cluster/update')?.body).toEqual({ mode: 'rolling', wave_size: 4 })
  await expect(line(page)).toContainText('3 nodes updated to 0.80.0')
  await line(page).getByRole('button', { name: 'Close' }).click()
  await expect(line(page)).toHaveCount(0)
})

test('with nothing known to be behind it offers to look for a release', async ({ page }) => {
  const { calls } = await mockCluster(page, { nodes: [manager(1, 'node-a'), agent(1, 'agent-01')], replies: stream({ ...started, total_nodes: 0 }, { overall: 'complete', updated: 0, failed: 0 }) })
  await page.goto('/cluster/nodes')
  await chooseForCluster(page, 'Update the panel')
  await expect(dialog(page).getByRole('heading')).toHaveText('Update the panel')
  await expect(dialog(page)).toContainText('Looks for a new release')
  await expect(dialog(page).getByRole('combobox')).toHaveCount(0)
  await dialog(page).getByRole('button', { name: 'Update' }).click()
  await expect.poll(() => calls.find((c) => c.path === '/cluster/update')?.body).toEqual({ mode: 'rolling', wave_size: 1 })
  await expect(line(page)).toContainText('Everything is up to date (0.80.0)')
})

test('says in each row what is being done to that server', async ({ page }) => {
  await mockCluster(page, behind)
  // The stream stays open: what has come so far is what there is to see.
  await page.addInitScript((body) => {
    const real = window.fetch
    window.fetch = (input, init) => {
      const url = String(input instanceof Request ? input.url : input)
      if (!url.includes('/cluster/update')) return real(input, init)
      const stream = new ReadableStream({ start: (c) => c.enqueue(new TextEncoder().encode(body)) })
      return Promise.resolve(new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } }))
    }
  }, sse(
    started, step('a-3', 'agent-03', 'skipped', { message: 'Node is offline' }), step('a-4', 'agent-04', 'online', { code: 'current', message: 'Already on v0.80.0' }),
    step('a-1', 'agent-01', 'updating', { message: 'Starting update...' }), step('a-1', 'agent-01', 'online', { message: 'Back on v0.80.0' }),
    step('a-2', 'agent-02', 'updating', { message: 'Starting update...' }), step('a-2', 'agent-02', 'waiting', { message: 'Waiting for the node to restart on v0.80.0...' }),
  ))
  await page.goto('/cluster/nodes')
  await start(page)
  await expect(line(page)).toContainText('Updating to 0.80.0 · 2 to go')
  await expect(todo(page)).toHaveCount(0)
  await expect(row(page, 'agent-03')).toContainText('Skipped (offline)')
  await expect(row(page, 'agent-04')).toContainText('Already up to date')
  // Back, though its next heartbeat has not brought the new version yet.
  await expect(row(page, 'agent-01')).toContainText('0.80.0')
  await expect(row(page, 'agent-02')).toContainText('Waiting for restart')
  await expect(row(page, 'node-b')).toContainText('Waiting its turn')
  await expect(page.getByText('Outdated')).toHaveCount(0)
  // The leader's own sentences stay with the older pages they were for.
  await expect(page.getByText(/Starting update|Already on v/)).toHaveCount(0)
  await page.getByRole('button', { name: 'Cluster actions' }).click()
  await expect(page.getByRole('menuitem', { name: 'Update the panel' })).toBeDisabled()
})

test('a run that stops says why in the reader\'s words, and leaves the rest to be done', async ({ page }) => {
  await mockCluster(page, {
    ...behind,
    replies: stream(
      started, step('a-1', 'agent-01', 'updating'), step('a-1', 'agent-01', 'error', { code: 'rolled_back', detail: '0.79.4', message: 'Update failed: did not answer on v0.80.0' }),
      { overall: 'error', code: 'wave', nodes: ['agent-01'], message: 'Wave 1 of 3 failed (agent-01): the update stopped, and no manager was updated', updated: 0, failed: 1 },
    ),
  }, 'ko')
  await page.goto('/cluster/nodes')
  await todo(page).getByRole('button', { name: '업데이트' }).click()
  await dialog(page).getByRole('button', { name: '업데이트' }).click()
  await expect(line(page)).toContainText('업데이트가 멈췄어요')
  await expect(line(page)).toContainText('agent-01에서 실패했어요. 매니저는 건드리지 않았어요.')
  await expect(line(page)).not.toContainText('Wave')
  await expect(row(page, 'agent-01')).toContainText('실패: 0.79.4(으)로 되돌아갔어요')
  // Not come to, and no longer waiting for a turn.
  await expect(row(page, 'node-b')).toContainText('최신 아님')
  await expect(todo(page).getByRole('button', { name: '업데이트' })).toBeVisible()
})

test('an older leader has no codes: its own sentence is what there is', async ({ page }) => {
  await mockCluster(page, {
    ...behind,
    replies: stream(started, step('a-1', 'agent-01', 'updating'), step('a-1', 'agent-01', 'error', { message: 'Update failed: timed out' }), { overall: 'error', message: 'Wave 1 of 2 failed (agent-01)' }),
  })
  await page.goto('/cluster/nodes')
  await start(page)
  await expect(line(page)).toContainText('Wave 1 of 2 failed (agent-01)')
  await expect(row(page, 'agent-01')).toContainText('Failed: Update failed: timed out')
})

test('a start that is refused says why, and leaves no run behind', async ({ page }) => {
  await mockCluster(page, {
    ...behind,
    replies: { 'POST /cluster/update': [fail(409, 'UPDATE_IN_PROGRESS', 'update already running'), fail(409, 'INVALID_REQUEST', 'the cluster is changing its members')] },
  })
  await page.goto('/cluster/nodes')
  await start(page)
  await expect(page.getByText('A cluster update is already running.')).toBeVisible()
  await expect(line(page)).toHaveCount(0)
  // Another conflict is not an update in progress: its own words.
  await start(page)
  await expect(page.getByText('the cluster is changing its members')).toBeVisible()
  await goElsewhere(page)
  await expect(page.locator('[data-cluster-update-chip]')).toHaveCount(0)
})

// The stream of a browser on another manager ends as that manager restarts for
// its own update, with no word on how the run went. It read "Update complete".
test('the leader says that it is updating, to a browser whose stream broke off and to one that never had it', async ({ page }) => {
  await page.clock.install()
  const { cluster, push } = await mockCluster(page, { ...behind, localId: 'm-2', updating: '0.80.0', replies: stream(started, step('m-2', 'node-b', 'updating')) })
  await page.goto('/cluster/nodes')
  // Someone else's: the line, no button, and no second start.
  await expect(line(page)).toContainText('Updating to 0.80.0 · 3 to go')
  await expect(todo(page)).toHaveCount(0)

  cluster.updating = undefined
  await push()
  await start(page)
  cluster.updating = '0.80.0'
  await push()
  await expect(line(page)).toContainText('Updating to 0.80.0 · 3 to go')
  await expect(page.getByText('complete')).toHaveCount(0)

  await goElsewhere(page)
  await expect(page.locator('[data-cluster-update-chip]')).toHaveCount(0) // it was seen there
})

test('from another page a broken stream claims no end, and goes once the leader is done', async ({ page }) => {
  await page.clock.install()
  let release: (() => void) | null = null
  const { cluster } = await mockCluster(page, { ...behind, localId: 'm-2' })
  await page.route('**/api/v1/cluster/update*', async (route) => {
    await new Promise<void>((r) => { release = r })
    await route.fulfill({ status: 200, headers: { 'Content-Type': 'text/event-stream' }, body: sse(started, step('m-2', 'node-b', 'updating')) })
  })
  await page.goto('/cluster/nodes')
  await start(page)
  await expect(line(page)).toContainText('Starting the update')
  await goElsewhere(page)
  const chip = page.locator('[data-cluster-update-chip]')
  await expect(chip).toContainText('Panel update')
  await expect.poll(() => release !== null).toBe(true)
  cluster.updating = '0.80.0'
  release!()
  await expect(chip).toContainText('Carrying on at the leader')
  await expect(chip).not.toContainText('complete')
  await expect(chip.locator('.text-success')).toHaveCount(0)
  await page.clock.runFor(16_000)
  await expect(chip).toContainText('Carrying on at the leader')

  cluster.updating = undefined
  await page.clock.runFor(16_000)
  await expect(chip).toHaveCount(0)
})

test('an update is followed from another page and its end is there on the way back', async ({ page }) => {
  let release: (() => void) | null = null
  const { cluster } = await mockCluster(page, behind)
  await page.route('**/api/v1/cluster/update*', async (route) => {
    await new Promise<void>((r) => { release = r })
    await route.fulfill({ status: 200, headers: { 'Content-Type': 'text/event-stream' }, body: sse(started, step('a-1', 'agent-01', 'updating'), step('a-1', 'agent-01', 'online'), { overall: 'complete', updated: 1, failed: 0 }) })
  })
  await page.goto('/cluster/nodes')
  await start(page)
  const chip = page.locator('[data-cluster-update-chip]')
  await expect(line(page)).toBeVisible()
  await expect(chip).toHaveCount(0) // the page itself shows the run

  await goElsewhere(page)
  await expect(chip).toContainText('Panel update')
  await expect.poll(() => release !== null).toBe(true)
  cluster.versions = { 'a-3': '0.79.0' }
  release!()
  await expect(chip).toContainText('Update complete')
  await chip.click()
  await expect(page).toHaveURL(/\/cluster\/nodes/)
  await expect(line(page)).toContainText('1 node updated to 0.80.0')

  // Seen: the finished run does not follow the operator around afterwards.
  await goElsewhere(page)
  await expect(chip).toHaveCount(0)
})
