import { test, expect, type Page, type Route, type WebSocketRoute } from '@playwright/test'

// The cluster's Tasks tab: group tasks picked from a list (built-in, the
// operator's own, imported from Git), set up and previewed, run, followed
// node by node, and found again in the history. Mocked API only: three
// managers (m-1 leads and serves this browser) and four agents in the groups
// web and db.
test.use({ viewport: { width: 1400, height: 1000 }, locale: 'en-US' })

// ---------------------------------------------------------------- fixture --

const seen = '2026-01-01T00:00:00Z'
const base = { status: 'online', joined_at: seen, last_seen: seen }
const managers = [1, 2, 3].map((i) => ({
  ...base,
  id: `m-${i}`,
  name: `manager-${i}`,
  kind: 'manager',
  role: 'voter',
  api_address: `192.0.2.${i}:3628`,
  grpc_address: `192.0.2.${i}:3629`,
}))
const agents = [1, 2, 3, 4].map((i) => ({
  ...base,
  id: `a-${i}`,
  name: `agent-0${i}`,
  kind: 'agent',
  role: '',
  api_address: `198.51.100.${i}:3628`,
  grpc_address: `198.51.100.${i}:3629`,
  labels: { group: i <= 2 ? 'web' : 'db' },
}))
const nodes = [...managers, ...agents]

// The built-ins as the server lists them: Korean names from the binary.
const builtin = (file: string, name: string, description: string) => ({
  id: `builtin/${file}`, name, description, source: { kind: 'builtin' }, read_only: true,
})
const BUILTINS = [
  builtin('package-update', '패키지 업데이트', '패키지 목록을 새로 받고 설치된 패키지를 모두 업그레이드해요.'),
  builtin('package-install', '패키지 설치', '패키지 목록을 새로 받고 입력한 패키지를 한 번에 설치해요. 여러 개는 공백이나 쉼표로 나눠요.'),
  builtin('service-restart', '서비스 재시작', '입력한 서비스를 재시작해요.'),
  builtin('command', '명령 실행', '입력한 명령을 root 권한으로 실행해요. 입력한 그대로 셸에 전달돼요.'),
  builtin('reboot', '재부팅 (필요할 때만)', '업데이트 뒤 재부팅이 필요한 서버만 재부팅하고, 다시 연결될 때까지 기다려요.'),
  // The agent install: listed after the tasks, with no document behind it.
  builtin('agent-install', '에이전트 설치 (SSH)', 'SSH로 서버에 접속해 SFPanel 에이전트를 설치하고 클러스터에 등록해요.'),
]
const USER_TASKS = [
  { id: '0a1b2c3d4e5f6071', name: 'Deploy web', description: 'Pulls and restarts the web stack', source: { kind: 'user' }, read_only: false, updated_at: seen, updated_by: 'admin' },
  { id: '1b2c3d4e5f607182', name: 'Rotate logs', source: { kind: 'user' }, read_only: false, updated_at: seen, updated_by: 'admin' },
]
const GIT_TASKS = [
  {
    id: '2c3d4e5f60718293', name: 'Nightly backup', description: 'Copies /srv to the backup host', read_only: true, updated_at: seen, updated_by: 'admin',
    source: { kind: 'git', repo: 'https://github.com/acme/ops', branch: 'main', path: 'tasks/backup.yaml', sha: '0123456789abcdef0123456789abcdef01234567' },
  },
]
const TASKS = [...BUILTINS, ...USER_TASKS, ...GIT_TASKS]

// The tasks as GET /cluster/tasks/:id has them: the document's model. Deploy
// web asks for a version (required) and extra flags (a default, raw), takes
// the group web, runs two agents at a time; its second step restarts nginx.
const DEPLOY_ID = '0a1b2c3d4e5f6071'
const DEPLOY = {
  ...USER_TASKS[0],
  yaml: 'name: Deploy web\n',
  task: {
    name: 'Deploy web',
    description: 'Pulls and restarts the web stack',
    inputs: [
      { name: 'version', label: 'Version', required: true },
      { name: 'flags', label: 'Extra flags', default: '--pull', raw: true },
    ],
    targets: { groups: ['web'] },
    batch: 2,
    stop_on_failure: true,
    steps: [
      { kind: 'stack', name: 'Update the web stack', stack: { name: 'web', compose: 'services: {}\n', up: true } },
      { kind: 'service', name: 'Restart nginx', service: { name: 'nginx.service', action: 'restart' } },
    ],
  },
}
// Built-ins define no targets: the picker starts empty for them.
const COMMAND = {
  ...BUILTINS[3],
  yaml: 'name: 명령 실행\n',
  task: {
    name: '명령 실행',
    inputs: [{ name: 'command', label: '실행할 명령', required: true, raw: true }],
    targets: {},
    batch: 1,
    stop_on_failure: true,
    steps: [{ kind: 'command', name: '명령 실행', command: { run: '{{ command }}', timeout: 600_000_000_000 } }],
  },
}
const REBOOT = {
  ...BUILTINS[4],
  yaml: 'name: 재부팅 (필요할 때만)\n',
  task: {
    name: '재부팅 (필요할 때만)',
    targets: {},
    batch: 1,
    stop_on_failure: true,
    steps: [{ kind: 'reboot', name: '필요하면 재부팅', reboot: { only_if_required: true, wait: 600_000_000_000 } }],
  },
}
const TASK_DETAILS = { [DEPLOY_ID]: DEPLOY, 'builtin/command': COMMAND, 'builtin/reboot': REBOOT }

/** A run's head as GET /cluster/task-runs lists it. */
function runRecord(over: Record<string, unknown> = {}) {
  return {
    id: 'r-1', task_id: 'builtin/package-update', task_name: '패키지 업데이트', rev: 'rev-1',
    nodes: ['m-1', 'a-1'], waves: [['a-1'], ['m-1']], batch: 1, stop_on_failure: true,
    status: 'succeeded', started_by: 'admin', started_at: seen, ended_at: seen,
    ...over,
  }
}

interface Reply { status: number; body: unknown }
const ok = (data: unknown): Reply => ({ status: 200, body: { success: true, data } })
const fail = (status: number, code: string, message: string, details?: Record<string, string>): Reply =>
  ({ status, body: { success: false, error: { code, message, details } } })
/** An SSE body: every event a data: line. */
const sse = (...events: unknown[]) => events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join('')

interface Fixture {
  /** GET /cluster/tasks. Default: the five built-ins and the agent install, two of the operator's own, one from Git. */
  tasks?: unknown[]
  /** GET /cluster/tasks/:id, by task ID. Default: the listed task, as it stands. */
  taskDetails?: Record<string, unknown>
  /** GET /cluster/task-runs. Default: one ended run. */
  runs?: unknown[]
  /** GET /cluster/task-runs/:id, by run ID. */
  runDetails?: Record<string, unknown>
  /** GET /cluster/task-runs/:id/stream, by run ID: SSE bodies in order, the last one repeats. */
  streams?: Record<string, string[]>
  /** GET …/nodes/:node/steps/:n/output, by "<run>/<node>/<step>": answers in order, the last one repeats. */
  outputs?: Record<string, unknown[]>
  /**
   * Any request, by "METHOD /path" (no query): answers in order, the last one
   * repeats, or a function asked at each request. Wins over everything above.
   */
  replies?: Record<string, Reply | Reply[] | (() => Reply)>
  /** /cluster/status answers {enabled: false}. */
  standalone?: boolean
  /** Milliseconds /cluster/nodes waits before it answers, as a busy cluster's list arrives after the task. */
  nodesDelay?: number
}

interface Call { method: string; path: string; body: unknown }

/**
 * Mocks the panel's API for the Tasks tab. calls has every write (method,
 * path with its query, JSON body); requests every request, reads included.
 */
async function mock(page: Page, fixture: Fixture = {}) {
  const calls: Call[] = []
  const requests: string[] = []
  const counts = new Map<string, number>()
  const nth = <T>(key: string, list: T[]): T => {
    const n = counts.get(key) ?? 0
    counts.set(key, n + 1)
    return list[Math.min(n, list.length - 1)]
  }
  const tasks = fixture.tasks ?? TASKS
  const runs = fixture.runs ?? [runRecord()]

  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
  })
  await page.route('**/api/v1/**', async (route: Route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.replace('/api/v1', '')
    const method = req.method()
    requests.push(`${method} ${path}${url.search}`)
    if (method !== 'GET') calls.push({ method, path: path + url.search, body: req.postData() ? req.postDataJSON() : null })

    const key = `${method} ${path}`
    const reply = fixture.replies?.[key]
    if (reply) {
      const r = typeof reply === 'function' ? reply() : Array.isArray(reply) ? nth(key, reply) : reply
      await route.fulfill({ status: r.status, json: r.body })
      return
    }
    const stream = path.match(/^\/cluster\/task-runs\/([^/]+)\/stream$/)
    if (stream) {
      const id = decodeURIComponent(stream[1])
      const bodies = fixture.streams?.[id]
      if (!bodies) {
        await route.fulfill({ status: 404, json: fail(404, 'TASK_RUN_NOT_FOUND', 'No such task run').body })
        return
      }
      await route.fulfill({ status: 200, headers: { 'Content-Type': 'text/event-stream' }, body: nth(key, bodies) })
      return
    }
    const output = path.match(/^\/cluster\/task-runs\/([^/]+)\/nodes\/([^/]+)\/steps\/(\d+)\/output$/)
    if (output) {
      const id = output.slice(1, 4).map(decodeURIComponent).join('/')
      const list = fixture.outputs?.[id]
      if (!list) {
        await route.fulfill({ status: 404, json: fail(404, 'TASK_RUN_NOT_FOUND', 'No such task run').body })
        return
      }
      await route.fulfill({ json: { success: true, data: nth(`output ${id}`, list) } })
      return
    }

    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status' && fixture.standalone) data = { enabled: false }
    else if (path === '/cluster/status') data = { enabled: true, name: 'lab', node_count: nodes.length, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/nodes') {
      if (fixture.nodesDelay) await new Promise((resolve) => setTimeout(resolve, fixture.nodesDelay))
      data = { nodes, local_id: 'm-1', is_leader: true }
    }
    else if (path === '/cluster/overview') data = { name: 'lab', node_count: nodes.length, leader_id: 'm-1', nodes, metrics: [] }
    else if (path === '/cluster/events') data = { events: [] }
    else if (path === '/cluster/tasks') data = tasks
    else if (path === '/cluster/task-runs') data = runs
    else if (path.startsWith('/cluster/tasks/') && method === 'GET') {
      const id = decodeURIComponent(path.slice('/cluster/tasks/'.length))
      const detail = fixture.taskDetails?.[id] ?? tasks.find((t) => (t as { id: string }).id === id)
      if (!detail) {
        await route.fulfill({ status: 404, json: fail(404, 'TASK_NOT_FOUND', 'No such task').body })
        return
      }
      data = detail
    } else if (path.startsWith('/cluster/task-runs/') && method === 'GET') {
      const id = decodeURIComponent(path.slice('/cluster/task-runs/'.length))
      const detail = fixture.runDetails?.[id]
      if (!detail) {
        await route.fulfill({ status: 404, json: fail(404, 'TASK_RUN_NOT_FOUND', 'No such task run').body })
        return
      }
      data = detail
    }
    await route.fulfill({ json: { success: true, data } })
  })
  const sockets: WebSocketRoute[] = []
  await page.routeWebSocket(/\/ws\//, (socket) => { sockets.push(socket) })
  return { calls, requests, sockets }
}

// ---------------------------------------------------------------- helpers --

/** A link in the page's main area, as the cluster page's tabs are. */
const tab = (page: Page, name: string) => page.getByRole('main').getByRole('link', { name, exact: true })
/** The task list: on a desktop, the left column. */
const list = (page: Page) => page.getByRole('navigation', { name: 'Task list' })
const section = (page: Page, name: string) => list(page).getByRole('region', { name, exact: true })
const items = (page: Page, name: string) => section(page, name).getByRole('link')

// ------------------------------------------------------------------ tests --

test('the server list has no tabs and group tasks is a page of its own', async ({ page }) => {
  await mock(page)
  await page.goto('/cluster/nodes')
  await expect(page.getByRole('heading', { level: 1, name: 'Nodes' })).toBeVisible()
  await expect(page.getByRole('main').locator('[data-tab-thumb]')).toHaveCount(0)
  await page.goto('/cluster/tasks')
  await expect(list(page)).toBeVisible()
  await expect(tab(page, 'Nodes')).toHaveCount(0)
  await expect(page.getByRole('heading', { level: 1, name: 'Group Tasks' })).toBeVisible()
})

test('lists built-in, own and Git tasks apart, in English, and the search narrows them', async ({ page }) => {
  await mock(page)
  await page.goto('/cluster/tasks')
  await expect(items(page, 'Built-in')).toHaveText([
    'Package update', 'Package install', 'Service restart', 'Run a command', 'Reboot (only when required)',
  ])
  await expect(items(page, 'My tasks')).toHaveText(['Deploy web', 'Rotate logs'])
  // Git tasks sit under their repository.
  const git = section(page, 'Git')
  await expect(git.getByRole('region', { name: 'acme/ops' }).getByRole('link')).toHaveText(['Nightly backup'])
  // The server's Korean names never reach an English screen.
  await expect(list(page)).not.toContainText('패키지')
  // No run under way: no band.
  await expect(page.getByTestId('task-runs-active')).toHaveCount(0)

  const search = list(page).getByRole('searchbox', { name: 'Search tasks' })
  // Matched against the name on screen, not the server's.
  await search.fill('package')
  await expect(items(page, 'Built-in')).toHaveText(['Package update', 'Package install'])
  await expect(section(page, 'My tasks')).toHaveCount(0)
  await expect(section(page, 'Git')).toHaveCount(0)
  // And against the description.
  await search.fill('backup host')
  await expect(section(page, 'Built-in')).toHaveCount(0)
  await expect(section(page, 'Git').getByRole('link')).toHaveText(['Nightly backup'])
  await search.fill('no such thing')
  await expect(list(page)).toContainText('No tasks match')
  // The way back stands in the field: the word cleared, and the next one typed.
  await list(page).getByRole('button', { name: 'Clear search' }).click()
  await expect(search).toHaveValue('')
  await expect(search).toBeFocused()
  await expect(items(page, 'My tasks')).toHaveText(['Deploy web', 'Rotate logs'])
})

test('a run under way shows a band that leads back to it', async ({ page }) => {
  await mock(page, {
    runs: [
      runRecord({ id: 'r-9', task_id: 'builtin/command', task_name: '명령 실행', status: 'running', ended_at: undefined }),
      runRecord({ id: 'r-8' }),
    ],
  })
  await page.goto('/cluster/tasks')
  const band = page.getByTestId('task-runs-active')
  await expect(band).toContainText('1 run under way')
  const link = band.getByRole('link', { name: 'Run a command' })
  await expect(link).toHaveAttribute('href', '/cluster/tasks/runs/r-9')
  await link.click()
  await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/r-9$/)
  await expect(page.getByTestId('task-pane-run')).toBeVisible()
})

test('a built-in task opened from its link stays chosen across a reload', async ({ page }) => {
  await mock(page)
  await page.goto('/cluster/tasks')
  await section(page, 'Built-in').getByRole('link', { name: 'Run a command' }).click()
  // The ID's slash is escaped once.
  await expect(page).toHaveURL(/\/cluster\/tasks\/builtin%2Fcommand$/)
  const chosen = () => section(page, 'Built-in').getByRole('link', { name: 'Run a command' })
  await expect(chosen()).toHaveAttribute('aria-current', 'page')
  await expect(page.getByTestId('task-pane-setup')).toContainText('Run a command')

  await page.reload()
  await expect(chosen()).toHaveAttribute('aria-current', 'page')
  await expect(page.getByTestId('task-pane-setup')).toContainText('Run a command')
  await expect(page.getByTestId('task-pane-setup')).toContainText('Runs the command you type as root')
})

test('every tasks route has its pane', async ({ page }) => {
  await mock(page)
  for (const [path, pane] of [
    // No task chosen: what ran, instead of a card that explains the page.
    ['/cluster/tasks', 'task-pane-history'],
    ['/cluster/tasks/new', 'task-pane-editor'],
    ['/cluster/tasks/runs', 'task-pane-history'],
    ['/cluster/tasks/runs/r-1', 'task-pane-run'],
    ['/cluster/tasks/0a1b2c3d4e5f6071', 'task-pane-setup'],
    ['/cluster/tasks/0a1b2c3d4e5f6071/edit', 'task-pane-editor'],
    ['/cluster/tasks/builtin%2Fagent-install', 'task-pane-install'],
  ]) {
    await page.goto(path)
    await expect(page.getByTestId(pane), path).toBeVisible()
    await expect(page.getByRole('heading', { level: 1, name: 'Group Tasks' }), path).toBeVisible()
  }
  // The history link at the foot of the list is the chosen entry there.
  await expect(list(page).getByRole('link', { name: 'Run history' })).toHaveAttribute('href', '/cluster/tasks/runs')
  // A task that is not in the list says so.
  await page.goto('/cluster/tasks/ffffffffffffffff')
  await expect(page.getByTestId('task-pane-setup')).toContainText('No such task')
})

test('a node outside a cluster is sent to create or join', async ({ page }) => {
  await mock(page, { standalone: true })
  await page.goto('/cluster/tasks')
  await expect(page).toHaveURL(/\/cluster\/overview$/)
  await expect(list(page)).toHaveCount(0)
})

test.describe('Korean', () => {
  test.use({ locale: 'ko-KR' })

  test('names the page, the sections, the built-ins and the band in Korean', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
    await mock(page, { runs: [runRecord({ id: 'r-9', status: 'running', ended_at: undefined })] })
    await page.goto('/cluster/tasks')
    await expect(page.getByRole('heading', { level: 1, name: '그룹 작업' })).toBeVisible()
    const listKo = page.getByRole('navigation', { name: '작업 목록' })
    await expect(listKo.getByRole('region', { name: '내장', exact: true }).getByRole('link')).toHaveText([
      '패키지 업데이트', '패키지 설치', '서비스 재시작', '명령 실행', '재부팅 (필요할 때만)',
    ])
    await expect(listKo.getByRole('region', { name: '내 작업', exact: true })).toBeVisible()
    await expect(page.getByTestId('task-runs-active')).toContainText('진행 중인 실행 1건')
  })
})

// On a phone the list becomes a picker at the top, as the More drawer's node
// picker is.
test.describe('phone', () => {
  test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

  test('the list is a picker at the top', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/tasks/0a1b2c3d4e5f6071')
    const picker = page.getByRole('button', { name: /Deploy web/ })
    await expect(picker).toHaveAttribute('aria-expanded', 'false')
    // The desktop column is not there; the picker is folded.
    await expect(page.getByRole('navigation', { name: 'Task list' })).toHaveCount(0)

    await picker.click()
    await expect(picker).toHaveAttribute('aria-expanded', 'true')
    const pickerList = page.getByRole('navigation', { name: 'Task list' })
    await expect(pickerList).toBeVisible()
    await pickerList.getByRole('searchbox', { name: 'Search tasks' }).fill('command')
    await pickerList.getByRole('link', { name: 'Run a command' }).click()

    await expect(page).toHaveURL(/\/cluster\/tasks\/builtin%2Fcommand$/)
    const chosen = page.getByRole('button', { name: /Run a command/ })
    await expect(chosen).toHaveAttribute('aria-expanded', 'false')
    await expect(page.getByTestId('task-pane-setup')).toContainText('Run a command')
    const box = await chosen.boundingBox()
    expect(box && box.x >= 0 && box.x + box.width <= 412).toBe(true)
  })
})

// ------------------------------------------------- run setup and preview --

const pn = (id: string, over: Record<string, unknown> = {}) => {
  const n = nodes.find((x) => x.id === id)
  return { id, name: n?.name ?? id, kind: n?.kind ?? '', verdicts: [{ step: 0 }, { step: 1 }], ...over }
}
/** A preview's answer: waves of PlanNodes, the left-out ones, a plan_id. */
const planReply = (over: Record<string, unknown> = {}): Reply => ok({
  waves: [[pn('a-1'), pn('a-2')]], plan_id: 'p-1', ...over,
})
const started = (runId = '20261101-120000-abcdef'): Reply => ({ status: 202, body: { success: true, data: { run_id: runId } } })

const setup = (page: Page) => page.getByTestId('task-pane-setup')
async function openInstall(page: Page) {
  const search = list(page).getByRole('searchbox', { name: 'Search tasks' })
  await search.fill('Agent install')
  await section(page, 'Built-in').getByRole('link', { name: 'Agent install (SSH)' }).click()
  await search.fill('')
}
const previewDialog = (page: Page) => page.getByRole('dialog')
const posts = (calls: Call[], path: string) => calls.filter((c) => c.method === 'POST' && c.path === path)

