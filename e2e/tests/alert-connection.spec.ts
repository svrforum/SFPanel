import { test, expect, type Page, type Request } from '@playwright/test'
import en from '../../web/src/i18n/locales/en.json'
import ko from '../../web/src/i18n/locales/ko.json'
import { servedOverHttps } from './helpers'

// Settings › Alerts: the one place the panel's own alerts go. Mocked API that
// keeps a connection the way the server does: nothing is saved unless the
// service took the message, and no answer has the secret in it.

const TOKEN = '123456789:AAH-fixture-token-Zz9q'
const words = en.settings.alerts.connection

type View = Record<string, unknown>
interface Answer { status?: number; code?: string; reason?: string; bot?: string; message?: string }

const connected: View = {
  connected: true, kind: 'telegram', name: 'alpha_alerts_bot', chat: 'Server alerts', secret_tail: 'Zz9q',
  base_url: 'https://192.0.2.10:3628', lang: 'en', off: [], done_after_min: 10,
  updated_at: '2026-12-25T00:00:00Z', updated_by: 'admin', last_sent_at: '2026-12-25T00:00:00Z', failure: null,
  managers: 3, sender: 'alpha-node',
}

const servers = [
  { id: 'n-a', name: 'alpha-node', role: 'voter', status: 'online', api_address: '192.0.2.10:3628', grpc_address: '192.0.2.10:3629', joined_at: '2026-01-01T00:00:00Z', last_seen: '2026-01-01T00:00:00Z' },
]

interface World {
  view: View
  cluster: boolean
  /** What the chats' search answers with, one after the other; the last one stays. */
  chats: { id: string; title: string; type: string }[][]
  /** What the next call of a method refuses with. */
  refuse: Partial<Record<'find' | 'PUT' | 'PATCH' | 'DELETE' | 'test', Answer>>
  /** The connection cannot be read, however often it is asked for. */
  unreadable: boolean
  tls: View
  calls: { what: string; body: Record<string, unknown> | null; url: string }[]
}

async function open(page: Page, changes: Partial<World> = {}, { lang = 'en', origin = '' } = {}): Promise<World> {
  const w: World = {
    view: { connected: false, managers: 3, sender: 'alpha-node' }, cluster: true, chats: [[]], refuse: {}, unreadable: false,
    tls: { enabled: false, managed: false }, calls: [], ...changes,
  }
  await page.addInitScript((lng) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', lng)
  }, lang)
  const body = (req: Request) => (req.postData() ? req.postDataJSON() as Record<string, unknown> : null)
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const at = url.pathname.replace('/api/v1', '')
    const say = (data: unknown) => route.fulfill({ json: { success: true, data } })
    const no = ({ status = 400, code = 'ALERT_CONNECTION_REFUSED', reason, bot, message = 'refused' }: Answer) =>
      route.fulfill({ status, json: { success: false, error: { code, message, details: reason ? { reason, ...(bot ? { bot } : {}) } : undefined } } })
    const refused = (what: keyof World['refuse']) => {
      const why = w.refuse[what]
      delete w.refuse[what]
      return why
    }

    if (at.startsWith('/alerts/connection')) {
      const what = at.endsWith('/telegram') ? 'find' : at.endsWith('/test') ? 'test' : req.method()
      w.calls.push({ what, body: body(req), url: url.search })
      if (what === 'GET') return w.unreadable ? no({ status: 500, code: 'INTERNAL_ERROR', message: 'database is locked' }) : say(w.view)
      const why = refused(what as keyof World['refuse'])
      if (why) return no(why)
      const sent = body(req) ?? {}
      switch (what) {
        case 'find': return say({ bot: 'alpha_alerts_bot', chats: w.chats.length > 1 ? w.chats.shift() : w.chats[0] })
        case 'PUT':
          w.view = {
            ...connected, kind: sent.kind, name: sent.kind === 'telegram' ? 'alpha_alerts_bot' : '',
            chat: sent.kind === 'telegram' ? sent.chat_title || sent.chat_id : '', base_url: sent.base_url, lang: sent.lang, off: sent.off,
            done_after_min: sent.done_after_min, last_sent_at: new Date().toISOString(), managers: w.view.managers, sender: w.view.sender,
          }
          return say(w.view)
        case 'PATCH':
          w.view = { ...w.view, ...sent }
          if (typeof sent.base_url === 'string') w.view.base_url = sent.base_url.replace(/\/$/, '')
          return say(w.view)
        case 'DELETE': w.view = { connected: false, managers: w.view.managers, sender: w.view.sender }; return say(w.view)
        default: w.view = { ...w.view, last_sent_at: new Date().toISOString(), failure: null }; return say(w.view)
      }
    }
    if (at === '/system/tls') return say(w.tls)
    if (at === '/auth/setup-status') return say({ setup_required: false })
    if (at === '/cluster/status') return say(w.cluster ? { enabled: true, name: 'lab', node_count: 1, leader_id: 'n-a', local_id: 'n-a', is_leader: true } : { enabled: false })
    if (at === '/cluster/nodes') return say({ nodes: servers })
    if (at === '/cluster/overview') return say({ name: 'lab', node_count: 1, leader_id: 'n-a', nodes: servers, metrics: [] })
    if (at === '/alerts/channels' || at === '/alerts/rules') return say([])
    return say({})
  })
  await page.goto(`${origin}/settings?tab=alerts`)
  await expect(page.getByRole('region', { name: lang === 'ko' ? ko.settings.alerts.connection.title : words.title })).toBeVisible({ timeout: 20_000 })
  return w
}

