import { test, expect, type Page } from '@playwright/test'
import { agent, choose, chooseForCluster, fail, manager, mockCluster, ok, type Reply } from './cluster-mock'

// Leaving the cluster and disbanding it, from the server list. The server
// restarts as a panel of its own, so whatever it could not do has to stay on
// screen until it has been read, whichever page the shell would go to by then.
// Mocked API.
test.use({ viewport: { width: 1400, height: 1000 }, locale: 'en-US' })

const nodes = [manager(1, 'node-a'), manager(2, 'node-b'), agent(3, 'agent-03', { status: 'offline' })]
const dialog = (page: Page) => page.getByRole('dialog')
const leaves = (...replies: Reply[]) => ({ 'POST /cluster/leave': replies })
const unreached = ok({
  message: "Cluster disbanded. All nodes are restarting in standalone mode... These agents were not reached and need 'sudo sfpanel agent reset --yes' on each: agent-03",
  warnings: [{ code: 'CLUSTER_AGENTS_NOT_REACHED', message: 'These agents were not reached: agent-03', details: { agents: 'agent-03' } }],
})

async function leave(page: Page) {
  await choose(page, 'node-a', 'Leave cluster')
  await dialog(page).getByRole('button', { name: 'Leave cluster' }).click()
}
async function disband(page: Page) {
  await chooseForCluster(page, 'Disband Cluster')
  await expect(dialog(page)).toContainText('agent')
  await dialog(page).getByRole('textbox').fill('lab')
  await dialog(page).getByRole('button', { name: 'Disband Cluster' }).click()
}
/** How often the page has asked whether the panel is back. */
function probes(page: Page) {
  const seen = { count: 0 }
  page.on('request', (r) => { if (r.url().endsWith('/auth/setup-status')) seen.count++ })
  return seen
}

test('offers to force a leave only for a quorum refusal', async ({ page }) => {
  const why = 'Leave refused: 1 of 2 voters would remain; pass ?force=true to override'
  const { calls } = await mockCluster(page, { nodes, replies: leaves(fail(409, 'CLUSTER_QUORUM', why), ok({ message: 'Leaving cluster' })) })
  await page.goto('/cluster/nodes')
  await leave(page)
  // The second question, with the server's reason under it.
  await expect(dialog(page)).toContainText('Force leave anyway?')
  await expect(dialog(page)).toContainText(why)
  await dialog(page).getByRole('button', { name: 'Leave anyway' }).click()
  await expect.poll(() => calls.filter((c) => c.path.startsWith('/cluster/leave')).map((c) => c.path)).toEqual(['/cluster/leave', '/cluster/leave?force=true'])
})

test('does not offer to force a leave refused for another reason', async ({ page }) => {
  const { calls } = await mockCluster(page, { nodes, replies: leaves(fail(409, 'INVALID_REQUEST', 'the cluster is changing its members')) })
  await page.goto('/cluster/nodes')
  await leave(page)
  await expect(page.getByText('the cluster is changing its members')).toBeVisible()
  await expect(dialog(page)).toHaveCount(0)
  expect(calls.filter((c) => c.path.startsWith('/cluster/leave')).map((c) => c.path)).toEqual(['/cluster/leave'])
})

test('disbanding takes the name of the cluster, typed', async ({ page }) => {
  const { calls } = await mockCluster(page, { nodes })
  await page.goto('/cluster/nodes')
  await chooseForCluster(page, 'Disband Cluster')
  const go = dialog(page).getByRole('button', { name: 'Disband Cluster' })
  await expect(go).toBeDisabled()
  await dialog(page).getByRole('textbox').fill('la')
  await expect(go).toBeDisabled()
  await dialog(page).getByRole('textbox').fill('lab')
  await expect(go).toBeEnabled()
  expect(calls.filter((c) => c.path === '/cluster/disband')).toEqual([])
})

test('keeps the disband warning on screen until it is read', async ({ page }) => {
  await page.clock.install()
  await mockCluster(page, { nodes, replies: { 'POST /cluster/disband': unreached } })
  await page.goto('/cluster/nodes')
  const seen = probes(page)
  await disband(page)
  const warning = dialog(page)
  await expect(warning).toContainText('The cluster is disbanded, with one thing left to do')
  await expect(warning).toContainText('agent-03')
  // Nothing waits for the restart (and reloads) while the operator reads.
  const before = seen.count
  await page.clock.runFor(10_000)
  expect(seen.count).toBe(before)
  await expect(warning).toContainText('agent-03')

  await warning.getByRole('button', { name: 'Confirm' }).click()
  await expect(dialog(page)).toHaveCount(0)
  await page.clock.runFor(5_100)
  await expect.poll(() => seen.count).toBeGreaterThan(before)
})

test('keeps a leave no leader acknowledged on screen until it is read', async ({ page }) => {
  await page.clock.install()
  const nodeID = '3f2b9c1e-6a4d-4b8e-9f0a-1c2d3e4f5a6b'
  await mockCluster(page, {
    nodes,
    replies: leaves(ok({ message: 'Leaving cluster', warnings: [{ code: 'CLUSTER_LEAVE_UNACKNOWLEDGED', message: 'no leader acknowledged the leave', details: { node_id: nodeID } }] })),
  })
  await page.goto('/cluster/nodes')
  const seen = probes(page)
  await leave(page)
  const warning = dialog(page)
  await expect(warning).toContainText('You left the cluster, with one thing left to do')
  await expect(warning).toContainText(`sudo sfpanel cluster remove ${nodeID}`)
  // A toast would be gone in four seconds and the reload with it.
  const before = seen.count
  await page.clock.runFor(10_000)
  expect(seen.count).toBe(before)
  await expect(warning).toContainText(nodeID)
  await warning.getByRole('button', { name: 'Confirm' }).click()
  await expect(dialog(page)).toHaveCount(0)
  await page.clock.runFor(5_100)
  await expect.poll(() => seen.count).toBeGreaterThan(before)
})

test('keeps the disband warning when the page sees the server standalone', async ({ page }) => {
  await page.clock.install()
  const { cluster } = await mockCluster(page, { nodes, replies: { 'POST /cluster/disband': unreached } })
  await page.goto('/cluster/nodes')
  await disband(page)
  await expect(dialog(page)).toContainText('agent-03')

  // Behind the dialog the cluster it showed, buttons and all, is gone: the
  // page says the service is restarting.
  await expect(page.getByText('Restarting service…')).toBeAttached()
  await expect(page.locator('[data-node-name]')).toHaveCount(0)
  await expect(page.locator('button', { hasText: 'Add server' })).toHaveCount(0)

  // The shell asks again, and is told that this server is in no cluster: it
  // would go to the page that offers to create one. Until the reload the page
  // still says it is restarting, and the warnings stay.
  cluster.standalone = true
  await page.clock.runFor(15_100)
  await expect(page.locator('aside').getByText('All servers')).toHaveCount(0)
  await expect(page.getByText('Restarting service…')).toBeAttached()
  await expect(page.getByText('Initialize Cluster')).toHaveCount(0)
  await expect(dialog(page)).toContainText('The cluster is disbanded, with one thing left to do')
  await expect(dialog(page)).toContainText('agent-03')
})