test.describe('run setup', () => {
  test('the preview shows the batches, the nodes left out and every verdict', async ({ page }) => {
    await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/task-runs/plan': planReply({
          waves: [
            [
              pn('a-1', { verdicts: [{ step: 0 }, { step: 1, refused: true, code: 'SERVICE_PROTECTED', reason: 'Refusing to restart nginx.service: the host depends on it' }] }),
              pn('a-2', { verdicts: undefined, check_error: 'context deadline exceeded' }),
            ],
            [pn('m-2', { verdicts: [{ step: 0, refused: true, code: 'COMPOSE_FORBIDDEN', reason: 'privileged: true is not allowed' }, { step: 1 }] })],
            [pn('m-1', { leader: true })],
          ],
          left: [
            pn('a-3', { verdicts: undefined, reason: 'busy', run_id: 'r-7' }),
            pn('m-3', { verdicts: undefined, reason: 'offline' }),
            { id: 'ghost', name: 'ghost', kind: '', reason: 'unknown' },
          ],
        }),
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await expect(setup(page).getByTestId('task-target-count')).toHaveText('2 nodes targeted')
    await setup(page).getByLabel('Version').fill('1.2.3')
    await setup(page).getByRole('button', { name: 'Preview' }).click()

    const dialog = previewDialog(page)
    await expect(dialog.getByRole('heading', { name: 'Preview: Deploy web' })).toBeVisible()
    // The values as the run fills them: a default applied, a raw one marked.
    const inputs = dialog.getByTestId('plan-inputs')
    await expect(inputs).toContainText('Version')
    await expect(inputs).toContainText('1.2.3')
    await expect(inputs).toContainText('--pull')
    await expect(inputs).toContainText('(default)')
    await expect(inputs).toContainText('Goes in as typed')

    const waves = dialog.getByTestId('plan-wave')
    await expect(waves).toHaveCount(3)
    await expect(waves.nth(0)).toContainText('Batch 1')
    await expect(waves.nth(0)).toContainText('agent-01')
    await expect(waves.nth(0)).toContainText('agent-02')
    // A verdict code the panel words reads in the screen's words, with the step it is about.
    await expect(waves.nth(0)).toContainText('Restart nginx')
    await expect(waves.nth(0)).toContainText("The panel won't do this to this unit")
    await expect(waves.nth(0)).toContainText('Could not check this node: context deadline exceeded')
    // A code it has no words for shows the node's reason.
    await expect(waves.nth(1)).toContainText('manager-2')
    await expect(waves.nth(1)).toContainText('privileged: true is not allowed')
    await expect(waves.nth(2)).toContainText('manager-1')
    await expect(waves.nth(2)).toContainText('Leader')
    await expect(waves.nth(2)).toContainText('Every step can run')

    const left = dialog.getByTestId('plan-left')
    await expect(left.getByRole('listitem')).toHaveCount(3)
    await expect(left).toContainText('agent-03')
    await expect(left).toContainText('Held by another run')
    await expect(left.getByRole('link', { name: 'r-7' })).toHaveAttribute('href', '/cluster/tasks/runs/r-7')
    await expect(left).toContainText('manager-3')
    await expect(left).toContainText('Offline')
    await expect(left).toContainText('No such node')

    // Nothing to confirm: Run is there to press, and says where it goes.
    await expect(dialog.getByRole('button', { name: 'Run on 4 nodes' })).toBeEnabled()
  })

  test('a confirmed step goes to the start with the preview plan_id and the same inputs and targets', async ({ page }) => {
    const { calls } = await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/task-runs/plan': planReply({
          waves: [
            [pn('a-1'), pn('a-2')],
            [pn('m-2', { verdicts: [{ step: 0 }, { step: 1, needs_confirm: true, code: 'SERVICE_CONFIRM_REQUIRED', reason: 'Type nginx.service to confirm' }] })],
          ],
        }),
        'POST /cluster/task-runs': started(),
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    const pane = setup(page)
    await pane.getByLabel('Version').fill('1.2.3')
    // The task's group is chosen; managers join it.
    await expect(pane.getByRole('group', { name: 'Groups' }).getByRole('button', { name: 'web' })).toHaveAttribute('aria-pressed', 'true')
    await pane.getByRole('group', { name: 'Kinds' }).getByRole('button', { name: 'Managers' }).click()
    await expect(pane.getByTestId('task-target-count')).toHaveText('5 nodes targeted')
    await pane.getByRole('button', { name: 'Run' }).click()

    // Run shows the preview, and a step to confirm holds its start back.
    const dialog = previewDialog(page)
    const confirm = dialog.getByRole('checkbox', { name: 'Confirm “Restart nginx” on every node' })
    await expect(confirm).toBeVisible()
    await expect(dialog).toContainText('This unit is needed to manage the host or run its guests')
    const run = dialog.getByRole('button', { name: 'Run on 3 nodes' })
    await expect(run).toBeDisabled()
    expect(posts(calls, '/cluster/task-runs')).toHaveLength(0)
    await confirm.click()
    await run.click()

    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/20261101-120000-abcdef$/)
    const [plan] = posts(calls, '/cluster/task-runs/plan')
    expect(plan.body).toEqual({
      task_id: DEPLOY_ID,
      inputs: { version: '1.2.3' },
      targets: { groups: ['web'], kinds: ['manager'], nodes: [] },
      batch: 2,
      stop_on_failure: true,
    })
    const [start] = posts(calls, '/cluster/task-runs')
    expect(start.body).toEqual({ ...(plan.body as object), confirmed: [1], plan_id: 'p-1' })
  })

  test('a task with nothing to confirm is previewed too, and starts from the preview naming its nodes', async ({ page }) => {
    const { calls } = await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: { 'POST /cluster/task-runs/plan': planReply(), 'POST /cluster/task-runs': started('20261101-120001-000001') },
    })
    await page.goto('/cluster/tasks/builtin%2Fcommand')
    const pane = setup(page)
    // A built-in takes no node until some are chosen: Run says so beside it,
    // and asks the server nothing.
    await expect(pane.getByTestId('task-target-count')).toHaveText('0 nodes targeted')
    await pane.getByLabel('Command to run').fill('uptime')
    await pane.getByRole('button', { name: 'Run' }).click()
    await expect(pane.getByTestId('task-run-error')).toHaveText('Choose at least one group, kind or node to run on.')
    expect(posts(calls, '/cluster/task-runs/plan')).toHaveLength(0)
    await pane.getByRole('checkbox', { name: 'agent-01' }).click()
    await pane.getByRole('checkbox', { name: 'agent-02' }).click()
    await expect(pane.getByTestId('task-target-count')).toHaveText('2 nodes targeted')
    await expect(pane.getByTestId('task-run-error')).toHaveCount(0)
    await pane.getByRole('button', { name: 'Run' }).click()

    // A root command on every node: shown before it starts, whatever the
    // server finds to say about it.
    const dialog = previewDialog(page)
    await expect(dialog.getByTestId('plan-wave')).toContainText('agent-01')
    await expect(dialog.getByTestId('plan-wave')).toContainText('agent-02')
    expect(posts(calls, '/cluster/task-runs')).toHaveLength(0)
    await dialog.getByRole('button', { name: 'Run on 2 nodes' }).click()

    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/20261101-120001-000001$/)
    await expect(page.getByTestId('task-pane-run')).toBeVisible()
    await expect(previewDialog(page)).toHaveCount(0)
    const [start] = posts(calls, '/cluster/task-runs')
    expect(start.body).toEqual({
      task_id: 'builtin/command',
      inputs: { command: 'uptime' },
      targets: { groups: [], kinds: [], nodes: ['a-1', 'a-2'] },
      batch: 1,
      stop_on_failure: true,
      plan_id: 'p-1',
    })
  })

  test('a Proxmox host shows its reboot as skipped, and the run still starts', async ({ page }) => {
    const { calls } = await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/task-runs/plan': planReply({
          waves: [
            [pn('m-2', { verdicts: [{ step: 0, refused: true, code: 'TASK_REBOOT_PVE_HOST', reason: 'This is a Proxmox VE host' }] })],
            [pn('m-1', { leader: true, verdicts: [{ step: 0 }] })],
          ],
        }),
        'POST /cluster/task-runs': started(),
      },
    })
    await page.goto('/cluster/tasks/builtin%2Freboot')
    await setup(page).getByRole('group', { name: 'Kinds' }).getByRole('button', { name: 'Managers' }).click()
    await setup(page).getByRole('button', { name: 'Run' }).click()
    const wave = previewDialog(page).getByTestId('plan-wave').first()
    await expect(wave).toContainText('manager-2')
    await expect(wave).toContainText('Skipped (Proxmox host)')
    await previewDialog(page).getByRole('button', { name: 'Run on 2 nodes' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\//)
    expect(posts(calls, '/cluster/task-runs')[0].body).not.toHaveProperty('confirmed')
  })

  // An agent step: a node that leaves the agent alone refuses it with a
  // reason in its details, and a run skips it there; a node whose version
  // does not run the step is left out.
  test('a node that leaves an agent alone reads as skipped and why, and one that cannot run the step is left out', async ({ page }) => {
    const listed = builtin('zabbix-agent', 'Zabbix 에이전트 배포', 'Zabbix 에이전트 2를 설치하거나 이미 있는 것을 알아보고, 연결값만 맞춰요.')
    const zabbix = {
      ...listed,
      yaml: 'name: Zabbix 에이전트 배포\n',
      task: {
        name: 'Zabbix 에이전트 배포', targets: {}, batch: 1, stop_on_failure: false,
        steps: [{ kind: 'agent', name: 'Zabbix 에이전트 2', agent: { name: 'zabbix' } }],
      },
    }
    const skip = {
      step: 0, refused: true, code: 'SERVER_AGENT_SKIPPED',
      reason: 'skipped: the old Zabbix agent (zabbix-agent) is here; only Zabbix Agent 2 is set up, and not beside it',
      details: { agent: 'zabbix', why: 'legacy' },
    }
    await mock(page, {
      tasks: [...TASKS, listed],
      taskDetails: { ...TASK_DETAILS, 'builtin/zabbix-agent': zabbix },
      replies: {
        'POST /cluster/task-runs/plan': planReply({
          waves: [[pn('a-1', { verdicts: [skip] }), pn('a-2', { verdicts: [{ step: 0 }] })]],
          left: [pn('a-3', { verdicts: undefined, reason: 'step_unsupported' })],
        }),
      },
    })
    await page.goto('/cluster/tasks/builtin%2Fzabbix-agent')
    await expect(setup(page)).toContainText('Deploy the Zabbix agent')
    await setup(page).getByRole('group', { name: 'Kinds' }).getByRole('button', { name: 'Agents' }).click()
    await setup(page).getByRole('button', { name: 'Preview' }).click()

    const dialog = previewDialog(page)
    const verdict = dialog.getByTestId('plan-wave').first().getByRole('listitem').filter({ hasText: /^Zabbix agent 2:/ })
    await expect(verdict).toHaveText('Zabbix agent 2: Zabbix skipped — the old Zabbix agent (agentd) is installed; agent 2 is not added beside it')
    // A skip, not a failure: it does not read as one.
    await expect(verdict).toHaveClass(/text-muted-foreground/)
    await expect(verdict).not.toHaveClass(/text-destructive/)
    const left = dialog.getByTestId('plan-left')
    await expect(left).toContainText('agent-03')
    await expect(left).toContainText("A version that does not run this task's steps — update it")
    await expect(dialog.getByRole('button', { name: 'Run on 2 nodes' })).toBeEnabled()
  })

  test('a plan changed since the preview is previewed again, and says why', async ({ page }) => {
    const confirmStep = { verdicts: [{ step: 0 }, { step: 1, needs_confirm: true, code: 'SERVICE_CONFIRM_REQUIRED' }] }
    const { calls } = await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/task-runs/plan': [
          planReply({ waves: [[pn('a-1', confirmStep)]], plan_id: 'p-1' }),
          planReply({ waves: [[pn('a-1', confirmStep), pn('a-2', confirmStep)]], plan_id: 'p-2' }),
        ],
        'POST /cluster/task-runs': [
          fail(409, 'TASK_PLAN_CHANGED', 'The task, its inputs or its targets changed since the preview'),
          started(),
        ],
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    await setup(page).getByRole('button', { name: 'Run' }).click()
    const dialog = previewDialog(page)
    const confirm = dialog.getByRole('checkbox', { name: 'Confirm “Restart nginx” on every node' })
    await confirm.click()
    await dialog.getByRole('button', { name: 'Run on 1 node' }).click()

    await expect(dialog.getByTestId('plan-notice')).toHaveText(
      'The task, its inputs or its targets changed since the preview, so it was previewed again. Check it and run again.',
    )
    // The fresh preview: a second node, and the confirmation asked again.
    await expect(dialog.getByTestId('plan-wave').first()).toContainText('agent-02')
    await expect(confirm).not.toBeChecked()
    expect(posts(calls, '/cluster/task-runs/plan')).toHaveLength(2)
    await confirm.click()
    await dialog.getByRole('button', { name: 'Run on 2 nodes' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\//)
    const starts = posts(calls, '/cluster/task-runs')
    expect(starts.map((c) => (c.body as { plan_id: string }).plan_id)).toEqual(['p-1', 'p-2'])
  })

  test('the preview names the steps of the document it previewed, not the one the screen read', async ({ page }) => {
    // The document changed after the screen read it: a step stopping docker
    // now comes first, and the stack's step lost its name.
    await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/task-runs/plan': planReply({
          waves: [[pn('a-1', {
            verdicts: [
              { step: 0, needs_confirm: true, code: 'SERVICE_CONFIRM_REQUIRED' },
              { step: 1, refused: true, code: 'COMPOSE_FORBIDDEN', reason: 'privileged: true is not allowed' },
              { step: 2 },
            ],
          })]],
          steps: [{ name: 'Stop docker', kind: 'service' }, { kind: 'stack' }, { name: 'Restart nginx', kind: 'service' }],
        }),
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    await setup(page).getByRole('button', { name: 'Run' }).click()
    const dialog = previewDialog(page)
    await expect(dialog.getByRole('checkbox', { name: 'Confirm “Stop docker” on every node' })).toBeVisible()
    const wave = dialog.getByTestId('plan-wave').first()
    await expect(wave).toContainText('Stop docker: This unit is needed')
    await expect(wave).toContainText('Step 2: privileged: true is not allowed')
    await expect(dialog).not.toContainText('Update the web stack')
  })

  test('a start refused as changed reads the task again, then previews the new document', async ({ page }) => {
    // Edited through another manager: an input more, and a step in front.
    const CHANGED = {
      ...DEPLOY,
      updated_at: '2026-01-02T00:00:00Z',
      task: {
        ...DEPLOY.task,
        inputs: [...DEPLOY.task.inputs, { name: 'port', label: 'Port' }],
        steps: [{ kind: 'service', name: 'Stop docker', service: { name: 'docker.service', action: 'stop' } }, ...DEPLOY.task.steps],
      },
    }
    let changed = false
    let starts = 0
    const { requests, calls } = await mock(page, {
      replies: {
        [`GET /cluster/tasks/${DEPLOY_ID}`]: () => ok(changed ? CHANGED : DEPLOY),
        'POST /cluster/task-runs/plan': () => changed
          ? planReply({
            waves: [[pn('a-1', { verdicts: [{ step: 0, needs_confirm: true, code: 'SERVICE_CONFIRM_REQUIRED' }, { step: 1 }, { step: 2 }] })]],
            plan_id: 'p-2',
            steps: [{ name: 'Stop docker', kind: 'service' }, { name: 'Update the web stack', kind: 'stack' }, { name: 'Restart nginx', kind: 'service' }],
          })
          : planReply({ steps: RUN_STEPS }),
        'POST /cluster/task-runs': () => {
          starts += 1
          if (starts > 1) return started()
          changed = true
          return fail(409, 'TASK_PLAN_CHANGED', 'The task, its inputs or its targets changed since the preview')
        },
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    // A clean preview: its Run starts it, and the start finds the document changed.
    await setup(page).getByRole('button', { name: 'Run' }).click()
    const dialog = previewDialog(page)
    await dialog.getByRole('button', { name: 'Run on 2 nodes' }).click()
    await expect(dialog.getByTestId('plan-notice')).toBeVisible()
    await expect(dialog.getByRole('checkbox', { name: 'Confirm “Stop docker” on every node' })).toBeVisible()
    // The values the new document asks for, the one typed kept.
    await expect(dialog.getByTestId('plan-inputs')).toContainText('Port')
    await expect(dialog.getByTestId('plan-inputs')).toContainText('1.2.3')
    // The task was read again between the refused start and the new preview.
    const refused = requests.indexOf('POST /cluster/task-runs')
    const again = requests.lastIndexOf('POST /cluster/task-runs/plan')
    expect(refused).toBeGreaterThanOrEqual(0)
    expect(again).toBeGreaterThan(refused)
    expect(requests.slice(refused, again)).toContain(`GET /cluster/tasks/${DEPLOY_ID}`)
    const plans = posts(calls, '/cluster/task-runs/plan')
    expect(plans).toHaveLength(2)
    expect(plans[1].body).toEqual(plans[0].body)
  })

  test('a preview that answers after the operator moved to another task starts nothing and leaves the page be', async ({ page }) => {
    const { calls } = await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: { 'POST /cluster/task-runs/plan': planReply(), 'POST /cluster/task-runs': started() },
    })
    // A large cluster: every node is asked, and the answer takes its time.
    await page.route('**/api/v1/cluster/task-runs/plan', async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 1500))
      await route.fallback()
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    const answered = page.waitForResponse('**/api/v1/cluster/task-runs/plan')
    await setup(page).getByRole('button', { name: 'Run' }).click()
    // The preview would open over the next task; the operator has moved on by then.
    await list(page).getByRole('link', { name: 'Rotate logs' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/1b2c3d4e5f607182$/)
    await answered
    await page.waitForTimeout(1000)
    expect(posts(calls, '/cluster/task-runs/plan')).toHaveLength(1)
    expect(posts(calls, '/cluster/task-runs')).toEqual([])
    await expect(page).toHaveURL(/\/cluster\/tasks\/1b2c3d4e5f607182$/)
    await expect(previewDialog(page)).toHaveCount(0)
  })

  test('a manager not ready keeps Run from starting and names it', async ({ page }) => {
    const { calls } = await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: { 'POST /cluster/task-runs/plan': planReply({ managers_not_ready: ['manager-3 (offline)', 'manager-2 (0.79.0)'] }) },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    await setup(page).getByRole('button', { name: 'Run' }).click()
    const dialog = previewDialog(page)
    const waiting = dialog.getByTestId('plan-managers')
    await expect(waiting).toContainText('The run cannot start until every manager is online and runs a version that knows group tasks')
    await expect(waiting.getByRole('listitem')).toHaveText(['manager-3: offline', 'manager-2: runs 0.79.0, which does not know group tasks — update it'])
    await expect(dialog.getByRole('button', { name: 'Run on 2 nodes' })).toBeDisabled()
    expect(posts(calls, '/cluster/task-runs')).toHaveLength(0)
  })

  test('a 413 with no envelope and a 503 read as the task screen words them', async ({ page }) => {
    await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/task-runs/plan': [{ status: 413, body: { message: 'Request Entity Too Large' } }, planReply()],
        'POST /cluster/task-runs': fail(503, 'INTERNAL_ERROR', 'No cluster leader available — retry in a few seconds'),
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    const error = setup(page).getByTestId('task-run-error')
    await setup(page).getByRole('button', { name: 'Run' }).click()
    await expect(error).toHaveText('The request is too large: the panel takes at most 1 MiB.')
    await setup(page).getByRole('button', { name: 'Run' }).click()
    // The start is the preview's: its refusal is said there.
    const dialog = previewDialog(page)
    await dialog.getByRole('button', { name: 'Run on 2 nodes' }).click()
    await expect(dialog.getByTestId('plan-error')).toHaveText('The cluster leader is changing or catching up. Try again in a few seconds.')
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${DEPLOY_ID}$`))
  })

  test('a node held by another run is named, not given by its ID', async ({ page }) => {
    await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/task-runs/plan': planReply(),
        'POST /cluster/task-runs': fail(409, 'TASK_TARGET_BUSY', 'Node a-2 is taken by run r-7', { node_id: 'a-2', run_id: 'r-7' }),
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    await setup(page).getByRole('button', { name: 'Run' }).click()
    await previewDialog(page).getByRole('button', { name: 'Run on 2 nodes' }).click()
    await expect(previewDialog(page).getByTestId('plan-error')).toHaveText(
      'agent-02 is held by another run under way. Try again once that run has finished.',
    )
  })

  test('a document that no longer parses keeps the line the server named', async ({ page }) => {
    await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: { 'POST /cluster/task-runs/plan': fail(400, 'TASK_INVALID', 'line 7: unknown step kind "pkgs"') },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('1.2.3')
    await setup(page).getByRole('button', { name: 'Preview' }).click()
    const error = setup(page).getByTestId('task-run-error')
    await expect(error).toContainText('The task document has problems.')
    await expect(error).toContainText('line 7: unknown step kind "pkgs"')
    await expect(previewDialog(page)).toHaveCount(0)
  })

  test('a required value left empty is asked for before the server is', async ({ page }) => {
    const { calls } = await mock(page, { taskDetails: TASK_DETAILS })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByRole('button', { name: 'Preview' }).click()
    await expect(setup(page).getByTestId('task-input-version')).toContainText('This value is required.')
    // Beside the buttons too, which may be a screen below the field; the field takes the focus.
    await expect(setup(page).getByTestId('task-run-error')).toHaveText('Correct the fields marked above.')
    await expect(setup(page).getByLabel('Version')).toBeFocused()
    await expect(setup(page).getByLabel('Version')).toHaveAccessibleDescription('This value is required.')
    expect(posts(calls, '/cluster/task-runs/plan')).toHaveLength(0)
    // The warning about what happens to the values sits above them.
    await expect(setup(page)).toContainText('Input values are kept in the run history and copied to every manager. Do not enter passwords.')
  })

  test('values render as text', async ({ page }) => {
    await mock(page, { taskDetails: TASK_DETAILS, replies: { 'POST /cluster/task-runs/plan': planReply() } })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await setup(page).getByLabel('Version').fill('<b>{{x}}</b>')
    await setup(page).getByRole('button', { name: 'Preview' }).click()
    const inputs = previewDialog(page).getByTestId('plan-inputs')
    await expect(inputs).toContainText('<b>{{x}}</b>')
    await expect(inputs.locator('b')).toHaveCount(0)
  })

  test('the five latest runs of this task are listed under it', async ({ page }) => {
    const mine = [1, 2, 3, 4, 5, 6].map((i) => runRecord({ id: `r-d${i}`, task_id: DEPLOY_ID, task_name: 'Deploy web', started_at: `2026-01-0${i}T00:00:00Z` }))
    await mock(page, {
      taskDetails: TASK_DETAILS,
      // Newest first, as the server lists them; another task's run among them.
      runs: [mine[5], runRecord({ id: 'r-other' }), mine[4], mine[3], { ...mine[2], status: 'failed' }, mine[1], mine[0]],
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    const recent = setup(page).getByRole('region', { name: 'Recent runs' })
    const links = recent.getByRole('link')
    await expect(links).toHaveCount(5)
    await expect(links.first()).toHaveAttribute('href', '/cluster/tasks/runs/r-d6')
    await expect(links.nth(3)).toContainText('Failed')
    await expect(recent).not.toContainText('r-other')
  })

  // Said after the whole form had been filled in, by the preview.
  test('a manager that does not answer is said at once, and a silent server cannot be ticked', async ({ page }) => {
    await mock(page, { taskDetails: TASK_DETAILS })
    let silent = ['m-2', 'a-3']
    await page.route('**/api/v1/cluster/nodes', (route) => route.fulfill({ json: { success: true, data: {
      nodes: nodes.map((n) => ({ ...n, status: silent.includes(n.id) ? 'offline' : 'online' })), local_id: 'm-1', is_leader: true,
    } } }))
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    const note = setup(page).getByTestId('task-managers-silent')
    const run = setup(page).getByRole('button', { name: 'Preview and run' })
    await expect(note).toContainText(`Waiting for: ${nodes.find((n) => n.id === 'm-2')!.name}`)
    await expect(run).toBeDisabled()
    const row = setup(page).getByRole('listitem').filter({ hasText: nodes.find((n) => n.id === 'a-3')!.name })
    await expect(row).toContainText('Offline')
    await expect(row.getByRole('checkbox')).toBeDisabled()
    silent = ['a-3']
    await expect(note).toHaveCount(0, { timeout: 15_000 })
    await expect(run).toBeEnabled()
  })

  test('recent runs that did not load say why, not that the task has not run', async ({ page }) => {
    await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: { 'GET /cluster/task-runs': fail(503, 'INTERNAL_ERROR', 'No cluster leader available — retry in a few seconds') },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    const recent = setup(page).getByRole('region', { name: 'Recent runs' })
    await expect(recent).toContainText('The cluster leader is changing or catching up. Try again in a few seconds.')
    await expect(recent).not.toContainText('This task has not run yet')
  })

  test.describe('Korean', () => {
    test.use({ locale: 'ko-KR' })

    test('counts the targets in 대 and names the buttons', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
      await mock(page, { taskDetails: TASK_DETAILS })
      await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
      await expect(setup(page).getByTestId('task-target-count')).toHaveText('대상 2대')
      await expect(setup(page).getByRole('button', { name: '미리보고 실행' })).toBeVisible()
      await expect(setup(page)).toContainText('묶음 크기')
      await expect(setup(page)).toContainText('실패하면 멈춤')
    })
  })

  test.describe('phone', () => {
    test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

    test('the setup and its preview fit the screen', async ({ page }) => {
      await mock(page, { taskDetails: TASK_DETAILS, replies: { 'POST /cluster/task-runs/plan': planReply() } })
      await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
      await setup(page).getByLabel('Version').fill('1.2.3')
      await setup(page).getByRole('button', { name: 'Preview' }).click()
      const run = previewDialog(page).getByRole('button', { name: 'Run on 2 nodes' })
      await expect(run).toBeVisible()
      const box = await previewDialog(page).boundingBox()
      expect(box && box.x >= 0 && box.x + box.width <= 412).toBe(true)
    })
  })
})

// Another screen opens a task's run setup with the servers and values it
// knows: ?nodes=<id,id> picks those servers alone, input.<name>=<value> fills
// the task's own inputs. The node list arrives after the task, as on a busy
// cluster, so the picks cannot wait for it.
test.describe('prefilled from another screen', () => {
  const planFails = { 'POST /cluster/task-runs/plan': fail(500, 'INTERNAL_ERROR', 'fixture') }
  const box = (page: Page, name: string) => setup(page).getByRole('checkbox', { name, exact: true })
  const groupChip = (page: Page, name: string) => setup(page).getByRole('group', { name: 'Groups' }).getByRole('button', { name, exact: true })

  test("the address picks the servers and fills the values, over the task's own targets", async ({ page }) => {
    const { calls } = await mock(page, { taskDetails: TASK_DETAILS, nodesDelay: 800, replies: planFails })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}?nodes=a-1,m-2&input.version=1.2.3&input.nope=x`)
    await expect(setup(page).getByLabel('Version')).toHaveValue('1.2.3')
    await expect(setup(page).getByLabel('Extra flags')).toHaveValue('')
    await expect(box(page, 'agent-01')).toBeChecked()
    await expect(box(page, 'manager-2')).toBeChecked()
    await expect(box(page, 'agent-02')).not.toBeChecked()
    await expect(groupChip(page, 'web')).toHaveAttribute('aria-pressed', 'false')
    await expect(setup(page).getByTestId('task-target-count')).toHaveText('2 nodes targeted')
    await setup(page).getByRole('button', { name: 'Preview' }).click()
    await expect.poll(() => posts(calls, '/cluster/task-runs/plan').length).toBe(1)
    const [plan] = posts(calls, '/cluster/task-runs/plan')
    expect(plan.body).toEqual({
      task_id: DEPLOY_ID,
      inputs: { version: '1.2.3' },
      targets: { groups: [], kinds: [], nodes: ['a-1', 'm-2'] },
      batch: 2,
      stop_on_failure: true,
    })
  })

  test('a server the cluster no longer has stays listed by its ID, and counts for nothing', async ({ page }) => {
    await mock(page, { taskDetails: TASK_DETAILS, nodesDelay: 800 })
    await page.goto(`/cluster/tasks/${encodeURIComponent('builtin/command')}?nodes=gone-1,a-1&input.command=uptime`)
    await expect(setup(page).getByLabel('Command to run')).toHaveValue('uptime')
    await expect(box(page, 'agent-01')).toBeChecked()
    await expect(box(page, 'gone-1')).toBeChecked()
    await expect(setup(page).getByTestId('task-target-count')).toHaveText('1 node targeted')
  })

  test('without an address the task keeps its own targets', async ({ page }) => {
    await mock(page, { taskDetails: TASK_DETAILS, nodesDelay: 800 })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    await expect(groupChip(page, 'web')).toHaveAttribute('aria-pressed', 'true')
    await expect(setup(page).getByTestId('task-target-count')).toHaveText('2 nodes targeted')
    await expect(setup(page).getByLabel('Version')).toHaveValue('')
  })

  // A snippet of several lines arrives as one value with line breaks. A
  // one-line field shows the lines run together, and any edit sends them so.
  test('a value of several lines keeps its line breaks on screen and after an edit', async ({ page }) => {
    const { calls } = await mock(page, { taskDetails: TASK_DETAILS, nodesDelay: 800, replies: planFails })
    const lines = 'apt-get update\napt-get -y upgrade'
    await page.goto(`/cluster/tasks/${encodeURIComponent('builtin/command')}?nodes=a-1&input.command=${encodeURIComponent(lines)}`)
    const field = setup(page).getByLabel('Command to run')
    await expect(field).toHaveValue(lines)
    await field.press('Control+End')
    await field.pressSequentially(' -q')
    await expect(field).toHaveValue(`${lines} -q`)
    await setup(page).getByRole('button', { name: 'Preview' }).click()
    await expect.poll(() => posts(calls, '/cluster/task-runs/plan').length).toBe(1)
    expect((posts(calls, '/cluster/task-runs/plan')[0].body as { inputs: unknown }).inputs).toEqual({ command: `${lines} -q` })
  })

  // The command box takes lines whatever it holds; other values stay one line.
  test("the built-in command's value is a box of lines, other values one line", async ({ page }) => {
    await mock(page, { taskDetails: TASK_DETAILS })
    await page.goto(`/cluster/tasks/${encodeURIComponent('builtin/command')}`)
    await expect(setup(page).getByLabel('Command to run')).toHaveJSProperty('tagName', 'TEXTAREA')
    await page.goto(`/cluster/tasks/${DEPLOY_ID}?input.version=1.2.3`)
    await expect(setup(page).getByLabel('Version')).toHaveValue('1.2.3')
    await expect(setup(page).getByLabel('Version')).toHaveJSProperty('tagName', 'INPUT')
  })

  // A command may carry a password: once read, the values leave the address
  // (by replace, so no address in the history has them), and the servers and
  // the rest stay. The history entry keeps the values in its state.
  test('the values leave the address once read, the servers stay, and the form keeps them', async ({ page }) => {
    const { calls } = await mock(page, { taskDetails: TASK_DETAILS, nodesDelay: 800, replies: planFails })
    await page.addInitScript(() => {
      const w = window as unknown as { __pushed: string[] }
      w.__pushed = []
      const push = history.pushState.bind(history)
      history.pushState = (...args: Parameters<History['pushState']>) => {
        push(...args)
        w.__pushed.push(location.href)
      }
    })
    await page.goto(`/cluster/tasks/${encodeURIComponent('builtin/command')}?nodes=a-1,m-2&input.command=${encodeURIComponent('echo s3cret')}&keep=1`)
    await expect(setup(page).getByLabel('Command to run')).toHaveValue('echo s3cret')
    await expect(page).toHaveURL(/\/cluster\/tasks\/builtin%2Fcommand\?nodes=a-1,m-2&keep=1$/)
    // The address dropped the values; the form did not.
    await expect(box(page, 'agent-01')).toBeChecked()
    await expect(box(page, 'manager-2')).toBeChecked()
    await setup(page).getByRole('button', { name: 'Preview' }).click()
    await expect.poll(() => posts(calls, '/cluster/task-runs/plan').length).toBe(1)
    expect((posts(calls, '/cluster/task-runs/plan')[0].body as { inputs: unknown }).inputs).toEqual({ command: 'echo s3cret' })
    expect(await page.evaluate(() => (window as unknown as { __pushed: string[] }).__pushed)).toEqual([])
    // The history entry keeps them: a reload fills the form again.
    await page.reload()
    await expect(setup(page).getByLabel('Command to run')).toHaveValue('echo s3cret')
    await expect(page).toHaveURL(/\/cluster\/tasks\/builtin%2Fcommand\?nodes=a-1,m-2&keep=1$/)
  })
})

// ------------------------------------------------------- a run's progress --

// Deploy web on two agents and the leader: one batch of agents, then m-1.
const RUN_ID = '20261101-120000-abcdef'
const RUN_PATH = `/cluster/task-runs/${RUN_ID}`
const RUN_STEPS = [{ name: 'Update the web stack', kind: 'stack' }, { name: 'Restart nginx', kind: 'service' }]
const liveRun = (over: Record<string, unknown> = {}) => runRecord({
  id: RUN_ID, task_id: DEPLOY_ID, task_name: 'Deploy web', rev: 'rev-d',
  nodes: ['a-1', 'a-2', 'm-1'], waves: [['a-1', 'a-2'], ['m-1']], batch: 2,
  status: 'running', ended_at: undefined, ...over,
})
type Steps = Record<string, unknown>[]
const rec = (status: string, steps?: Steps, over: Record<string, unknown> = {}) => ({ status, ...(steps ? { steps } : {}), ...over })
const st = (status: string, over: Record<string, unknown> = {}) => ({ status, ...over })
const PENDING = { 'a-1': rec('pending'), 'a-2': rec('pending'), 'm-1': rec('pending') }
/** GET /cluster/task-runs/:id, which knows the step names. */
const runDetail = (run: unknown, nodeRecords: unknown, over: Record<string, unknown> = {}) => ({ run, nodes: nodeRecords, steps: RUN_STEPS, ...over })
const snapshot = (run: unknown, nodeRecords: unknown) => ({ type: 'snapshot', run, nodes: nodeRecords })
const nodeEvent = (id: string, record: unknown) => ({ type: 'node', node_id: id, record })

