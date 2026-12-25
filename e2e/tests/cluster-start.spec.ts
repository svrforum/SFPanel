import { test, expect } from '@playwright/test'
import { fail, mockCluster } from './cluster-mock'

// The cluster page of a server that is in none: create one or join one.
// cluster-standalone.spec.ts has which addresses lead here. Mocked API.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

// The form's fields were named by their placeholders ("sfpanel", "sha256:…"),
// the address chosen was a 10% tint, and Join stayed greyed out until all
// three fields had something in them, with nothing saying why.
test('the form names its fields, and says which ones a join is missing', async ({ page }) => {
  const { calls } = await mockCluster(page, { standalone: true })
  await page.goto('/cluster/overview')
  await expect(page.getByRole('textbox', { name: 'Cluster Name' })).toHaveValue('sfpanel')
  const addresses = page.getByRole('radiogroup', { name: 'Advertise Address' })
  await expect(addresses.getByRole('radio', { name: /192\.0\.2\.10/ })).toBeChecked()
  await addresses.getByRole('radio', { name: /198\.51\.100\.20/ }).check()
  await expect(addresses.getByRole('radio', { name: /192\.0\.2\.10/ })).not.toBeChecked()

  await page.getByRole('button', { name: 'Join Cluster' }).click()
  await expect(page.getByRole('textbox', { name: 'Leader Address' })).toHaveAttribute('aria-invalid', 'true')
  await expect(page.getByText("Enter the leader's gRPC address (IP:port).")).toBeVisible()
  await expect(page.getByText('Paste the join token made on the leader.')).toBeVisible()
  await expect(page.getByText('Paste the --ca value from the join command.')).toBeVisible()
  expect(calls.filter((c) => c.path.startsWith('/cluster/join'))).toEqual([])

  // Typing in a field takes its line away.
  await page.getByRole('textbox', { name: 'Join Token' }).fill('tok')
  await expect(page.getByText('Paste the join token made on the leader.')).toHaveCount(0)
  await expect(page.getByText('Paste the --ca value from the join command.')).toBeVisible()
})

test('in a cluster the old address leads to the servers', async ({ page }) => {
  await mockCluster(page)
  await page.goto('/cluster/overview')
  await expect(page).toHaveURL(/\/cluster\/nodes$/)
  await expect(page.locator('[data-node-name]').first()).toBeAttached()
})

// A status that could not be read was taken for "in no cluster", and a server
// that is in one was offered to start another.
test('a status that cannot be read is no offer to create a cluster', async ({ page }) => {
  const { cluster } = await mockCluster(page, { replies: { 'GET /cluster/status': fail(500, 'INTERNAL_ERROR', 'status unavailable') } })
  await page.goto('/cluster/overview')
  await expect(page.getByRole('alert')).toContainText('Could not tell whether this server is in a cluster.')
  await expect(page.getByRole('alert')).toContainText('status unavailable')
  await expect(page.getByRole('button', { name: 'Initialize Cluster' })).toHaveCount(0)

  cluster.replies = {}
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(page).toHaveURL(/\/cluster\/nodes$/)
})
