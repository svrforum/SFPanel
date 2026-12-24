import { test, expect, type Page, type Request } from '@playwright/test'

// The first screen asks every server of the cluster what needs the operator
// and says it in its first line. What can go wrong here is not seen: every
// answer being the one server's that was picked last, or "nothing" said for a
// server that never answered. Mocked API: managers m-1 (attached) and m-2,
// agents, and whatever a test makes of them.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'ko-KR' })

const now = '2026-12-24T13:00:00Z'
const base = { joined_at: '2026-01-01T00:00:00Z', last_seen: now, status: 'online' }
const manager = (id: string, over = {}) => ({ ...base, id, name: `${id}-name`, kind: 'manager', role: 'voter', api_address: '192.0.2.1:3628', grpc_address: '192.0.2.1:3629', ...over })
const agent = (id: string, over = {}) => ({ ...base, id, name: `${id}-name`, kind: 'agent', role: '', api_address: '198.51.100.1:3628', grpc_address: '198.51.100.1:3629', ...over })
const FOUR = [manager('m-1'), manager('m-2'), agent('a-1'), agent('a-2')]

const report = (over = {}) => ({ now, problems: [], suggestions: [], dismissed: [], sessions: [], working: 0, guessing: 0, muted: [], unread: [], ...over })
const full = { id: 'p1', kind: 'disk_full', subject: '/data', since: '2026-12-24T12:00:00Z', level: 'problem', data: { percent: 91 } }

/** What a server answers; 'never' leaves the page waiting. */
type Answer = { report: object; delay?: number } | { status: number; code: string } | 'never'

/** The two lists only the leader has: the shell's, and the page's own. */
const LISTS = ['/cluster/nodes', '/cluster/overview']

interface Opts {
  nodes?: { id: string }[]
  /** By server id; '' is a request that names none. The rest say there is nothing. */
  answers?: Record<string, Answer>
  /** The lists the panel has no leader to ask for, or could not reach it. */
  refused?: string[]
  standalone?: boolean
}

/**
 * Mocks the panel; hands back the node= of every attention request, how many
 * were out at once at most, and how often a list was refused. Set down, it
 * answers nothing any more.
 */