// The first batch under way: the stream's snapshot.
const FIRST_BATCH = {
  'a-1': rec('running', [st('running', { job_id: 'j-a1-0' }), st('pending')]),
  'a-2': rec('running', [st('succeeded', { job_id: 'j-a2-0', changed: true }), st('running', { job_id: 'j-a2-1' })]),
  'm-1': rec('pending'),
}
// What the node events after it make of the first batch, and the leader started.
const A1_DONE = rec('succeeded', [st('succeeded', { job_id: 'j-a1-0', changed: true }), st('succeeded', { job_id: 'j-a1-1' })])
const A2_DONE = rec('succeeded', [st('succeeded', { job_id: 'j-a2-0', changed: true }), st('succeeded', { job_id: 'j-a2-1', changed: true })])
const M1_RUNNING = rec('running', [st('running', { job_id: 'j-m1-0' }), st('pending')])
const M1_DONE = rec('succeeded', [st('succeeded', { job_id: 'j-m1-0', changed: true }), st('succeeded', { job_id: 'j-m1-1', changed: true })])
const SECOND_BATCH = { 'a-1': A1_DONE, 'a-2': A2_DONE, 'm-1': M1_RUNNING }
/** The stream while the second batch runs: a snapshot of the first, then node records; no end. */
const UNDER_WAY = sse(
  snapshot(liveRun(), FIRST_BATCH),
  nodeEvent('a-1', A1_DONE),
  nodeEvent('a-2', A2_DONE),
  nodeEvent('m-1', M1_RUNNING),
)
const FINISHED = sse(
  snapshot(liveRun(), SECOND_BATCH),
  nodeEvent('m-1', M1_DONE),
  { type: 'run', run: liveRun({ status: 'succeeded', ended_at: seen }) },
  { type: 'end' },
)

const runPane = (page: Page) => page.getByTestId('task-pane-run')
const matrix = (page: Page) => page.getByTestId('task-run-matrix')
/** A cell of the desktop table: node ID and step index. */
const cell = (page: Page, node: string, step: number) => matrix(page).locator(`[data-cell="${node}/${step}"]`)
const streamCount = (requests: string[]) => requests.filter((r) => r === `GET ${RUN_PATH}/stream`).length

