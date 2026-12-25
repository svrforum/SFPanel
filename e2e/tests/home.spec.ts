import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { test, expect, type Locator, type Page, type Request } from '@playwright/test'

// The first screen asks every server of the cluster what needs the operator
// and says it in its first line. What can go wrong here is not seen: every
// answer being the one server's that was picked last, or "nothing" said for a
// server that never answered. Mocked API: managers m-1 (attached) and m-2,
// agents, and whatever a test makes of them.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'ko-KR' })

/** The script the Android app puts into the page: 48px under every finger. */
const PANEL_JS = resolve(__dirname, '../../android/app/src/main/assets/panel.js')

const now = '2026-12-24T13:00:00Z'
const base = { joined_at: '2026-01-01T00:00:00Z', last_seen: now, status: 'online' }
const manager = (id: string, over = {}) => ({ ...base, id, name: `${id}-name`, kind: 'manager', role: 'voter', api_address: '192.0.2.1:3628', grpc_address: '192.0.2.1:3629', ...over })
const agent = (id: string, over = {}) => ({ ...base, id, name: `${id}-name`, kind: 'agent', role: '', api_address: '198.51.100.1:3628', grpc_address: '198.51.100.1:3629', ...over })
const FOUR = [manager('m-1'), manager('m-2'), agent('a-1'), agent('a-2')]
const SIX = [manager('m-1'), manager('m-2'), manager('m-3'), agent('a-1'), agent('a-2'), agent('a-3')]

interface Item { id: string; kind: string; subject: string; since: string; level: string; data: object }
interface Report {
  now: string; problems: Item[]; suggestions: Item[]; dismissed: Item[]; sessions: object[]; working: number; guessing: number
  muted: { kind: string; subject: string }[]; disk?: { mount: string; percent: number }; unread: string[]
}
const report = (over: Partial<Report> = {}): Report => ({ now, problems: [], suggestions: [], dismissed: [], sessions: [], working: 0, guessing: 0, muted: [], unread: [], ...over })
/** Some minutes before now, by the servers' clock. */
const ago = (minutes: number) => new Date(Date.parse(now) - minutes * 60_000).toISOString()
const item = (kind: string, subject: string, minutes: number, data = {}, id = `${kind}-${subject}`): Item => ({ id, kind, subject, since: ago(minutes), level: 'problem', data })
const advice = (kind: string, data = {}): Item => ({ id: kind, kind, subject: '', since: ago(60), level: 'notice', data })
const session = (id: string, title: string, reason: string, minutes: number, over = {}) => ({ id, title, tool: 'claude', reason, since: ago(minutes), worked_s: 600, ...over })
const full = item('disk_full', '/data', 60, { percent: 91 }, 'p1')

/** What a server answers; 'never' leaves the page waiting, until: the answer comes once that is settled. */
type Answer = { report: Report; delay?: number; until?: Promise<void> } | { status: number; code: string } | 'never'

/** A promise, and what settles it. */
function gate(): { until: Promise<void>; open: () => void } {
  let open!: () => void
  const until = new Promise<void>((done) => { open = done })
  return { until, open }
}

/** Dismisses or restores as the panel does: the report that is left is the answer; null for an item that is over. */
function change(of: Report, path: string, body: { id?: string; always?: boolean; kind?: string; subject?: string }): Report | null {
  const lists = path.endsWith('/dismiss') ? [of.problems, of.suggestions, of.dismissed] : [of.dismissed]
  if (body.kind) {
    of.muted = of.muted.filter((m) => m.kind !== body.kind || m.subject !== body.subject)
    return of
  }
  const list = lists.find((l) => l.some((i) => i.id === body.id))
  if (!list) return null
  const [found] = list.splice(list.findIndex((i) => i.id === body.id), 1)
  if (body.always) of.muted.push({ kind: found.kind, subject: found.subject })
  else if (path.endsWith('/dismiss')) of.dismissed.push(found)
  else (found.level === 'notice' && !found.kind.startsWith('disk') ? of.suggestions : of.problems).push(found)
  return of
}

/** The two lists only the leader has: the shell's, and the page's own. */
const LISTS = ['/cluster/nodes', '/cluster/overview']

interface Opts {
  nodes?: { id: string }[]
  /** The leader's numbers of each server. */
  metrics?: object[]
  /** By server id; '' is a request that names none. The rest say there is nothing. */
  answers?: Record<string, Answer>
  /** The lists the panel has no leader to ask for, or could not reach it. */
  refused?: string[]
  /** One server. notStarted: a member of a cluster that did not start. */
  standalone?: boolean | 'notStarted'
  lang?: 'ko' | 'en'
  /** Answers a request itself, if it says so. */
  on?: (at: { method: string; path: string; node: string; body: unknown; ok: (data: unknown) => Promise<void>; fail: (status: number, code: string) => Promise<void>; raw: (status: number, body: string) => Promise<void> }) => Promise<boolean> | boolean | undefined
}

const GIB = 1024 ** 3
const NUMBERS = {
  cpu: 12, mem_total: 16 * GIB, mem_used: 8 * GIB, mem_percent: 50, swap_total: 0, swap_used: 0, swap_percent: 0,
  disk_total: 100 * GIB, disk_used: 40 * GIB, disk_percent: 40, net_bytes_sent: GIB, net_bytes_recv: GIB, timestamp: Date.parse(now),
}

/**
 * Mocks the panel; hands back the node= of every attention request, how many
 * were out at once at most, how often a list was refused, and what was sent to
 * change something. Set down, it answers nothing any more.
 */