const card = (page: Page) => page.getByRole('region', { name: words.title }).or(page.getByRole('region', { name: ko.settings.alerts.connection.title }))
const find = (page: Page) => card(page).getByRole('button', { name: words.check, exact: true })
const sent = (w: World, what: string) => w.calls.filter((c) => c.what === what)

test.describe('connecting Telegram', () => {
  test('goes from a token to a message, and saves only then', async ({ page }) => {
    // The first look finds nobody; then the operator writes to the bot.
    const w = await open(page, { chats: [[], [{ id: '-100123', title: 'Server alerts', type: 'supergroup' }]] })
    await expect(card(page).getByText(words.shared)).toBeVisible()

    const token = card(page).getByLabel(words.token.label)
    await expect(token).toHaveAttribute('type', 'password')
    await token.fill(`  ${TOKEN}\n`.trim())
    await find(page).click()

    await expect(card(page).getByText('Bot @alpha_alerts_bot')).toBeVisible()
    await expect(card(page).getByRole('link', { name: words.chat.open })).toHaveAttribute('href', 'https://t.me/alpha_alerts_bot')
    await expect(card(page).getByText(words.chat.waiting)).toBeVisible()
    // Nothing is pressed here: the chat is found while the operator is in Telegram.
    await expect(card(page).getByText('Chat: Server alerts')).toBeVisible({ timeout: 10_000 })

    // What goes out is shown before anything does, a folder's name included.
    await expect(card(page).getByText(words.send.example)).toBeVisible()
    await expect(card(page).getByText('api-server')).toBeVisible()
    await expect(card(page).getByText(words.send.privacy)).toBeVisible()
    expect(sent(w, 'PUT')).toEqual([])
    const address = card(page).getByLabel(words.send.address)
    await expect(address).toHaveValue(new URL(page.url()).origin)
    await address.fill('https://192.0.2.10:3628')

    await card(page).getByRole('button', { name: words.send.button }).click()
    await expect(card(page).getByText(words.open.title)).toBeVisible()
    expect(sent(w, 'PUT').map((c) => c.body)).toEqual([{
      kind: 'telegram', bot_token: TOKEN, chat_id: '-100123', chat_title: 'Server alerts', url: '',
      base_url: 'https://192.0.2.10:3628', lang: 'en', off: [], done_after_min: 10,
    }])
    // The connection is every server's: no address of it names one.
    expect(w.calls.map((c) => c.url)).toEqual(w.calls.map(() => ''))
    // The token is nowhere on the page any more, and not in the browser's storage.
    expect(await page.evaluate((secret) => [document.documentElement.outerHTML, JSON.stringify(localStorage), JSON.stringify(sessionStorage)]
      .concat([...document.querySelectorAll('input')].map((i) => i.value)).some((s) => s.includes(secret)), TOKEN)).toBe(false)
  })

  test('several chats are a choice, and one chosen can be taken back', async ({ page }) => {
    const w = await open(page, { chats: [[{ id: '1', title: 'Kim', type: 'private' }, { id: '-2', title: 'Ops', type: 'group' }]] })
    await card(page).getByLabel(words.token.label).fill(TOKEN)
    await find(page).click()
    await card(page).getByRole('button', { name: 'Kim' }).click()
    await expect(card(page).getByRole('button', { name: words.send.button })).toBeVisible()
    await card(page).getByRole('listitem').filter({ hasText: 'Chat: Kim' }).getByRole('button', { name: words.edit }).click()
    await card(page).getByRole('button', { name: 'Ops' }).click()
    await card(page).getByRole('button', { name: words.send.button }).click()
    await expect.poll(() => sent(w, 'PUT').map((c) => c.body?.chat_id)).toEqual(['-2'])
  })

  test('a bot another program reads goes on with a chat ID', async ({ page }) => {
    const w = await open(page, { refuse: { find: { reason: 'busy', bot: 'alpha_alerts_bot' } } })
    await card(page).getByLabel(words.token.label).fill(TOKEN)
    await find(page).click()
    await expect(card(page).getByText(words.reason.busy)).toBeVisible()
    await expect(card(page).getByText('Bot @alpha_alerts_bot')).toBeVisible()
    await card(page).getByLabel(words.chat.id).fill('-100777')
    await card(page).getByRole('button', { name: words.chat.use }).click()
    await card(page).getByRole('button', { name: words.send.button }).click()
    await expect.poll(() => sent(w, 'PUT').map((c) => [c.body?.bot_token, c.body?.chat_id])).toEqual([[TOKEN, '-100777']])
  })

  test('a refusal stands at the step it is put right in', async ({ page }) => {
    const w = await open(page, { chats: [[{ id: '1', title: 'Kim', type: 'private' }]], refuse: { find: { reason: 'token' } } })
    const step = (title: string) => card(page).getByRole('listitem').filter({ hasText: title })
    await find(page).click()
    await expect(step(words.token.step).getByText(words.token.missing)).toBeVisible()
    await expect(card(page).getByLabel(words.token.label)).toBeFocused()
    expect(sent(w, 'find')).toEqual([])

    await card(page).getByLabel(words.token.label).fill(TOKEN)
    await find(page).click()
    await expect(step(words.token.step).getByText(words.reason.token)).toBeVisible()
    await expect(card(page).getByLabel(words.token.label)).toHaveAttribute('aria-invalid', 'true')

    await find(page).click()
    const send = card(page).getByRole('button', { name: words.send.button })
    for (const [answer, at, text] of [
      [{ reason: 'link' }, words.send.step, words.reason.link],
      [{ status: 502, code: 'ALERT_CONNECTION_UNREACHABLE', reason: 'network' }, words.send.step, words.reason.network.replace('{{service}}', 'Telegram').replace('{{server}}', 'alpha-node')],
      [{ status: 404, code: 'NOT_FOUND' }, words.send.step, words.oldLeader.replace('{{server}}', 'alpha-node')],
      [{ status: 503, code: 'INTERNAL_ERROR' }, words.send.step, words.noLeaderNow],
      [{ reason: 'blocked' }, words.chat.step, words.reason.blocked],
    ] as [Answer, string, string][]) {
      w.refuse.PUT = answer
      await send.click()
      await expect(step(at).getByText(text)).toBeVisible()
    }
    // Refused, nothing was saved.
    expect(w.view.connected).toBe(false)
  })

  test('two minutes without a message end the waiting with what to do', async ({ page }) => {
    await page.clock.install()
    const w = await open(page)
    await card(page).getByLabel(words.token.label).fill(TOKEN)
    await find(page).click()
    await expect(card(page).getByText(words.chat.waiting)).toBeVisible()
    for (let i = 0; i < 45; i++) {
      await page.clock.runFor(3_000)
      await page.evaluate(() => new Promise((done) => queueMicrotask(() => done(null))))
    }
    await expect(card(page).getByText(words.chat.notFound)).toBeVisible()
    const looks = sent(w, 'find').length
    await page.clock.runFor(60_000)
    expect(sent(w, 'find').length).toBe(looks)
    await card(page).getByRole('button', { name: words.chat.look }).click()
    await expect(card(page).getByText(words.chat.waiting)).toBeVisible()
  })
})