test.describe('run progress', () => {
  test('the table follows the stream: a snapshot, node records, the head and its end', async ({ page }) => {
    const streams = { [RUN_ID]: [UNDER_WAY] }
    const { requests } = await mock(page, { runDetails: { [RUN_ID]: runDetail(liveRun(), PENDING) }, streams })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)

    const pane = runPane(page)
    await expect(pane.getByRole('heading', { name: 'Deploy web' })).toBeVisible()
    await expect(pane.getByTestId('task-run-status')).toHaveText('Running')
    await expect(matrix(page).getByRole('columnheader')).toHaveText(['Node', 'Update the web stack', 'Restart nginx'])
    await expect(matrix(page).getByRole('rowheader')).toContainText(['agent-01', 'agent-02', 'manager-1'])
    // The node records after the snapshot are in the table: the snapshot alone
    // had agent-01 running and the first batch under way.
    await expect(cell(page, 'a-1', 0)).toHaveText('Succeeded')
    await expect(cell(page, 'a-1', 1)).toHaveText('No change')
    await expect(cell(page, 'm-1', 0)).toHaveText('Running')
    await expect(cell(page, 'm-1', 1)).toHaveText('Waiting')
    await expect(pane.getByTestId('task-run-wave')).toHaveText('Batch 2 of 2')

    // The run ends: the leader's record, the head, then end.
    streams[RUN_ID].push(FINISHED)
    await expect(pane.getByTestId('task-run-status')).toHaveText('Succeeded')
    await expect(cell(page, 'm-1', 1)).toHaveText('Succeeded')
    await expect(pane.getByTestId('task-run-wave')).toHaveCount(0)
    await expect(pane.getByTestId('task-run-counts')).toHaveText(/Succeeded\s*5.*No change\s*1/)
    // Nothing is opened again after the end.
    const opened = streamCount(requests)
    await page.waitForTimeout(2500)
    expect(streamCount(requests)).toBe(opened)
  })

  // The band and the history read the runs every ten seconds: a run this view
  // sees end is read again there at once, not left "under way" above it.
  test('the band lets go of a run as soon as its view sees it end', async ({ page }) => {
    const streams = { [RUN_ID]: [UNDER_WAY] }
    let ended = false
    await mock(page, {
      runDetails: { [RUN_ID]: runDetail(liveRun(), PENDING) },
      streams,
      replies: { 'GET /cluster/task-runs': () => ok([ended ? liveRun({ status: 'succeeded', ended_at: seen }) : liveRun()]) },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    const band = page.getByTestId('task-runs-active')
    await expect(band).toContainText('Deploy web')
    await expect(cell(page, 'm-1', 0)).toHaveText('Running')

    ended = true
    streams[RUN_ID].push(FINISHED)
    await expect(runPane(page).getByTestId('task-run-status')).toHaveText('Succeeded')
    await expect(band).toHaveCount(0, { timeout: 3000 })
  })

  test('a reload re-attaches to the same table, from a new snapshot', async ({ page }) => {
    // The GET is behind the stream: every node pending.
    const { requests } = await mock(page, {
      runDetails: { [RUN_ID]: runDetail(liveRun(), PENDING) },
      streams: { [RUN_ID]: [UNDER_WAY] },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    await expect(cell(page, 'a-1', 0)).toHaveText('Succeeded')

    const before = requests.length
    await page.reload()
    await expect.poll(() => requests.slice(before)).toContain(`GET ${RUN_PATH}/stream`)
    const after = requests.slice(before)
    // The run is read first (step names, a session refreshed), then followed.
    expect(after.indexOf(`GET ${RUN_PATH}`)).toBeGreaterThanOrEqual(0)
    expect(after.indexOf(`GET ${RUN_PATH}`)).toBeLessThan(after.indexOf(`GET ${RUN_PATH}/stream`))
    await expect(cell(page, 'a-1', 0)).toHaveText('Succeeded')
    await expect(cell(page, 'a-2', 1)).toHaveText('Succeeded')
    await expect(cell(page, 'm-1', 0)).toHaveText('Running')
    await expect(runPane(page).getByTestId('task-run-wave')).toHaveText('Batch 2 of 2')
  })

  test('the run as read shows before the stream answers', async ({ page }) => {
    // The stream will not open (a manager restarting); the GET has the run.
    await mock(page, {
      runDetails: { [RUN_ID]: runDetail(liveRun(), FIRST_BATCH) },
      replies: { [`GET ${RUN_PATH}/stream`]: fail(503, 'INTERNAL_ERROR', 'No cluster leader available — retry in a few seconds') },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    await expect(cell(page, 'a-2', 0)).toHaveText('Succeeded')
    await expect(cell(page, 'a-2', 1)).toHaveText('Running')
    await expect(runPane(page).getByTestId('task-run-wave')).toHaveText('Batch 1 of 2')
  })

  test('a stream that closes without an end is opened again and carries on', async ({ page }) => {
    const { requests } = await mock(page, {
      runDetails: { [RUN_ID]: runDetail(liveRun(), PENDING) },
      streams: { [RUN_ID]: [sse(snapshot(liveRun(), FIRST_BATCH)), FINISHED] },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    await expect(runPane(page).getByTestId('task-run-status')).toHaveText('Succeeded')
    await expect(cell(page, 'm-1', 0)).toHaveText('Succeeded')
    expect(streamCount(requests)).toBe(2)
    await page.waitForTimeout(2000)
    expect(streamCount(requests)).toBe(2)
  })

  test('a node chosen shows its output, taken on from next_skip until done', async ({ page }) => {
    const job = { id: 'j-a1-0', run_id: RUN_ID, kind: 'stack', changed: false, started_at: seen }
    const { requests } = await mock(page, {
      runDetails: { [RUN_ID]: runDetail(liveRun(), FIRST_BATCH) },
      streams: { [RUN_ID]: [sse(snapshot(liveRun(), FIRST_BATCH))] },
      outputs: {
        [`${RUN_ID}/a-1/0`]: [
          // next_skip is where the node's raw log stands, not the text's length.
          { ...job, status: 'running', output: 'pulling web\n', next_skip: 4096, done: false },
          { ...job, status: 'succeeded', output: 'web is up\n', next_skip: 8192, done: true },
        ],
      },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    await expect(cell(page, 'a-1', 0)).toHaveText('Running')
    await expect(page.getByTestId('task-node-output')).toHaveCount(0)
    // The node's name opens the step it is on.
    await matrix(page).getByRole('button', { name: 'agent-01', exact: true }).click()
    const output = page.getByTestId('task-node-output')
    await expect(output.getByRole('heading')).toHaveText('agent-01 · Update the web stack')
    await expect(output.getByTestId('task-node-output-text')).toHaveText('pulling web\nweb is up\n')
    const asked = () => requests.filter((r) => r.startsWith(`GET ${RUN_PATH}/nodes/a-1/steps/0/output`))
    expect(asked()).toEqual([`GET ${RUN_PATH}/nodes/a-1/steps/0/output?skip=0`, `GET ${RUN_PATH}/nodes/a-1/steps/0/output?skip=4096`])
    // done: nothing more is asked for.
    await page.waitForTimeout(2500)
    expect(asked()).toHaveLength(2)
  })

  // A node that leaves an agent alone records the step skipped with the
  // refusal's code and details; the output pane says why in the screen's
  // words, as the preview did. A run recorded before them keeps the node's sentence.
  test('a skipped agent step says why in the screen\'s words, from its code and details', async ({ page }) => {
    const steps = [{ name: 'Zabbix agent 2', kind: 'agent' }, { name: 'Wazuh agent', kind: 'agent' }]
    const nodes = {
      'a-1': rec('succeeded', [
        st('skipped', { summary: 'skipped: the old Zabbix agent (zabbix-agent) is here; only Zabbix Agent 2 is set up, and not beside it', code: 'SERVER_AGENT_SKIPPED', details: { agent: 'zabbix', why: 'legacy' }, ended_at: seen }),
        st('skipped', { summary: 'skipped: the Wazuh agent here, 4.14.11-1, is newer than 4.14.10, the version set for the cluster; it is left as it is', code: 'SERVER_AGENT_SKIPPED', details: { agent: 'wazuh', why: 'newer', installed: '4.14.11-1', version: '4.14.10' }, ended_at: seen }),
      ]),
      'a-2': rec('succeeded', [st('skipped', { summary: 'skipped: an older node’s sentence', ended_at: seen }), st('succeeded', { job_id: 'j-a2-1' })]),
      'm-1': rec('succeeded', [st('succeeded', { job_id: 'j-m1-0' }), st('succeeded', { job_id: 'j-m1-1' })]),
    }
    const run = liveRun({ status: 'succeeded', ended_at: seen })
    await mock(page, {
      runDetails: { [RUN_ID]: runDetail(run, nodes, { steps }) },
      streams: { [RUN_ID]: [sse(snapshot(run, nodes), { type: 'end' })] },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    const output = page.getByTestId('task-node-output')

    await cell(page, 'a-1', 0).getByRole('button').click()
    await expect(output.getByRole('heading')).toHaveText('agent-01 · Zabbix agent 2')
    await expect(output).toContainText('Zabbix skipped — the old Zabbix agent (agentd) is installed; agent 2 is not added beside it')
    await expect(output).not.toContainText('zabbix-agent) is here')

    await cell(page, 'a-1', 1).getByRole('button').click()
    await expect(output).toContainText('Wazuh skipped — the installed version, 4.14.11-1, is newer than 4.14.10, the one set; left alone')

    await cell(page, 'a-2', 0).getByRole('button').click()
    await expect(output).toContainText('skipped: an older node’s sentence')
  })

  test('Stop and Force stop ask first, and send force false and true', async ({ page }) => {
    const { calls } = await mock(page, {
      runDetails: { [RUN_ID]: runDetail(liveRun(), FIRST_BATCH) },
      streams: { [RUN_ID]: [sse(snapshot(liveRun(), FIRST_BATCH))] },
      replies: {
        [`POST ${RUN_PATH}/stop`]: [
          ok(liveRun({ status: 'stopping', reason: 'stopped by admin', stopped_by: 'admin' })),
          ok(liveRun({ status: 'stopping', reason: 'stopped by admin', stopped_by: 'admin', force: true })),
        ],
      },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    const pane = runPane(page)
    const dialog = page.getByRole('dialog')

    // Cancelled: nothing is sent.
    await pane.getByRole('button', { name: 'Stop', exact: true }).click()
    await expect(dialog).toContainText('No new step starts')
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    expect(posts(calls, `${RUN_PATH}/stop`)).toHaveLength(0)

    await pane.getByRole('button', { name: 'Stop', exact: true }).click()
    await dialog.getByRole('button', { name: 'Stop', exact: true }).click()
    await expect.poll(() => posts(calls, `${RUN_PATH}/stop`).length).toBe(1)
    expect(posts(calls, `${RUN_PATH}/stop`)[0].body).toEqual({ force: false })

    await pane.getByRole('button', { name: 'Force stop' }).click()
    await expect(dialog).toContainText('cancels the command and reboot jobs under way')
    await dialog.getByRole('button', { name: 'Force stop' }).click()
    await expect.poll(() => posts(calls, `${RUN_PATH}/stop`).length).toBe(2)
    expect(posts(calls, `${RUN_PATH}/stop`)[1].body).toEqual({ force: true })
  })

  test.describe('an ended run', () => {
    // a-2 failed; with stop on failure, the leader never ran.
    const FAILED_NODES = {
      'a-1': A1_DONE,
      'a-2': rec('failed', [st('succeeded', { job_id: 'j-a2-0', changed: true }), st('failed', { job_id: 'j-a2-1', summary: 'exit 1' })], { reason: 'step 2 (Restart nginx) failed' }),
      'm-1': rec('pending'),
    }
    // The reason as the leader writes it (internal/feature/tasks/run.go).
    const failedRun = liveRun({ status: 'failed', ended_at: seen, reason: 'a node failed and the run stops on failure: no further nodes were started' })
    const NEW_RUN = '20261101-130000-123456'
    const fixture = (): Fixture => ({
      runDetails: { [RUN_ID]: runDetail(failedRun, FAILED_NODES) },
      streams: { [RUN_ID]: [sse(snapshot(failedRun, FAILED_NODES), { type: 'end' })] },
      replies: { [`POST ${RUN_PATH}/rerun`]: { status: 202, body: { success: true, data: { run_id: NEW_RUN } } } },
    })

    test('reruns the nodes that did not succeed with ?only=failed', async ({ page }) => {
      const { calls } = await mock(page, fixture())
      await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
      const pane = runPane(page)
      await expect(pane.getByTestId('task-run-status')).toHaveText('Failed')
      // Why, in the screen's words rather than the leader's English.
      await expect(pane).toContainText('A node failed and this run stops on failure, so no further nodes were started.')
      // A node's own reason sits under its name in the table, not in a tooltip.
      const failedRow = matrix(page).getByRole('rowheader').filter({ hasText: 'agent-02' })
      await expect(failedRow).toContainText('Step 2 (Restart nginx) failed.')
      await expect(failedRow.getByRole('button', { name: 'agent-02', exact: true })).not.toHaveAttribute('title', /failed/)
      await expect(pane.getByRole('button', { name: 'Stop', exact: true })).toHaveCount(0)
      await expect(pane.getByRole('button', { name: 'Force stop' })).toHaveCount(0)

      await pane.getByRole('button', { name: 'Rerun nodes that did not succeed' }).click()
      const dialog = page.getByRole('dialog')
      await expect(dialog).toContainText('2 nodes')
      await dialog.getByRole('button', { name: 'Rerun', exact: true }).click()
      await expect(page).toHaveURL(new RegExp(`/cluster/tasks/runs/${NEW_RUN}$`))
      const reruns = calls.filter((c) => c.path.startsWith(`${RUN_PATH}/rerun`))
      expect(reruns).toEqual([{ method: 'POST', path: `${RUN_PATH}/rerun?only=failed`, body: null }])
    })

    test('a rerun says which nodes it left out', async ({ page }) => {
      const fx = fixture()
      fx.replies![`POST ${RUN_PATH}/rerun`] = { status: 202, body: { success: true, data: { run_id: NEW_RUN, left: [{ id: 'm-1', name: 'manager-01', reason: 'offline' }] } } }
      await mock(page, fx)
      await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
      await runPane(page).getByRole('button', { name: 'Rerun nodes that did not succeed' }).click()
      await page.getByRole('dialog').getByRole('button', { name: 'Rerun', exact: true }).click()
      await expect(page).toHaveURL(new RegExp(`/cluster/tasks/runs/${NEW_RUN}$`))
      const notice = page.locator('[data-sonner-toast]').filter({ hasText: 'Rerun started without 1 node' })
      await expect(notice).toContainText('manager-01 (Offline)')
    })

    test('reruns the nodes chosen', async ({ page }) => {
      const { calls } = await mock(page, fixture())
      await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
      await runPane(page).getByRole('button', { name: 'Choose nodes to rerun' }).click()
      const dialog = page.getByRole('dialog')
      // The nodes that did not succeed are ticked to begin with.
      await expect(dialog.getByRole('checkbox', { name: 'agent-01' })).not.toBeChecked()
      await expect(dialog.getByRole('checkbox', { name: 'agent-02' })).toBeChecked()
      await expect(dialog.getByRole('checkbox', { name: 'manager-1' })).toBeChecked()
      await dialog.getByRole('checkbox', { name: 'manager-1' }).click()
      await dialog.getByRole('checkbox', { name: 'agent-01' }).click()
      await dialog.getByRole('button', { name: 'Rerun', exact: true }).click()
      await expect(page).toHaveURL(new RegExp(`/cluster/tasks/runs/${NEW_RUN}$`))
      const reruns = calls.filter((c) => c.path.startsWith(`${RUN_PATH}/rerun`))
      expect(reruns).toEqual([{ method: 'POST', path: `${RUN_PATH}/rerun`, body: { nodes: ['a-1', 'a-2'] } }])
    })
  })

  test('step headers: a built-in in the screen words, a run with no names as Step N', async ({ page }) => {
    const cmd = liveRun({ id: 'r-cmd', task_id: 'builtin/command', task_name: '명령 실행', nodes: ['a-1'], waves: [['a-1']] })
    const lost = liveRun({ id: 'r-lost' })
    const lostNodes = { 'a-1': rec('running', [st('succeeded'), st('running'), st('pending')]), 'a-2': rec('pending'), 'm-1': rec('pending') }
    await mock(page, {
      runDetails: {
        'r-cmd': { run: cmd, nodes: { 'a-1': rec('running', [st('running')]) }, steps: [{ name: '명령 실행', kind: 'command' }] },
        // The run's revision cannot be read: no steps, and the longest record counts them.
        'r-lost': { run: lost, nodes: lostNodes },
      },
      streams: {
        'r-cmd': [sse(snapshot(cmd, { 'a-1': rec('running', [st('running')]) }))],
        'r-lost': [sse(snapshot(lost, lostNodes))],
      },
    })
    await page.goto('/cluster/tasks/runs/r-cmd')
    await expect(runPane(page).getByRole('heading', { name: 'Run a command' })).toBeVisible()
    await expect(matrix(page).getByRole('columnheader')).toHaveText(['Node', 'Run the command'])
    await page.goto('/cluster/tasks/runs/r-lost')
    await expect(matrix(page).getByRole('columnheader')).toHaveText(['Node', 'Step 1', 'Step 2', 'Step 3'])
  })

  test('a run that is not there says so', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/tasks/runs/r-gone')
    await expect(runPane(page)).toContainText('No such run. It may have been cleared from the history.', { timeout: 10_000 })
  })

  test('a run this manager had not caught up with is read again for its step names', async ({ page }) => {
    // Read a moment too early (a run just started on the leader): the stream
    // finds it, and the run is read once more for the names of its steps.
    await mock(page, {
      replies: { [`GET ${RUN_PATH}`]: [fail(404, 'TASK_RUN_NOT_FOUND', 'No such task run'), ok(runDetail(liveRun(), FIRST_BATCH))] },
      streams: { [RUN_ID]: [UNDER_WAY] },
    })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    await expect(matrix(page).getByRole('columnheader')).toHaveText(['Node', 'Update the web stack', 'Restart nginx'])
  })

  // A row of a task run is a server in the cluster: it leads to that
  // server's own screens, whichever server this page is showing.
  test("a node row leads to that server's terminal and dashboard", async ({ page }) => {
    await mock(page, { nodesDelay: 800, runDetails: { [RUN_ID]: runDetail(liveRun(), PENDING) }, streams: { [RUN_ID]: [UNDER_WAY] } })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    const row = matrix(page).getByRole('rowheader').filter({ hasText: 'agent-01' })
    await expect(row.getByRole('link', { name: "This server's terminal: agent-01" })).toHaveAttribute('href', '/terminal?node=a-1')
    await expect(row.getByRole('link', { name: 'Open this server: agent-01' })).toHaveAttribute('href', '/dashboard?node=a-1')
    await expect(row.getByRole('link', { name: 'Open this server: agent-01' })).toHaveAttribute('title', 'Open this server')
    // Followed, the shell shows that server.
    await row.getByRole('link', { name: 'Open this server: agent-01' }).click()
    await expect(page).toHaveURL(/\/dashboard\?node=a-1$/)
    await expect.poll(() => page.evaluate(() => localStorage.getItem('sfpanel_current_node'))).toBe('a-1')
  })

  test('a node no longer in the cluster has no links', async ({ page }) => {
    // The run took a-1 and gone-1; the node list has no gone-1. The stream's
    // snapshot sets the rows, so it names both too.
    const run = liveRun({ nodes: ['a-1', 'gone-1'], waves: [['a-1', 'gone-1']] })
    const records = { 'a-1': rec('running', [st('running', { job_id: 'j-a1-0' }), st('pending')]), 'gone-1': rec('pending') }
    await mock(page, { nodesDelay: 800, runDetails: { [RUN_ID]: runDetail(run, records) }, streams: { [RUN_ID]: [sse(snapshot(run, records))] } })
    await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
    await expect(matrix(page).getByRole('rowheader').filter({ hasText: 'agent-01' }).getByRole('link')).toHaveCount(2)
    await expect(matrix(page).getByRole('rowheader').filter({ hasText: 'gone-1' })).toBeVisible()
    await expect(matrix(page).getByRole('rowheader').filter({ hasText: 'gone-1' }).getByRole('link')).toHaveCount(0)
  })

  test.describe('Korean', () => {
    test.use({ locale: 'ko-KR' })

    test('names the batch, the cells and the buttons in Korean', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
      await mock(page, {
        runDetails: { [RUN_ID]: runDetail(liveRun(), PENDING) },
        streams: { [RUN_ID]: [UNDER_WAY] },
      })
      await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
      const pane = runPane(page)
      await expect(pane.getByTestId('task-run-wave')).toHaveText('묶음 2/2')
      await expect(cell(page, 'a-1', 1)).toHaveText('변경 없음')
      await expect(cell(page, 'm-1', 1)).toHaveText('대기')
      await expect(pane.getByRole('button', { name: '중지', exact: true })).toBeVisible()
      await expect(pane.getByRole('button', { name: '강제 중지' })).toBeVisible()
    })
  })

  test.describe('phone', () => {
    test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

    test('nodes are cards, and a step tapped shows its output under it, in its card', async ({ page }) => {
      const job = { id: 'j-a2-1', run_id: RUN_ID, kind: 'service', changed: false, started_at: seen }
      await mock(page, {
        runDetails: { [RUN_ID]: runDetail(liveRun(), FIRST_BATCH) },
        streams: { [RUN_ID]: [sse(snapshot(liveRun(), FIRST_BATCH))] },
        outputs: { [`${RUN_ID}/a-2/1`]: [{ ...job, status: 'running', output: 'restarting nginx\n', next_skip: 17, done: false }] },
      })
      await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
      const cards = page.getByTestId('task-run-node-card')
      await expect(cards).toHaveCount(3)
      // The table is there, and hidden: an element not there yet would pass as hidden too.
      await expect(matrix(page)).toHaveCount(1)
      await expect(matrix(page)).toBeHidden()
      const card = cards.filter({ hasText: 'agent-02' })
      await expect(card).toContainText('Restart nginx')
      await card.getByRole('button', { name: /Restart nginx/ }).click()
      const output = page.getByTestId('task-node-output')
      await expect(output).toContainText('restarting nginx')
      await expect(card.getByTestId('task-node-output')).toHaveCount(1)
      const [o, c] = await Promise.all([output.boundingBox(), cards.last().boundingBox()])
      expect(o && c && o.y < c.y).toBe(true)
      expect(o && o.x >= 0 && o.x + o.width <= 412).toBe(true)
    })

    test("a node's card leads to that server's terminal and dashboard", async ({ page }) => {
      await mock(page, {
        nodesDelay: 800,
        runDetails: { [RUN_ID]: runDetail(liveRun(), FIRST_BATCH) },
        streams: { [RUN_ID]: [sse(snapshot(liveRun(), FIRST_BATCH))] },
      })
      await page.goto(`/cluster/tasks/runs/${RUN_ID}`)
      const card = page.getByTestId('task-run-node-card').filter({ hasText: 'agent-01' })
      const open = card.getByRole('link', { name: 'Open this server: agent-01' })
      await expect(open).toBeVisible()
      await expect(open).toHaveAttribute('href', '/dashboard?node=a-1')
      await expect(card.getByRole('link', { name: "This server's terminal: agent-01" })).toBeVisible()
      await expect(card.getByRole('link', { name: "This server's terminal: agent-01" })).toHaveAttribute('href', '/terminal?node=a-1')
      // A finger's height, each.
      for (const link of [open, card.getByRole('link', { name: "This server's terminal: agent-01" })]) {
        expect((await link.boundingBox())?.height ?? 0).toBeGreaterThanOrEqual(40)
      }
    })
  })
})

// ------------------------------------------------------------ the history --

// The clock the history's "when" is read against.
const NOW = new Date('2026-11-01T12:00:00Z')
const ago = (seconds: number) => new Date(NOW.getTime() - seconds * 1000).toISOString()
/** A run started `since` seconds before NOW that took `took` seconds; null: under way. */
const histRun = (id: string, since: number, took: number | null, over: Record<string, unknown> = {}) => runRecord({
  id, started_at: ago(since), ended_at: took === null ? undefined : ago(since - took), ...over,
})
// Newest first, as the server lists them.
const HISTORY = [
  histRun('r-5', 120, null, { task_id: DEPLOY_ID, task_name: 'Deploy web', nodes: ['a-1', 'a-2', 'm-1'], status: 'running' }),
  histRun('r-4', 3600, 95, { status: 'failed', started_by: 'ops' }),
  histRun('r-3', 86_400, 3725, { task_id: DEPLOY_ID, task_name: 'Deploy web', nodes: ['a-1'] }),
  histRun('r-2', 2 * 86_400, 42, { task_id: 'builtin/command', task_name: '명령 실행', nodes: ['a-1', 'a-2', 'a-3', 'a-4'], status: 'stopped' }),
]

const historyPane = (page: Page) => page.getByTestId('task-pane-history')
/** The desktop table's rows, the header row left out. */
const historyRows = (page: Page) => page.getByTestId('task-history-table').locator('tbody tr')
const cellsOf = (page: Page, i: number) => historyRows(page).nth(i).getByRole('cell')
const statusFilter = (page: Page) => historyPane(page).getByLabel('Filter by status')
const taskFilter = (page: Page) => historyPane(page).getByLabel('Filter by task')

test.describe('history', () => {
  test.beforeEach(async ({ page }) => {
    await page.clock.setFixedTime(NOW)
  })

  test('lists the runs newest first: status, task, nodes, who, when and how long', async ({ page }) => {
    await mock(page, { runs: HISTORY })
    await page.goto('/cluster/tasks/runs')
    await expect(historyPane(page).getByRole('heading', { name: 'Run history' })).toBeVisible()
    await expect(page.getByTestId('task-history-table').getByRole('columnheader'))
      .toHaveText(['Status', 'Task', 'Nodes', 'Started by', 'Started', 'Took'])
    await expect(historyRows(page)).toHaveCount(4)
    await expect(cellsOf(page, 0)).toHaveText(['Running', 'Deploy web', '3 nodes', 'admin', '2 minutes ago', 'Under way'])
    // A built-in in the screen's words, whatever name the run kept.
    await expect(cellsOf(page, 1)).toHaveText(['Failed', 'Package update', '2 nodes', 'ops', '1 hour ago', '1m 35s'])
    await expect(cellsOf(page, 2)).toHaveText(['Succeeded', 'Deploy web', '1 node', 'admin', '1 day ago', '1h 2m'])
    await expect(cellsOf(page, 3)).toHaveText(['Stopped', 'Run a command', '4 nodes', 'admin', '2 days ago', '42s'])
    await expect(historyPane(page)).not.toContainText('패키지')
  })

  test('narrows the list by status and by task', async ({ page }) => {
    await mock(page, { runs: HISTORY })
    await page.goto('/cluster/tasks/runs')
    await expect(historyRows(page)).toHaveCount(4)
    await expect(statusFilter(page).locator('option'))
      .toHaveText(['All statuses', 'Under way', 'Succeeded', 'Failed', 'Stopped'])
    // Each task the history holds, once, in the screen's words.
    await expect(taskFilter(page).locator('option'))
      .toHaveText(['All tasks', 'Deploy web', 'Package update', 'Run a command'])

    await statusFilter(page).selectOption({ label: 'Failed' })
    await expect(historyRows(page)).toHaveCount(1)
    await expect(cellsOf(page, 0).nth(1)).toHaveText('Package update')
    await statusFilter(page).selectOption({ label: 'Under way' })
    await expect(historyRows(page)).toHaveCount(1)
    await expect(cellsOf(page, 0).first()).toHaveText('Running')

    await statusFilter(page).selectOption({ label: 'All statuses' })
    await taskFilter(page).selectOption({ label: 'Deploy web' })
    await expect(historyRows(page).locator('td:nth-child(5)')).toHaveText(['2 minutes ago', '1 day ago'])
    await statusFilter(page).selectOption({ label: 'Succeeded' })
    await expect(historyRows(page)).toHaveCount(1)
    await expect(cellsOf(page, 0).nth(4)).toHaveText('1 day ago')
    await statusFilter(page).selectOption({ label: 'Stopped' })
    await expect(historyPane(page)).toContainText('No runs match these filters.')
    await expect(historyRows(page)).toHaveCount(0)
    // The way back: both filters cleared.
    await historyPane(page).getByRole('button', { name: 'Clear the filters' }).click()
    await expect(historyRows(page)).toHaveCount(4)
    await expect(statusFilter(page)).toHaveValue('')
    await expect(taskFilter(page)).toHaveValue('')
    await expect(statusFilter(page)).toBeFocused()
  })

  test('a row leads to that run, which ends at once when it has ended', async ({ page }) => {
    const ended = HISTORY[1]
    const endedNodes = { 'a-1': rec('failed', [st('failed', { job_id: 'j-1' })]), 'm-1': rec('pending') }
    const { requests } = await mock(page, {
      runs: HISTORY,
      runDetails: { 'r-4': { run: ended, nodes: endedNodes, steps: [{ name: 'Upgrade the packages', kind: 'package' }] } },
      streams: { 'r-4': [sse(snapshot(ended, endedNodes), { type: 'end' })] },
    })
    await page.goto('/cluster/tasks/runs')
    const link = historyRows(page).nth(1).getByRole('link')
    await expect(link).toHaveAttribute('href', '/cluster/tasks/runs/r-4')
    // Anywhere on the row will do, not just the name.
    await cellsOf(page, 1).nth(3).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/r-4$/)
    await expect(runPane(page).getByTestId('task-run-status')).toHaveText('Failed')
    await expect(cell(page, 'a-1', 0)).toHaveText('Failed')
    await expect(runPane(page).getByRole('button', { name: 'Rerun nodes that did not succeed' })).toBeVisible()
    // The snapshot and its end are all there is: nothing is opened again.
    const streams = () => requests.filter((r) => r === 'GET /cluster/task-runs/r-4/stream').length
    const opened = streams()
    expect(opened).toBeGreaterThan(0)
    await page.waitForTimeout(2500)
    expect(streams()).toBe(opened)
  })

  test('shows 50 runs to a page, and a filter starts again from the first', async ({ page }) => {
    // 120 runs a minute apart, newest first; every third one failed.
    const many = Array.from({ length: 120 }, (_, i) => histRun(`r-${String(120 - i).padStart(3, '0')}`, 60 * (i + 1), 10, {
      status: i % 3 === 2 ? 'failed' : 'succeeded',
    }))
    await mock(page, { runs: many })
    await page.goto('/cluster/tasks/runs')
    const link = (i: number) => historyRows(page).nth(i).getByRole('link')
    await expect(historyRows(page)).toHaveCount(50)
    await expect(link(0)).toHaveAttribute('href', '/cluster/tasks/runs/r-120')
    await expect(historyPane(page)).toContainText('Page 1 / 3')
    const next = historyPane(page).getByRole('button', { name: 'Next' })
    await next.click()
    await expect(historyPane(page)).toContainText('Page 2 / 3')
    await expect(link(0)).toHaveAttribute('href', '/cluster/tasks/runs/r-070')
    await next.click()
    await expect(historyRows(page)).toHaveCount(20)
    await expect(link(19)).toHaveAttribute('href', '/cluster/tasks/runs/r-001')
    await expect(next).toBeDisabled()

    // From page 3, a filter starts on the first page of what it keeps: 80
    // succeeded runs, two pages.
    await statusFilter(page).selectOption({ label: 'Succeeded' })
    await expect(historyPane(page)).toContainText('Page 1 / 2')
    await expect(link(0)).toHaveAttribute('href', '/cluster/tasks/runs/r-120')
    // 40 failed runs fit one page: no pager.
    await statusFilter(page).selectOption({ label: 'Failed' })
    await expect(historyRows(page)).toHaveCount(40)
    await expect(historyPane(page)).not.toContainText('Page ')
    await expect(link(0)).toHaveAttribute('href', '/cluster/tasks/runs/r-118')
  })

  test('says when there is nothing yet, and when the list does not load', async ({ page }) => {
    const replies: Record<string, Reply> = { 'GET /cluster/task-runs': fail(503, 'INTERNAL_ERROR', 'leader changed') }
    const { requests } = await mock(page, { replies })
    await page.goto('/cluster/tasks/runs')
    await expect(historyPane(page)).toContainText('Could not load the run history')
    // A 503 in the task screen's words, not the server's.
    await expect(historyPane(page)).toContainText('The cluster leader is changing or catching up.')
    await expect(historyPane(page)).not.toContainText('leader changed')
    const before = requests.filter((r) => r === 'GET /cluster/task-runs').length
    replies['GET /cluster/task-runs'] = ok([])
    await historyPane(page).getByRole('button', { name: 'Retry' }).click()
    await expect(historyPane(page)).toContainText('No runs yet.')
    expect(requests.filter((r) => r === 'GET /cluster/task-runs').length).toBeGreaterThan(before)
  })

  test('task names and who started a run render as text', async ({ page }) => {
    await mock(page, { runs: [histRun('r-x', 60, 5, { task_id: '3d4e5f6071829304', task_name: '<b>{{x}}</b>', started_by: '<i>ops</i>' })] })
    await page.goto('/cluster/tasks/runs')
    await expect(cellsOf(page, 0).nth(1)).toHaveText('<b>{{x}}</b>')
    await expect(cellsOf(page, 0).nth(3)).toHaveText('<i>ops</i>')
    await expect(historyPane(page).locator('b, i')).toHaveCount(0)
  })

  test.describe('Korean', () => {
    test.use({ locale: 'ko-KR' })

    test('counts the nodes in 대 and words the rest in Korean', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
      await mock(page, { runs: HISTORY })
      await page.goto('/cluster/tasks/runs')
      await expect(page.getByTestId('task-history-table').getByRole('columnheader'))
        .toHaveText(['상태', '작업', '대상', '시작한 사람', '시작', '걸린 시간'])
      await expect(cellsOf(page, 0)).toHaveText(['진행 중', 'Deploy web', '3대', 'admin', '2분 전', '진행 중'])
      await expect(cellsOf(page, 1)).toHaveText(['실패', '패키지 업데이트', '2대', 'ops', '1시간 전', '1분 35초'])
      await expect(cellsOf(page, 2).last()).toHaveText('1시간 2분')
      await expect(statusFilter(page)).toHaveCount(0)
      await expect(historyPane(page).getByLabel('상태로 거르기').locator('option'))
        .toHaveText(['모든 상태', '진행 중', '성공', '실패', '중지됨'])
    })
  })

  test.describe('phone', () => {
    test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

    test('runs are cards, and a card tapped opens its run', async ({ page }) => {
      const ended = HISTORY[1]
      await mock(page, {
        runs: HISTORY,
        runDetails: { 'r-4': { run: ended, nodes: {} } },
        streams: { 'r-4': [sse(snapshot(ended, {}), { type: 'end' })] },
      })
      await page.goto('/cluster/tasks/runs')
      const cards = page.getByTestId('task-history-card')
      await expect(cards).toHaveCount(4)
      // The table is there, and hidden.
      await expect(page.getByTestId('task-history-table')).toHaveCount(1)
      await expect(page.getByTestId('task-history-table')).toBeHidden()
      const card = cards.nth(1)
      await expect(card).toContainText('Package update')
      await expect(card).toContainText('2 nodes')
      await expect(card).toContainText('1m 35s')
      // Each value with the table's name for it: "1m 35s" alone does not say what it is.
      await expect(card.getByRole('term')).toHaveText(['Nodes', 'Started by', 'Started', 'Took'])
      const box = await card.boundingBox()
      expect(box && box.x >= 0 && box.x + box.width <= 412).toBe(true)
      await card.tap()
      await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/r-4$/)
      await expect(runPane(page).getByTestId('task-run-status')).toHaveText('Failed')
    })
  })
})

// ----------------------------------------------------------------- editor --

// The editor holds one document in two views: step cards (the model validate
// returns) and YAML (Monaco). The web has no YAML parser: cards become YAML
// through POST /cluster/tasks/format, YAML becomes cards through validate.
test.describe('editor', () => {
  const GIT_ID = '2c3d4e5f60718293'
  const editorPane = (page: Page) => page.getByTestId('task-pane-editor')
  const viewButton = (page: Page, name: 'Form' | 'YAML') => editorPane(page).getByRole('button', { name, exact: true })
  const problemList = (page: Page) => editorPane(page).getByRole('region', { name: 'Problems in the document' })
  /** The editor's line n (from 1), as Monaco draws its decorations. */
  const editorLine = (page: Page, n: number) => editorPane(page).locator('.view-overlays > div').nth(n - 1)
  const valid = (task: unknown): Reply => ok({ valid: true, problems: [], task })

  test('a new task built from cards is formatted, validated, then created from that YAML', async ({ page }) => {
    const id = '3d4e5f6071829304'
    const yaml = 'name: Check disk\nsteps:\n  - command:\n      run: df -h\n  - reboot: {}\n'
    const model = {
      name: 'Check disk', targets: {}, batch: 1, stop_on_failure: true,
      steps: [
        { kind: 'command', command: { run: 'df -h', timeout: 600_000_000_000 } },
        { kind: 'reboot', reboot: { only_if_required: true, wait: 600_000_000_000 } },
      ],
    }
    const tasks: unknown[] = [...TASKS]
    const { calls } = await mock(page, {
      tasks,
      replies: {
        'POST /cluster/tasks/format': ok({ yaml }),
        'POST /cluster/tasks/validate': valid(model),
        'POST /cluster/tasks': ok({ id, name: 'Check disk', source: { kind: 'user' }, read_only: false, updated_at: seen, updated_by: 'admin', yaml, task: model }),
      },
    })
    await page.goto('/cluster/tasks')
    await list(page).getByRole('link', { name: 'New task' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/new$/)
    const editor = editorPane(page)
    await expect(viewButton(page, 'Form')).toHaveAttribute('aria-pressed', 'true')
    await editor.getByLabel('Task name').fill('Check disk')
    await editor.getByRole('button', { name: 'Add step' }).click()
    await page.getByRole('menuitem', { name: 'Command' }).click()
    await editor.getByTestId('task-step-0').getByLabel('Command', { exact: true }).fill('df -h')
    await editor.getByRole('button', { name: 'Add step' }).click()
    await page.getByRole('menuitem', { name: 'Reboot' }).click()
    await expect(editor.getByTestId('task-step-1').getByLabel('Only when the node needs it')).toBeChecked()

    // The list read after the save has the new task.
    tasks.push({ id, name: 'Check disk', source: { kind: 'user' }, read_only: false, updated_at: seen, updated_by: 'admin' })
    await editor.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${id}$`))
    // Defaults the server's format leaves out still go: stop on failure, and
    // a reboot only when required, are true.
    expect(calls).toEqual([
      { method: 'POST', path: '/cluster/tasks/format', body: { task: model } },
      { method: 'POST', path: '/cluster/tasks/validate', body: { yaml } },
      { method: 'POST', path: '/cluster/tasks', body: { yaml } },
    ])
    await expect(section(page, 'My tasks').getByRole('link', { name: 'Check disk' })).toHaveAttribute('aria-current', 'page')
    await expect(page.getByTestId('task-pane-setup')).toContainText('Check disk')
  })

  test('an agent step picks its agent, and leads to the Monitoring Agents page for the connection values', async ({ page }) => {
    const yaml = 'name: Agents\nsteps:\n  - agent:\n      name: wazuh\n'
    const model = { name: 'Agents', targets: {}, batch: 1, stop_on_failure: true, steps: [{ kind: 'agent', agent: { name: 'wazuh' } }] }
    const id = '4e5f607182930416'
    const tasks: unknown[] = [...TASKS]
    const { calls } = await mock(page, {
      tasks,
      replies: {
        'POST /cluster/tasks/format': ok({ yaml }),
        'POST /cluster/tasks/validate': valid(model),
        'POST /cluster/tasks': ok({ id, name: 'Agents', source: { kind: 'user' }, read_only: false, updated_at: seen, updated_by: 'admin', yaml, task: model }),
      },
    })
    await page.goto('/cluster/tasks/new')
    const editor = editorPane(page)
    await editor.getByLabel('Task name').fill('Agents')
    await editor.getByRole('button', { name: 'Add step' }).click()
    // A monitoring agent, apart from the SFPanel agent the built-in "Agent install (SSH)" sets up.
    await page.getByRole('menuitem', { name: 'Deploy a monitoring agent' }).click()
    const card = editor.getByTestId('task-step-0')
    await expect(card.getByRole('heading')).toHaveText('Step 1 · Deploy a monitoring agent')
    const agent = card.getByLabel('Agent', { exact: true })
    await expect(agent).toHaveValue('zabbix')
    await expect(agent.getByRole('option')).toHaveText(['Zabbix', 'Wazuh'])
    await expect(agent).toHaveAccessibleDescription('Connection values are set on the Monitoring Agents page')
    await expect(card.getByRole('link', { name: 'Connection values are set on the Monitoring Agents page' })).toHaveAttribute('href', '/agents')
    await agent.selectOption('wazuh')

    // The step goes to the format as the agent's name alone.
    tasks.push({ id, name: 'Agents', source: { kind: 'user' }, read_only: false, updated_at: seen, updated_by: 'admin' })
    await editor.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${id}$`))
    expect(calls.find((c) => c.path === '/cluster/tasks/format')?.body).toEqual({ task: model })
  })

  test('a template token in a hint stays on one line', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/tasks/new')
    const tokens = editorPane(page).locator('code')
    await expect(tokens).toHaveText(['{{ name }}', '{{ name }}', '{{ node.name }}', '{{ node.address }}'])
    for (const token of await tokens.all()) await expect(token).toHaveCSS('white-space', 'nowrap')
  })

  test('a step or an input removed comes back from its toast, where and as it was', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/tasks/new')
    const editor = editorPane(page)
    await editor.getByRole('button', { name: 'Add step' }).click()
    await page.getByRole('menuitem', { name: 'Command' }).click()
    await editor.getByTestId('task-step-0').getByLabel('Command', { exact: true }).fill('df -h')
    await editor.getByRole('button', { name: 'Add step' }).click()
    await page.getByRole('menuitem', { name: 'Reboot' }).click()

    // No question first: the toast offers it back.
    await editor.getByRole('button', { name: 'Remove step 1' }).click()
    await expect(editor.getByTestId('task-step-1')).toHaveCount(0)
    await expect(page.getByText('Step 1 removed.')).toBeVisible()
    await page.getByRole('button', { name: 'Undo' }).click()
    await expect(editor.getByTestId('task-step-0').getByLabel('Command', { exact: true })).toHaveValue('df -h')
    await expect(editor.getByTestId('task-step-1')).toContainText('Reboot')

    await editor.getByRole('button', { name: 'Add input' }).click()
    await editor.getByTestId('task-input-0').getByLabel('Name', { exact: true }).fill('version')
    await editor.getByRole('button', { name: 'Remove input 1' }).click()
    await expect(editor.getByTestId('task-input-0')).toHaveCount(0)
    // The step's toast is still fading out when this one arrives: the Undo
    // meant is this toast's own.
    await page.getByRole('listitem').filter({ hasText: 'Input 1 removed.' }).getByRole('button', { name: 'Undo' }).click()
    await expect(editor.getByTestId('task-input-0').getByLabel('Name', { exact: true })).toHaveValue('version')
  })

  test('a YAML with problems shows them listed and on their line, and is not saved', async ({ page }) => {
    // No newline at the end: Monaco would indent the line after it.
    const bad = 'name: Bad\nsteps:\n  - shell: { run: ls }'
    const { calls } = await mock(page, {
      replies: {
        'POST /cluster/tasks/format': ok({ yaml: 'name: ""\nsteps: []\n' }),
        'POST /cluster/tasks/validate': ok({ valid: false, task: null, problems: [{ line: 3, message: 'unknown step kind "shell"' }] }),
      },
    })
    await page.goto('/cluster/tasks/new')
    const editor = editorPane(page)
    await viewButton(page, 'YAML').click()
    await expect(editor.locator('.view-lines')).toContainText('steps: []')
    await editor.locator('.monaco-editor').click()
    await page.keyboard.press('Control+a')
    await page.keyboard.insertText(bad)
    await editor.getByRole('button', { name: 'Save', exact: true }).click()

    await expect(problemList(page).getByRole('button')).toHaveText(['Line 3: unknown step kind "shell"'])
    await expect(editorLine(page, 3).locator('.squiggly-error')).toHaveCount(1)
    await expect(editor.locator('.view-overlays .squiggly-error')).toHaveCount(1)
    expect(calls).toEqual([
      { method: 'POST', path: '/cluster/tasks/format', body: { task: { name: '', targets: {}, batch: 1, stop_on_failure: true, steps: [] } } },
      { method: 'POST', path: '/cluster/tasks/validate', body: { yaml: bad } },
    ])
    // A problem chosen puts the cursor on its line, from wherever it was.
    await editor.locator('.monaco-editor').click()
    await page.keyboard.press('Control+Home')
    await expect(editorLine(page, 1).locator('.current-line')).toHaveCount(1)
    await problemList(page).getByRole('button').click()
    await expect(editorLine(page, 3).locator('.current-line')).toHaveCount(1)
  })

  test('problems found on saving the cards are listed there and lead to their line in YAML', async ({ page }) => {
    const yaml = 'name: ""\nsteps: []\n'
    const { calls } = await mock(page, {
      replies: {
        'POST /cluster/tasks/format': ok({ yaml }),
        'POST /cluster/tasks/validate': ok({
          valid: false, task: null,
          problems: [{ line: 1, message: 'name is required' }, { line: 2, message: 'a task needs at least one step' }],
        }),
      },
    })
    await page.goto('/cluster/tasks/new')
    await editorPane(page).getByRole('button', { name: 'Save', exact: true }).click()
    await expect(problemList(page).getByRole('button')).toHaveText(['Line 1: name is required', 'Line 2: a task needs at least one step'])
    await expect(viewButton(page, 'Form')).toHaveAttribute('aria-pressed', 'true')
    expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual(['POST /cluster/tasks/format', 'POST /cluster/tasks/validate'])

    await problemList(page).getByRole('button', { name: /^Line 2/ }).click()
    await expect(viewButton(page, 'YAML')).toHaveAttribute('aria-pressed', 'true')
    await expect(editorPane(page).locator('.view-lines')).toContainText('steps: []')
    await expect(editorLine(page, 2).locator('.squiggly-error')).toHaveCount(1)
    await expect(editorLine(page, 2).locator('.current-line')).toHaveCount(1)
  })

  test('a YAML with comments asks before it becomes cards', async ({ page }) => {
    const yaml = '# rolls the web stack\nname: Deploy web\n'
    const { calls } = await mock(page, {
      taskDetails: { [DEPLOY_ID]: { ...DEPLOY, yaml } },
      replies: { 'POST /cluster/tasks/validate': valid(DEPLOY.task) },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}/edit`)
    const editor = editorPane(page)
    // A document with comments opens as it is written.
    await expect(viewButton(page, 'YAML')).toHaveAttribute('aria-pressed', 'true')
    await expect(editor.locator('.view-lines')).toContainText('# rolls the web stack')

    await viewButton(page, 'Form').click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toContainText('Comments and formatting will be lost')
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toHaveCount(0)
    await expect(viewButton(page, 'YAML')).toHaveAttribute('aria-pressed', 'true')
    expect(calls).toEqual([])

    await viewButton(page, 'Form').click()
    await page.getByRole('dialog').getByRole('button', { name: 'Switch to the form' }).click()
    await expect(editor.getByLabel('Task name')).toHaveValue('Deploy web')
    expect(calls).toEqual([{ method: 'POST', path: '/cluster/tasks/validate', body: { yaml } }])
  })

  test("an operator's own task is changed with PUT, and its pane is shown again", async ({ page }) => {
    const yaml = 'name: Deploy web\ndescription: Rolls the web stack\n'
    const { calls } = await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'POST /cluster/tasks/format': ok({ yaml }),
        'POST /cluster/tasks/validate': valid({ ...DEPLOY.task, description: 'Rolls the web stack' }),
        [`PUT /cluster/tasks/${DEPLOY_ID}`]: ok({ ...DEPLOY, yaml }),
      },
    })
    await page.goto(`/cluster/tasks/${DEPLOY_ID}`)
    const pane = page.getByTestId('task-pane-setup')
    await pane.getByRole('link', { name: 'Edit', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${DEPLOY_ID}/edit$`))
    const editor = editorPane(page)
    await expect(viewButton(page, 'Form')).toHaveAttribute('aria-pressed', 'true')
    await expect(editor.getByLabel('Task name')).toHaveValue('Deploy web')
    await editor.getByLabel('Description').fill('Rolls the web stack')
    await editor.getByRole('button', { name: 'Save', exact: true }).click()
    // A stored task is changed in place, not created again.
    await expect.poll(() => calls.map((c) => `${c.method} ${c.path}`)).toEqual([
      'POST /cluster/tasks/format', 'POST /cluster/tasks/validate', `PUT /cluster/tasks/${DEPLOY_ID}`,
    ])
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${DEPLOY_ID}$`))
    // Everything the cards did not touch goes back as it came.
    expect(calls).toEqual([
      { method: 'POST', path: '/cluster/tasks/format', body: { task: { ...DEPLOY.task, description: 'Rolls the web stack' } } },
      { method: 'POST', path: '/cluster/tasks/validate', body: { yaml } },
      { method: 'PUT', path: `/cluster/tasks/${DEPLOY_ID}`, body: { yaml } },
    ])
  })

  test('Delete asks first, then sends DELETE and goes back to the list', async ({ page }) => {
    const tasks: { id: string }[] = [...TASKS]
    const { calls } = await mock(page, { tasks })
    await page.goto(`/cluster/tasks/${GIT_ID}`)
    const pane = page.getByTestId('task-pane-setup')
    await pane.getByRole('button', { name: 'Delete', exact: true }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toContainText('Delete Nightly backup?')
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toHaveCount(0)
    expect(calls).toEqual([])

    await pane.getByRole('button', { name: 'Delete', exact: true }).click()
    tasks.splice(tasks.findIndex((x) => x.id === GIT_ID), 1)
    await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks$/)
    expect(calls).toEqual([{ method: 'DELETE', path: `/cluster/tasks/${GIT_ID}`, body: null }])
    // The list is read again, without it.
    await expect(section(page, 'Git')).toHaveCount(0)
  })

  // The browser's manager is a follower: a write goes on to the leader, and
  // this manager has it a second or two later. The page waits for the list
  // to show the write before it moves on.
  test('a task saved through a follower is waited for: the page lands on it, and the list has it', async ({ page }) => {
    const id = '3d4e5f6071829304'
    const yaml = 'name: Check disk\nsteps:\n  - command:\n      run: df -h\n'
    const model = { name: 'Check disk', targets: {}, batch: 1, stop_on_failure: true, steps: [{ kind: 'command', command: { run: 'df -h', timeout: 600_000_000_000 } }] }
    const created = { id, name: 'Check disk', source: { kind: 'user' }, read_only: false, updated_at: '2026-01-02T00:00:00Z', updated_by: 'admin' }
    let saved = false
    let readsAfter = 0
    await mock(page, {
      replies: {
        'GET /cluster/tasks': () => {
          if (!saved) return ok(TASKS)
          readsAfter += 1
          return ok(readsAfter >= 2 ? [...TASKS, created] : TASKS)
        },
        [`GET /cluster/tasks/${id}`]: ok({ ...created, yaml, task: model }),
        'POST /cluster/tasks/format': ok({ yaml }),
        'POST /cluster/tasks/validate': valid(model),
        'POST /cluster/tasks': () => {
          saved = true
          return ok({ ...created, yaml, task: model })
        },
      },
    })
    await page.goto('/cluster/tasks/new')
    const editor = editorPane(page)
    await editor.getByLabel('Task name').fill('Check disk')
    await editor.getByRole('button', { name: 'Add step' }).click()
    await page.getByRole('menuitem', { name: 'Command' }).click()
    await editor.getByTestId('task-step-0').getByLabel('Command', { exact: true }).fill('df -h')
    await editor.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${id}$`))
    const pane = page.getByTestId('task-pane-setup')
    await expect(pane.getByRole('heading', { name: 'Check disk' })).toBeVisible()
    await expect(pane).not.toContainText('No such task')
    await expect(section(page, 'My tasks').getByRole('link', { name: 'Check disk' })).toHaveAttribute('aria-current', 'page')
    expect(readsAfter).toBe(2)
  })

  test('a task deleted through a follower is waited for: it leaves the list without a reload', async ({ page }) => {
    const ID = '1b2c3d4e5f607182'
    let deleted = false
    let readsAfter = 0
    await mock(page, {
      replies: {
        'GET /cluster/tasks': () => {
          if (!deleted) return ok(TASKS)
          readsAfter += 1
          return ok(readsAfter >= 2 ? TASKS.filter((x) => x.id !== ID) : TASKS)
        },
        [`DELETE /cluster/tasks/${ID}`]: () => {
          deleted = true
          return ok({})
        },
      },
    })
    await page.goto(`/cluster/tasks/${ID}`)
    await page.getByTestId('task-pane-setup').getByRole('button', { name: 'Delete', exact: true }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks$/)
    await expect(section(page, 'My tasks').getByRole('link')).toHaveText(['Deploy web'])
    expect(readsAfter).toBe(2)
  })

  test('a delete waited for while the operator opens another task leaves the page on that task', async ({ page }) => {
    const ID = '1b2c3d4e5f607182'
    let deleted = false
    let readsAfter = 0
    await mock(page, {
      taskDetails: TASK_DETAILS,
      replies: {
        'GET /cluster/tasks': () => {
          if (!deleted) return ok(TASKS)
          readsAfter += 1
          // The follower has the delete from the fourth read, 1.5 s on.
          return ok(readsAfter >= 4 ? TASKS.filter((x) => x.id !== ID) : TASKS)
        },
        [`DELETE /cluster/tasks/${ID}`]: () => {
          deleted = true
          return ok({})
        },
      },
    })
    await page.goto(`/cluster/tasks/${ID}`)
    await page.getByTestId('task-pane-setup').getByRole('button', { name: 'Delete', exact: true }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click()
    await expect.poll(() => readsAfter).toBeGreaterThanOrEqual(1)
    await list(page).getByRole('link', { name: 'Deploy web' }).click()
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${DEPLOY_ID}$`))
    await expect(section(page, 'My tasks').getByRole('link')).toHaveText(['Deploy web'])
    expect(readsAfter).toBe(4)
    await page.waitForTimeout(500)
    await expect(page).toHaveURL(new RegExp(`/cluster/tasks/${DEPLOY_ID}$`))
  })

  test('read-only tasks offer no edit: a built-in only a clone, a Git task a delete as well', async ({ page }) => {
    await mock(page, { taskDetails: TASK_DETAILS })
    const actions = async (path: string, name: string) => {
      await page.goto(path)
      const pane = page.getByTestId('task-pane-setup')
      await expect(pane.getByRole('heading', { level: 2 })).toHaveText(name)
      return {
        edit: await pane.getByRole('link', { name: 'Edit', exact: true }).count(),
        clone: await pane.getByRole('link', { name: 'Clone and edit', exact: true }).count(),
        delete: await pane.getByRole('button', { name: 'Delete', exact: true }).count(),
      }
    }
    expect(await actions('/cluster/tasks/builtin%2Freboot', 'Reboot (only when required)')).toEqual({ edit: 0, clone: 1, delete: 0 })
    expect(await actions(`/cluster/tasks/${GIT_ID}`, 'Nightly backup')).toEqual({ edit: 0, clone: 1, delete: 1 })
    expect(await actions('/cluster/tasks/1b2c3d4e5f607182', 'Rotate logs')).toEqual({ edit: 1, clone: 0, delete: 1 })

    // An edit address for a read-only task shows it read-only, with the clone.
    await page.goto(`/cluster/tasks/${GIT_ID}/edit`)
    const editor = editorPane(page)
    await expect(editor).toContainText('imported from Git')
    await expect(editor.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0)
    await expect(editor.getByLabel('Task name')).toHaveCount(0)
    await expect(editor.getByRole('button', { name: 'Delete', exact: true })).toHaveCount(1)

    await page.goto('/cluster/tasks/builtin%2Fcommand/edit')
    await expect(editor).toContainText('A built-in task cannot be changed')
    await expect(editor.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0)
    await expect(editor.getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0)
    // The clone takes the screen's words for a built-in.
    await editor.getByRole('link', { name: 'Clone and edit', exact: true }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/new\?from=builtin%2Fcommand$/)
    await expect(editor.getByLabel('Task name')).toHaveValue('Run a command copy')
    await expect(editor.getByLabel('Description')).toHaveValue('Runs the command you type as root. It goes to the shell exactly as typed.')
  })

  test('a draft survives a trip to another menu, and leaving the page asks first', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/tasks/new')
    const editor = editorPane(page)
    await editor.getByLabel('Task name').fill('Half done')
    // Moves inside the app, whichever menu draws the links.
    await page.evaluate(() => { history.pushState({}, '', '/cluster/nodes'); dispatchEvent(new PopStateEvent('popstate')) })
    await expect(page).toHaveURL(/\/cluster\/nodes$/)
    // Left, and not only by the address: the editor itself is gone.
    await expect(editor).toHaveCount(0)
    await page.evaluate(() => { history.pushState({}, '', '/cluster/tasks'); dispatchEvent(new PopStateEvent('popstate')) })
    await expect(page).toHaveURL(/\/cluster\/tasks$/)
    await list(page).getByRole('link', { name: 'New task' }).click()
    await expect(editor.getByLabel('Task name')).toHaveValue('Half done')
    await expect(editor).toContainText('Your unsaved changes were kept')

    let asked = ''
    page.on('dialog', (d) => {
      asked = d.type()
      void d.dismiss()
    })
    await page.close({ runBeforeUnload: true })
    await expect.poll(() => asked).toBe('beforeunload')
  })

  test.describe('Korean', () => {
    test.use({ locale: 'ko-KR' })

    test('[복제해서 고치기] on a built-in opens a new task named "<이름> 복사본", saved with POST', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
      const yaml = 'name: 명령 실행 복사본\n'
      const copy = { id: '4e5f607182930415', name: '명령 실행 복사본', source: { kind: 'user' }, read_only: false, updated_at: seen, updated_by: 'admin' }
      const tasks: unknown[] = [...TASKS]
      const { calls } = await mock(page, {
        tasks,
        taskDetails: TASK_DETAILS,
        replies: {
          'POST /cluster/tasks/format': ok({ yaml }),
          'POST /cluster/tasks/validate': valid({ ...COMMAND.task, name: '명령 실행 복사본' }),
          'POST /cluster/tasks': ok(copy),
        },
      })
      await page.goto('/cluster/tasks/builtin%2Fcommand')
      const pane = page.getByTestId('task-pane-setup')
      await expect(pane.getByRole('heading', { level: 2 })).toHaveText('명령 실행')
      await expect(pane.getByRole('link', { name: '고치기', exact: true })).toHaveCount(0)
      await expect(pane.getByRole('button', { name: '삭제', exact: true })).toHaveCount(0)
      await pane.getByRole('link', { name: '복제해서 고치기' }).click()
      await expect(page).toHaveURL(/\/cluster\/tasks\/new\?from=builtin%2Fcommand$/)
      const editor = editorPane(page)
      await expect(editor.getByLabel('작업 이름')).toHaveValue('명령 실행 복사본')
      // The address keeps the clone across a reload.
      await page.reload()
      await expect(editor.getByLabel('작업 이름')).toHaveValue('명령 실행 복사본')

      tasks.push(copy)
      await editor.getByRole('button', { name: '저장', exact: true }).click()
      await expect(page).toHaveURL(/\/cluster\/tasks\/4e5f607182930415$/)
      expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual(['POST /cluster/tasks/format', 'POST /cluster/tasks/validate', 'POST /cluster/tasks'])
      expect(calls[0].body).toEqual({
        task: {
          ...COMMAND.task,
          name: '명령 실행 복사본',
          description: '입력한 명령을 root 권한으로 실행해요. 입력한 그대로 셸에 전달돼요.',
        },
      })
      expect(calls[2].body).toEqual({ yaml })
    })
  })

  test.describe('phone', () => {
    test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

    test('the editor, its inputs and a step fit the screen', async ({ page }) => {
      await mock(page)
      await page.goto('/cluster/tasks/new')
      const editor = editorPane(page)
      await editor.getByRole('button', { name: 'Add input' }).click()
      await editor.getByRole('button', { name: 'Add step' }).click()
      await page.getByRole('menuitem', { name: 'File' }).click()
      await expect(editor.getByTestId('task-step-0')).toBeVisible()
      const main = page.getByRole('main')
      expect(await main.evaluate((m) => m.scrollWidth <= m.clientWidth)).toBe(true)
      for (const part of [editor, editor.getByTestId('task-step-0'), editor.getByTestId('task-input-0')]) {
        const box = await part.boundingBox()
        expect(box && box.x >= 0 && box.x + box.width <= 412).toBe(true)
      }
    })
  })
})

test.describe('Git import', () => {
  const REPO = 'https://github.com/acme/ops'
  const COMMIT = 'fedcba9876543210fedcba9876543210fedcba98'
  const TOKEN = 'ghp_FixtureToken0123456789'
  const file = (name: string, state: string, extra: Record<string, unknown> = {}) =>
    ({ path: `tasks/${name}`, name, sha: '1'.repeat(40), size: 512, state, ...extra })
  const PREVIEW = {
    repo: REPO, branch: 'main', path: 'tasks', commit: COMMIT,
    files: [
      file('deploy.yaml', 'new'),
      file('backup.yaml', 'changed', { task_id: '2c3d4e5f60718293', task_name: 'Nightly backup' }),
      file('prune.yaml', 'unchanged', { task_id: '5f60718293041526', task_name: 'Prune images' }),
      file('huge.yaml', 'too_large'),
      file('broken.yml', 'new'),
    ],
    removed: [{ task_id: '60718293a4b5c6d7', task_name: 'Old cleanup', path: 'tasks/old.yaml' }],
  }
  const IMPORTED = {
    commit: COMMIT,
    imported: [{ id: '7182930415263748', name: 'Deploy everything', read_only: true, updated_at: seen, updated_by: 'admin', source: { kind: 'git', repo: REPO, branch: 'main', path: 'tasks/deploy.yaml', sha: COMMIT } }],
    failed: [{ code: 'TASK_INVALID', message: 'line 3: steps: at least one step', details: { path: 'tasks/broken.yml', line: '3' } }],
  }
  const importDialog = (page: Page) => page.getByRole('dialog')
  const fileBox = (page: Page, path: string) => importDialog(page).getByRole('checkbox', { name: path })
  const listReads = (requests: string[]) => requests.filter((r) => r === 'GET /cluster/tasks').length

  test('previews a folder, then imports only the files picked, at the commit the preview read', async ({ page }) => {
    const tasks: unknown[] = [...TASKS]
    const { calls, requests } = await mock(page, {
      tasks,
      replies: { 'POST /cluster/tasks/import/preview': ok(PREVIEW), 'POST /cluster/tasks/import': ok(IMPORTED) },
    })
    await page.goto('/cluster/tasks')
    await list(page).getByRole('button', { name: 'Import from Git' }).click()
    const dialog = importDialog(page)
    await expect(dialog.getByRole('heading', { name: 'Import tasks from Git' })).toBeVisible()
    await expect(dialog.getByLabel('Branch')).toHaveValue('main')
    await dialog.getByLabel('Repository URL').fill(REPO)
    await dialog.getByLabel('Folder').fill('tasks')
    await dialog.getByRole('button', { name: 'Preview' }).click()

    // New and changed files start picked; unchanged and too large cannot be.
    await expect(fileBox(page, 'tasks/deploy.yaml')).toBeChecked()
    await expect(fileBox(page, 'tasks/backup.yaml')).toBeChecked()
    await expect(fileBox(page, 'tasks/broken.yml')).toBeChecked()
    await expect(fileBox(page, 'tasks/prune.yaml')).not.toBeChecked()
    await expect(fileBox(page, 'tasks/prune.yaml')).toBeDisabled()
    await expect(fileBox(page, 'tasks/huge.yaml')).not.toBeChecked()
    await expect(fileBox(page, 'tasks/huge.yaml')).toBeDisabled()
    for (const state of ['New', 'Changed', 'Unchanged', 'Too large']) await expect(dialog.getByText(state, { exact: true }).first()).toBeVisible()
    await expect(dialog).toContainText('fedcba9')

    await fileBox(page, 'tasks/backup.yaml').click()
    const reads = listReads(requests)
    // The list read after the import has what it imported.
    tasks.push(...IMPORTED.imported)
    await dialog.getByRole('button', { name: /^Import/ }).click()

    await expect(dialog.getByTestId('import-result')).toContainText('Imported 1 task')
    await expect(dialog.getByTestId('import-result')).toContainText('Deploy everything')
    const failed = dialog.getByTestId('import-failed')
    await expect(failed).toContainText('The task document has problems.')
    await expect(failed).toContainText('tasks/broken.yml')
    await expect(failed).toContainText('line 3')
    expect(calls).toEqual([
      { method: 'POST', path: '/cluster/tasks/import/preview', body: { url: REPO, branch: 'main', path: 'tasks' } },
      { method: 'POST', path: '/cluster/tasks/import', body: { url: REPO, branch: 'main', path: 'tasks', commit: COMMIT, files: ['tasks/deploy.yaml', 'tasks/broken.yml'] } },
    ])
    // The list is read again before the result shows; once, as it has the
    // task imported. The result stays.
    await expect.poll(() => listReads(requests)).toBe(reads + 1)
    await expect(dialog.getByTestId('import-result')).toBeVisible()
  })

  test('the token is a password, sent in the bodies only: in no address, and not kept', async ({ page }) => {
    const { calls, requests } = await mock(page, {
      tasks: [...TASKS, ...IMPORTED.imported],
      replies: { 'POST /cluster/tasks/import/preview': ok(PREVIEW), 'POST /cluster/tasks/import': ok(IMPORTED) },
    })
    await page.goto('/cluster/tasks')
    await list(page).getByRole('button', { name: 'Import from Git' }).click()
    const dialog = importDialog(page)
    await dialog.getByLabel('Repository URL').fill(REPO)
    await expect(dialog.getByLabel('Token', { exact: true })).toHaveAttribute('type', 'password')
    await expect(dialog).toContainText('never stored')
    await dialog.getByLabel('Token', { exact: true }).fill(TOKEN)
    await dialog.getByRole('button', { name: 'Preview' }).click()
    await dialog.getByRole('button', { name: /^Import/ }).click()
    await expect(dialog.getByTestId('import-result')).toBeVisible()

    expect(calls.map((c) => (c.body as { token?: string }).token)).toEqual([TOKEN, TOKEN])
    expect(requests.length).toBeGreaterThan(2)
    expect(requests.filter((r) => r.includes(TOKEN) || r.includes(encodeURIComponent(TOKEN)))).toEqual([])
    const kept = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }) + location.href)
    expect(kept).not.toContain(TOKEN)

    // Closed and opened again, the dialog has forgotten it.
    await dialog.getByRole('button', { name: 'Close', exact: true }).first().click()
    await list(page).getByRole('button', { name: 'Import from Git' }).click()
    await expect(importDialog(page).getByLabel('Token', { exact: true })).toHaveValue('')
  })

  test.describe('rate limit', () => {
    test.use({ timezoneId: 'UTC' })

    test('reads as the local time the allowance resets, not as a token problem', async ({ page }) => {
      await mock(page, {
        replies: {
          'POST /cluster/tasks/import/preview': fail(429, 'GIT_RATE_LIMITED', 'GitHub rate limit exceeded', { reset_at: '2026-11-01T10:07:00Z', limit: '60' }),
        },
      })
      await page.goto('/cluster/tasks')
      await list(page).getByRole('button', { name: 'Import from Git' }).click()
      const dialog = importDialog(page)
      await dialog.getByLabel('Repository URL').fill(REPO)
      await dialog.getByRole('button', { name: 'Preview' }).click()
      await expect(dialog.getByRole('alert')).toHaveText("GitHub's request allowance is used up. Try again after 10:07, or add a token.")
      // The form stays, to add a token.
      await expect(dialog.getByLabel('Token', { exact: true })).toBeVisible()
    })
  })

  test('a GitHub address is checked before anything is sent', async ({ page }) => {
    const { calls } = await mock(page)
    await page.goto('/cluster/tasks')
    await list(page).getByRole('button', { name: 'Import from Git' }).click()
    const dialog = importDialog(page)
    await dialog.getByLabel('Repository URL').fill('https://gitlab.com/acme/ops')
    await dialog.getByRole('button', { name: 'Preview' }).click()
    await expect(dialog).toContainText('Enter a GitHub address: https://github.com/<owner>/<repo>')
    expect(calls).toEqual([])
  })

  test('[Pull again] opens the dialog on the folder the tasks came from; only new and changed files are ticked', async ({ page }) => {
    const { calls } = await mock(page, {
      replies: { 'POST /cluster/tasks/import/preview': ok(PREVIEW), 'DELETE /cluster/tasks/60718293a4b5c6d7': ok({}) },
    })
    // From a task's pane: deleting a task gone from the repository keeps the page and the dialog.
    await page.goto('/cluster/tasks/2c3d4e5f60718293')
    await section(page, 'acme/ops').getByRole('button', { name: 'Pull again' }).click()
    const dialog = importDialog(page)
    await expect(dialog.getByLabel('Repository URL')).toHaveValue(REPO)
    await expect(dialog.getByLabel('Branch')).toHaveValue('main')
    await expect(dialog.getByLabel('Folder')).toHaveValue('tasks')
    await expect(dialog.getByLabel('Token', { exact: true })).toHaveValue('')
    await dialog.getByRole('button', { name: 'Preview' }).click()
    expect(calls).toEqual([{ method: 'POST', path: '/cluster/tasks/import/preview', body: { url: REPO, branch: 'main', path: 'tasks' } }])
    const ticked = await dialog.getByRole('checkbox').evaluateAll((boxes) =>
      boxes.filter((b) => b.getAttribute('aria-checked') === 'true').map((b) => b.getAttribute('aria-label')))
    expect(ticked).toEqual(['tasks/deploy.yaml', 'tasks/backup.yaml', 'tasks/broken.yml'])

    // A task whose file is gone is offered for deletion, asked first.
    const gone = dialog.getByTestId('import-removed')
    await expect(gone).toContainText('Gone from the repository')
    await expect(gone).toContainText('Old cleanup')
    await expect(gone).toContainText('tasks/old.yaml')
    await gone.getByRole('button', { name: 'Delete', exact: true }).click()
    const confirm = page.getByRole('dialog').filter({ hasText: 'Delete Old cleanup?' })
    await confirm.getByRole('button', { name: 'Delete', exact: true }).click()
    await expect(gone).toHaveCount(0)
    expect(calls.slice(1)).toEqual([{ method: 'DELETE', path: '/cluster/tasks/60718293a4b5c6d7', body: null }])
    await expect(page).toHaveURL(/\/cluster\/tasks\/2c3d4e5f60718293$/)
    await expect(fileBox(page, 'tasks/deploy.yaml')).toBeChecked()
  })

  test('[Pull again] on the open task shows the new version in its pane without a reload', async ({ page }) => {
    const GIT_ID = '2c3d4e5f60718293'
    const model = {
      name: 'Nightly backup', targets: { groups: ['db'] }, batch: 1, stop_on_failure: true,
      steps: [{ kind: 'command', name: 'Copy', command: { run: 'rsync -a /srv/ backup:/srv/', timeout: 600_000_000_000 } }],
    }
    const pulledTask = { ...GIT_TASKS[0], updated_at: '2026-01-02T00:00:00Z', source: { ...GIT_TASKS[0].source, sha: COMMIT } }
    let pulled = false
    await mock(page, {
      replies: {
        'GET /cluster/tasks': () => ok(pulled ? [...BUILTINS, ...USER_TASKS, pulledTask] : TASKS),
        [`GET /cluster/tasks/${GIT_ID}`]: () => ok(pulled
          ? { ...pulledTask, yaml: 'name: Nightly backup\n', task: { ...model, inputs: [{ name: 'port', label: 'Port' }] } }
          : { ...GIT_TASKS[0], yaml: 'name: Nightly backup\n', task: model }),
        'POST /cluster/tasks/import/preview': ok({ ...PREVIEW, files: [file('backup.yaml', 'changed', { task_id: GIT_ID, task_name: 'Nightly backup' })], removed: [] }),
        'POST /cluster/tasks/import': () => {
          pulled = true
          return ok({ commit: COMMIT, imported: [pulledTask], failed: [] })
        },
      },
    })
    await page.goto(`/cluster/tasks/${GIT_ID}`)
    const pane = page.getByTestId('task-pane-setup')
    await expect(pane.getByTestId('task-target-count')).toHaveText('2 nodes targeted')
    await expect(pane.getByLabel('Port')).toHaveCount(0)
    await section(page, 'acme/ops').getByRole('button', { name: 'Pull again' }).click()
    const dialog = importDialog(page)
    await dialog.getByRole('button', { name: 'Preview' }).click()
    await dialog.getByRole('button', { name: /^Import/ }).click()
    await expect(dialog.getByTestId('import-result')).toContainText('Imported 1 task')
    await dialog.getByRole('button', { name: 'Close', exact: true }).first().click()
    await expect(pane.getByTestId('task-source')).toContainText('fedcba9')
    await expect(pane.getByLabel('Port')).toBeVisible()
  })

  test("a Git task's pane names its repository, branch, path and commit", async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/tasks/2c3d4e5f60718293')
    const source = page.getByTestId('task-pane-setup').getByTestId('task-source')
    await expect(source).toContainText(REPO)
    await expect(source).toContainText('main')
    await expect(source).toContainText('tasks/backup.yaml')
    await expect(source).toContainText('0123456')
    await expect(source).not.toContainText('01234567')
    await page.goto('/cluster/tasks/0a1b2c3d4e5f6071')
    await expect(page.getByTestId('task-pane-setup').getByRole('heading', { level: 2 })).toHaveText('Deploy web')
    await expect(page.getByTestId('task-source')).toHaveCount(0)
  })

  test.describe('Korean', () => {
    test.use({ locale: 'ko-KR', timezoneId: 'UTC' })

    test('the buttons, the states and the rate limit read in Korean', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
      await mock(page, {
        replies: {
          'POST /cluster/tasks/import/preview': [
            fail(429, 'GIT_RATE_LIMITED', 'GitHub rate limit exceeded', { reset_at: '2026-11-01T10:07:00Z' }),
            ok(PREVIEW),
          ],
        },
      })
      await page.goto('/cluster/tasks')
      const koList = page.getByRole('navigation', { name: '작업 목록' })
      await expect(koList.getByRole('button', { name: 'Git에서 가져오기' })).toBeVisible()
      await koList.getByRole('region', { name: 'acme/ops', exact: true }).getByRole('button', { name: '다시 받기' }).click()
      const dialog = importDialog(page)
      await expect(dialog.getByRole('heading', { name: 'Git에서 작업 가져오기' })).toBeVisible()
      await expect(dialog).toContainText('저장하지 않아요')
      await dialog.getByRole('button', { name: '미리보기' }).click()
      await expect(dialog.getByRole('alert')).toHaveText('GitHub 요청 한도를 다 썼어요. 10:07 이후에 다시 하거나 토큰을 넣으세요.')
      await dialog.getByRole('button', { name: '미리보기' }).click()
      for (const state of ['새로', '바뀜', '그대로', '너무 큼']) await expect(dialog.getByText(state, { exact: true }).first()).toBeVisible()
      await expect(dialog.getByTestId('import-removed')).toContainText('저장소에서 사라짐')
      await expect(dialog.getByRole('button', { name: /가져오기/ })).toBeEnabled()
    })
  })

  test.describe('phone', () => {
    test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

    test('the import is reached from the list and its preview fits the screen', async ({ page }) => {
      await mock(page, { replies: { 'POST /cluster/tasks/import/preview': ok(PREVIEW) } })
      await page.goto('/cluster/tasks')
      await list(page).getByRole('button', { name: 'Import from Git' }).click()
      const dialog = importDialog(page)
      await dialog.getByLabel('Repository URL').fill(REPO)
      await dialog.getByRole('button', { name: 'Preview' }).click()
      await expect(fileBox(page, 'tasks/deploy.yaml')).toBeChecked()
      const box = await dialog.boundingBox()
      expect(box && box.x >= 0 && box.x + box.width <= 412).toBe(true)
      expect(await dialog.evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true)
    })
  })
})

// ----------------------------------------------------------- agent install --

// The agent install's own form, opened from the built-in list: servers, one
// account, how to install, then [Preview] or [Start install]. Its secrets
// live in the form alone and leave the browser in the start's body.
test.describe('agent install', () => {
  const INSTALL_PATH = '/cluster/tasks/builtin%2Fagent-install'
  const PASSWORD = 'Fixture-Pw-0123'
  const SUDO = 'Fixture-Sudo-4567'
  const KEY = '-----BEGIN OPENSSH PRIVATE KEY-----\nFixtureKeyMaterial89ab\n-----END OPENSSH PRIVATE KEY-----\n'
  const PASSPHRASE = 'Fixture-Phrase-cdef'
  const pane = (page: Page) => page.getByTestId('task-pane-install')
  const row = (page: Page, i: number) => page.getByTestId(`install-server-${i}`)
  const host = (page: Page, n: number) => pane(page).getByRole('textbox', { name: `Server ${n}: IP or host`, exact: true })
  const started = (over: Record<string, unknown> = {}): Reply => ({ status: 202, body: { success: true, data: { run_id: 'i-1', ...over } } })

  test('is found by a search, and opens again across a reload, with nothing to clone or edit', async ({ page }) => {
    const { requests } = await mock(page)
    await page.goto('/cluster/tasks')
    // Add server opens it: the list has it for one who looks for it, and while it is open.
    await expect(items(page, 'Built-in').last()).toHaveText('Reboot (only when required)')
    await openInstall(page)
    await expect(page).toHaveURL(new RegExp(`${INSTALL_PATH}$`))
    const chosen = () => section(page, 'Built-in').getByRole('link', { name: 'Agent install (SSH)' })
    await expect(chosen()).toHaveAttribute('aria-current', 'page')
    await expect(pane(page).getByRole('heading', { name: 'Agent install (SSH)' })).toBeVisible()
    await expect(pane(page)).toContainText('installs the SFPanel agent')
    await expect(page.getByTestId('task-pane-setup')).toHaveCount(0)
    for (const name of ['Clone', 'Edit', 'Delete']) await expect(pane(page).getByRole('button', { name })).toHaveCount(0)
    await expect(pane(page).getByRole('link', { name: /Clone|Edit/ })).toHaveCount(0)

    await page.reload()
    await expect(chosen()).toHaveAttribute('aria-current', 'page')
    await expect(pane(page).getByRole('button', { name: 'Start install' })).toBeVisible()
    // It is not a task: no task route is asked about it.
    expect(requests.filter((r) => r.startsWith('GET /cluster/tasks/builtin'))).toEqual([])
  })

  test('pasted lines fill the table, and a line left out is named by its number', async ({ page }) => {
    await mock(page)
    await page.goto(INSTALL_PATH)
    await pane(page).getByRole('button', { name: 'Paste several lines' }).click()
    await pane(page).getByRole('textbox', { name: 'Servers, one a line' }).fill(
      '192.0.2.21 web-04 web\n# a comment\n192.0.2.22:2222\nnot/a/host\n192.0.2.21\n',
    )
    await pane(page).getByRole('button', { name: 'Add to the list' }).click()
    // The blank row the form starts with is taken by the first server.
    await expect(pane(page).locator('[data-testid^="install-server-"]')).toHaveCount(2)
    await expect(host(page, 1)).toHaveValue('192.0.2.21')
    await expect(pane(page).getByRole('textbox', { name: 'Server 1: name' })).toHaveValue('web-04')
    await expect(pane(page).getByRole('textbox', { name: 'Server 1: group' })).toHaveValue('web')
    await expect(host(page, 2)).toHaveValue('192.0.2.22')
    await expect(pane(page).getByRole('textbox', { name: 'Server 2: SSH port' })).toHaveValue('2222')
    const skipped = pane(page).getByTestId('install-paste-problems')
    await expect(skipped).toContainText('Line 4: Enter an IP address or a host name.')
    await expect(skipped).toContainText('Line 5: This server is already on line 1.')

    // A row is added by hand and taken away.
    await pane(page).getByRole('button', { name: 'Add server' }).click()
    await expect(row(page, 2)).toBeVisible()
    await pane(page).getByRole('button', { name: 'Remove server 3' }).click()
    await expect(pane(page).locator('[data-testid^="install-server-"]')).toHaveCount(2)
  })

  // The leader's tailnet (GET /cluster/agent-installs/tailnet): its Linux
  // devices, online first. agent-01 sits at its address in the cluster already.
  const TAILNET = 'GET /cluster/agent-installs/tailnet'
  const device = (name: string, ip: string, over: Record<string, unknown> = {}) =>
    ({ name, dns_name: `${name}.example.ts.net`, ip, os: 'linux', online: true, ssh: true, node: '', ...over })
  const tailnet = (peers: unknown[]): Reply => ok({ on_tailscale: true, reason: '', peers })
  const PEERS = [
    device('agent-01', '100.64.0.33', { node: 'agent-01' }),
    device('web-01', '100.64.0.11'),
    device('web-02', '100.64.0.12'),
    device('db-01', '100.64.0.21', { online: false, ssh: false }),
  ]
  const picker = (page: Page) => page.getByRole('dialog', { name: 'Pick from Tailscale' })

  test('servers picked from the tailnet fill the table, and the login turns to Tailscale SSH', async ({ page }) => {
    const { requests } = await mock(page, { replies: { [TAILNET]: tailnet(PEERS) } })
    await page.goto(INSTALL_PATH)
    const account = pane(page).getByTestId('install-account')
    await expect(account.getByRole('radio', { name: 'Password' })).toBeChecked()
    await pane(page).getByRole('button', { name: 'Pick from Tailscale' }).click()
    const d = picker(page)
    await expect(d.getByTestId('install-tailnet-peers').getByRole('listitem')).toHaveCount(4)
    await expect(d.getByRole('button', { name: 'Add 0 servers' })).toBeDisabled()
    await d.getByRole('checkbox', { name: 'web-01' }).check()
    await d.getByRole('checkbox', { name: 'web-02' }).check()
    await d.getByRole('button', { name: 'Add 2 servers' }).click()
    await expect(d).toHaveCount(0)

    // The blank row the form starts with is taken by the picks.
    await expect(pane(page).locator('[data-testid^="install-server-"]')).toHaveCount(2)
    await expect(host(page, 1)).toHaveValue('100.64.0.11')
    await expect(pane(page).getByRole('textbox', { name: 'Server 1: name' })).toHaveValue('web-01')
    await expect(host(page, 2)).toHaveValue('100.64.0.12')
    await expect(pane(page).getByRole('textbox', { name: 'Server 2: name' })).toHaveValue('web-02')
    await expect(account.getByRole('radio', { name: 'Tailscale SSH' })).toBeChecked()
    await expect(pane(page).getByTestId('install-tailnet-note')).toHaveText('Every server added runs Tailscale SSH, so the login is now Tailscale SSH.')

    // Picked again: an IP the table holds is skipped.
    await pane(page).getByRole('button', { name: 'Pick from Tailscale' }).click()
    await picker(page).getByRole('checkbox', { name: 'web-01' }).check()
    await picker(page).getByRole('button', { name: 'Add 1 server' }).click()
    await expect(pane(page).locator('[data-testid^="install-server-"]')).toHaveCount(2)
    expect(requests.filter((r) => r === 'GET /cluster/agent-installs/tailnet')).toHaveLength(2)
  })

  test('a device already in the cluster, or offline, cannot be picked', async ({ page }) => {
    await mock(page, { replies: { [TAILNET]: tailnet(PEERS) } })
    await page.goto(INSTALL_PATH)
    await pane(page).getByRole('button', { name: 'Pick from Tailscale' }).click()
    const d = picker(page)
    const node = d.getByTestId('install-tailnet-100.64.0.33')
    await expect(node).toContainText('Already in the cluster as agent-01')
    await expect(node.getByRole('checkbox', { name: 'agent-01' })).toBeDisabled()
    await expect(node).toContainText('Tailscale SSH')
    const offline = d.getByTestId('install-tailnet-100.64.0.21')
    await expect(offline).toContainText('Offline')
    await expect(offline.getByRole('checkbox', { name: 'db-01' })).toBeDisabled()
    await expect(offline).not.toContainText('Tailscale SSH')
    await expect(d.getByRole('checkbox', { name: 'web-01' })).toBeEnabled()
  })

  test('a leader off Tailscale says why and what to do; a leader that cannot read it says so', async ({ page }) => {
    await mock(page, {
      replies: {
        [TAILNET]: [
          ok({ on_tailscale: false, reason: 'not_running', peers: [] }),
          fail(500, 'AGENT_INSTALL_TAILNET_FAILED', 'tailscale status: failed to connect to local tailscaled'),
          tailnet([]),
        ],
      },
    })
    await page.goto(INSTALL_PATH)
    const open = () => pane(page).getByRole('button', { name: 'Pick from Tailscale' }).click()
    await open()
    const off = picker(page).getByTestId('install-tailnet-off')
    await expect(off).toContainText('Tailscale is not running on the cluster leader: it is stopped or logged out.')
    await expect(off).toContainText('On the Nodes page, make one the leader')
    await expect(picker(page).getByRole('button', { name: 'Add 0 servers' })).toBeDisabled()
    await picker(page).getByRole('button', { name: 'Cancel' }).click()

    await open()
    await expect(picker(page).getByRole('alert')).toHaveText(
      'The leader could not read its tailnet: tailscale status failed there. Check that tailscaled is running on the leader, then try again.',
    )
    await picker(page).getByRole('button', { name: 'Cancel' }).click()

    await open()
    await expect(picker(page)).toContainText("No Linux device is in the leader's tailnet.")
  })

  test('the login method decides the fields: Tailscale SSH asks for no secret', async ({ page }) => {
    await mock(page)
    await page.goto(INSTALL_PATH)
    const account = pane(page).getByTestId('install-account')
    await expect(account.getByRole('radio', { name: 'Password' })).toBeChecked()
    await expect(account.getByLabel('Login password', { exact: true })).toHaveAttribute('type', 'password')
    await expect(account.getByRole('checkbox', { name: 'The sudo password is the login password' })).toBeChecked()
    await expect(account.getByLabel('sudo password', { exact: true })).toHaveCount(0)
    await account.getByRole('checkbox', { name: 'The sudo password is the login password' }).click()
    await expect(account.getByLabel('sudo password', { exact: true })).toHaveAttribute('type', 'password')

    await account.getByRole('radio', { name: 'Private key' }).check()
    await expect(account.getByLabel('Login password', { exact: true })).toHaveCount(0)
    const key = account.getByRole('textbox', { name: 'Private key' })
    await expect(key).toHaveAttribute('spellcheck', 'false')
    await expect(key).toHaveAttribute('autocomplete', 'off')
    await expect(account.getByLabel('Key passphrase', { exact: true })).toHaveAttribute('type', 'password')
    await expect(account.getByRole('button', { name: 'Read from a file' })).toBeVisible()
    // A key login cannot hand its password to sudo: sudo's own field.
    await expect(account.getByRole('checkbox', { name: 'The sudo password is the login password' })).toHaveCount(0)
    await expect(account.getByLabel('sudo password', { exact: true })).toBeVisible()

    await account.getByRole('radio', { name: 'Tailscale SSH' }).check()
    await expect(account.getByLabel('Login password', { exact: true })).toHaveCount(0)
    await expect(account.getByRole('textbox', { name: 'Private key' })).toHaveCount(0)
    await expect(account.getByLabel('Key passphrase', { exact: true })).toHaveCount(0)
    await expect(account).toContainText("tailnet's SSH rules")

    // root needs no sudo.
    await account.getByRole('textbox', { name: 'User' }).fill('root')
    await expect(account.getByLabel('sudo password', { exact: true })).toHaveCount(0)
    await expect(account).toContainText('root needs no sudo')
  })

  test('[Start install] sends the form and opens the run; [Preview] asks the run to stop for a review', async ({ page }) => {
    const { calls } = await mock(page, { replies: { 'POST /cluster/agent-installs': started() } })
    await page.goto(INSTALL_PATH)
    await host(page, 1).fill('192.0.2.21')
    await pane(page).getByRole('textbox', { name: 'Server 1: name' }).fill('web-04')
    await pane(page).getByRole('textbox', { name: 'Server 1: group' }).fill('web')
    await pane(page).getByRole('button', { name: 'Add server' }).click()
    await host(page, 2).fill('host-b.example.ts.net')
    await pane(page).getByRole('textbox', { name: 'Server 2: SSH port' }).fill('2222')
    const account = pane(page).getByTestId('install-account')
    await account.getByRole('textbox', { name: 'User' }).fill('ubuntu')
    await account.getByLabel('Login password', { exact: true }).fill(PASSWORD)
    await pane(page).getByRole('radio', { name: 'Offline' }).check()
    await pane(page).getByLabel('Servers at once').selectOption('2')
    await expect(pane(page)).toContainText('never stored')
    await pane(page).getByRole('button', { name: 'Start install' }).click()

    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)
    expect(calls).toEqual([{
      method: 'POST',
      path: '/cluster/agent-installs',
      body: {
        servers: [{ host: '192.0.2.21', port: 22, name: 'web-04', group: 'web' }, { host: 'host-b.example.ts.net', port: 2222 }],
        account: { user: 'ubuntu', method: 'password', password: PASSWORD, sudo_same: true },
        review: false,
        mode: 'offline',
        concurrency: 2,
      },
    }])

    await page.goto(INSTALL_PATH)
    await host(page, 1).fill('192.0.2.30')
    await pane(page).getByTestId('install-account').getByRole('textbox', { name: 'User' }).fill('root')
    await pane(page).getByTestId('install-account').getByRole('radio', { name: 'Tailscale SSH' }).check()
    await pane(page).getByRole('button', { name: 'Preview' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)
    expect(calls[1]).toEqual({
      method: 'POST',
      path: '/cluster/agent-installs',
      body: { servers: [{ host: '192.0.2.30', port: 22 }], account: { user: 'root', method: 'tailscale' }, review: true, mode: 'auto', concurrency: 3 },
    })
  })

  test('a form with problems is not sent, and says where', async ({ page }) => {
    const { calls } = await mock(page)
    await page.goto(INSTALL_PATH)
    await host(page, 1).fill('not/a/host')
    await pane(page).getByRole('button', { name: 'Start install' }).click()
    await expect(row(page, 0)).toContainText('Enter an IP address or a host name.')
    await expect(pane(page).getByTestId('install-account')).toContainText('Enter the SSH user.')
    await expect(pane(page).getByTestId('install-account')).toContainText('Enter the login password.')
    await expect(pane(page).getByRole('alert')).toContainText('Correct the fields marked above.')
    // Each field is described by its problem, for a screen reader on the field.
    await expect(host(page, 1)).toHaveAccessibleDescription('Enter an IP address or a host name.')
    await expect(pane(page).getByTestId('install-account').getByRole('textbox', { name: 'User' })).toHaveAccessibleDescription('Enter the SSH user.')
    await expect(pane(page).getByTestId('install-account').getByLabel('Login password', { exact: true })).toHaveAccessibleDescription('Enter the login password.')
    expect(calls).toEqual([])
    // Each problem goes as it is put right.
    await host(page, 1).fill('192.0.2.21')
    await expect(row(page, 0)).not.toContainText('Enter an IP address')
    await pane(page).getByTestId('install-account').getByRole('textbox', { name: 'User' }).fill('ubuntu')
    await pane(page).getByTestId('install-account').getByLabel('Login password', { exact: true }).fill(PASSWORD)
    await expect(pane(page).getByRole('alert')).toHaveCount(0)
  })

  test('the secrets are passwords, sent in the body alone: in no address, not kept, gone when the form opens again', async ({ page }) => {
    const { calls, requests } = await mock(page, { replies: { 'POST /cluster/agent-installs': started() } })
    await page.goto(INSTALL_PATH)
    await host(page, 1).fill('192.0.2.21')
    const account = pane(page).getByTestId('install-account')
    await account.getByRole('textbox', { name: 'User' }).fill('ubuntu')
    const password = account.getByLabel('Login password', { exact: true })
    await expect(password).toHaveAttribute('type', 'password')
    // Another system's password: neither filled from nor saved as the panel's login.
    await expect(password).toHaveAttribute('autocomplete', 'new-password')
    await password.fill(PASSWORD)
    await account.getByRole('button', { name: 'Show the login password' }).click()
    await expect(password).toHaveAttribute('type', 'text')
    await account.getByRole('button', { name: 'Hide the login password' }).click()
    await expect(password).toHaveAttribute('type', 'password')
    await account.getByRole('checkbox', { name: 'The sudo password is the login password' }).click()
    await expect(account.getByLabel('sudo password', { exact: true })).toHaveAttribute('type', 'password')
    await account.getByLabel('sudo password', { exact: true }).fill(SUDO)

    // Left for another task and opened again, inside the page, the form has
    // forgotten both: nothing outlives the pane.
    const reopen = async () => {
      await section(page, 'Built-in').getByRole('link', { name: 'Run a command' }).click()
      await expect(page.getByTestId('task-pane-setup')).toBeVisible()
      await openInstall(page)
      await expect(pane(page)).toBeVisible()
    }
    await reopen()
    await expect(account.getByLabel('Login password', { exact: true })).toHaveValue('')
    await expect(account.getByRole('checkbox', { name: 'The sudo password is the login password' })).toBeChecked()
    await account.getByRole('checkbox', { name: 'The sudo password is the login password' }).click()
    await expect(account.getByLabel('sudo password', { exact: true })).toHaveValue('')

    await host(page, 1).fill('192.0.2.21')
    await account.getByRole('textbox', { name: 'User' }).fill('ubuntu')
    await account.getByLabel('Login password', { exact: true }).fill(PASSWORD)
    await account.getByLabel('sudo password', { exact: true }).fill(SUDO)
    await pane(page).getByRole('button', { name: 'Preview' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)

    // Opened again from the run, the form is empty.
    await openInstall(page)
    await expect(account.getByLabel('Login password', { exact: true })).toHaveValue('')

    // A key, read from a file, with its passphrase.
    await host(page, 1).fill('192.0.2.22')
    await account.getByRole('textbox', { name: 'User' }).fill('ubuntu')
    await account.getByRole('radio', { name: 'Private key' }).check()
    await account.locator('input[type=file]').setInputFiles({ name: 'id_ed25519', mimeType: 'application/octet-stream', buffer: Buffer.from(KEY) })
    await expect(account.getByRole('textbox', { name: 'Private key' })).toHaveValue(KEY)
    await expect(account.getByLabel('Key passphrase', { exact: true })).toHaveAttribute('type', 'password')
    await account.getByLabel('Key passphrase', { exact: true }).fill(PASSPHRASE)
    await pane(page).getByRole('button', { name: 'Start install' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)

    expect(calls.map((c) => (c.body as { account: unknown }).account)).toEqual([
      { user: 'ubuntu', method: 'password', password: PASSWORD, sudo_password: SUDO },
      { user: 'ubuntu', method: 'key', key: KEY, passphrase: PASSPHRASE },
    ])
    expect(requests.length).toBeGreaterThan(4)
    for (const secret of [PASSWORD, SUDO, PASSPHRASE, 'FixtureKeyMaterial89ab']) {
      expect(requests.filter((r) => r.includes(secret) || r.includes(encodeURIComponent(secret)))).toEqual([])
      const kept = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }) + location.href)
      expect(kept).not.toContain(secret)
    }
    await openInstall(page)
    await account.getByRole('radio', { name: 'Private key' }).check()
    await expect(account.getByRole('textbox', { name: 'Private key' })).toHaveValue('')
    await expect(account.getByLabel('Key passphrase', { exact: true })).toHaveValue('')
  })

  test('a refusal that names a row or a field is shown beside it, and the secrets stay for the next start', async ({ page }) => {
    const { calls } = await mock(page, {
      replies: {
        'POST /cluster/agent-installs': [
          fail(400, 'AGENT_INSTALL_INVALID', 'A server\'s SSH port is 1 to 65535', { field: 'port', row: 's2' }),
          fail(400, 'AGENT_INSTALL_INVALID', 'The user is missing', { field: 'user' }),
          fail(409, 'TASK_RUN_ACTIVE', 'Run r-9 is under way', { run_id: 'r-9' }),
          started(),
        ],
      },
    })
    await page.goto(INSTALL_PATH)
    // Three rows, the middle one left blank: the leader's s2 is the third row.
    await host(page, 1).fill('192.0.2.21')
    await pane(page).getByRole('button', { name: 'Add server' }).click()
    await pane(page).getByRole('button', { name: 'Add server' }).click()
    await host(page, 3).fill('192.0.2.23')
    const account = pane(page).getByTestId('install-account')
    await account.getByRole('textbox', { name: 'User' }).fill('ubuntu')
    const password = account.getByLabel('Login password', { exact: true })
    await password.fill(PASSWORD)
    await account.getByRole('checkbox', { name: 'The sudo password is the login password' }).click()
    const sudo = account.getByLabel('sudo password', { exact: true })
    await sudo.fill(SUDO)
    await pane(page).getByRole('button', { name: 'Start install' }).click()

    await expect(row(page, 2)).toContainText('The SSH port is a number from 1 to 65535.')
    await expect(row(page, 0)).not.toContainText('SSH port is a number')
    await expect(row(page, 1)).not.toContainText('SSH port is a number')
    await expect(pane(page).getByRole('alert')).toContainText("correct a server's SSH port")
    await expect(page).toHaveURL(new RegExp(`${INSTALL_PATH}$`))
    // Refused: the secrets are still in the form.
    await expect(password).toHaveValue(PASSWORD)
    await expect(sudo).toHaveValue(SUDO)

    // Started again as it stands, nothing typed twice.
    await pane(page).getByRole('button', { name: 'Start install' }).click()
    await expect(account).toContainText('Enter the SSH user.')
    await expect(row(page, 2)).not.toContainText('SSH port is a number')
    await expect(password).toHaveValue(PASSWORD)

    // A conflict keeps them too.
    await pane(page).getByRole('button', { name: 'Start install' }).click()
    await expect.poll(() => calls.length).toBe(3)
    await expect(pane(page).getByRole('alert')).toBeVisible()
    await expect(password).toHaveValue(PASSWORD)
    await expect(sudo).toHaveValue(SUDO)

    // Taken: the run opens, and the form opened again holds no secret.
    await pane(page).getByRole('button', { name: 'Start install' }).click()
    await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)
    expect(calls.map((c) => (c.body as { account: unknown }).account)).toEqual(
      Array(4).fill({ user: 'ubuntu', method: 'password', password: PASSWORD, sudo_password: SUDO }),
    )
    await openInstall(page)
    await expect(password).toHaveValue('')
    await account.getByRole('checkbox', { name: 'The sudo password is the login password' }).click()
    await expect(sudo).toHaveValue('')
  })

  // Saved logins (/cluster/agent-installs/logins): kept by the cluster, picked
  // in the pane, never answered with a secret. The browser keeps the ID of the
  // one the last install took (sfpanel_install_login), and nothing else.
  test.describe('saved logins', () => {
    const LOGINS = 'GET /cluster/agent-installs/logins'
    const LAST = 'sfpanel_install_login'
    const savedLogin = (id: string, name: string, over: Record<string, unknown> = {}) => ({
      id, name, user: 'ubuntu', method: 'password',
      has_password: true, has_key: false, has_passphrase: false, sudo_same: true, has_sudo_password: false,
      created_at: seen, updated_at: seen, updated_by: 'admin', ...over,
    })
    const BASIC = savedLogin('3f9a1c0b7d2e4a61', '기본 계정')
    const OPS = savedLogin('5b2e8d1c9a4f7360', 'ops key', {
      user: 'ops', method: 'key', has_password: false, has_key: true, has_passphrase: true, sudo_same: false, has_sudo_password: true,
    })
    const listed = (...logins: unknown[]): Reply => ok({ logins })
    const account = (page: Page) => pane(page).getByTestId('install-account')
    const chooser = (page: Page) => account(page).getByLabel('Saved login', { exact: true })
    const reads = (requests: string[]) => requests.filter((r) => r === LOGINS).length

    test('the login last used is chosen again, and the start sends its ID alone, with no secret', async ({ page }) => {
      await page.addInitScript(([key, id]) => localStorage.setItem(key, id), [LAST, OPS.id])
      const { calls } = await mock(page, { replies: { [LOGINS]: listed(BASIC, OPS), 'POST /cluster/agent-installs': started() } })
      await page.goto(INSTALL_PATH)
      await expect(chooser(page)).toHaveValue(OPS.id)
      await expect(chooser(page).locator('option')).toHaveText(['Type it in', '기본 계정 (ubuntu · Password)', 'ops key (ops · Private key)'])
      // A login chosen shows one line, none of its fields.
      await expect(account(page).getByTestId('install-login-summary')).toHaveText('ops · Private key · sudo password saved')
      await expect(account(page).getByRole('textbox')).toHaveCount(0)
      await expect(account(page).getByRole('radio')).toHaveCount(0)
      await expect(account(page).getByRole('checkbox', { name: 'Save this login' })).toHaveCount(0)
      await expect(pane(page)).toContainText("A saved login is kept by the cluster's managers")
      await expect(pane(page)).not.toContainText('never stored')

      await host(page, 1).fill('192.0.2.21')
      await pane(page).getByRole('button', { name: 'Start install' }).click()
      await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)
      expect(calls).toEqual([{
        method: 'POST',
        path: '/cluster/agent-installs',
        body: { servers: [{ host: '192.0.2.21', port: 22 }], account: { login: OPS.id }, review: false, mode: 'auto', concurrency: 3 },
      }])
    })

    test('a typed account saved as a login is saved first, then the install starts with the account as typed; the browser keeps the new ID alone', async ({ page }) => {
      const NEW = savedLogin('9c8b7a6f5e4d3c21', '기본 계정')
      const kept: unknown[] = []
      const { calls } = await mock(page, {
        replies: {
          [LOGINS]: () => listed(...kept),
          'POST /cluster/agent-installs/logins': () => {
            kept.push(NEW)
            return { status: 201, body: { success: true, data: { login: NEW } } }
          },
          'POST /cluster/agent-installs': started(),
        },
      })
      await page.goto(INSTALL_PATH)
      // Nothing saved: typing, and nothing to manage.
      await expect(chooser(page)).toHaveValue('')
      await expect(chooser(page).locator('option')).toHaveText(['Type it in'])
      await expect(account(page).getByRole('button', { name: 'Manage' })).toHaveCount(0)
      await host(page, 1).fill('192.0.2.21')
      await account(page).getByRole('textbox', { name: 'User' }).fill('ubuntu')
      await account(page).getByLabel('Login password', { exact: true }).fill(PASSWORD)
      await expect(pane(page)).toContainText('never stored')
      await expect(account(page).getByRole('textbox', { name: 'Login name' })).toHaveCount(0)
      await account(page).getByRole('checkbox', { name: 'Save this login' }).check()
      // Saved, it is no longer "never stored".
      await expect(pane(page)).not.toContainText('never stored')
      await expect(pane(page)).toContainText("A saved login is kept by the cluster's managers")
      await account(page).getByRole('textbox', { name: 'Login name' }).fill(' 기본 계정 ')
      await pane(page).getByRole('button', { name: 'Start install' }).click()

      await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)
      const typed = { user: 'ubuntu', method: 'password', password: PASSWORD, sudo_same: true }
      expect(calls).toEqual([
        { method: 'POST', path: '/cluster/agent-installs/logins', body: { name: '기본 계정', ...typed } },
        // The account as typed, which the leader does not limit as it limits
        // a saved login's run.
        { method: 'POST', path: '/cluster/agent-installs', body: { servers: [{ host: '192.0.2.21', port: 22 }], account: typed, review: false, mode: 'auto', concurrency: 3 } },
      ])
      // No login named, so the run's inputs carry none (the leader records
      // inputs.login from account.login alone).
      expect((calls[1].body as { account: Record<string, unknown> }).account).not.toHaveProperty('login')
      expect(await page.evaluate((key) => localStorage.getItem(key), LAST)).toBe(NEW.id)
      const stored = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }) + location.href)
      expect(stored).not.toContain(PASSWORD)

      // Opened again, the pane starts on it.
      await openInstall(page)
      await expect(chooser(page)).toHaveValue(NEW.id)
      await expect(account(page).getByTestId('install-login-summary')).toHaveText('ubuntu · Password · sudo takes the login password')
    })

    test('a start refused after the save keeps the account typed with its secrets, the box unticked: starting again saves nothing more', async ({ page }) => {
      const NEW = savedLogin('9c8b7a6f5e4d3c21', '기본 계정')
      const kept: unknown[] = []
      const { calls } = await mock(page, {
        replies: {
          [LOGINS]: () => listed(...kept),
          'POST /cluster/agent-installs/logins': () => {
            kept.push(NEW)
            return { status: 201, body: { success: true, data: { login: NEW } } }
          },
          'POST /cluster/agent-installs': [fail(409, 'AGENT_INSTALL_ACTIVE', 'An agent install is under way'), started()],
        },
      })
      await page.goto(INSTALL_PATH)
      await expect(chooser(page)).toHaveValue('')
      await host(page, 1).fill('192.0.2.21')
      await account(page).getByRole('textbox', { name: 'User' }).fill('ubuntu')
      const password = account(page).getByLabel('Login password', { exact: true })
      await password.fill(PASSWORD)
      const save = account(page).getByRole('checkbox', { name: 'Save this login' })
      await save.check()
      await account(page).getByRole('textbox', { name: 'Login name' }).fill('기본 계정')
      const start = pane(page).getByRole('button', { name: 'Start install' })
      await start.click()

      // Saved, then refused: listed, but the account stays as typed, secrets and all.
      await expect(pane(page).getByTestId('install-error')).toContainText('An agent install is under way.')
      await expect(chooser(page).locator('option')).toHaveText(['Type it in', '기본 계정 (ubuntu · Password)'])
      await expect(chooser(page)).toHaveValue('')
      await expect(password).toHaveValue(PASSWORD)
      await expect(save).not.toBeChecked()
      await expect(account(page).getByRole('textbox', { name: 'Login name' })).toHaveCount(0)
      await expect(page).toHaveURL(new RegExp(`${INSTALL_PATH}$`))
      expect(await page.evaluate((key) => localStorage.getItem(key), LAST)).toBeNull()

      // Started again: no second save, the same typed account.
      await start.click()
      await expect(page).toHaveURL(/\/cluster\/tasks\/runs\/i-1$/)
      const typed = { user: 'ubuntu', method: 'password', password: PASSWORD, sudo_same: true }
      const body = { servers: [{ host: '192.0.2.21', port: 22 }], account: typed, review: false, mode: 'auto', concurrency: 3 }
      expect(calls).toEqual([
        { method: 'POST', path: '/cluster/agent-installs/logins', body: { name: '기본 계정', ...typed } },
        { method: 'POST', path: '/cluster/agent-installs', body },
        { method: 'POST', path: '/cluster/agent-installs', body },
      ])
      // The login it saved is the one the next visit starts on.
      expect(await page.evaluate((key) => localStorage.getItem(key), LAST)).toBe(NEW.id)
    })

    test('a save refused starts nothing: a name on the name, anything else as the form\'s error, and the secrets stay', async ({ page }) => {
      const { calls } = await mock(page, {
        replies: {
          [LOGINS]: listed(BASIC),
          'POST /cluster/agent-installs/logins': [
            fail(409, 'AGENT_INSTALL_LOGIN_EXISTS', 'Another saved login has this name', { field: 'name' }),
            fail(409, 'AGENT_INSTALL_LOGIN_LIMIT', 'at most 32 saved logins', { max: '32' }),
            { status: 413, body: { message: 'Request Entity Too Large' } },
          ],
        },
      })
      await page.goto(INSTALL_PATH)
      await expect(chooser(page)).toHaveValue(BASIC.id)
      await chooser(page).selectOption('')
      await host(page, 1).fill('192.0.2.21')
      await account(page).getByRole('textbox', { name: 'User' }).fill('ubuntu')
      const password = account(page).getByLabel('Login password', { exact: true })
      await password.fill(PASSWORD)
      await account(page).getByRole('checkbox', { name: 'Save this login' }).check()
      const name = account(page).getByRole('textbox', { name: 'Login name' })
      const start = pane(page).getByRole('button', { name: 'Start install' })

      // The list says the name is taken before anything is sent, without regard to case.
      await name.fill('기본 계정')
      await start.click()
      await expect(account(page)).toContainText('Another saved login already has this name.')
      await expect(pane(page).getByRole('alert')).toContainText('Correct the fields marked above.')
      expect(calls).toEqual([])

      // The leader's refusals: the name on the name, the rest as the form's error.
      await name.fill('ops')
      await expect(account(page)).not.toContainText('Another saved login already has this name.')
      await start.click()
      await expect(account(page)).toContainText('Another saved login already has this name.')
      await start.click()
      await expect(pane(page).getByRole('alert')).toContainText('The cluster keeps at most 32 saved logins.')
      await start.click()
      await expect(pane(page).getByRole('alert')).toContainText('The login is too large to save: a saved login takes at most 64 KiB.')
      expect(calls.map((c) => c.path)).toEqual(Array(3).fill('/cluster/agent-installs/logins'))
      await expect(page).toHaveURL(new RegExp(`${INSTALL_PATH}$`))
      await expect(password).toHaveValue(PASSWORD)
    })

    test('a name the leader refused goes when a saved login is chosen or the box is unticked: no alert stays for a field not shown', async ({ page }) => {
      const { calls } = await mock(page, {
        replies: {
          [LOGINS]: listed(BASIC),
          'POST /cluster/agent-installs/logins': fail(409, 'AGENT_INSTALL_LOGIN_EXISTS', 'Another saved login has this name', { field: 'name' }),
        },
      })
      await page.goto(INSTALL_PATH)
      await chooser(page).selectOption('')
      await host(page, 1).fill('192.0.2.21')
      await account(page).getByRole('textbox', { name: 'User' }).fill('ubuntu')
      await account(page).getByLabel('Login password', { exact: true }).fill(PASSWORD)
      const save = account(page).getByRole('checkbox', { name: 'Save this login' })
      await save.check()
      await account(page).getByRole('textbox', { name: 'Login name' }).fill('ops')
      const start = pane(page).getByRole('button', { name: 'Start install' })
      await start.click()
      await expect(account(page)).toContainText('Another saved login already has this name.')
      await expect(pane(page).getByTestId('install-error')).toHaveText('Correct the fields marked above.')

      // A saved login chosen: the name is not shown, nor is its refusal.
      await chooser(page).selectOption(BASIC.id)
      await expect(pane(page).getByTestId('install-error')).toHaveCount(0)
      // Typed again, the box still ticked: the refusal went with the choice.
      await chooser(page).selectOption('')
      await expect(save).toBeChecked()
      await expect(account(page)).not.toContainText('Another saved login already has this name.')
      await expect(pane(page).getByTestId('install-error')).toHaveCount(0)

      // Refused again, then the box unticked.
      await start.click()
      await expect(pane(page).getByTestId('install-error')).toHaveText('Correct the fields marked above.')
      await save.uncheck()
      await expect(pane(page).getByTestId('install-error')).toHaveCount(0)
      expect(calls.map((c) => c.path)).toEqual(Array(2).fill('/cluster/agent-installs/logins'))
    })

    test('Manage changes a login, a secret left empty kept, and deletes one after asking; the pane follows', async ({ page }) => {
      const CHANGED = { ...BASIC, user: 'admin' }
      const { calls } = await mock(page, {
        replies: {
          [LOGINS]: listed(BASIC, OPS),
          [`PUT /cluster/agent-installs/logins/${BASIC.id}`]: [
            fail(409, 'AGENT_INSTALL_LOGIN_EXISTS', 'Another saved login has this name', { field: 'name' }),
            fail(400, 'AGENT_INSTALL_INVALID', 'The account needs a user', { field: 'user' }),
            fail(400, 'AGENT_INSTALL_INVALID', 'unknown field "x"', { field: 'body' }),
            ok({ login: CHANGED }),
          ],
          [`DELETE /cluster/agent-installs/logins/${BASIC.id}`]: ok({ id: BASIC.id }),
        },
      })
      await page.goto(INSTALL_PATH)
      // None used before: the first listed.
      await expect(chooser(page)).toHaveValue(BASIC.id)
      await account(page).getByRole('button', { name: 'Manage' }).click()
      const d = page.getByRole('dialog', { name: 'Saved logins' })
      await expect(d.getByTestId('install-logins').getByRole('listitem')).toHaveCount(2)
      await expect(d.getByTestId(`install-login-${OPS.id}`)).toContainText('ops key')
      await expect(d.getByTestId(`install-login-${OPS.id}`)).toContainText('ops · Private key')

      await d.getByRole('button', { name: 'Edit 기본 계정' }).click()
      const edit = page.getByRole('dialog', { name: 'Edit saved login' })
      await expect(edit.getByRole('textbox', { name: 'Login name' })).toHaveValue('기본 계정')
      await expect(edit.getByRole('textbox', { name: 'User' })).toHaveValue('ubuntu')
      await expect(edit.getByRole('radio', { name: 'Password' })).toBeChecked()
      // Never shown: the field is empty, and says leaving it so keeps the saved one.
      await expect(edit.getByLabel('Login password', { exact: true })).toHaveValue('')
      await expect(edit).toContainText('Leave it empty to keep the saved password.')
      await edit.getByRole('textbox', { name: 'User' }).fill('admin')
      const saveChange = () => edit.getByRole('button', { name: 'Save' }).click()
      // Refusals sit on the field they name; one the form does not show is the dialog's.
      await saveChange()
      await expect(edit.getByRole('textbox', { name: 'Login name' })).toHaveAttribute('aria-invalid', 'true')
      await expect(edit).toContainText('Another saved login already has this name.')
      await saveChange()
      await expect(edit.getByRole('textbox', { name: 'User' })).toHaveAttribute('aria-invalid', 'true')
      await expect(edit).toContainText('Enter the SSH user.')
      await expect(edit).not.toContainText('Another saved login already has this name.')
      await saveChange()
      await expect(edit.getByRole('alert')).toHaveText('The panel refused the request: reload the page and try again.')
      await saveChange()
      await expect.poll(() => calls.length).toBe(4)
      expect(calls).toEqual(Array(4).fill({
        method: 'PUT',
        path: `/cluster/agent-installs/logins/${BASIC.id}`,
        body: { name: '기본 계정', user: 'admin', method: 'password', sudo_same: true },
      }))
      await expect(d.getByTestId(`install-login-${BASIC.id}`)).toContainText('admin · Password')
      await expect(chooser(page).locator('option', { hasText: '기본 계정' })).toHaveText('기본 계정 (admin · Password)')
      // The login changed is still the one chosen.
      await expect(chooser(page)).toHaveValue(BASIC.id)

      // Deleted after asking: the login chosen goes, and the pane takes the default.
      await d.getByRole('button', { name: 'Delete 기본 계정' }).click()
      const ask = page.getByRole('dialog', { name: 'Delete the saved login 기본 계정?' })
      await ask.getByRole('button', { name: 'Cancel' }).click()
      expect(calls).toHaveLength(4)
      await d.getByRole('button', { name: 'Delete 기본 계정' }).click()
      await ask.getByRole('button', { name: 'Delete' }).click()
      await expect.poll(() => calls.length).toBe(5)
      expect(calls[4]).toEqual({ method: 'DELETE', path: `/cluster/agent-installs/logins/${BASIC.id}`, body: null })
      await expect(d.getByTestId('install-logins').getByRole('listitem')).toHaveCount(1)
      await d.locator('[data-slot="dialog-footer"]').getByRole('button', { name: 'Close' }).click()
      await expect(chooser(page)).toHaveValue(OPS.id)
      await expect(account(page).getByTestId('install-login-summary')).toHaveText('ops · Private key · sudo password saved')
    })

    test('a change and a delete in Manage leave an account being typed as it is', async ({ page }) => {
      const CHANGED = { ...OPS, user: 'admin' }
      const { calls } = await mock(page, {
        replies: {
          [LOGINS]: listed(BASIC, OPS),
          [`PUT /cluster/agent-installs/logins/${OPS.id}`]: ok({ login: CHANGED }),
          [`DELETE /cluster/agent-installs/logins/${BASIC.id}`]: ok({ id: BASIC.id }),
        },
      })
      await page.goto(INSTALL_PATH)
      await expect(chooser(page)).toHaveValue(BASIC.id)
      await chooser(page).selectOption('')
      await account(page).getByRole('textbox', { name: 'User' }).fill('ops')
      await account(page).getByRole('button', { name: 'Manage' }).click()
      const d = page.getByRole('dialog', { name: 'Saved logins' })
      await d.getByRole('button', { name: 'Edit ops key' }).click()
      const edit = page.getByRole('dialog', { name: 'Edit saved login' })
      await edit.getByRole('textbox', { name: 'User' }).fill('admin')
      await edit.getByRole('button', { name: 'Save' }).click()
      await expect(d.getByTestId(`install-login-${OPS.id}`)).toContainText('admin · Private key')
      await expect(chooser(page)).toHaveValue('')

      await d.getByRole('button', { name: 'Delete 기본 계정' }).click()
      await page.getByRole('dialog', { name: 'Delete the saved login 기본 계정?' }).getByRole('button', { name: 'Delete' }).click()
      await expect(d.getByTestId('install-logins').getByRole('listitem')).toHaveCount(1)
      await expect(chooser(page)).toHaveValue('')
      await d.locator('[data-slot="dialog-footer"]').getByRole('button', { name: 'Close' }).click()
      await expect(chooser(page)).toHaveValue('')
      await expect(account(page).getByRole('textbox', { name: 'User' })).toHaveValue('ops')
      expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual([
        `PUT /cluster/agent-installs/logins/${OPS.id}`,
        `DELETE /cluster/agent-installs/logins/${BASIC.id}`,
      ])
    })

    test('a saved login deleted since the list was read: the start says so, and the list is read again', async ({ page }) => {
      let saved = [BASIC, OPS]
      const { calls, requests } = await mock(page, {
        replies: {
          [LOGINS]: () => listed(...saved),
          'POST /cluster/agent-installs': () => {
            saved = [OPS]
            return fail(404, 'AGENT_INSTALL_LOGIN_NOT_FOUND', 'No saved login has this ID')
          },
        },
      })
      await page.goto(INSTALL_PATH)
      await expect(chooser(page)).toHaveValue(BASIC.id)
      const before = reads(requests)
      await host(page, 1).fill('192.0.2.21')
      await pane(page).getByRole('button', { name: 'Start install' }).click()
      await expect(pane(page).getByRole('alert')).toContainText('The saved login you chose was deleted. Choose a login again, then start.')
      await expect.poll(() => reads(requests)).toBe(before + 1)
      await expect(chooser(page)).toHaveValue(OPS.id)
      await expect(chooser(page).locator('option')).toHaveCount(2)
      await expect(page).toHaveURL(new RegExp(`${INSTALL_PATH}$`))
      expect(calls.map((c) => (c.body as { account: unknown }).account)).toEqual([{ login: BASIC.id }])
    })

    test('an account typed before the list came stays typed: it is not swapped for a saved login', async ({ page }) => {
      await mock(page)
      // The leader answers late, as during an election.
      let answer!: () => void
      const late = new Promise<void>((resolve) => { answer = resolve })
      await page.route('**/api/v1/cluster/agent-installs/logins', async (route) => {
        await late
        await route.fulfill({ json: { success: true, data: { logins: [BASIC] } } })
      })
      await page.goto(INSTALL_PATH)
      await account(page).getByRole('textbox', { name: 'User' }).fill('ops')
      answer()
      await expect(chooser(page).locator('option')).toHaveCount(2)
      await expect(chooser(page)).toHaveValue('')
      await expect(account(page).getByRole('textbox', { name: 'User' })).toHaveValue('ops')
      await expect(account(page).getByTestId('install-login-summary')).toHaveCount(0)
    })

    test('a pick that turned the login to Tailscale SSH before the list came keeps it, and its note stays true', async ({ page }) => {
      await mock(page, { replies: { [TAILNET]: tailnet(PEERS) } })
      let answer!: () => void
      const late = new Promise<void>((resolve) => { answer = resolve })
      await page.route('**/api/v1/cluster/agent-installs/logins', async (route) => {
        await late
        await route.fulfill({ json: { success: true, data: { logins: [BASIC] } } })
      })
      await page.goto(INSTALL_PATH)
      await pane(page).getByRole('button', { name: 'Pick from Tailscale' }).click()
      await picker(page).getByRole('checkbox', { name: 'web-01' }).check()
      await picker(page).getByRole('button', { name: 'Add 1 server' }).click()
      await expect(pane(page).getByTestId('install-tailnet-note')).toHaveText('Every server added runs Tailscale SSH, so the login is now Tailscale SSH.')
      answer()
      await expect(chooser(page).locator('option')).toHaveCount(2)
      await expect(chooser(page)).toHaveValue('')
      await expect(account(page).getByRole('radio', { name: 'Tailscale SSH' })).toBeChecked()
    })

    test('a pick with a saved Tailscale SSH login chosen names the devices without it, the login unchanged; a saved password login hears nothing', async ({ page }) => {
      const TS = savedLogin('7d6c5b4a39281706', 'tailnet root', { user: 'root', method: 'tailscale', has_password: false, sudo_same: false })
      await page.addInitScript(([key, id]) => localStorage.setItem(key, id), [LAST, TS.id])
      const peers = [
        device('web-01', '100.64.0.11'),
        device('web-03', '100.64.0.13', { ssh: false }),
        device('web-04', '100.64.0.14', { ssh: false }),
        device('web-05', '100.64.0.15'),
      ]
      await mock(page, { replies: { [LOGINS]: listed(BASIC, TS), [TAILNET]: tailnet(peers) } })
      await page.goto(INSTALL_PATH)
      await expect(chooser(page)).toHaveValue(TS.id)
      await pane(page).getByRole('button', { name: 'Pick from Tailscale' }).click()
      await picker(page).getByRole('checkbox', { name: 'web-01' }).check()
      await picker(page).getByRole('checkbox', { name: 'web-03' }).check()
      await picker(page).getByRole('button', { name: 'Add 2 servers' }).click()
      await expect(pane(page).getByTestId('install-tailnet-note')).toHaveText(
        'Not every server added runs Tailscale SSH, so the login was left as it is. Without it: web-03',
      )
      // The saved login stays chosen, its method its own.
      await expect(chooser(page)).toHaveValue(TS.id)
      await expect(account(page).getByTestId('install-login-summary')).toHaveText('root · Tailscale SSH · root needs no sudo')

      // A saved password login needs no Tailscale SSH: no note.
      await chooser(page).selectOption(BASIC.id)
      await expect(pane(page).getByTestId('install-tailnet-note')).toHaveCount(0)
      await pane(page).getByRole('button', { name: 'Pick from Tailscale' }).click()
      await picker(page).getByRole('checkbox', { name: 'web-04' }).check()
      await picker(page).getByRole('checkbox', { name: 'web-05' }).check()
      await picker(page).getByRole('button', { name: 'Add 2 servers' }).click()
      await expect(pane(page).locator('[data-testid^="install-server-"]')).toHaveCount(4)
      await expect(pane(page).getByTestId('install-tailnet-note')).toHaveCount(0)
      await expect(chooser(page)).toHaveValue(BASIC.id)
    })

    test('a list that cannot be read leaves the account to type, and says why', async ({ page }) => {
      await mock(page, { replies: { [LOGINS]: fail(503, 'INTERNAL_ERROR', 'Cluster leader is changing') } })
      await page.goto(INSTALL_PATH)
      await expect(account(page).getByTestId('install-logins-error')).toHaveText(
        'The saved logins could not be read, so the account is typed in. The cluster leader is changing or catching up. Try again in a few seconds.',
      )
      await expect(chooser(page)).toHaveCount(0)
      await expect(account(page).getByRole('checkbox', { name: 'Save this login' })).toHaveCount(0)
      await expect(account(page).getByRole('textbox', { name: 'User' })).toBeVisible()
    })

    test.describe('Korean', () => {
      test.use({ locale: 'ko-KR' })

      test('the saved logins read in Korean', async ({ page }) => {
        await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
        await mock(page, { replies: { [LOGINS]: listed(BASIC) } })
        await page.goto(INSTALL_PATH)
        const select = account(page).getByLabel('저장된 로그인', { exact: true })
        await expect(select.locator('option')).toHaveText(['직접 입력', '기본 계정 (ubuntu · 비밀번호)'])
        await expect(account(page).getByTestId('install-login-summary')).toHaveText('ubuntu · 비밀번호 · sudo에 접속 비밀번호 사용')
        await expect(account(page).getByRole('button', { name: '관리' })).toBeVisible()
        await select.selectOption('')
        await expect(account(page).getByRole('checkbox', { name: '이 로그인 정보 저장' })).toBeVisible()
        await account(page).getByRole('button', { name: '관리' }).click()
        const d = page.getByRole('dialog', { name: '저장된 로그인' })
        await expect(d.getByRole('button', { name: '기본 계정 고치기' })).toHaveText('고치기')
        await expect(d.getByRole('button', { name: '기본 계정 삭제' })).toHaveText('삭제')
      })
    })

    test.describe('phone', () => {
      test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

      test('the dialog fits the screen: names wrap whole, the list scrolls, the buttons stay in view', async ({ page }) => {
        const LONG = 'production cluster initial account for the web and database servers in the rack'
        const many = [
          savedLogin('0000000000000001', LONG.slice(0, 64), { user: 'administrator-for-production-servers' }),
          ...Array.from({ length: 11 }, (_, i) => savedLogin(`00000000000001${String(i).padStart(2, '0')}`, `login ${i + 2}`)),
          OPS,
        ]
        await mock(page, { replies: { [LOGINS]: listed(...many) } })
        await page.goto(INSTALL_PATH)
        await account(page).getByRole('button', { name: 'Manage' }).click()
        const d = page.getByRole('dialog', { name: 'Saved logins' })
        // On a phone the dialog is a sheet that rises from the bottom edge: measured once it is at rest.
        const atRest = (el: ReturnType<Page['locator']>) => expect.poll(() => el.evaluate((node) => node.getAnimations().length)).toBe(0)
        await atRest(d)
        const inView = async (el: ReturnType<Page['locator']>) => {
          const box = await el.boundingBox()
          expect(box && box.x >= 0 && box.x + box.width <= 412 && box.y >= 0 && box.y + box.height <= 860).toBe(true)
        }
        await inView(d.locator('[data-slot="dialog-footer"]').getByRole('button', { name: 'Close' }))
        const list = d.getByTestId('install-logins')
        expect(await list.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true)
        expect(await d.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
        // The long name wraps at its spaces, inside the dialog.
        const name = d.getByTestId('install-login-0000000000000001').getByText(LONG.slice(0, 64))
        const box = await name.boundingBox()
        expect(box && box.x + box.width <= 412 && box.height > 30).toBe(true)
        await inView(d.getByRole('button', { name: `Edit ${LONG.slice(0, 64)}` }))

        // A key login's change, with every field, scrolls inside; its buttons stay in view.
        await list.evaluate((el) => { el.scrollTop = el.scrollHeight })
        await d.getByRole('button', { name: 'Edit ops key' }).click()
        const edit = page.getByRole('dialog', { name: 'Edit saved login' })
        await expect(edit.getByRole('textbox', { name: 'Private key' })).toBeVisible()
        await atRest(edit)
        await inView(edit.getByRole('button', { name: 'Save' }))
        await inView(edit.getByRole('button', { name: 'Cancel' }))
        expect(await edit.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
      })
    })
  })

  test.describe('Korean', () => {
    test.use({ locale: 'ko-KR' })

    test('the form reads in Korean', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
      await mock(page)
      await page.goto(INSTALL_PATH)
      const p = pane(page)
      await expect(p.getByRole('heading', { name: '에이전트 설치 (SSH)' })).toBeVisible()
      for (const text of ['설치할 서버', '접속 계정 (모든 서버에 같이 씀)', '비밀번호·키는 이 설치에만 쓰고 저장하지 않아요']) await expect(p).toContainText(text)
      await expect(p.getByRole('textbox', { name: '1번째 서버: IP 또는 호스트' })).toBeVisible()
      await expect(p.getByRole('radio', { name: '비밀번호' })).toBeChecked()
      await expect(p.getByRole('radio', { name: '개인 키' })).toBeVisible()
      await expect(p.getByRole('checkbox', { name: 'sudo 비밀번호는 접속 비밀번호와 같음' })).toBeChecked()
      await expect(p.getByRole('button', { name: '미리보기' })).toBeVisible()
      await expect(p.getByRole('button', { name: '설치 시작' })).toBeVisible()
      await p.getByRole('button', { name: '여러 줄 붙여넣기' }).click()
      await p.getByRole('textbox', { name: '서버 목록 (한 줄에 하나)' }).fill('192.0.2.21\nnot/a/host')
      await p.getByRole('button', { name: '목록에 넣기' }).click()
      await expect(p.getByTestId('install-paste-problems')).toContainText('2번째 줄: IP 주소나 호스트 이름을 넣으세요.')
    })
  })

  test.describe('phone', () => {
    test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

    test('the form fits the screen, a server a card', async ({ page }) => {
      await mock(page)
      await page.goto(INSTALL_PATH)
      await expect(page.getByRole('button', { name: /Agent install \(SSH\)/ })).toBeVisible()
      await pane(page).getByRole('button', { name: 'Add server' }).click()
      // A card names its fields, which a placeholder stops doing once a value is in.
      await host(page, 1).fill('192.0.2.21')
      for (const label of ['IP or host', 'SSH port', 'Name (optional)', 'Group (optional)']) {
        await expect(row(page, 0).getByText(label, { exact: true })).toBeVisible()
      }
      for (const el of [host(page, 1), host(page, 2), pane(page).getByRole('button', { name: 'Remove server 2' }), pane(page).getByRole('button', { name: 'Start install' })]) {
        await el.scrollIntoViewIfNeeded()
        const box = await el.boundingBox()
        expect(box && box.x >= 0 && box.x + box.width <= 412).toBe(true)
      }
      expect(await pane(page).evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true)
    })
  })

  // The install's progress: the run view of a run of kind agent-install. Its
  // rows are servers (s1, s2 …) through five phases; a row waiting on the
  // operator asks above the table, and what can be done about a server that
  // failed is said below it.
  test.describe('progress', () => {
    const IRUN = 'i-1'
    const ROWS = `/cluster/agent-installs/${IRUN}`
    const FINGERPRINT = 'ED25519 SHA256:4mF1xQb7Lw0eTqGZc2yP9sVhK3nRjUa8oXdE5iBk9Pz'
    const FINGERPRINT2 = 'ECDSA SHA256:Zq0+Xc9yWv8uTs7rQp6oNm5lKj4iHg3fEd2cBa1zYxw'
    const CLEANUP = 'curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/v0.81.0/scripts/install.sh | sudo bash -s -- uninstall --purge; sudo rm -rf /tmp/sfpanel-agent.*'
    const install = (over: Record<string, unknown> = {}) => ({
      id: IRUN, kind: 'agent-install', task_id: 'builtin/agent-install', task_name: '에이전트 설치 (SSH)', rev: '',
      inputs: { mode: 'auto', review: 'false', version: '0.81.0' },
      nodes: ['s1', 's2'], waves: [['s1', 's2']], batch: 2, stop_on_failure: false,
      status: 'running', started_by: 'admin', started_at: seen, ...over,
    })
    const ended = (over: Record<string, unknown> = {}) => install({ status: 'failed', ended_at: seen, ...over })
    /** A server's row: its five phases as given (the rest pending), each with the job ID its log is read by. */
    const srv = (key: string, status: string, phases: string[], over: Record<string, unknown> = {}) =>
      ({ status, steps: Array.from({ length: 5 }, (_, i) => st(phases[i] ?? 'pending', { job_id: `install/${key}/${i}` })), ...over })
    const ALL_DONE = ['succeeded', 'succeeded', 'succeeded', 'succeeded', 'succeeded']
    const CHECK_FAILED = ['succeeded', 'succeeded', 'succeeded', 'succeeded', 'failed']
    /** The run as read and as streamed; an install has no document, so no step names. */
    const follow = (run: Record<string, unknown>, rows: Record<string, unknown>, id = IRUN): Fixture => ({
      runDetails: { [id]: { run, nodes: rows } },
      streams: { [id]: [sse(snapshot(run, rows), ...(run.status === 'running' ? [] : [{ type: 'end' }]))] },
    })
    const wait = (page: Page, key: string) => runPane(page).getByTestId(`install-wait-${key}`)
    const server = (page: Page, key: string) => runPane(page).getByTestId(`install-row-${key}`)
    // A registered server whose connection check failed: the agent never reached the managers.
    const OFFLINE = srv('s2', 'failed', CHECK_FAILED, {
      host: '192.0.2.22', ip: '192.0.2.22', name: 'web-06', node_id: 'a-10',
      reason: 'AGENT_INSTALL_OFFLINE', reason_details: { cause: 'agent_to_managers', port: '3629' },
    })
    const SUCCEEDED = srv('s1', 'succeeded', ALL_DONE, { host: '192.0.2.21', ip: '192.0.2.21', name: 'web-04', node_id: 'a-1' })

    test('a host key waits for the operator: the whole fingerprint, and the answer carries it as shown', async ({ page }) => {
      const rows = {
        s1: srv('s1', 'running', ['running'], { host: '192.0.2.21', name: 'web-04', awaiting: 'host_key', host_key: FINGERPRINT }),
        s2: srv('s2', 'running', ['running'], { host: '192.0.2.22', awaiting: 'host_key', host_key: FINGERPRINT2 }),
      }
      const job = { id: 'install/s1/0', run_id: IRUN, kind: '', changed: false, started_at: seen }
      const { calls } = await mock(page, {
        ...follow(install(), rows),
        outputs: { [`${IRUN}/s1/0`]: [{ ...job, status: 'running', output: 'host key ED25519: waiting for the operator\n', next_skip: 43, done: false }] },
        replies: {
          [`POST ${ROWS}/servers/s1/host-key`]: ok(null),
          [`POST ${ROWS}/servers/s2/host-key`]: fail(409, 'AGENT_INSTALL_NOT_WAITING', 'This server is not waiting for that answer'),
        },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const p = runPane(page)
      await expect(p.getByRole('heading', { name: 'Agent install (SSH)' })).toBeVisible()
      await expect(p.getByTestId('install-run-size')).toHaveText('2 servers · 2 at a time')
      await expect(p.getByRole('button', { name: 'Stop', exact: true })).toBeVisible()
      await expect(p.getByRole('button', { name: 'Force stop' })).toHaveCount(0)
      await expect(matrix(page).getByRole('columnheader')).toHaveText(['Server', 'Connect', 'Pre-flight check', 'Install', 'Register', 'Connection check'])
      await expect(matrix(page).getByRole('rowheader')).toContainText(['web-04', '192.0.2.22'])
      // Its rows are servers being installed, not nodes: nothing to lead to.
      await expect(matrix(page).getByRole('link', { name: /This server's terminal/ })).toHaveCount(0)

      // The whole fingerprint and its key type, never shortened.
      const s1 = wait(page, 's1')
      await expect(s1).toContainText('Connecting to web-04 for the first time')
      await expect(s1.getByTestId('install-host-key')).toHaveText(FINGERPRINT)
      await s1.getByRole('button', { name: 'Yes, continue' }).click()
      await expect.poll(() => posts(calls, `${ROWS}/servers/s1/host-key`).length).toBe(1)
      expect(posts(calls, `${ROWS}/servers/s1/host-key`)[0].body).toEqual({ fingerprint: FINGERPRINT, accept: true })

      // A refusal reads as a sentence by the row, and nothing is sent again by itself.
      const s2 = wait(page, 's2')
      await expect(s2.getByTestId('install-host-key')).toHaveText(FINGERPRINT2)
      await s2.getByRole('button', { name: 'No, stop' }).click()
      await expect(s2.getByRole('alert')).toHaveText('This server is no longer waiting for that answer. The screen shows where it is now.')
      expect(posts(calls, `${ROWS}/servers/s2/host-key`).map((c) => c.body)).toEqual([{ fingerprint: FINGERPRINT2, accept: false }])
      await page.waitForTimeout(1500)
      expect(posts(calls, `${ROWS}/servers/s2/host-key`)).toHaveLength(1)

      // A cell opens that phase's log.
      await cell(page, 's1', 0).click()
      const output = page.getByTestId('task-node-output')
      await expect(output.getByRole('heading')).toHaveText('web-04 · Connect')
      await expect(output.getByTestId('task-node-output-text')).toHaveText('host key ED25519: waiting for the operator\n')
    })

    test("a host key says whether Tailscale reports the same key, and the answer is still the operator's", async ({ page }) => {
      const rows = {
        s1: srv('s1', 'running', ['running'], { host: '100.64.0.11', name: 'web-01', awaiting: 'host_key', host_key: FINGERPRINT, host_key_tailscale: 'match' }),
        s2: srv('s2', 'running', ['running'], { host: '100.64.0.12', name: 'web-02', awaiting: 'host_key', host_key: FINGERPRINT2, host_key_tailscale: 'mismatch' }),
        s3: srv('s3', 'running', ['running'], { host: '192.0.2.23', name: 'web-03', awaiting: 'host_key', host_key: FINGERPRINT }),
      }
      const { calls } = await mock(page, {
        ...follow(install({ nodes: ['s1', 's2', 's3'], waves: [['s1', 's2', 's3']], batch: 3 }), rows),
        replies: { [`POST ${ROWS}/servers/s2/host-key`]: ok(null) },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      await expect(wait(page, 's1').getByTestId('install-host-key-tailscale')).toHaveText('Tailscale reports the same key for this device.')
      await expect(wait(page, 's2').getByTestId('install-host-key-tailscale')).toHaveText(
        'Tailscale reports another key for this device. Do not approve before you have checked the key on the server.',
      )
      await expect(wait(page, 's3').getByTestId('install-host-key')).toHaveText(FINGERPRINT)
      await expect(wait(page, 's3').getByTestId('install-host-key-tailscale')).toHaveCount(0)
      // Nothing was answered for the operator, and the buttons are as ever.
      await page.waitForTimeout(500)
      expect(calls).toEqual([])
      await wait(page, 's2').getByRole('button', { name: 'Yes, continue' }).click()
      await expect.poll(() => posts(calls, `${ROWS}/servers/s2/host-key`).map((c) => c.body)).toEqual([{ fingerprint: FINGERPRINT2, accept: true }])
    })

    test('a Tailscale check links an https address and shows its host; anything else is only text', async ({ page }) => {
      const rows = {
        s1: srv('s1', 'running', ['running'], { host: 'web-05', awaiting: 'check', check_url: 'https://login.tailscale.com/a/1a2b3c4d' }),
        s2: srv('s2', 'running', ['running'], { host: '100.64.0.7', awaiting: 'check', check_url: 'javascript:alert(document.cookie)' }),
      }
      await mock(page, follow(install(), rows))
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const link = wait(page, 's1').getByRole('link')
      await expect(link).toHaveAttribute('href', 'https://login.tailscale.com/a/1a2b3c4d')
      await expect(link).toHaveAttribute('target', '_blank')
      await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
      await expect(wait(page, 's1')).toContainText('login.tailscale.com')
      await expect(wait(page, 's2')).toContainText('javascript:alert(document.cookie)')
      await expect(wait(page, 's2').getByRole('link')).toHaveCount(0)
      await expect(runPane(page).locator('a[href^="javascript:"]')).toHaveCount(0)
    })

    test('a standalone panel becomes an agent only when the operator says so; Stop asks first', async ({ page }) => {
      const rows = {
        s1: srv('s1', 'running', ['succeeded', 'running'], { host: '192.0.2.21', name: 'web-04', awaiting: 'standalone' }),
        s2: srv('s2', 'running', ['succeeded', 'running'], { host: '192.0.2.22', awaiting: 'standalone' }),
      }
      const { calls } = await mock(page, {
        ...follow(install(), rows),
        replies: {
          [`POST ${ROWS}/servers/s1/standalone`]: ok(null),
          [`POST ${ROWS}/servers/s2/standalone`]: ok(null),
          [`POST /cluster/task-runs/${IRUN}/stop`]: ok(install({ status: 'stopping', stopped_by: 'admin' })),
        },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      // Worded for a panel that runs and for the data an earlier one left alike.
      await expect(wait(page, 's1')).toContainText('web-04 already has SFPanel: a standalone panel that runs, or the data an earlier SFPanel left.')
      await expect(wait(page, 's1')).toContainText('their local accounts go')
      await wait(page, 's1').getByRole('button', { name: 'Convert it' }).click()
      await wait(page, 's2').getByRole('button', { name: 'Skip it' }).click()
      await expect.poll(() => calls.filter((c) => c.path.endsWith('/standalone')).length).toBe(2)
      expect(posts(calls, `${ROWS}/servers/s1/standalone`).map((c) => c.body)).toEqual([{ accept: true }])
      expect(posts(calls, `${ROWS}/servers/s2/standalone`).map((c) => c.body)).toEqual([{ accept: false }])

      const p = runPane(page)
      const dialog = page.getByRole('dialog')
      await p.getByRole('button', { name: 'Stop', exact: true }).click()
      await expect(dialog).toContainText('A server not yet registered is stopped and cleaned up')
      await expect(dialog).toContainText('one already registered as an agent stays in the cluster until you revert it')
      await expect(dialog).toContainText('credentials are cleared at once')
      await dialog.getByRole('button', { name: 'Cancel' }).click()
      expect(posts(calls, `/cluster/task-runs/${IRUN}/stop`)).toHaveLength(0)
      await p.getByRole('button', { name: 'Stop', exact: true }).click()
      await dialog.getByRole('button', { name: 'Stop', exact: true }).click()
      await expect.poll(() => posts(calls, `/cluster/task-runs/${IRUN}/stop`).map((c) => c.body)).toEqual([{ force: false }])
    })

    test('a review opens once every server is ready; a server that failed its check says why, with nothing to undo', async ({ page }) => {
      const run = install({ nodes: ['s1', 's2', 's3'], waves: [['s1', 's2', 's3']], inputs: { mode: 'auto', review: 'true', version: '0.81.0' } })
      const s1 = srv('s1', 'running', ['succeeded', 'succeeded'], { host: '192.0.2.21', name: 'web-04', awaiting: 'review' })
      const s3 = srv('s3', 'failed', ['succeeded', 'failed', 'skipped', 'skipped', 'skipped'], {
        host: '192.0.2.23', reason: 'AGENT_INSTALL_ARCH', reason_details: { arch: 'armv7l' },
      })
      // s2 still waits for its host key, then reaches the review: the stream
      // closes and opens again a second later with the next snapshot.
      const asking = { s1, s2: srv('s2', 'running', ['running'], { host: '192.0.2.22', awaiting: 'host_key', host_key: FINGERPRINT2 }), s3 }
      const ready = { s1, s2: srv('s2', 'running', ['succeeded', 'succeeded'], { host: '192.0.2.22', awaiting: 'review' }), s3 }
      const { calls } = await mock(page, {
        runDetails: { [IRUN]: { run, nodes: asking } },
        streams: { [IRUN]: [sse(snapshot(run, asking)), sse(snapshot(run, asking)), sse(snapshot(run, ready))] },
        replies: { [`POST ${ROWS}/proceed`]: ok(null) },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const review = runPane(page).getByTestId('install-review')
      await expect(review).toHaveText('Passed the pre-flight check: 1 of 3 servers. The review opens once every server is ready.')
      await expect(review.getByRole('button')).toHaveCount(0)
      await expect(wait(page, 's2').getByTestId('install-host-key')).toHaveText(FINGERPRINT2)

      await expect(review).toContainText('Ready to install: web-04, 192.0.2.22.')
      await expect(review.getByRole('button')).toHaveCount(1)
      await expect(wait(page, 's1')).toHaveCount(0)
      await expect(wait(page, 's2')).toHaveCount(0)
      await expect(server(page, 's3')).toContainText('No SFPanel release is built for this CPU (armv7l)')
      await expect(server(page, 's3').getByRole('button')).toHaveCount(0)
      await review.getByRole('button', { name: 'Continue install' }).click()
      await expect.poll(() => posts(calls, `${ROWS}/proceed`).map((c) => c.body)).toEqual([null])
    })

    test('a registered server that failed its check: [Recheck], and [Revert] after asking', async ({ page }) => {
      await page.clock.setFixedTime(NOW)
      const run = ended({ credentials_until: new Date(NOW.getTime() + 600_000).toISOString() })
      const { calls } = await mock(page, {
        ...follow(run, { s1: SUCCEEDED, s2: OFFLINE }),
        replies: {
          [`POST ${ROWS}/servers/s2/recheck`]: fail(404, 'AGENT_INSTALL_NOT_FOUND', 'No such install'),
          [`POST ${ROWS}/servers/s2/revert`]: ok(null),
        },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const s2 = server(page, 's2')
      await expect(s2).toContainText("its heartbeat never reached the leader: the agent cannot reach the managers' port 3629")
      await expect(server(page, 's1').getByRole('button', { name: 'Recheck' })).toHaveCount(0)
      await expect(server(page, 's1').getByRole('button', { name: 'Revert' })).toHaveCount(0)

      // The leader no longer holds the session: what to do by hand.
      await s2.getByRole('button', { name: 'Recheck' }).click()
      await expect(s2.getByRole('alert')).toHaveText(
        'The session that ran this install is gone: the cluster leader changed, or another install started. Nothing here can undo it: remove the node on its page, and clean the server by hand.',
      )
      expect(posts(calls, `${ROWS}/servers/s2/recheck`).map((c) => c.body)).toEqual([null])

      const dialog = page.getByRole('dialog')
      await s2.getByRole('button', { name: 'Revert' }).click()
      await expect(dialog).toContainText('web-06 is removed from the cluster')
      await expect(dialog).toContainText('had no SFPanel before')
      await dialog.getByRole('button', { name: 'Cancel' }).click()
      expect(posts(calls, `${ROWS}/servers/s2/revert`)).toHaveLength(0)
      await s2.getByRole('button', { name: 'Revert' }).click()
      await dialog.getByRole('button', { name: 'Revert' }).click()
      await expect.poll(() => posts(calls, `${ROWS}/servers/s2/revert`).map((c) => c.body)).toEqual([null])
      await page.waitForTimeout(1000)
      expect(posts(calls, `${ROWS}/servers/s2/recheck`)).toHaveLength(1)
    })

    test('the credentials run down to their end, then a server left to clean shows the command for it', async ({ page }) => {
      await page.clock.setFixedTime(NOW)
      const run = ended({ credentials_until: new Date(NOW.getTime() + 65_000).toISOString() })
      await mock(page, follow(run, { s1: SUCCEEDED, s2: OFFLINE }))
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const left = runPane(page).getByTestId('install-credentials')
      await expect(left).toContainText('cleared in 1:05')
      await expect(runPane(page).getByText(CLEANUP)).toHaveCount(0)

      await page.clock.setFixedTime(new Date(NOW.getTime() + 60_000))
      await expect(left).toContainText('cleared in 0:05')
      await page.clock.setFixedTime(new Date(NOW.getTime() + 66_000))
      await expect(left).toContainText('The credentials are cleared')
      await expect(server(page, 's2').getByText(CLEANUP)).toBeVisible()
      await expect(server(page, 's2').getByRole('button', { name: 'Copy' })).toBeVisible()
      await expect(server(page, 's1').getByText(CLEANUP)).toHaveCount(0)
    })

    test('a server that succeeded opens its node; the run reason is worded; an install offers no rerun', async ({ page }) => {
      const run = ended({ reason: 'AGENT_INSTALL_LEADER_CHANGED' })
      const rows = {
        s1: SUCCEEDED,
        s2: srv('s2', 'failed', ['succeeded', 'succeeded', 'unknown'], { host: '192.0.2.22', ip: '192.0.2.22', reason: 'AGENT_INSTALL_LEADER_CHANGED' }),
      }
      await mock(page, follow(run, rows))
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const p = runPane(page)
      await expect(p.getByTestId('task-run-status')).toHaveText('Failed')
      await expect(p.getByTestId('install-run-reason')).toContainText('The cluster leader changed during the install')
      await expect(p).not.toContainText('AGENT_INSTALL_LEADER_CHANGED')
      for (const name of ['Rerun nodes that did not succeed', 'Choose nodes to rerun', 'Rerun', 'Stop', 'Force stop']) {
        await expect(p.getByRole('button', { name, exact: true })).toHaveCount(0)
      }
      // The leader that held the credentials is gone: an agent that registered
      // after it is removed on the node list, and the server is cleaned by hand.
      await expect(server(page, 's2')).toContainText('If the node list has an agent at 192.0.2.22, remove it there')
      await expect(server(page, 's2').getByText(CLEANUP)).toBeVisible()
      await expect(server(page, 's2').getByRole('button', { name: 'Revert' })).toHaveCount(0)

      await server(page, 's1').getByRole('button', { name: 'Open node' }).click()
      await expect(page).toHaveURL(/\/dashboard\?node=a-1$/)
      await expect.poll(() => page.evaluate(() => localStorage.getItem('sfpanel_current_node'))).toBe('a-1')
    })

    test('a server stopped after it registered: [Revert] alone, then the cleanup command; an agent without its group opens its node', async ({ page }) => {
      const STOPPED = ['succeeded', 'succeeded', 'succeeded', 'succeeded', 'cancelled']
      const run = ended({ status: 'stopped', stopped_by: 'admin' })
      const labelled = srv('s1', 'succeeded', ALL_DONE, {
        host: '192.0.2.21', ip: '192.0.2.21', name: 'web-04', group: 'web', node_id: 'a-1',
        reason: 'AGENT_INSTALL_LABEL_FAILED', reason_details: { group: 'web' },
      })
      const stopped = (over: Record<string, unknown> = {}) => srv('s2', 'stopped', STOPPED, {
        host: '192.0.2.22', ip: '192.0.2.22', name: 'web-06', node_id: 'a-10',
        reason: 'AGENT_INSTALL_STOPPED', reason_details: { registered: '1' }, ...over,
      })
      const reverted = stopped({ reason: 'AGENT_INSTALL_CREDENTIALS_GONE', reason_details: { registered: '1', reverted: 'removed' } })
      const { calls } = await mock(page, {
        runDetails: { ...follow(run, { s1: labelled, s2: stopped() }).runDetails, ...follow(ended({ id: 'i-2', status: 'stopped' }), { s1: labelled, s2: reverted }, 'i-2').runDetails },
        streams: { ...follow(run, { s1: labelled, s2: stopped() }).streams, ...follow(ended({ id: 'i-2', status: 'stopped' }), { s1: labelled, s2: reverted }, 'i-2').streams },
        replies: { [`POST ${ROWS}/servers/s2/revert`]: fail(404, 'AGENT_INSTALL_NOT_FOUND', 'No such install') },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const s2 = server(page, 's2')
      await expect(s2).toContainText('The install was stopped after this server registered as an agent. It stays in the cluster until you revert it.')
      await expect(s2.getByRole('button', { name: 'Recheck' })).toHaveCount(0)
      await expect(s2.getByText(CLEANUP)).toHaveCount(0)

      // Revert asks first, and a session the leader no longer holds says what to do by hand.
      const dialog = page.getByRole('dialog')
      await s2.getByRole('button', { name: 'Revert' }).click()
      await expect(dialog).toContainText('web-06 is removed from the cluster')
      await dialog.getByRole('button', { name: 'Revert' }).click()
      await expect.poll(() => posts(calls, `${ROWS}/servers/s2/revert`).map((c) => c.body)).toEqual([null])
      await expect(s2.getByRole('alert')).toContainText('The session that ran this install is gone')
      await expect(s2.getByRole('alert')).toContainText('remove the node on its page, and clean the server by hand')

      // Online without its group: the node page, where the group is set; nothing to undo or clean.
      const s1 = server(page, 's1')
      await expect(s1).toContainText('The agent is online, but the group web could not be set on it. Set the group on its node page.')
      await expect(s1.getByRole('button', { name: 'Open node' })).toBeVisible()
      for (const name of ['Recheck', 'Revert']) await expect(s1.getByRole('button', { name })).toHaveCount(0)
      await expect(s1.getByText(CLEANUP)).toHaveCount(0)

      // Reverted: the node is gone, and the server is cleaned by hand.
      await page.goto('/cluster/tasks/runs/i-2')
      await expect(s2).toContainText('run the cleanup command on it')
      await expect(s2.getByText(CLEANUP)).toBeVisible()
      await expect(s2.getByRole('button', { name: 'Revert' })).toHaveCount(0)
    })

    test('a server that had SFPanel before is never given the cleanup command', async ({ page }) => {
      const run = ended({ nodes: ['s1', 's2', 's3'], waves: [['s1', 's2', 's3']] })
      const rows = {
        // Registered, failed its check, the credentials gone: the cleanup command a server without SFPanel gets.
        s1: srv('s1', 'failed', CHECK_FAILED, {
          host: '192.0.2.21', ip: '192.0.2.21', name: 'web-04', node_id: 'a-1', sfpanel_before: true,
          reason: 'AGENT_INSTALL_OFFLINE', reason_details: { cause: 'agent_to_managers', port: '3629' },
        }),
        // install.sh failed, and the panel it stopped could not be started again.
        s2: srv('s2', 'failed', ['succeeded', 'succeeded', 'failed', 'skipped', 'skipped'], {
          host: '192.0.2.22', ip: '192.0.2.22', sfpanel_before: true,
          reason: 'AGENT_INSTALL_FAILED', reason_details: { step: 'install', exit: '1', panel: 'restart_failed' },
        }),
        s3: srv('s3', 'failed', ['succeeded', 'succeeded', 'failed', 'skipped', 'skipped'], {
          host: '192.0.2.23', ip: '192.0.2.23', sfpanel_before: true,
          reason: 'AGENT_INSTALL_FAILED', reason_details: { step: 'install', exit: '1', panel: 'restarted' },
        }),
      }
      const left = ended({ id: 'i-2', reason: 'AGENT_INSTALL_LEADER_CHANGED', nodes: ['s1'], waves: [['s1']] })
      const leftRows = {
        s1: srv('s1', 'failed', ['succeeded', 'succeeded', 'unknown'], { host: '192.0.2.24', ip: '192.0.2.24', sfpanel_before: true, reason: 'AGENT_INSTALL_LEADER_CHANGED' }),
      }
      await mock(page, {
        runDetails: { ...follow(run, rows).runDetails, ...follow(left, leftRows, 'i-2').runDetails },
        streams: { ...follow(run, rows).streams, ...follow(left, leftRows, 'i-2').streams },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const p = runPane(page)
      await expect(server(page, 's1')).toContainText('SFPanel was on this server before the install, so nothing was removed from it.')
      await expect(p.getByText(CLEANUP)).toHaveCount(0)
      await expect(p.getByText('uninstall --purge')).toHaveCount(0)
      // Its revert removes the node alone.
      const dialog = page.getByRole('dialog')
      await server(page, 's1').getByRole('button', { name: 'Revert' }).click()
      await expect(dialog).toContainText('SFPanel was on the server before the install, so nothing is removed from the server.')
      await expect(dialog).not.toContainText('cleanup command')
      await dialog.getByRole('button', { name: 'Cancel' }).click()

      await expect(server(page, 's2')).toContainText('nothing was removed from it')
      await expect(server(page, 's2')).toContainText('If its panel is stopped, start it with this command:')
      await expect(server(page, 's2').getByText('sudo systemctl start sfpanel', { exact: true })).toBeVisible()
      await expect(server(page, 's3')).toContainText('Its panel, which the install had stopped, was started again.')
      await expect(server(page, 's3').getByText('sudo systemctl start sfpanel', { exact: true })).toHaveCount(0)

      // A leader change during its install: no cleanup command, and its panel may be stopped.
      await page.goto('/cluster/tasks/runs/i-2')
      await expect(server(page, 's1')).toContainText('If the node list has an agent at 192.0.2.24, remove it there.')
      await expect(server(page, 's1')).toContainText('nothing was removed from it')
      await expect(server(page, 's1').getByText('sudo systemctl start sfpanel', { exact: true })).toBeVisible()
      await expect(p.getByText('uninstall --purge')).toHaveCount(0)
    })

    test("a revert's cleanup that asks for a Tailscale check shows the check on the failed server", async ({ page }) => {
      const run = ended({ credentials_until: new Date(Date.now() + 600_000).toISOString() })
      const removing = { ...OFFLINE, reason_details: { cause: 'agent_to_managers', port: '3629', reverted: 'removing' }, awaiting: 'check', check_url: 'https://login.tailscale.com/a/5e6f7a8b' }
      await mock(page, follow(run, { s1: SUCCEEDED, s2: removing }))
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      await expect(wait(page, 's2')).toContainText('web-06 uses Tailscale SSH')
      await expect(wait(page, 's2').getByRole('link')).toHaveAttribute('href', 'https://login.tailscale.com/a/5e6f7a8b')
    })

    test("a server a saved login's password may not go to says why, and to type the account for it", async ({ page }) => {
      const rows = {
        s1: SUCCEEDED,
        s2: srv('s2', 'failed', ['failed', 'skipped', 'skipped', 'skipped', 'skipped'], {
          host: '203.0.113.9', ip: '203.0.113.9', reason: 'AGENT_INSTALL_LOGIN_OFF_NETWORK', reason_details: { address: '203.0.113.9' },
        }),
      }
      await mock(page, follow(ended({ inputs: { mode: 'auto', review: 'false', version: '0.81.0', login: '기본 계정' } }), rows))
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      await expect(server(page, 's2')).toContainText(
        "A saved login's password goes only to servers on a private network or in the leader's tailnet, and 203.0.113.9 is on neither. Install this server with the account typed in.",
      )
      await expect(runPane(page)).not.toContainText('AGENT_INSTALL_')
      // Nothing reached the server: there is nothing to clean or revert.
      await expect(server(page, 's2').getByRole('button')).toHaveCount(0)
    })

    test("the head names the saved login an install took, and says nothing of one that took none", async ({ page }) => {
      const withLogin = ended({ inputs: { mode: 'auto', review: 'false', version: '0.81.0', login: '기본 계정' } })
      const typed = ended({ id: 'i-2' })
      await mock(page, {
        runDetails: { ...follow(withLogin, { s1: SUCCEEDED }).runDetails, ...follow(typed, { s1: SUCCEEDED }, 'i-2').runDetails },
        streams: { ...follow(withLogin, { s1: SUCCEEDED }).streams, ...follow(typed, { s1: SUCCEEDED }, 'i-2').streams },
      })
      await page.goto(`/cluster/tasks/runs/${IRUN}`)
      const login = runPane(page).getByTestId('install-run-login')
      await expect(login).toHaveText('기본 계정')
      await expect(login.locator('xpath=preceding-sibling::dt[1]')).toHaveText('Saved login')
      await page.goto('/cluster/tasks/runs/i-2')
      await expect(runPane(page).getByTestId('install-run-size')).toBeVisible()
      await expect(runPane(page).getByTestId('install-run-login')).toHaveCount(0)
    })

    test.describe('Korean', () => {
      test.use({ locale: 'ko-KR' })

      test('the progress reads in Korean', async ({ page }) => {
        await page.addInitScript(() => localStorage.setItem('sfpanel_language', 'ko'))
        await page.clock.setFixedTime(NOW)
        const waiting = { s1: srv('s1', 'running', ['running'], { host: '192.0.2.21', name: 'web-04', awaiting: 'host_key', host_key: FINGERPRINT }), s2: srv('s2', 'pending', []) }
        const failed = ended({ id: 'i-2', credentials_until: new Date(NOW.getTime() + 65_000).toISOString() })
        await mock(page, { runDetails: { ...follow(install(), waiting).runDetails, ...follow(failed, { s1: SUCCEEDED, s2: OFFLINE }, 'i-2').runDetails },
          streams: { ...follow(install(), waiting).streams, ...follow(failed, { s1: SUCCEEDED, s2: OFFLINE }, 'i-2').streams } })
        await page.goto(`/cluster/tasks/runs/${IRUN}`)
        const p = runPane(page)
        await expect(p.getByRole('heading', { name: '에이전트 설치 (SSH)' })).toBeVisible()
        await expect(p.getByTestId('install-run-size')).toHaveText('2대 · 한 번에 2대')
        await expect(matrix(page).getByRole('columnheader')).toHaveText(['서버', '접속', '사전 점검', '설치', '등록', '연결 확인'])
        await expect(wait(page, 's1')).toContainText('web-04에 처음 접속해요')
        await expect(wait(page, 's1').getByRole('button', { name: '맞음, 계속' })).toBeVisible()
        await expect(wait(page, 's1').getByRole('button', { name: '아니요, 중단' })).toBeVisible()
        await expect(p.getByRole('button', { name: '중지', exact: true })).toBeVisible()

        await page.goto('/cluster/tasks/runs/i-2')
        await expect(p.getByTestId('install-credentials')).toContainText('1:05 뒤 지워요')
        await expect(server(page, 's2').getByRole('button', { name: '다시 확인' })).toBeVisible()
        await expect(server(page, 's2').getByRole('button', { name: '되돌리기' })).toBeVisible()
        await expect(server(page, 's1').getByRole('button', { name: '서버 열기' })).toBeVisible()
        await expect(server(page, 's2')).toContainText('3629')
      })
    })

    test.describe('phone', () => {
      test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

      test('the questions, the servers and their buttons fit the screen', async ({ page }) => {
        const rows = {
          s1: srv('s1', 'running', ['running'], { host: '192.0.2.21', name: 'web-04', awaiting: 'host_key', host_key: FINGERPRINT }),
          s2: OFFLINE,
        }
        await mock(page, follow(install(), rows))
        await page.goto(`/cluster/tasks/runs/${IRUN}`)
        await expect(page.getByTestId('task-run-node-card')).toHaveCount(2)
        // A row's reason is worded once, below the cards: never its code.
        await expect(server(page, 's2')).toContainText("the agent cannot reach the managers' port 3629")
        await expect(runPane(page)).not.toContainText('AGENT_INSTALL_')
        for (const el of [
          wait(page, 's1').getByTestId('install-host-key'),
          wait(page, 's1').getByRole('button', { name: 'Yes, continue' }),
          wait(page, 's1').getByRole('button', { name: 'No, stop' }),
          server(page, 's2').getByRole('button', { name: 'Revert' }),
        ]) {
          await el.scrollIntoViewIfNeeded()
          const box = await el.boundingBox()
          expect(box && box.x >= 0 && box.x + box.width <= 412).toBe(true)
        }
        expect(await runPane(page).evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true)
      })
    })
  })
})