async function mock(page: Page, { nodes = FOUR, metrics = [], answers = {}, refused = [], standalone, lang = 'ko', on }: Opts = {}) {
  const seen = { asked: [] as string[], most: 0, refusals: 0, down: false, sent: [] as string[] }
  const out = new Set<Request>()
  // Let go by the page: no longer waited for.
  page.on('requestfailed', (request) => out.delete(request))
  await page.addInitScript((lang) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', lang)
    // The server the operator looked at last, which a call that names none is sent to.
    localStorage.setItem('sfpanel_current_node', 'a-1')
  }, lang)
  await page.route('**/api/v1/**', async (route) => {
    if (seen.down) return
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    const node = url.searchParams.get('node') ?? ''
    const method = route.request().method()
    const body = route.request().postDataJSON() as Record<string, never> | null
    const ok = (data: unknown) => route.fulfill({ json: { success: true, data } })
    const fail = (status: number, code: string) => route.fulfill({ status, json: { success: false, error: { code, message: code } } })
    const raw = (status: number, text: string) => route.fulfill({ status, contentType: 'text/html', body: text })
    if (method !== 'GET' && !path.startsWith('/auth/')) seen.sent.push(`${method} ${path}${url.search} ${JSON.stringify(body)}`)
    if (await on?.({ method, path, node, body, ok, fail, raw })) return
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status') data = standalone
      ? { enabled: false, configured: standalone === 'notStarted' }
      : { enabled: true, name: 'lab', node_count: nodes.length, leader_id: 'm-1', local_id: 'm-1', is_leader: refused.length === 0 }
    else if (path === '/system/overview') data = { version: 'test', host: { hostname: 'alpha-node' }, metrics: NUMBERS, metrics_history: [] }
    else if (path === '/filesystems') data = [{ source: '/dev/sda1', fstype: 'ext4', size: 100 * GIB, used: 91 * GIB, available: 9 * GIB, use_percent: 91, mount_point: '/data' }]
    else if (LISTS.includes(path)) {
      if (refused.includes(path)) { seen.refusals++; return fail(503, 'INTERNAL_ERROR') }
      data = { name: 'lab', node_count: nodes.length, leader_id: 'm-1', nodes, metrics, local_id: 'm-1', is_leader: true }
    } else if (path.startsWith('/system/attention/')) {
      const answer = answers[node]
      const left = typeof answer === 'object' && 'report' in answer ? change(answer.report, path, body ?? {}) : null
      if (!left) return fail(409, 'ATTENTION_ITEM_GONE')
      data = left
    } else if (path === '/system/attention') {
      seen.asked.push(node)
      out.add(route.request())
      seen.most = Math.max(seen.most, out.size)
      const answer = answers[node] ?? { report: report() }
      if (answer === 'never') return
      // As it stands now: an answer that is late says what was so when it was asked for.
      if ('report' in answer) data = structuredClone(answer.report)
      if ('delay' in answer) await new Promise((resolve) => setTimeout(resolve, answer.delay))
      if ('until' in answer) await answer.until
      out.delete(route.request())
      if ('status' in answer) return fail(answer.status, answer.code)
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

test('asks every server for itself, five at a time: the attached one by its id, one the leader calls off too', async ({ page }) => {
  const nodes = [...FOUR, agent('a-3'), agent('a-4', { status: 'offline', silent_since: '2026-12-24T12:50:00Z' }), agent('a-5'), agent('a-6'), agent('a-7', { status: 'joining' })]
  const seen = await mock(page, { nodes, answers: Object.fromEntries(nodes.map((n) => [n.id, { report: report(), delay: 300 }])) })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(NOTHING)
  // Each by name: without one the client asks a-1, the server picked last, and every answer is that one's.
  expect([...new Set(seen.asked)].sort()).toEqual(['a-1', 'a-2', 'a-3', 'a-4', 'a-5', 'a-6', 'm-1', 'm-2'])
  // One of a browser's six connections to the panel is left for the next page's code.
  expect(seen.most).toBe(5)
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

// Over plain HTTP a browser opens six connections to one address. Up to five
// of them wait for servers that do not answer, for ten seconds, and the page
// opened from Home has a dozen things of its own to ask over the one left.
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

// ------------------------------------------------------------ what is drawn --

const region = (page: Page, name: string | RegExp) => page.getByRole('region', { name })
const problems = (page: Page) => region(page, '확인할 것')
const sessions = (page: Page) => region(page, /세션/)
const servers = (page: Page) => region(page, /^서버 \d/)
const advised = (page: Page) => region(page, /^권장 설정/)
/** Each line's page, as the address it leads to. */
const links = (of: Locator) => of.getByRole('listitem').getByRole('link').evaluateAll((all) => all.map((a) => a.getAttribute('href')))
const dismiss = (page: Page, name: RegExp | string) => page.getByRole('button', { name })

const HEARTBEAT = { cpu_percent: 12.4, memory_percent: 61, disk_percent: 1, container_count: 34, uptime_seconds: 0, version: 'test', timestamp: 0 }

test('draws what every server says in one order, and holds nothing back for the one that is slow', async ({ page }) => {
  const slow = gate()
  await mock(page, {
    nodes: SIX,
    answers: {
      'm-1': { report: report({ problems: [item('container_failed', 'paperless-demo', 180, { container: 'c0ffee', code: 255 })], sessions: [session('0123456789ab', 'photo-import', 'done', 12)], working: 2 }) },
      'm-2': { status: 404, code: 'NOT_FOUND' },
      'a-1': { report: report({ problems: [item('disk_full', '/data', 20, { percent: 91 })], sessions: [session('ba9876543210', 'blog-theme', 'question', 9)] }) },
      'a-2': { report: report({ problems: [item('raid_degraded', 'md0', 4)], sessions: [session('a1b2c3d4e5f6', 'api-server', 'permission', 4)] }), until: slow.until },
      'a-3': { status: 504, code: 'INTERNAL_ERROR' },
    },
  })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 확인할 것이 2개 있어요')
  await expect(page.getByText('서버 6대 중 3대를 확인했어요')).toBeVisible()
  await expect(problems(page).getByRole('listitem')).toHaveText([/디스크가 91% 찼어요.*\/data.*a-1-name.*20분 전/, /컨테이너가 비정상 종료했어요.*paperless-demo.*m-1-name.*3시간 전.*종료 코드 255/])
  await expect(sessions(page).getByRole('listitem')).toHaveText([/blog-theme.*답을 기다려요.*a-1-name.*9분 전/, /photo-import.*끝났어요.*m-1-name.*12분 전/])
  await expect(sessions(page).getByText('일하는 중 2')).toBeVisible()

  slow.open()
  await expect(headline(page)).toHaveText('홈: 확인할 것이 3개 있어요')
  await expect(page.getByText('서버 6대 중 4대를 확인했어요')).toBeVisible()
  expect(await links(problems(page))).toEqual(['/disk/raid?node=a-2', '/disk/usage?path=%2Fdata&node=a-1', '/docker/containers?container=c0ffee&tab=logs&node=m-1'])
  expect(await links(sessions(page))).toEqual(['/terminal?session=a1b2c3d4e5f6&node=a-2', '/terminal?session=ba9876543210&node=a-1', '/terminal?session=0123456789ab&node=m-1'])
})

test('says how each server is, in an order that does not follow the leader, and opens its dashboard', async ({ page }) => {
  const nodes = [agent('a-1'), manager('m-2'), manager('m-1'), agent('a-2', { status: 'offline', silent_since: new Date(Date.now() - 12 * 60_000).toISOString() }), manager('m-3'), agent('a-3')]
  await mock(page, {
    nodes,
    metrics: nodes.map((n) => ({ ...HEARTBEAT, node_id: n.id })),
    answers: {
      'm-1': { report: report({ problems: [full], disk: { mount: '/data', percent: 91.4 } }) },
      'm-2': { report: report({ unread: ['raid', 'updates'] }) },
      'm-3': { status: 404, code: 'NOT_FOUND' },
      'a-2': { status: 502, code: 'CLUSTER_NODE_UNREACHABLE' },
      'a-3': { status: 502, code: 'CLUSTER_AGENT_AUTH_FAILED' },
    },
  })
  await page.goto('/home')
  // The disk is the fullest one where the server says so; the leader knows only of the root's.
  await expect(servers(page).getByRole('listitem')).toHaveText([
    /m-1-name.*확인할 것 1.*CPU 12%.*메모리 61%.*디스크 91%.*컨테이너 34/,
    /m-2-name.*다 읽지 못했어요.*확인하지 못한 것: RAID.*디스크 1%/,
    /m-3-name.*업데이트하면 보여요.*CPU 12%/,
    /a-1-name.*정상.*CPU 12%/,
    // The last numbers of a server that is off are nobody's now.
    /^a-2-name\s*응답 없음.*마지막 응답 12분 전$/,
    // Why, where that is something to act on.
    /a-3-name.*답하지 않아요.*시계가 맞는지 확인하세요/,
  ])
  await servers(page).getByRole('link', { name: 'a-1-name' }).click()
  await expect(page).toHaveURL(/\/dashboard\?node=a-1$/)
})

test('asks a server that did not answer once more when told to', async ({ page }) => {
  const answers: Record<string, Answer> = { 'a-1': { status: 504, code: 'INTERNAL_ERROR' } }
  const seen = await mock(page, { answers })
  await page.goto('/home')
  const row = servers(page).getByRole('listitem').filter({ hasText: 'a-1-name' })
  await expect(row).toContainText('답하지 않아요')
  // What a library said on the way there is no reason for the operator.
  await expect(row).not.toContainText('INTERNAL_ERROR')
  answers['a-1'] = { report: report() }
  const before = seen.asked.length
  await row.getByRole('button', { name: /다시 시도/ }).click()
  await expect(headline(page)).toHaveText(NOTHING)
  expect(seen.asked.slice(before)).toEqual(['a-1'])
})

test('with no session waiting is one line that leads to the terminal, and claims it only of the servers that said so', async ({ page }) => {
  const slow = gate()
  await mock(page, { answers: { 'a-1': { report: report({ guessing: 3, working: 1 }) }, 'm-2': { report: report(), until: slow.until } } })
  await page.goto('/home')
  await expect(sessions(page).getByText('확인한 서버에는 기다리는 세션이 없어요')).toBeVisible()
  slow.open()
  await expect(sessions(page).getByText('기다리는 세션이 없어요', { exact: true })).toBeVisible()
  await expect(sessions(page).getByText('일하는 중 1')).toBeVisible()
  await expect(sessions(page).getByText('상태를 알 수 없는 세션 3 · 도구를 끝내고 다시 실행하면 보여 줘요')).toBeVisible()
  await expect(sessions(page).getByRole('link', { name: '터미널 열기' })).toHaveAttribute('href', '/terminal')
})

for (const { width, shown, rest } of [{ width: 360, shown: 3, rest: 3 }, { width: 1280, shown: 5, rest: 1 }]) {
  test(`draws ${shown} lines at ${width}px and folds the others`, async ({ page }) => {
    await page.setViewportSize({ width, height: 740 })
    await mock(page, { answers: { 'm-1': { report: report({ problems: ['a', 'b', 'c', 'd', 'e', 'f'].map((name, i) => item('container_failed', name, i)) }) } } })
    await page.goto('/home')
    await expect(headline(page)).toHaveText('홈: 확인할 것이 6개 있어요')
    await expect(problems(page).getByRole('listitem')).toHaveCount(shown)
    const more = page.getByRole('button', { name: `외 ${rest}건 보기` })
    await more.click()
    await expect(problems(page).getByRole('listitem')).toHaveCount(6)
    await page.getByRole('button', { name: '접기', exact: true }).click()
    await expect(problems(page).getByRole('listitem')).toHaveCount(shown)
  })
}

// ------------------------------------------------- putting aside, taking back --

// A refresh every thirty seconds and a press meet on the way. The answer that
// was under way still has the line, and lands last.
test('a line put aside is gone at once, and does not come back with a refresh already on its way', async ({ page }) => {
  await page.clock.install({ time: new Date(now) })
  const mine: { report: Report; until?: Promise<void> } = { report: report({ problems: [full, item('raid_degraded', 'md0', 4)] }) }
  const taken = gate()
  await mock(page, {
    answers: { 'm-1': mine },
    on: async ({ path }) => { if (path === '/system/attention/dismiss') await taken.until; return false },
  })
  await page.goto('/home')
  await expect(problems(page).getByRole('listitem')).toHaveCount(2)

  // The next round goes out, and its answer from m-1 stays out: what stood then.
  const late = gate()
  mine.until = late.until
  const out = page.waitForRequest((r) => r.url().includes('/system/attention?node=m-1'))
  await pass(page, 30)
  await out
  await dismiss(page, /^넘기기.*\/data/).click()
  // Before the server has said a word.
  await expect(problems(page).getByRole('listitem')).toHaveText([/RAID/])
  await expect(headline(page)).toHaveText('홈: 확인할 것이 1개 있어요')
  taken.open()
  await expect(page.getByText('넘겼어요')).toBeVisible()
  const landed = page.waitForResponse((r) => r.url().includes('/system/attention?node=m-1'))
  late.open()
  await landed
  await pass(page, 1)
  await expect(problems(page).getByRole('listitem')).toHaveText([/RAID/])
  await expect(page.getByRole('button', { name: '넘긴 항목 1' })).toBeVisible()
})

for (const standalone of [false, true]) test(`a line its server would not put aside is back, and the refusal is said${standalone ? ', on a panel that is one server' : ''}`, async ({ page }) => {
  const taken = gate()
  await mock(page, {
    standalone,
    answers: { [standalone ? 'a-1' : 'm-1']: { report: report({ problems: [full] }) } },
    on: async ({ path, fail }) => {
      if (path !== '/system/attention/dismiss') return false
      await taken.until
      await fail(500, 'DB_ERROR')
      return true
    },
  })
  await page.goto('/home')
  await dismiss(page, /^넘기기.*\/data/).click()
  await expect(headline(page)).toHaveText(NOTHING)
  taken.open()
  await expect(problems(page).getByRole('listitem')).toHaveText([/\/data/])
  await expect(headline(page)).toHaveText('홈: 확인할 것이 1개 있어요')
  await expect(page.getByText('넘겼어요')).toHaveCount(0)
  await expect(page.locator('[data-sonner-toast][data-type=error]')).toBeVisible()
})

test('a line put aside by mistake is taken back from the message that says so, or from the list of them', async ({ page }) => {
  const seen = await mock(page, { answers: { 'a-1': { report: report({ problems: [full] }) } } })
  await page.goto('/home')
  await dismiss(page, /^넘기기.*\/data/).click()
  await page.getByRole('button', { name: '되돌리기' }).click()
  await expect(problems(page).getByRole('listitem')).toHaveText([/\/data/])

  await dismiss(page, /^넘기기.*\/data/).click()
  await page.getByRole('button', { name: '넘긴 항목 1' }).click()
  const dialog = page.getByRole('dialog', { name: '넘긴 항목' })
  await expect(dialog.getByRole('listitem')).toHaveText([/디스크가 91% 찼어요.*\/data.*a-1-name/])
  await dialog.getByRole('button', { name: /^되돌리기/ }).click()
  await expect(dialog.getByText('넘긴 항목이 없어요')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(problems(page).getByRole('listitem')).toHaveText([/\/data/])
  await expect(page.getByRole('button', { name: /^넘긴 항목/ })).toHaveCount(0)
  // Told to the server the line came from, not to the one picked last.
  expect(seen.sent).toEqual(['dismiss', 'restore', 'dismiss', 'restore'].map((what) => `POST /system/attention/${what}?node=a-1 {"id":"p1"}`))
})

test('what keeps recurring is hidden for good from that list, and taken back there', async ({ page }) => {
  const failed = item('container_failed', 'nightly-backup', 60, { container: 'c1', code: 1 })
  const answer = { report: report({ dismissed: [failed] }) }
  const seen = await mock(page, { answers: { 'a-1': answer } })
  await page.goto('/home')
  await page.getByRole('button', { name: '넘긴 항목 1' }).click()
  const dialog = page.getByRole('dialog', { name: '넘긴 항목' })
  await dialog.getByRole('button', { name: /^계속 숨기기.*nightly-backup/ }).click()
  const hidden = dialog.getByRole('region', { name: '계속 숨기는 항목' })
  await expect(hidden.getByRole('listitem')).toHaveText([/컨테이너가 비정상 종료했어요.*nightly-backup.*a-1-name/])
  await hidden.getByRole('button', { name: /^되돌리기/ }).click()
  await expect(dialog.getByText('넘긴 항목이 없어요')).toBeVisible()
  expect(seen.sent).toEqual([
    `POST /system/attention/dismiss?node=a-1 {"id":"${failed.id}","always":true}`,
    'POST /system/attention/restore?node=a-1 {"kind":"container_failed","subject":"nightly-backup"}',
  ])
})

// The slip is dark on a light screen and light on a dark one, and what it
// said under its first line was grey on grey in both: which line had gone, or
// why a backup had failed.
for (const theme of ['light', 'dark'] as const) test(`which line was put aside can be read, and its way back is as large as a thumb, in the ${theme} theme`, async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await page.addInitScript((theme) => localStorage.setItem('sfpanel-theme', theme), theme)
  await mock(page, { answers: { 'm-1': { report: report({ problems: [full] }) } } })
  await page.goto('/home')
  await dismiss(page, /^넘기기.*\/data/).click()
  const said = page.locator('[data-sonner-toast] [data-description]')
  await expect(said).toHaveText('디스크가 91% 찼어요 · /data · m-1-name')
  const contrast = await said.evaluate((el) => {
    const light = (colour: string) => {
      const [r, g, b] = colour.match(/[\d.]+/g)!.slice(0, 3).map((v) => Number(v) / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
      return 0.2126 * r + 0.7152 * g + 0.0722 * b
    }
    const [a, b] = [light(getComputedStyle(el).color), light(getComputedStyle(el.closest('[data-sonner-toast]')!).backgroundColor)]
    return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
  })
  expect(contrast).toBeGreaterThan(4.5)
  expect((await page.getByRole('button', { name: '되돌리기' }).boundingBox())!.height).toBeGreaterThanOrEqual(44)
})

// A server that is off cannot keep it: the leader does, and there is nothing
// to hide for good, as it is over when the server is heard again.
test('a server switched off on purpose is put aside with the leader', async ({ page }) => {
  const nodes = [manager('m-1'), agent('a-1', { status: 'offline', silent_since: new Date(Date.now() - 12 * 60_000).toISOString() }) as ReturnType<typeof agent> & { silent_dismissed?: boolean }]
  const seen = await mock(page, {
    nodes, answers: { 'a-1': { status: 502, code: 'CLUSTER_NODE_UNREACHABLE' } },
    on: async ({ method, path, ok }) => {
      if (path !== '/cluster/nodes/a-1/dismiss-offline') return false
      nodes[1].silent_dismissed = method === 'POST'
      await ok(null)
      return true
    },
  })
  await page.goto('/home')
  const line = problems(page).getByRole('listitem')
  // Its name once, though it is both what the line is about and where.
  await expect(line).toHaveText([/^서버가 응답하지 않아요a-1-name · 12분 전/])
  expect(await links(problems(page))).toEqual(['/cluster/nodes?status=offline'])
  await dismiss(page, /^넘기기.*a-1-name/).click()
  await expect(headline(page)).toHaveText(NOTHING)
  await page.getByRole('button', { name: '넘긴 항목 1' }).click()
  const dialog = page.getByRole('dialog', { name: '넘긴 항목' })
  await expect(dialog.getByRole('button', { name: /^계속 숨기기/ })).toHaveCount(0)
  await dialog.getByRole('button', { name: /^되돌리기/ }).click()
  await page.keyboard.press('Escape')
  await expect(line).toHaveCount(1)
  expect(seen.sent).toEqual(['POST /cluster/nodes/a-1/dismiss-offline null', 'DELETE /cluster/nodes/a-1/dismiss-offline null'])
})

// ------------------------------------------------------- what is recommended --

test('on a new panel recommends first of all to connect the alerts, right under the first line, and folds once they are', async ({ page }) => {
  const mine = { report: report({ suggestions: [advice('no_backup'), advice('no_2fa'), advice('no_alerts'), advice('updates', { count: 55, security: 12 })] }) }
  await page.clock.install({ time: new Date(now) })
  await mock(page, { answers: { 'm-1': mine } })
  await page.goto('/home')
  const lines = advised(page).getByRole('listitem')
  await expect(lines).toHaveText([
    /알림 연결하기.*Telegram으로 알려 줘요.*연결하기/, /2단계 인증 켜기.*인증 앱이 필요해요.*켜기/,
    /매일 백업 켜기.*7개를 남겨요.*m-1-name.*켜기/, /업데이트 55건 설치하기.*보안 업데이트가 12건.*m-1-name.*보기/,
  ])
  // An address the Internet cannot reach: the server recommends no firewall, and the page does not either.
  await expect(advised(page)).not.toContainText('방화벽')
  const connect = lines.getByRole('link', { name: /^연결하기/ })
  await expect(connect).toHaveAttribute('href', '/settings?tab=alerts')
  // The one thing this screen is for just now, and the only filled button.
  await expect(page.locator('main [data-variant=default]')).toHaveCount(1)
  await expect(connect).toHaveAttribute('data-variant', 'default')
  const top = async (of: Locator) => (await of.boundingBox())!.y
  expect(await top(advised(page))).toBeLessThan(await top(sessions(page)))
  expect(await top(sessions(page))).toBeLessThan(await top(servers(page)))

  mine.report.suggestions = mine.report.suggestions.filter((s) => s.kind !== 'no_alerts')
  await pass(page, 30)
  const fold = advised(page).getByRole('button', { name: /^권장 설정 3/ })
  await expect(fold).toHaveAttribute('aria-expanded', 'false')
  await expect(lines).toHaveCount(0)
  await expect(fold).toContainText('2단계 인증 켜기 · 매일 백업 켜기 · 업데이트 55건 설치하기')
  await fold.click()
  await expect(lines).toHaveCount(3)
  await expect(page.locator('main [data-variant=default]')).toHaveCount(0)
})

test('recommends below everything else while something needs the operator', async ({ page }) => {
  await mock(page, { answers: { 'm-1': { report: report({ problems: [full], suggestions: [advice('no_alerts')] }) } } })
  await page.goto('/home')
  await expect(advised(page).getByRole('listitem')).toHaveCount(1)
  const y = await Promise.all([problems(page), sessions(page), servers(page), advised(page)].map(async (r) => (await r.boundingBox())!.y))
  expect(y).toEqual([...y].sort((a, b) => a - b))
  await expect(page.locator('main [data-variant=default]')).toHaveCount(0)
})

test('keeps the recommendations as they were left when they move up the page', async ({ page }) => {
  await mock(page, { answers: { 'm-1': { report: report({ problems: [full], suggestions: [advice('no_2fa'), advice('no_backup')] }) } } })
  await page.goto('/home')
  await advised(page).getByRole('button', { name: /^권장 설정 2/ }).click()
  await dismiss(page, /^넘기기.*\/data/).click()
  await expect(headline(page)).toHaveText(NOTHING)
  await expect(advised(page).getByRole('listitem')).toHaveCount(2)
  expect((await advised(page).boundingBox())!.y).toBeLessThan((await sessions(page).boundingBox())!.y)
})

// Asked again at once, a server answers with what it had ready from before,
// and the line that had just been done with stood there for half a minute.
test('turns daily backups on from the line, on every server it names, and names the ones that would not', async ({ page }) => {
  await page.clock.install({ time: new Date(now) })
  const without = () => ({ report: report({ suggestions: [advice('no_backup')] }) })
  const refuses = ['a-2']
  const seen = await mock(page, {
    answers: { 'm-1': without(), 'a-1': without(), 'a-2': without() },
    on: async ({ path, node, ok, fail }) => {
      if (path !== '/system/backup/schedule') return false
      await (refuses.includes(node) ? fail(500, 'DB_ERROR') : ok({ message: 'saved' }))
      return true
    },
  })
  await page.goto('/home')
  await advised(page).getByRole('button', { name: /^권장 설정 1/ }).click()
  const line = advised(page).getByRole('listitem')
  await expect(line).toContainText('m-1-name, a-1-name, a-2-name')
  await line.getByRole('button', { name: /^켜기/ }).click()
  await expect(page.getByText('매일 백업을 켜지 못한 서버: a-2-name')).toBeVisible()
  await expect(line).toContainText('a-2-name')
  await expect(line).not.toContainText('m-1-name')

  refuses.length = 0
  await line.getByRole('button', { name: /^켜기/ }).click()
  await expect(page.getByText('매일 백업을 켰어요')).toBeVisible()
  await expect(advised(page)).toHaveCount(0)
  const daily = '{"enabled":true,"interval_hours":24,"retention":7}'
  expect(seen.sent.sort()).toEqual(['a-1', 'a-2', 'a-2', 'm-1'].map((id) => `PUT /system/backup/schedule?node=${id} ${daily}`))
  // An answer kept from before does not bring it back; one that still says so later does.
  await pass(page, 5)
  await expect(advised(page)).toHaveCount(0)
  await pass(page, 30)
  await expect(advised(page).getByRole('button', { name: /^권장 설정 1/ })).toBeVisible()
})

test('puts a recommendation aside on every server that makes it, and it is one line among what was put aside', async ({ page }) => {
  const same = () => ({ report: report({ suggestions: [advice('no_alerts')] }) })
  const seen = await mock(page, { answers: { 'm-1': same(), 'm-2': same() } })
  await page.goto('/home')
  // It is the cluster's, so no server is named.
  await expect(advised(page).getByRole('listitem')).not.toContainText('-name')
  await dismiss(page, /^넘기기.*알림 연결하기/).click()
  await expect(advised(page)).toHaveCount(0)
  await page.getByRole('button', { name: '넘긴 항목 1' }).click()
  const dialog = page.getByRole('dialog', { name: '넘긴 항목' })
  await dialog.getByRole('button', { name: /^되돌리기.*알림 연결하기/ }).click()
  await page.keyboard.press('Escape')
  await expect(advised(page).getByRole('listitem')).toHaveCount(1)
  expect(seen.sent.sort()).toEqual(['dismiss', 'restore'].flatMap((what) => ['m-1', 'm-2'].map((id) => `POST /system/attention/${what}?node=${id} {"id":"no_alerts"}`)))
})

test('asks which server to open where a recommendation is made for several', async ({ page }) => {
  await mock(page, { answers: { 'm-1': { report: report({ suggestions: [advice('updates', { count: 40 }), advice('reboot_required')] }) }, 'a-1': { report: report({ suggestions: [advice('updates', { count: 15 })] }) } } })
  await page.goto('/home')
  await advised(page).getByRole('button', { name: /^권장 설정 2/ }).click()
  await expect(advised(page).getByRole('link', { name: /^터미널 열기/ })).toHaveAttribute('href', '/terminal?node=m-1')
  await advised(page).getByRole('button', { name: /^보기.*업데이트 55건/ }).click()
  await expect(page.getByRole('menuitem')).toHaveText([/m-1-name\s*40/, /a-1-name\s*15/])
  await page.getByRole('menuitem', { name: /a-1-name/ }).click()
  await expect(page).toHaveURL(/\/packages\?node=a-1$/)
})

// ------------------------------------------------ one server, and no cluster --

test('on a panel that is one server shows its numbers in four cards and leads to its dashboard', async ({ page }) => {
  await mock(page, { standalone: true, answers: { 'a-1': { report: report({ problems: [full] }) } } })
  await page.goto('/home')
  const here = region(page, '이 서버')
  await expect(here.getByRole('link', { name: /CPU 사용률/ })).toContainText('12.0%')
  await expect(here.getByRole('link', { name: /디스크/ })).toContainText('/data')
  await expect(here.getByRole('link')).toHaveCount(5)
  await expect(servers(page)).toHaveCount(0)
  // No other server to tell it from: the lines name none.
  await expect(problems(page).getByRole('listitem')).toHaveText([/^디스크가 91% 찼어요\/data · 1시간 전/])
  await here.getByRole('link', { name: '대시보드' }).click()
  await expect(page).toHaveURL(/\/dashboard$/)
})

test('of one server says what it could not read, and asks again when told to', async ({ page }) => {
  const answers: Record<string, Answer> = { 'a-1': { report: report({ unread: ['raid', 'containers'] }) } }
  await mock(page, { standalone: true, answers })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 이 서버의 상태를 다 읽지 못했어요')
  await expect(page.getByText('확인하지 못한 것: RAID, 컨테이너')).toBeVisible()
  answers['a-1'] = { report: report() }
  await page.getByRole('button', { name: '다시 시도' }).click()
  await expect(headline(page)).toHaveText(NOTHING)
})

test('of one server that does not answer says why', async ({ page }) => {
  await mock(page, { standalone: true, answers: { 'a-1': { status: 503, code: 'DB_BUSY' } } })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 이 서버의 상태를 다 읽지 못했어요')
  await expect(page.locator('header').getByText('DB_BUSY')).toBeVisible()
  await expect(sessions(page).getByText('기다리는 세션이 있는지 알 수 없어요')).toBeVisible()
  await expect(page.getByRole('button', { name: '다시 시도' })).toBeVisible()
})

test('a cluster of one server has its row, and lines that need not say which server', async ({ page }) => {
  await mock(page, { nodes: [manager('m-1')], answers: { 'm-1': { report: report({ problems: [full], sessions: [session('0123456789ab', 'api-server', 'permission', 4)] }) } } })
  await page.goto('/home')
  await expect(servers(page).getByRole('listitem')).toHaveText([/m-1-name.*확인할 것 1/])
  await expect(problems(page).getByRole('listitem')).toHaveText([/^디스크가 91% 찼어요\/data · 1시간 전/])
  await expect(sessions(page).getByRole('listitem')).not.toContainText('m-1-name')
  // The address names it all the same: the panel may have been on another before.
  expect(await links(problems(page))).toEqual(['/disk/usage?path=%2Fdata&node=m-1'])
})

// Kept from the last visit, "this is one server" says nothing of a cluster
// joined since, or of one that did not start with the panel.
test('does not say that there is nothing before the panel has said whether it is in a cluster', async ({ page }) => {
  const status = gate()
  await page.addInitScript(() => localStorage.setItem('sfpanel-cluster-mode', 'false'))
  await mock(page, { standalone: 'notStarted', answers: { 'a-1': { report: report({ problems: [] }) } }, on: async ({ path }) => { if (path === '/cluster/status') await status.until; return false } })
  await page.goto('/home')
  await expect(region(page, '이 서버').getByRole('link', { name: /CPU 사용률/ })).toContainText('12.0%')
  await expect(headline(page)).toHaveText('홈: 확인하고 있어요')
  status.open()
  await expect(headline(page)).toHaveText('홈: 이 서버의 클러스터가 시작되지 않았어요')
})

test('of a member whose cluster did not start says so above its own answer, and leads to what to do', async ({ page }) => {
  await mock(page, { standalone: 'notStarted', answers: { 'a-1': { report: report({ problems: [full] }) } } })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 이 서버의 클러스터가 시작되지 않았어요')
  await expect(page.getByText('다른 서버는 확인하지 못했어요')).toBeVisible()
  await expect(problems(page).getByRole('listitem')).toHaveCount(1)
  await expect(sessions(page).getByText('확인한 서버에는 기다리는 세션이 없어요')).toBeVisible()
  await expect(page.getByRole('link', { name: '클러스터 화면 열기' })).toHaveAttribute('href', '/cluster/overview')
})

// ------------------------------------------------------- without a whole list --

test('without a leader shows what the server it is attached to says, says that only that one was asked, and tries again', async ({ page }) => {
  const refused = [...LISTS]
  await mock(page, { refused, answers: { 'm-1': { report: report({ problems: [full] }) } } })
  await page.goto('/home')
  await expect(headline(page)).toHaveText(CUT_OFF)
  // Which server the line is from: it has no name without the list.
  await expect(problems(page).getByRole('listitem')).toHaveText([/디스크가 91% 찼어요.*\/data.*접속한 서버/])
  await expect(sessions(page).getByText('확인한 서버에는 기다리는 세션이 없어요')).toBeVisible()
  const alert = page.getByRole('alert')
  await expect(alert).toContainText('접속한 서버만 확인했어요')
  await expect(alert).toContainText('서버 목록을 불러오지 못했어요')
  refused.length = 0
  await alert.getByRole('button', { name: '다시 시도' }).click()
  await expect(servers(page).getByRole('listitem')).toHaveCount(4)
})

test('counts the problems of the attached server as its own when the list of servers did not come', async ({ page }) => {
  await mock(page, {
    answers: { 'm-1': { report: report({ problems: [full] }) } },
    on: async ({ path, fail }) => { if (!LISTS.includes(path)) return false; await fail(500, 'INTERNAL_ERROR'); return true },
  })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 확인할 것이 1개 있어요')
  await expect(page.locator('header').getByText('서버 목록을 불러오지 못했어요')).toBeVisible()
})

// A reverse proxy answers 503 with a page of its own while the panel restarts:
// that says nothing of managers, and "no alerts are sent" would be made up.
test('does not take the 503 of a proxy in front of the panel for a cluster without a leader', async ({ page }) => {
  await mock(page, { on: async ({ path, raw }) => { if (!LISTS.includes(path)) return false; await raw(503, '<html>Service Unavailable</html>'); return true } })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('홈: 서버 목록을 불러오지 못했어요')
})

test('is not taken back by an older list of servers that lands last', async ({ page }) => {
  const first = gate()
  let held = 0
  let later = false
  await mock(page, {
    on: async ({ path, ok }) => {
      if (path !== '/cluster/overview') return false
      // The first one stays out; those after it know of a server that has joined since.
      const nodes = later ? [...FOUR, agent('a-9')] : FOUR
      if (!later) { held++; await first.until }
      await ok({ name: 'lab', node_count: nodes.length, leader_id: 'm-1', nodes, metrics: [] })
      return true
    },
  })
  await page.goto('/home')
  await expect.poll(() => held).toBeGreaterThan(0)
  later = true
  await inSight(page, false)
  await inSight(page, true)
  await expect(servers(page).getByText('a-9-name')).toBeVisible()
  const landed = page.waitForResponse((r) => r.url().includes('/cluster/overview'))
  first.open()
  await landed
  await expect(headline(page)).toHaveText(NOTHING)
  await page.waitForTimeout(300)
  await expect(servers(page).getByText('a-9-name')).toBeVisible()
})

for (const standalone of [false, true]) {
  test(`asks ${standalone ? 'its one server' : 'every server'} again every thirty seconds`, async ({ page }) => {
    await page.clock.install({ time: new Date(now) })
    const answers: Record<string, Answer> = { 'a-1': { report: report() } }
    const seen = await mock(page, { standalone, answers })
    await page.goto('/home')
    await expect(headline(page)).toHaveText(NOTHING)
    const first = seen.asked.length
    answers['a-1'] = { report: report({ problems: [full] }) }
    await pass(page, 30)
    await expect(headline(page)).toHaveText('홈: 확인할 것이 1개 있어요')
    expect(seen.asked.slice(first).sort()).toEqual(standalone ? ['a-1'] : ['a-1', 'a-2', 'm-1', 'm-2'])
  })
}

// ----------------------------------------------------- a phone, and a keyboard --

/** Five problems, three sessions and everything there is to recommend, with names as long as they come. */
const busy = (): Record<string, Answer> => ({
  'm-1': { report: report({
    problems: [item('container_restarting', 'home-assistant-companion', 50), item('container_failed', 'paperless-ngx-consumer', 180, { code: 137, oom: true }), item('backup_failed', '', 600)],
    sessions: [session('0123456789ab', 'Claude · home-automation-dashboard', 'permission', 4), session('ba9876543210', 'photo-import', 'done', 12, { tool: 'codex', trailing: true })],
    suggestions: ['no_alerts', 'no_2fa', 'no_backup', 'reboot_required', 'firewall_off'].map((kind) => advice(kind)), working: 2, guessing: 3,
  }) },
  'a-1': { report: report({
    problems: [item('disk_full', '/mnt/pictures-and-videos/library', 20, { percent: 91 }), item('share_down', '/mnt/nas', 30, { state: 'silent' })],
    sessions: [session('a1b2c3d4e5f6', 'blog-theme', 'question', 9)], suggestions: [advice('updates', { count: 55, security: 12 }), advice('no_backup')], unread: ['raid', 'services', 'certificate'],
  }) },
  'm-2': { status: 404, code: 'NOT_FOUND' },
  'a-2': { status: 504, code: 'INTERNAL_ERROR' },
})
const NUMBERED = FOUR.map((n) => ({ ...HEARTBEAT, node_id: n.id, cpu_percent: 100, memory_percent: 100, container_count: 134 }))

const overflow = (page: Page) => page.locator('main').evaluate((main) => main.scrollWidth - main.clientWidth)

for (const app of [false, true]) {
  test(`shows the first session on a phone's first screen under five problems, and nothing past its edge${app ? ', in the app' : ''}`, async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await mock(page, { answers: busy(), metrics: NUMBERED })
    await page.goto('/home')
    await expect(headline(page)).toHaveText('홈: 확인할 것이 5개 있어요')
    if (app) await page.evaluate(readFileSync(PANEL_JS, 'utf8'))
    await expect(problems(page).getByRole('listitem')).toHaveCount(3)
    const bar = (await page.getByRole('navigation').last().boundingBox())!
    const first = (await sessions(page).getByRole('listitem').first().boundingBox())!
    expect(first.y + first.height).toBeLessThanOrEqual(bar.y)
    // Everything unfolded, too.
    await page.getByRole('button', { name: '외 2건 보기' }).click()
    await expect(advised(page).getByRole('listitem')).toHaveCount(6)
    expect(await overflow(page)).toBe(0)
    // A finger's width for all there is to press; a link that covers its row is as large as the row.
    const small = await page.locator('main').evaluate((main) => [...main.querySelectorAll('a[href], button')].filter((el) => {
      const covers = getComputedStyle(el, '::after').position === 'absolute'
      const { width, height } = (covers ? el.closest('li')! : el).getBoundingClientRect()
      return Math.min(width, height) < 44
    }).map((el) => el.textContent))
    expect(small).toEqual([])
  })
}

test('fits 320px in English', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  await mock(page, { answers: busy(), metrics: NUMBERED, lang: 'en' })
  await page.goto('/home')
  await expect(headline(page)).toHaveText('Home: 5 things need attention')
  await page.getByRole('button', { name: 'Show 2 more' }).click()
  expect(await overflow(page)).toBe(0)
  // In a list of what was put aside as well, whose two buttons stand under each line.
  await page.getByRole('button', { name: /^Dismiss.*library/ }).click()
  await page.getByRole('button', { name: 'Dismissed items 1' }).click()
  const dialog = page.getByRole('dialog', { name: 'Dismissed items' })
  await expect(dialog.getByRole('button', { name: /^Keep hidden/ })).toBeVisible()
  expect(await dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0)
})

test('a keyboard reaches all there is to press, each by a name of its own, and keeps its place when a line goes', async ({ page }) => {
  await mock(page, { answers: busy(), metrics: NUMBERED })
  await page.goto('/home')
  await expect(problems(page).getByRole('listitem')).toHaveCount(5)
  await expect(advised(page).getByRole('listitem')).toHaveCount(6)
  const names = await page.locator('main').evaluate((main) => [...main.querySelectorAll('a[href], button')]
    .map((el) => el.getAttribute('aria-label') ?? el.textContent!.trim().replace(/\s+/g, ' ')))
  expect(new Set(names).size, names.join('\n')).toBe(names.length)
  expect(names.filter((name) => name === '')).toEqual([])

  const focused = () => page.evaluate(() => { const el = document.activeElement!; return el.getAttribute('aria-label') ?? el.textContent!.trim().replace(/\s+/g, ' ') })
  await page.locator('main').focus()
  const reached: string[] = []
  for (let i = 0; i < names.length; i++) {
    await page.keyboard.press('Tab')
    reached.push(await focused())
  }
  expect(reached).toEqual(names)

  // The line under the one put aside is next, and the last one's neighbour is the one before it.
  await dismiss(page, /^넘기기.*library/).focus()
  await page.keyboard.press('Enter')
  await expect(problems(page).getByRole('listitem')).toHaveCount(4)
  await expect.poll(focused).toMatch(/^넘기기.*nas/)
  await dismiss(page, /^넘기기.*예약 백업/).focus()
  await page.keyboard.press('Enter')
  await expect(problems(page).getByRole('listitem')).toHaveCount(3)
  await expect.poll(focused).toMatch(/^넘기기.*paperless/)

  // In the dialog a line goes when its server has answered.
  await page.getByRole('button', { name: '넘긴 항목 2' }).focus()
  await page.keyboard.press('Enter')
  const dialog = page.getByRole('dialog', { name: '넘긴 항목' })
  await dialog.getByRole('button', { name: /^되돌리기.*library/ }).focus()
  await page.keyboard.press('Enter')
  await expect(dialog.getByRole('listitem')).toHaveCount(1)
  await expect.poll(focused).toMatch(/^되돌리기.*예약 백업/)
  await page.keyboard.press('Enter')
  await expect(dialog.getByText('넘긴 항목이 없어요')).toBeVisible()
  // The button that opened it is gone; the page has the focus, not the top of the document.
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(page.locator('main')).toBeFocused()
})

// The words only a screen reader gets are taken out of the flow, and stood in
// the document instead of the page's own scrolling box. The document grew by
// the length of the page, so that a phone scrolled on past its end into nothing.
test('ends where its last line does: the document itself has nothing to scroll', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 640 })
  await mock(page, { answers: { 'm-1': { report: report({ suggestions: [advice('no_backup'), advice('no_2fa'), advice('no_alerts'), advice('updates', { count: 55, security: 12 })] }) } } })
  await page.goto('/home')
  await expect(advised(page).locator('.sr-only').last()).toBeAttached()
  const length = () => page.evaluate(() => ({ page: document.getElementById('main-content')!.scrollHeight, document: document.scrollingElement!.scrollHeight, screen: innerHeight }))
  await expect.poll(async () => (await length()).page).toBeGreaterThan(900)
  const { document, screen } = await length()
  expect(document).toBeLessThanOrEqual(screen)
})
