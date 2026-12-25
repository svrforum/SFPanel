import { test, expect, type Page } from '@playwright/test'
import { choose, chooseForCluster, fail, manager, mockCluster, row } from './cluster-mock'

// Leader operations — labels, making another manager the leader, removing a
// server — were offered on the leader's screen alone (#66), though the server
// forwards a follower's request to the leader. Every manager offers them, and
// a follower can take the lead itself. The cluster's name can be changed from
// any of them too (#67). Mocked API.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const nodes = [manager(1, 'alpha'), manager(2, 'beta'), manager(3, 'gamma')]

// The row's operations live in its menu: open it, read what it offers, close it.
async function actions(page: Page, name: string) {
  await row(page, name).getByRole('button', { name: `Node actions for ${name}` }).click()
  const menu = page.getByRole('menu')
  await expect(menu).toBeVisible()
  const offered = {
    labels: await menu.getByRole('menuitem', { name: 'Edit group and labels' }).count(),
    lead: await menu.getByRole('menuitem', { name: 'Make this the leader' }).count(),
    remove: await menu.getByRole('menuitem', { name: 'Remove node' }).count(),
    leave: await menu.getByRole('menuitem', { name: 'Leave cluster' }).count(),
  }
  await page.keyboard.press('Escape')
  await expect(menu).toHaveCount(0)
  return offered
}

test('a follower offers the leader operations, and can take the lead itself', async ({ page }) => {
  const { calls } = await mockCluster(page, { nodes, localId: 'm-2' })
  await page.goto('/cluster/nodes')
  await expect(row(page, 'gamma')).toBeVisible()
  // The leader cannot be removed, and it already leads.
  expect(await actions(page, 'alpha')).toEqual({ labels: 1, lead: 0, remove: 0, leave: 0 })
  // This server leaves; the others are removed.
  expect(await actions(page, 'beta')).toEqual({ labels: 1, lead: 1, remove: 0, leave: 1 })
  expect(await actions(page, 'gamma')).toEqual({ labels: 1, lead: 1, remove: 1, leave: 0 })

  await choose(page, 'beta', 'Make this the leader')
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('Make beta the leader?')
  await dialog.getByRole('button', { name: 'Make leader' }).click()
  await expect.poll(() => calls.find((c) => c.path === '/cluster/leader-transfer')?.body).toEqual({ target_node_id: 'm-2' })
})

test('the leader offers what it always did', async ({ page }) => {
  await mockCluster(page, { nodes })
  await page.goto('/cluster/nodes')
  await expect(row(page, 'gamma')).toBeVisible()
  expect(await actions(page, 'alpha')).toEqual({ labels: 1, lead: 0, remove: 0, leave: 1 })
  expect(await actions(page, 'beta')).toEqual({ labels: 1, lead: 1, remove: 1, leave: 0 })
  expect(await actions(page, 'gamma')).toEqual({ labels: 1, lead: 1, remove: 1, leave: 0 })
})

test('any manager renames the cluster, and a refused name says why', async ({ page }) => {
  const refused = 'Cluster name must be 1-64 characters with no control characters'
  const { cluster, calls } = await mockCluster(page, { nodes, localId: 'm-2', name: 'homelab', replies: { 'PUT /cluster/name': fail(400, 'INVALID_NAME', refused) } })
  await page.goto('/cluster/nodes')
  const dialog = page.getByRole('dialog')
  await chooseForCluster(page, 'Rename')
  await expect(dialog.getByRole('textbox')).toHaveValue('homelab')
  await dialog.getByRole('textbox').fill('x'.repeat(65))
  await dialog.getByRole('button', { name: 'Rename' }).click()
  await expect(page.getByText('A name is 1–64 characters, without control characters such as line breaks.')).toBeVisible()

  cluster.replies = {}
  await chooseForCluster(page, 'Rename')
  await dialog.getByRole('textbox').fill('  lab-2  ')
  await dialog.getByRole('button', { name: 'Rename' }).click()
  await expect.poll(() => calls.filter((c) => c.path === '/cluster/name').at(-1)).toEqual({ method: 'PUT', path: '/cluster/name', body: { name: 'lab-2' } })
  await expect(page.getByText('Cluster renamed to lab-2')).toBeVisible()
})