test('Discord takes one address', async ({ page }) => {
  const w = await open(page, { refuse: { PUT: { reason: 'url' } } })
  await card(page).getByRole('radio', { name: 'Discord' }).check({ force: true })
  const send = card(page).getByRole('button', { name: words.send.button })
  await send.click()
  await expect(card(page).getByText(words.url.missing)).toBeVisible()
  const url = card(page).getByLabel(words.url.label)
  await expect(url).toBeFocused()
  await expect(url).toHaveAttribute('type', 'password')
  await url.fill('https://discord.com/api/webhooks/1/fixture')
  await send.click()
  await expect(card(page).getByText(words.reason.url)).toBeVisible()
  await send.click()
  await expect(card(page).getByText(words.open.title)).toBeVisible()
  expect(sent(w, 'PUT').at(-1)?.body).toMatchObject({ kind: 'discord', url: 'https://discord.com/api/webhooks/1/fixture', bot_token: '', chat_id: '' })
})

test.describe('connected', () => {
  test('says where it goes, who sends and when it last did', async ({ page }) => {
    await open(page, { view: connected })
    await expect(card(page).getByText('Telegram · Server alerts')).toBeVisible()
    for (const text of ['Bot @alpha_alerts_bot', 'alpha-node', 'Zz9q']) await expect(card(page).getByText(text, { exact: true })).toBeVisible()
    await expect(card(page).getByText('With 2 of the 3 managers off at once', { exact: false })).toBeVisible()
    // Nothing of the way there is left once it is made.
    await expect(card(page).getByText(words.open.title)).toHaveCount(0)
  })

  test('a switch leaves alone what it is not about, and the last of several wins', async ({ page }) => {
    const w = await open(page, { view: { ...connected, off: ['gpu_hot'] } })
    const disks = card(page).getByRole('switch', { name: words.kinds.disks })
    const done = card(page).getByRole('switch', { name: words.kinds.sessionDone })
    await expect(disks).toBeChecked()
    await disks.click()
    await expect(disks).not.toBeChecked()
    await done.click()
    await expect(card(page).getByRole('radiogroup', { name: words.kinds.doneAfter })).toHaveCount(0)
    await disks.click()
    await expect.poll(() => sent(w, 'PATCH').map((c) => c.body?.off)).toEqual([
      ['gpu_hot', 'disk_full', 'raid_degraded', 'share_down'],
      ['gpu_hot', 'disk_full', 'raid_degraded', 'share_down', 'session_done'],
      ['gpu_hot', 'session_done'],
    ])
    await expect(disks).toBeChecked()
    await expect(done).not.toBeChecked()

    await done.click()
    await card(page).getByRole('radio', { name: '30 min' }).check({ force: true })
    await card(page).getByRole('radio', { name: '한국어' }).check({ force: true })
    await expect.poll(() => sent(w, 'PATCH').slice(4).map((c) => c.body)).toEqual([{ done_after_min: 30 }, { lang: 'ko' }])
  })

  test('a change that could not be saved is taken back, with the reason', async ({ page }) => {
    const w = await open(page, { view: connected, refuse: { PATCH: { status: 503, code: 'INTERNAL_ERROR' } } })
    const disks = card(page).getByRole('switch', { name: words.kinds.disks })
    await disks.click()
    await expect(page.getByText(words.noLeaderNow)).toBeVisible()
    await expect(disks).toBeChecked()
    expect(w.view.off).toEqual([])
  })

  test('the address of the links is changed in place', async ({ page }) => {
    const w = await open(page, { view: connected, refuse: { PATCH: { reason: 'link' } } })
    const address = card(page).getByLabel(words.send.address)
    await expect(card(page).getByRole('button', { name: 'Save' })).toHaveCount(0)
    await address.fill('http://localhost:3628')
    await expect(card(page).getByText(words.send.addressOnlyHere)).toBeVisible()
    await address.fill('https://192.0.2.10:3628/home')
    await card(page).getByRole('button', { name: 'Save' }).click()
    await expect(card(page).getByText(words.reason.link)).toBeVisible()
    await address.fill('https://panel.example.com')
    await card(page).getByRole('button', { name: 'Save' }).click()
    await expect.poll(() => w.view.base_url).toBe('https://panel.example.com')
    await expect(card(page).getByRole('button', { name: 'Save' })).toHaveCount(0)
    // The server takes it without the slash: that is no change, and no saving without an end.
    await address.fill('https://panel.example.com/')
    await card(page).getByRole('button', { name: 'Save' }).click()
    await expect(address).toHaveValue('https://panel.example.com')
    await expect(card(page).getByRole('button', { name: 'Save' })).toHaveCount(0)

    // Without one there are no links, and nothing is said of them.
    await expect(card(page).getByText(words.limits.links)).toBeVisible()
    await address.fill('')
    await card(page).getByRole('button', { name: 'Save' }).click()
    await expect(card(page).getByText(words.limits.links)).toHaveCount(0)
    await expect(card(page).getByText(words.open.trouble)).toHaveCount(0)
  })

  test('says why nothing goes out, and that nobody sends without a leader', async ({ page }) => {
    await open(page, { view: { ...connected, sender: '', failure: { reason: 'blocked', since: new Date(Date.now() - 3_600_000).toISOString() } } })
    await expect(card(page).getByRole('alert').filter({ hasText: words.reason.blocked })).toBeVisible()
    await expect(card(page).getByText(words.view.noLeader)).toBeVisible()
  })

  test('a leader that does not send is named, not left to look like silence', async ({ page }) => {
    await open(page, { view: { ...connected, sender: '', leader: 'beta-node' } })
    await expect(card(page).getByText(words.view.idleLeader.replace('{{server}}', 'beta-node'))).toBeVisible()
    await expect(card(page).getByText(words.view.noLeader)).toHaveCount(0)
  })

  test('a test message is asked for, and refused with its reason', async ({ page }) => {
    const w = await open(page, { view: { ...connected, failure: { reason: 'network', since: '2026-12-25T00:00:00Z' } }, refuse: { test: { reason: 'blocked' } } })
    const again = card(page).getByRole('button', { name: words.view.test })
    await again.click()
    await expect(page.locator('[data-sonner-toast]').getByText(words.reason.blocked)).toBeVisible()
    await again.click()
    await expect(page.locator('[data-sonner-toast]').getByText(words.view.tested)).toBeVisible()
    await expect(card(page).getByRole('alert')).toHaveCount(0)
    expect(sent(w, 'test')).toHaveLength(2)
  })

  test('is cut after a question, and offers to connect again', async ({ page }) => {
    const w = await open(page, { view: connected })
    await card(page).getByRole('button', { name: words.view.cut }).click()
    const dialog = page.getByRole('dialog', { name: words.view.cutTitle })
    await expect(dialog.getByText(words.view.cutBody)).toBeVisible()
    await dialog.getByRole('button', { name: words.view.cut }).click()
    await expect(card(page).getByLabel(words.token.label)).toBeVisible()
    expect(sent(w, 'DELETE')).toHaveLength(1)
  })

  test('one that somebody else has cut is read again', async ({ page }) => {
    const w = await open(page, { view: connected, refuse: { test: { status: 409, code: 'ALERT_NOT_CONNECTED' } } })
    await expect(card(page).getByText('Telegram · Server alerts')).toBeVisible()
    w.view = { connected: false, managers: 3, sender: 'alpha-node' }
    await card(page).getByRole('button', { name: words.view.test }).click()
    await expect(card(page).getByLabel(words.token.label)).toBeVisible()
  })

  test('another place takes over its settings, and its token can stay', async ({ page }) => {
    const w = await open(page, { view: { ...connected, lang: 'ko', off: ['disk_full'], done_after_min: 30 }, chats: [[{ id: '-9', title: 'Night shift', type: 'group' }]] })
    await card(page).getByRole('button', { name: words.view.change }).click()
    await card(page).getByRole('button', { name: words.token.keep.replace('{{tail}}', 'Zz9q') }).click()
    await expect(card(page).getByText('Chat: Night shift')).toBeVisible()
    // The example is in the words the message will have.
    await expect(card(page).getByText('승인을 기다려요')).toBeVisible()
    await card(page).getByRole('button', { name: words.send.button }).click()
    await expect(card(page).getByText(words.open.title)).toBeVisible()
    expect(sent(w, 'find')[0].body).toEqual({ bot_token: '' })
    expect(sent(w, 'PUT')[0].body).toMatchObject({ bot_token: '', chat_id: '-9', lang: 'ko', off: ['disk_full'], done_after_min: 30, base_url: 'https://192.0.2.10:3628' })
  })

  test('a connection that cannot be read is no reason to make another', async ({ page }) => {
    const w = await open(page, { view: connected, unreadable: true })
    await expect(card(page).getByText(words.loadFailed)).toBeVisible()
    await expect(card(page).getByLabel(words.token.label)).toHaveCount(0)
    w.unreadable = false
    await card(page).getByRole('button', { name: 'Retry' }).click()
    await expect(card(page).getByText('Telegram · Server alerts')).toBeVisible()
  })
})