async function mock(page: Page, { nodes = FOUR, answers = {}, refused = [], standalone }: Opts = {}) {
  const seen = { asked: [] as string[], most: 0, refusals: 0, down: false }
  const out = new Set<Request>()
  // Let go by the page: no longer waited for.
  page.on('requestfailed', (request) => out.delete(request))
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'ko')
    // The server the operator looked at last, which a call that names none is sent to.
    localStorage.setItem('sfpanel_current_node', 'a-1')
  })
  await page.route('**/api/v1/**', async (route) => {
    if (seen.down) return
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    const fail = (status: number, code: string) => route.fulfill({ status, json: { success: false, error: { code, message: code } } })
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status') data = standalone ? { enabled: false } : { enabled: true, name: 'lab', node_count: nodes.length, leader_id: 'm-1', local_id: 'm-1', is_leader: refused.length === 0 }
    else if (LISTS.includes(path)) {
      if (refused.includes(path)) { seen.refusals++; return fail(503, 'INTERNAL_ERROR') }
      data = { name: 'lab', node_count: nodes.length, leader_id: 'm-1', nodes, metrics: [], local_id: 'm-1', is_leader: true }
    } else if (path === '/system/attention') {
      const node = url.searchParams.get('node') ?? ''
      seen.asked.push(node)
      out.add(route.request())
      seen.most = Math.max(seen.most, out.size)
      const answer = answers[node] ?? { report: report() }
      if (answer === 'never') return
      if ('delay' in answer) await new Promise((resolve) => setTimeout(resolve, answer.delay))
      out.delete(route.request())
      if ('status' in answer) return fail(answer.status, answer.code)
      data = answer.report
    }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  return seen
}

const headline = (page: Page) => page.getByRole('heading', { level: 1 })
const NOTHING = '홈: 확인할 것이 없어요'
const CUT_OFF = '홈: 매니저 과반과 끊겼어요. 이동안 알림이 오지 않아요'

/** Out of sight and back: a phone in a pocket, another tab in front. */
const inSight = (page: Page, yes: boolean) => page.evaluate((hidden) => {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
  document.dispatchEvent(new Event('visibilitychange'))
}, !yes)

/** Seconds pass on the page, one by one: a timer that one of them sets has the next ones to run out in. */
const pass = async (page: Page, seconds: number) => { for (let s = 0; s < seconds; s++) await page.clock.runFor(1_000) }

test('asks every server for itself, six at a time: the attached one by its id, one the leader calls off too', async ({ page }) => {
  const nodes = [...FOUR, agent('a-3'), agent('a-4', { status: 'offline', silent_since: '2026-12-24T12:50:00Z' }), agent('a-5'), agent('a-6'), agent('a-7', { status: 'joining' })]
  const seen = await mock(page, { nodes, answers: Object.fromEntries(nodes.map((n) => [n.id, { report: report(), delay: 300 }])) })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(NOTHING)
  // Each by name: without one the client asks a-1, the server picked last, and every answer is that one's.
  expect([...new Set(seen.asked)].sort()).toEqual(['a-1', 'a-2', 'a-3', 'a-4', 'a-5', 'a-6', 'm-1', 'm-2'])
  expect(seen.most).toBe(6)
})

test('counts the problems of all of them, and a server that is off is one until it answers', async ({ page }) => {
  const off = { silent_since: '2026-12-24T12:50:00Z', status: 'offline' }
  await mock(page, {
    nodes: [manager('m-1'), manager('m-2'), agent('a-1', off), agent('a-2', off)],
    // a-1 answers all the same: the leader's word on it is old.
    answers: { 'm-2': { report: report({ problems: [full] }) }, 'a-2': { status: 502, code: 'CLUSTER_NODE_UNREACHABLE' } },
  })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 확인할 것이 2개 있어요')
  await expect(page.getByText('서버 4대 중 3대를 확인했어요')).toBeVisible()
})

test('does not say there is nothing for a server that has not said so', async ({ page }) => {
  // One that never answers is still being asked; the others are not held back by it.
  await mock(page, { answers: { 'm-2': 'never' } })
  await page.goto('/home')
  await expect(page.getByText('서버 4대 중 3대를 확인했어요')).toBeVisible()
  await expect(headline(page)).toHaveText('홈: 확인하고 있어요')
})

test('says how many were checked when one failed and one is from before the question', async ({ page }) => {
  await mock(page, { answers: { 'm-2': { status: 404, code: 'NOT_FOUND' }, 'a-1': { status: 504, code: 'INTERNAL_ERROR' } } })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 서버 4대 중 2대를 확인했어요')
})

test('says that it could not read the sessions of a server: one may be waiting there', async ({ page }) => {
  await mock(page, { answers: { 'a-1': { report: report({ unread: ['sessions'] }) } } })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(NOTHING)
  await expect(page.getByText('서버 1대의 세션을 확인하지 못했어요', { exact: true })).toBeVisible()
})

test('without a leader says so, and still asks the server it is attached to', async ({ page }) => {
  const seen = await mock(page, { refused: LISTS })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(CUT_OFF)
  await expect.poll(() => [...new Set(seen.asked)]).toEqual(['m-1'])
})

// The shell reads its list from the same leader every fifteen seconds. One
// refused read of the page's own stood there for half a minute as "cut off,
// no alerts are sent", beside a menu that had just heard from the leader.
test('does not take one refused list for a cluster without a leader, and asks for it again soon', async ({ page }) => {
  await page.clock.install()
  const refused: string[] = []
  const seen = await mock(page, { refused })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(NOTHING)

  refused.push('/cluster/overview')
  await page.clock.runFor(30_000)
  await expect.poll(() => seen.refusals).toBeGreaterThanOrEqual(1)
  // Some seconds, not the thirty to the next round.
  await pass(page, 8)
  await expect.poll(() => seen.refusals).toBeGreaterThanOrEqual(2)
  await expect(headline(page)).toHaveText(NOTHING)
})

// An election, or a leader that restarts for its update, is over in seconds.
test('is back with every server seconds after there is a leader again', async ({ page }) => {
  await page.clock.install()
  const refused = [...LISTS]
  const seen = await mock(page, { refused })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(CUT_OFF)
  refused.length = 0
  await pass(page, 8)
  await expect(headline(page)).toHaveText(NOTHING)
  expect([...new Set(seen.asked)].sort()).toEqual(['a-1', 'a-2', 'm-1', 'm-2'])
})

test('goes on asking for a refused list while it is looked at, and not out of sight', async ({ page }) => {
  await page.clock.install()
  const seen = await mock(page, { refused: LISTS })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(CUT_OFF)
  const first = seen.refusals
  await pass(page, 8)
  await expect.poll(() => seen.refusals).toBeGreaterThan(first)
  await inSight(page, false)
  // One already on its way is answered.
  await pass(page, 1)
  const until = seen.refusals
  await pass(page, 12)
  expect(seen.refusals).toBe(until)
})

// Looked at again after an hour, on a network that is not up yet: while the
// new requests hang, the first line said of now what had been true then, and
// whoever glanced at it had read an hour's silence as all well. The timers of
// a phone stand still with it, so none tells the page how late it is.
const anHourLater = new Date(Date.parse(now) + 3_600_000)
for (const [was, then, refused] of [['nothing needed attention', NOTHING, []], ['there was no leader', CUT_OFF, LISTS]] as const) {
  test(`does not still say that ${was} an hour after it was last in sight`, async ({ page }) => {
    await page.clock.install({ time: new Date(now) })
    const seen = await mock(page, { refused: [...refused] })
    await page.goto('/home')
    await expect(headline(page)).toHaveText(then)
    await inSight(page, false)
    seen.down = true
    await page.clock.setSystemTime(anHourLater)
    await inSight(page, true)
    await expect(headline(page)).toHaveText('홈: 확인하고 있어요')
  })
}

// Nothing tells a page that the laptop slept with it in front.
test('does not still say so on a laptop that slept with the page open', async ({ page }) => {
  await page.clock.install({ time: new Date(now) })
  const seen = await mock(page)
  await page.goto('/home')
  await expect(headline(page)).toHaveText(NOTHING)
  seen.down = true
  await page.clock.setSystemTime(anHourLater)
  await page.clock.runFor(5_000)
  await expect(headline(page)).toHaveText('홈: 확인하고 있어요')
})

// Over plain HTTP a browser has six connections to the panel. The servers
// that do not answer held them for ten seconds, and a session opened from
// Home waited behind.
test('lets go of the servers that have not answered when it is left', async ({ page }) => {
  await mock(page, { answers: { 'm-2': 'never', 'a-2': 'never' } })
  await page.goto('/home')
  await expect(page.getByText('서버 4대 중 2대를 확인했어요')).toBeVisible()
  const dropped: string[] = []
  page.on('requestfailed', (r) => { if (r.url().includes('/system/attention')) dropped.push(new URL(r.url()).searchParams.get('node') ?? '') })
  await page.getByRole('navigation', { name: '주 메뉴' }).getByRole('link', { name: '설정' }).click()
  await expect(page).toHaveTitle('설정 · SFPanel')
  await expect.poll(() => [...new Set(dropped)].sort()).toEqual(['a-2', 'm-2'])
})

test('on a panel that is one server asks that one, and says when it is too old to answer', async ({ page }) => {
  const seen = await mock(page, { standalone: true, answers: { 'a-1': { report: report({ problems: [full] }) } } })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 확인할 것이 1개 있어요')
  expect(seen.asked.length).toBeGreaterThan(0)

  await page.unrouteAll({ behavior: 'ignoreErrors' })
  await mock(page, { standalone: true, answers: { 'a-1': { status: 404, code: 'NOT_FOUND' } } })
  await page.reload()
  await expect(headline(page)).toHaveText('홈: 이 서버를 업데이트하면 확인할 것이 보여요')
})

// A browser takes the start address for an installed app's identity unless the
// manifest names one. The start moved from /dashboard to /: without the old
// identity beside it, every icon already on a home screen is another app's.
test('is what an installed web app opens, and the app stays the one that was installed', async ({ page, context }) => {
  await mock(page)
  await page.goto('/home')
  const { manifest } = await (await context.newCDPSession(page)).send('Page.getAppManifest')
  const { origin } = new URL(page.url())
  expect({ id: manifest.id, start: manifest.startUrl }).toEqual({ id: `${origin}/dashboard`, start: `${origin}/` })
  await page.goto(manifest.startUrl!)
  await expect(page).toHaveURL(`${origin}/home`)
})