test('a panel on its own is told what it cannot tell, and not of servers', async ({ page }) => {
  await open(page, { cluster: false, view: { ...connected, managers: 1, sender: 'alpha-node' } })
  await expect(card(page).getByText(words.limits.oneServer)).toBeVisible()
  await expect(card(page).getByText(words.shared)).toHaveCount(0)
  await expect(card(page).getByRole('switch', { name: words.kinds.servers })).toHaveCount(0)
  await expect(card(page).getByRole('switch', { name: words.kinds.containers })).toBeVisible()
})

test.describe('on the phone the message comes to', () => {
  test.use({ viewport: { width: 360, height: 740 }, hasTouch: true, userAgent: 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36' })

  test("a link that does not open leads to the panel's certificate, for this phone", async ({ page, baseURL }) => {
    const origin = await servedOverHttps(page, baseURL!)
    const w = await open(page, { chats: [[{ id: '1', title: 'Kim', type: 'private' }]], tls: { enabled: true, managed: true } }, { origin })
    await page.route('**/system/tls/ca.crt*', (route) => route.fulfill({ contentType: 'application/x-x509-ca-cert', body: 'fixture' }))
    await card(page).getByLabel(words.token.label).fill(TOKEN)
    await find(page).tap()
    await card(page).getByRole('button', { name: words.send.button }).tap()
    await card(page).getByRole('button', { name: words.open.fails }).tap()
    expect(w.view.base_url).toBe(origin)
    await expect(card(page).getByText(words.open.signIn)).toBeVisible()
    await expect(card(page).getByText(words.open.reach.replace('{{address}}', origin))).toBeVisible()
    // What to do with the file, on this device; the others' ways are folded.
    await expect(card(page).getByText(en.certificate.android.steps)).toBeVisible()
    await expect(card(page).getByText(en.certificate.windows.steps)).toBeHidden()
    const file = page.waitForEvent('download')
    await card(page).getByRole('button', { name: en.certificate.get }).tap()
    expect((await file).suggestedFilename()).toBe('sfpanel-ca.crt')

    await card(page).getByRole('button', { name: words.open.works }).tap()
    await expect(card(page).getByText(words.open.title)).toHaveCount(0)
  })

  test('a panel over http has no certificate to speak of', async ({ page }) => {
    await open(page, { view: { ...connected, base_url: 'http://192.0.2.10:3628' }, tls: { enabled: false, managed: false } })
    await card(page).getByText(words.open.trouble).tap()
    await expect(card(page).getByText(words.open.signIn)).toBeVisible()
    await expect(card(page).getByText(words.open.certificate)).toHaveCount(0)
    await expect(card(page).getByText(words.open.certificateElsewhere)).toHaveCount(0)
  })

  test('another manager’s address sends to that server for its certificate', async ({ page }) => {
    await open(page, { view: { ...connected, base_url: 'https://192.0.2.77:3628' } })
    await card(page).getByText(words.open.trouble).tap()
    await expect(card(page).getByText(words.open.certificateElsewhere)).toBeVisible()
  })
})

for (const [lang, width] of [['ko', 360], ['en', 320]] as const) {
  test(`fits a phone of ${width}px in ${lang}, connecting and connected`, async ({ page }) => {
    await page.setViewportSize({ width, height: 740 })
    const wide = () => page.locator('main').evaluate((main) => main.scrollWidth - main.clientWidth)
    const w = await open(page, { chats: [[{ id: '-100123456789', title: 'A chat with a rather long name, for alerts of all the servers', type: 'supergroup' }, { id: '2', title: '', type: 'private' }]] }, { lang })
    const field = card(page).locator('input[type=password]')
    await expect(field).toBeVisible()
    expect(await wide()).toBe(0)
    await field.fill(TOKEN)
    await card(page).locator('form').getByRole('button').last().click()
    await card(page).getByRole('button', { name: /A chat with/ }).click()
    await expect(card(page).locator('figure')).toBeVisible()
    expect(await wide()).toBe(0)
    await card(page).locator('form').getByRole('button').last().click()
    await expect(card(page).getByRole('switch').first()).toBeVisible()
    expect(await wide()).toBe(0)
    expect(w.view.connected).toBe(true)
  })
}
