import { beforeAll, describe, expect, it } from 'vitest'
import i18next, { type TFunction } from 'i18next'
import ko from '@/i18n/locales/ko.json'
import en from '@/i18n/locales/en.json'
import links from '../../../internal/notify/testdata/links.json'
import type { AttentionData, AttentionItem, AttentionReport, AttentionSession } from '@/types/api'
import { navOwner } from './navigation'
import { SETTINGS_TABS, settingsTab } from './settingsTabs'
import {
  coverage, fleetAside, fleetProblems, fleetSessions, fleetSuggestions, guessingText, headline, linePath, lineText, noSessionsText,
  problemPath, problemText, sayings, serverState, serverText, sessionPath, sessionsUnreadText, sessionText, sourcesText, suggestionText, whereText,
  type AttentionServer,
} from './attention'

let tk: TFunction
let te: TFunction
beforeAll(async () => {
  const make = async (lng: string) => {
    const i18n = i18next.createInstance()
    await i18n.init({ lng, resources: { ko: { translation: ko }, en: { translation: en } }, interpolation: { escapeValue: false } })
    return i18n.t
  }
  tk = await make('ko')
  te = await make('en')
})

// The kinds a server sends (internal/notify), written out: a kind added there
// without words or a link here is one the operator cannot read or follow.
const PROBLEMS = [
  'server_offline', 'alerts_failing', 'raid_degraded', 'disk_full', 'share_down', 'container_restarting', 'container_unhealthy',
  'container_failed', 'service_failed', 'backup_failed', 'cert_expiring', 'server_unread',
]
const SUGGESTIONS = ['no_alerts', 'no_2fa', 'no_backup', 'updates', 'reboot_required', 'firewall_off']

const T0 = Date.parse('2026-12-24T13:00:00Z')
const HOUR = 60
const AN_HOUR_AGO = T0 - HOUR * 60_000
/** A moment some minutes before T0, by a clock that is `ahead` minutes fast. */
const ago = (minutes: number, ahead = 0) => new Date(T0 + (ahead - minutes) * 60_000).toISOString()

const item = (kind: string, over: Partial<AttentionItem> = {}): AttentionItem => ({
  id: `${kind}/${over.subject ?? ''}`, kind, subject: '', since: ago(5), level: 'problem', data: {}, ...over,
})
const session = (id: string, reason: string, minutes = 5): AttentionSession => ({ id, title: id, tool: 'claude', reason, since: ago(minutes), worked_s: 600 })
const report = (over: Partial<AttentionReport> = {}): AttentionReport => ({
  now: ago(0), problems: [], suggestions: [], dismissed: [], sessions: [], working: 0, guessing: 0, muted: [], unread: [], ...over,
})
const ready = (id: string, over: Partial<AttentionReport> = {}, at = T0): AttentionServer => ({ id, name: id, load: { phase: 'ready', report: report(over), at, lag: 0 } })
const failing = (id: string, over: Partial<AttentionServer> = {}): AttentionServer => ({ id, name: id, load: { phase: 'error', error: 'no answer' }, ...over })
const old = (id: string): AttentionServer => ({ id, name: id, load: { phase: 'old' } })
const waiting = (id: string): AttentionServer => ({ id, name: id, load: undefined })

describe('where an item leads', () => {
  // One table, read by the panel's messages (Go) and by this page.
  it.each(links)('$kind $subject $session on "$node" opens $path', ({ kind, subject, data, session, node, path }) => {
    expect(session ? sessionPath(session, node) : problemPath({ kind, subject, data: data as AttentionData }, node)).toBe(path)
  })

  it('has a line in the table for every kind there is', () => {
    const listed = new Set(links.map((c) => c.kind))
    expect([...PROBLEMS, ...SUGGESTIONS, 'session_asks', 'session_done'].filter((kind) => !listed.has(kind))).toEqual([])
  })

  it('is a page of the panel, and a settings tab that exists', () => {
    const lost = links.filter(({ path }) => {
      const url = new URL(path, 'http://x')
      const tab = url.searchParams.get('tab')
      const settings = url.pathname === '/settings' && tab !== null
      return navOwner(url.pathname) === null || (settings && (!(SETTINGS_TABS as readonly string[]).includes(tab) || settingsTab(url.search) !== tab))
    })
    expect(lost.map((c) => c.path)).toEqual([])
  })

  it('is the server itself for a kind a newer server sends', () => {
    expect(problemPath(item('quota_exceeded', { subject: 'x' }), 'n-2')).toBe('/dashboard?node=n-2')
    expect(problemPath(item('quota_exceeded'))).toBe('/dashboard')
  })
})

describe('what an item says', () => {
  const words = (kind: string, data: AttentionData = {}) => [tk, te].map((t) => problemText({ kind, data }, ago(0), t))

  it('has words of its own for every kind, in both languages, and neutral ones for a kind not known', () => {
    const [neutralKo, neutralEn] = words('quota_exceeded')
    expect(neutralKo).toEqual({ title: '확인이 필요해요', detail: '' })
    expect(neutralEn).toEqual({ title: 'Needs a look', detail: '' })
    for (const kind of [...PROBLEMS, ...SUGGESTIONS]) {
      const said = words(kind).map((w) => w.title)
      // A key without an entry reads as the key.
      expect(said.filter((s) => s === neutralKo.title || s === neutralEn.title || /home\.|\{\{/.test(s)), kind).toEqual([])
    }
  })

  it('says how a container ended', () => {
    const said = (data: AttentionData) => problemText({ kind: 'container_failed', data }, ago(0), tk)
    expect(said({ code: 255 })).toEqual({ title: '컨테이너가 비정상 종료했어요', detail: '종료 코드 255' })
    expect(said({ code: 137, oom: true })).toEqual({ title: '컨테이너가 메모리 부족으로 종료됐어요', detail: '' })
    expect(said({ code: 128, start_failed: true })).toEqual({ title: '컨테이너가 시작하지 못했어요', detail: '' })
    expect(said({ state: 'dead' })).toEqual({ title: '컨테이너가 dead 상태로 남아 있어요', detail: '' })
    // Exit code 0 is a code: a loop of clean exits is still a loop.
    expect(problemText({ kind: 'service_failed', data: { code: 0 } }, ago(0), tk).detail).toBe('종료 코드 0')
  })

  it('tells a pool from a mount and an array, and a drive that is silent from one that is not mounted', () => {
    const title = (kind: string, data: AttentionData) => problemText({ kind, data }, ago(0), tk).title
    expect(title('disk_full', { percent: 91.4 })).toBe('디스크가 91% 찼어요')
    expect(title('disk_full', { percent: 97, pool: true })).toBe('ZFS 풀이 97% 찼어요')
    expect(title('raid_degraded', {})).toBe('RAID에서 디스크가 빠졌어요')
    expect(problemText({ kind: 'raid_degraded', data: { pool: true, state: 'degraded' } }, ago(0), tk)).toEqual({ title: 'ZFS 풀이 정상이 아니에요', detail: '상태 degraded' })
    expect(title('share_down', { state: 'silent' })).toBe('네트워크 드라이브가 응답하지 않아요')
    expect(title('share_down', { state: 'unmounted' })).toBe('네트워크 드라이브가 마운트되지 않았어요')
  })

  // Hidden for good, an item keeps its kind and its name and nothing else.
  it('makes a sentence without the numbers', () => {
    expect(words('disk_full').map((w) => w.title)).toEqual(['디스크가 찼어요', 'The disk is full'])
    expect(words('updates').map((w) => w.title)).toEqual(['업데이트 설치하기', 'Install updates'])
    expect(words('cert_expiring').map((w) => w.title)).toEqual(['HTTPS 인증서가 곧 만료돼요', 'The HTTPS certificate expires soon'])
    expect(problemText({ kind: 'disk_full' }, ago(0), tk).title).toBe('디스크가 찼어요')
  })

  it("counts a certificate's days by the server's clock, not by this browser's", () => {
    const at = (hours: number, over: AttentionData = {}) => problemText({ kind: 'cert_expiring', data: { not_after: ago(-hours * HOUR), ...over } }, ago(0), tk)
    expect(at(10 * 24 + 1).title).toBe('HTTPS 인증서가 10일 뒤에 만료돼요')
    expect(at(23).title).toBe('HTTPS 인증서가 하루 안에 만료돼요')
    expect(at(-1).title).toBe('HTTPS 인증서가 만료됐어요')
    expect(at(48, { restart_panel: true }).detail).toBe('패널을 다시 시작하면 새 인증서를 써요')
    // A server a year behind: the same certificate is a year further off there.
    expect(problemText({ kind: 'cert_expiring', data: { not_after: ago(-24 * HOUR) } }, ago(365 * 24 * HOUR), te).title).toBe('The HTTPS certificate expires in 366 days')
  })

  it('says why a session waits, and to look at one that waits for a reason not known', () => {
    const say = (reason: string, trailing?: boolean) => sessionText({ reason, trailing }, tk)
    expect(['permission', 'question', 'error', 'attention', 'done'].map((r) => say(r)))
      .toEqual(['승인을 기다려요', '답을 기다려요', '오류로 멈췄어요', '확인해 주세요', '끝났어요'])
    expect(say('done', true)).toBe('끝났어요, 뒤에서 도는 작업이 있어요')
    expect(say('handover')).toBe('확인해 주세요')
  })
})

describe('the problems of all servers', () => {
  const kinds = (servers: AttentionServer[]) => fleetProblems(servers).map((l) => l.item.kind)

  it('come worst first, whatever server they are on and in whatever order it sent them', () => {
    const at = (kind: string) => item(kind)
    expect(kinds([
      ready('a', { problems: [at('cert_expiring'), at('service_failed'), at('disk_full'), at('quota_exceeded'), at('container_failed')] }),
      failing('b', { silent: { since: ago(9), dismissed: false } }),
      ready('c', { problems: [at('backup_failed'), at('share_down'), at('container_restarting'), at('raid_degraded'), at('alerts_failing')] }),
    ])).toEqual([
      'server_offline', 'alerts_failing', 'raid_degraded', 'disk_full', 'share_down', 'container_restarting', 'container_failed',
      'service_failed', 'backup_failed', 'cert_expiring', 'quota_exceeded',
    ])
  })

  it('of one sort come newest first; a loop and a failing health check are one sort', () => {
    const lines = fleetProblems([
      ready('a', { problems: [item('container_restarting', { subject: 'old', since: ago(50) }), item('container_unhealthy', { subject: 'new', since: ago(3) })] }),
      ready('b', { problems: [item('container_restarting', { subject: 'mid', since: ago(20) })] }),
    ])
    expect(lines.map((l) => l.item.subject)).toEqual(['new', 'mid', 'old'])
  })

  // b's clock is an hour fast: by what it wrote its item began 58 minutes from now.
  it('are as old as their own server says, whatever its clock', () => {
    const fast = { id: 'b', name: 'b', load: { phase: 'ready' as const, at: T0, lag: -HOUR * 60_000, report: report({ now: ago(0, HOUR), problems: [item('container_failed', { subject: 'two', since: ago(2, HOUR) })] }) } }
    const lines = fleetProblems([ready('a', { problems: [item('container_failed', { subject: 'one', since: ago(1) })] }), fast])
    expect(lines.map((l) => [l.item.subject, l.began])).toEqual([['one', T0 - 60_000], ['two', T0 - 120_000]])
  })

  it('that began at no known moment have no age', () => {
    expect(fleetProblems([ready('a', { problems: [item('disk_full', { since: '' })] })])[0].began).toBeNull()
    expect(fleetProblems([failing('a', { silent: { since: '0001-01-01T00:00:00Z', dismissed: false } })])[0].began).toBeNull()
  })

  it('name the server each is on, and stay told apart when two servers have the same one', () => {
    const lines = fleetProblems([ready('a', { problems: [item('backup_failed')] }), ready('b', { problems: [item('backup_failed')] })])
    expect(lines.map((l) => l.server)).toEqual([{ id: 'a', name: 'a' }, { id: 'b', name: 'b' }])
    expect(new Set(lines.map((l) => l.key)).size).toBe(2)
  })

  // The alert connection is one for the cluster and every manager answers for
  // it: three lines and a count of three for one thing that is wrong.
  it('that all managers say of what they share are one line, put aside on every one of them', () => {
    const failing = (minutes: number) => item('alerts_failing', { since: ago(minutes) })
    const lines = fleetProblems([ready('a', { problems: [failing(90)] }), ready('b', { problems: [failing(95), item('backup_failed')] }), ready('c', { problems: [failing(85)] })])
    expect(lines.map((l) => [l.item.kind, sayings(l).map((s) => s.server.id).sort()])).toEqual([['alerts_failing', ['a', 'b', 'c']], ['backup_failed', ['b']]])
    // It names none of them, in its words or in its link: it is about no one server.
    expect(lines.map((l) => [whereText(l), linePath(l)])).toEqual([[[], '/settings?tab=alerts'], [['b'], '/settings?tab=system&node=b']])
  })

  it('say what they are about and on which server, each once', () => {
    const [off, disk] = fleetProblems([failing('a', { name: 'alpha-node', silent: { since: ago(9), dismissed: false } }), ready('b', { problems: [item('disk_full', { subject: '/data' })] })])
    expect(whereText(off)).toEqual(['alpha-node'])
    expect(whereText(disk)).toEqual(['/data', 'b'])
    // On the page of one server.
    expect(whereText(disk, false)).toEqual(['/data'])
  })
})

// The leader hears nothing from a server; the page asks it all the same. A
// server that answers is not off, whatever the leader has heard.
describe('a server the leader hears nothing from', () => {
  const silent = { since: ago(9), dismissed: false }
  const offline = (server: AttentionServer) => fleetProblems([server]).filter((l) => l.item.kind === 'server_offline')

  it('is a line while it does not answer here either', () => {
    expect(offline(failing('a', { name: 'alpha-node', silent }))).toMatchObject([{ server: { id: 'a', name: 'alpha-node' }, item: { subject: 'alpha-node', level: 'problem' }, began: T0 - 9 * 60_000 }])
    expect(offline({ ...waiting('a'), silent })).toHaveLength(1)
    expect(offline({ ...ready('a'), silent, load: { phase: 'ready', report: report(), at: T0, lag: 0, refreshError: 'timeout' } })).toHaveLength(1)
  })

  it('is none once it answers, though it be to say it is too old a panel', () => {
    expect(offline({ ...ready('a'), silent })).toEqual([])
    expect(offline({ ...old('a'), silent })).toEqual([])
  })

  it('put aside is with what was put aside, and a line no more', () => {
    const server = failing('a', { silent: { ...silent, dismissed: true } })
    expect(offline(server)).toEqual([])
    expect(fleetAside([server]).dismissed.map((l) => l.item.kind)).toEqual(['server_offline'])
  })
})

describe('the sessions of all servers', () => {
  it('come in the order they need the operator, the newest first; a reason not known counts as one to look at', () => {
    const { waiting: lines } = fleetSessions([
      ready('a', { sessions: [session('done', 'done'), session('handover', 'handover', 9), session('asks', 'question')] }),
      ready('b', { sessions: [session('error', 'error'), session('approve-old', 'permission', 40), session('approve-new', 'permission', 2), session('bell', 'attention', 4)] }),
    ], T0)
    expect(lines.map((l) => l.session.id)).toEqual(['approve-new', 'approve-old', 'asks', 'error', 'bell', 'handover', 'done'])
    expect(lines[0].server).toEqual({ id: 'b', name: 'b' })
  })

  it('at work and only guessed at are counted over all servers', () => {
    expect(fleetSessions([ready('a', { working: 2, guessing: 1 }), ready('b', { working: 1 }), failing('c'), old('d')], T0)).toMatchObject({ waiting: [], working: 3, guessing: 1 })
  })

  // An account whose tmux does not answer is not one without sessions: "none
  // is waiting" is a claim about every server, as "nothing" is.
  it('are not known of a server that could not read them, nor of one that has not said so just now', () => {
    const off = { since: ago(600), dismissed: true }
    const { waiting: lines, unread } = fleetSessions([
      ready('read'), ready('tmux', { unread: ['sessions'], sessions: [session('s', 'done')] }), ready('raid', { unread: ['updates', 'raid'] }),
      waiting('asked'), failing('failed'), old('old'), ready('hour-old', {}, AN_HOUR_AGO),
      { ...ready('kept'), load: { phase: 'ready', report: report(), at: T0, lag: 0, refreshError: 'timeout' } },
      // Of these no answer is expected.
      { ...waiting('new'), joining: true }, failing('put-aside', { silent: off }),
    ], T0)
    expect(unread.map((s) => s.id)).toEqual(['tmux', 'asked', 'failed', 'old', 'hour-old', 'kept'])
    // What it did read is there all the same.
    expect(lines.map((l) => l.session.id)).toEqual(['s'])
  })

  // "None is waiting" is a claim about every server; short of that the line
  // says how far it goes, and does not repeat the numbers of the headline.
  it('are said to be none only when every server has said so', () => {
    const say = (servers: AttentionServer[], list: Parameters<typeof headline>[0]['list'] = 'ready', t = tk) => {
      const { unread } = fleetSessions(servers, T0)
      return noSessionsText({ unread: unread.length, coverage: coverage(servers, T0), list }, t)
    }
    expect(say([ready('a'), ready('b')])).toBe('기다리는 세션이 없어요')
    expect(say([ready('a'), ready('b')], 'ready', te)).toBe('No session is waiting')
    for (const other of [waiting('b'), failing('b'), old('b'), ready('b', { unread: ['sessions'] })]) expect(say([ready('a'), other])).toBe('확인한 서버에는 기다리는 세션이 없어요')
    // Without a list of servers, or beside a cluster that did not start, one was asked.
    for (const list of ['failed', 'noLeader', 'notStarted'] as const) expect(say([ready('a')], list)).toBe('확인한 서버에는 기다리는 세션이 없어요')
    expect(say([waiting('a'), waiting('b')])).toBe('세션을 확인하고 있어요')
    // Who else there is to ask is on its way.
    expect(say([ready('a')], 'loading')).toBe('세션을 확인하고 있어요')
    expect(say([], 'loading')).toBe('세션을 확인하고 있어요')
    expect(say([failing('a'), old('b')])).toBe('기다리는 세션이 있는지 알 수 없어요')
    expect(say([ready('', { unread: ['sessions'] })])).toBe('기다리는 세션이 있는지 알 수 없어요')
  })

  it('that are not known get one line, and none when all are', () => {
    expect(sessionsUnreadText(2, 6, tk)).toBe('서버 2대의 세션을 확인하지 못했어요')
    expect(sessionsUnreadText(1, 6, te)).toBe('The sessions of 1 server could not be checked')
    expect(sessionsUnreadText(2, 6, te)).toBe('The sessions of 2 servers could not be checked')
    expect([tk, te].map((t) => sessionsUnreadText(1, 1, t))).toEqual(['이 서버의 세션을 확인하지 못했어요', "This server's sessions could not be checked"])
    expect(sessionsUnreadText(0, 6, tk)).toBe('')
  })

  it('that are only guessed at get one line, and none when there are none', () => {
    expect(guessingText(3, tk)).toBe('상태를 알 수 없는 세션 3 · 도구를 끝내고 다시 실행하면 보여 줘요')
    expect(guessingText(1, te)).toBe('1 session in an unknown state · Quit its tool and run it again to see it')
    expect(guessingText(0, tk)).toBe('')
  })
})

describe('what is recommended', () => {
  it('is one line per thing, in a fixed order, naming every server it is said of', () => {
    const groups = fleetSuggestions([
      ready('a', { suggestions: [item('firewall_off'), item('updates', { data: { count: 40, security: 2 } }), item('no_alerts')] }),
      ready('b', { suggestions: [item('quota_soon'), item('reboot_required'), item('updates', { data: { count: 15 } }), item('no_backup'), item('no_2fa')] }),
    ])
    expect(groups.map((g) => g.kind)).toEqual(['no_alerts', 'no_2fa', 'no_backup', 'updates', 'reboot_required', 'firewall_off', 'quota_soon'])
    const updates = groups.find((g) => g.kind === 'updates')!
    expect(updates.lines.map((l) => l.server.id)).toEqual(['a', 'b'])
    expect([updates.count, updates.security]).toEqual([55, 2])
  })

  it('says what to do, why, and what the button does', () => {
    expect(suggestionText({ kind: 'updates', count: 55, security: 2 }, tk)).toEqual({ title: '업데이트 55건 설치하기', body: '보안 업데이트가 2건 들어 있어요.', action: '보기' })
    expect(suggestionText({ kind: 'updates', count: 1, security: 0 }, te)).toEqual({ title: 'Install 1 update', body: '', action: 'View' })
    for (const kind of SUGGESTIONS.filter((k) => k !== 'updates')) for (const t of [tk, te]) {
      const said = Object.values(suggestionText({ kind, count: 0, security: 0 }, t))
      expect(said.filter((s) => s === '' || /home\./.test(s)), kind).toEqual([])
    }
    expect(suggestionText({ kind: 'quota_soon', count: 0, security: 0 }, tk)).toEqual({ title: '확인이 필요해요', body: '', action: '보기' })
  })
})

describe('what was put aside', () => {
  it('is listed over all servers, the problems first; what is hidden for good apart', () => {
    const aside = fleetAside([
      ready('a', { dismissed: [item('no_backup'), item('disk_full', { subject: '/data' })], muted: [{ kind: 'container_failed', subject: 'nightly' }] }),
      ready('b', { dismissed: [item('container_failed', { subject: 'web' })] }),
    ])
    expect(aside.dismissed.map((l) => [l.server.id, l.item.kind])).toEqual([['a', 'disk_full'], ['b', 'container_failed'], ['a', 'no_backup']])
    expect(aside.muted).toMatchObject([{ server: { id: 'a', name: 'a' }, item: { kind: 'container_failed', subject: 'nightly' } }])
  })

  // Put aside with one press on every server that recommends it, it is one
  // line here too: "3 put aside" after one press was not what was done.
  it('is one line for a recommendation, however many servers make it; a problem stays one per server', () => {
    const { dismissed, muted } = fleetAside([
      ready('a', { dismissed: [item('no_backup'), item('no_alerts'), item('backup_failed')], muted: [{ kind: 'updates', subject: '' }] }),
      ready('b', { dismissed: [item('no_backup'), item('no_alerts'), item('backup_failed')], muted: [{ kind: 'updates', subject: '' }, { kind: 'container_failed', subject: 'nightly' }] }),
    ])
    expect(dismissed.map((l) => [l.item.kind, whereText(l)])).toEqual([['backup_failed', ['a']], ['backup_failed', ['b']], ['no_alerts', []], ['no_backup', ['a, b']]])
    expect(muted.map((l) => [l.item.kind, whereText(l), sayings(l).length])).toEqual([['updates', ['a, b'], 2], ['container_failed', ['nightly', 'b'], 1]])
  })
})

// One row per server says how it is; the numbers beside it are the leader's.
describe('the state of a server', () => {
  const ago = (at: number) => `${(T0 - at) / 60_000}분 전`
  const say = (server: AttentionServer, t = tk) => {
    const { mark, text, detail } = serverText(serverState(server), ago, t)
    return [mark, text, detail]
  }
  const silent = { since: new Date(T0 - 12 * 60_000).toISOString(), dismissed: false }

  it('is well only when it has said so itself and could read everything', () => {
    expect(say(ready('a'))).toEqual(['online', '정상', ''])
    expect(serverText(serverState(ready('a')), ago, tk).usual).toBe(true)
    expect(say(ready('a', { problems: [item('disk_full'), item('backup_failed')] }))).toEqual(['suspect', '확인할 것 2', ''])
    expect(say(ready('a', { problems: [item('disk_full')] }), te)).toEqual(['suspect', '1 needs attention', ''])
  })

  it('names what it could not read, but not the updates it is still counting', () => {
    expect(say(ready('a', { unread: ['updates'] }))).toEqual(['online', '정상', ''])
    expect(say(ready('a', { unread: ['raid', 'updates', 'sessions'] }))).toEqual(['suspect', '다 읽지 못했어요', '확인하지 못한 것: RAID, 세션'])
    // A server with a problem that could not read everything says both.
    expect(say(ready('a', { problems: [item('disk_full')], unread: ['containers'] }))).toEqual(['suspect', '확인할 것 1', '확인하지 못한 것: 컨테이너'])
  })

  it('of one that does not answer is told by who hears nothing from it, and since when', () => {
    expect(say(failing('a', { silent }))).toEqual(['offline', '응답 없음', '마지막 응답 12분 전'])
    expect(say(failing('a', { silent: { ...silent, since: '0001-01-01T00:00:00Z' } }))).toEqual(['offline', '응답 없음', '응답한 적 없음'])
    // The leader hears it, this page does not: with why, where the panel has words for that.
    expect(say(failing('a'))).toEqual(['suspect', '답하지 않아요', ''])
    expect(say(failing('a', { load: { phase: 'error', error: 'x', why: '시계가 맞는지 확인하세요.' } }))).toEqual(['suspect', '답하지 않아요', '시계가 맞는지 확인하세요.'])
    expect(say({ ...ready('a'), load: { phase: 'ready', report: report({ problems: [item('disk_full')] }), at: T0 - 60_000, lag: 0, refreshError: 'timeout' } })).toEqual(['suspect', '답하지 않아요', '마지막 답 1분 전'])
  })

  it('switched off on purpose is no alarm any more', () => {
    expect(say(failing('a', { silent: { ...silent, dismissed: true } }))).toEqual(['', '응답 없음', '마지막 응답 12분 전'])
  })

  it('that is not known yet is not said to be well', () => {
    expect(say(waiting('a'))).toEqual(['', '확인하고 있어요', ''])
    expect(say(old('a'))).toEqual(['', '업데이트하면 보여요', ''])
    expect(say({ ...waiting('a'), joining: true })).toEqual(['', '참가 중', ''])
  })

  it('has a word for every source there is, and one for a source not known', () => {
    const sources = ['containers', 'services', 'filesystems', 'raid', 'backup', 'certificate', 'updates', 'sessions']
    expect(sourcesText(sources, tk)).toBe('컨테이너, 서비스, 디스크, RAID, 예약 백업, 인증서, 업데이트, 세션')
    for (const t of [tk, te]) expect(sourcesText([...sources, 'quotas', 'shares'], t)).not.toMatch(/home\.|quotas|shares/)
    // Two not known are one word.
    expect(sourcesText(['quotas', 'shares'], tk)).toBe('그 밖의 것')
  })
})

// "Nothing needs attention" is a claim about every server.
describe('the headline', () => {
  const head = (servers: AttentionServer[], over: Partial<Parameters<typeof headline>[0]> = {}, t = tk) =>
    headline({ problems: fleetProblems(servers).length, coverage: coverage(servers, T0), list: 'ready', ...over }, t)
  const say = (...of: Parameters<typeof head>) => head(...of).title
  const others = ['b', 'c', 'd', 'e', 'f'].map((id) => ready(id))

  it('says there is nothing only when every server has said so', () => {
    expect(say([ready('a'), ...others])).toBe('확인할 것이 없어요')
    for (const [why, server] of Object.entries({
      'has not answered yet': waiting('a'),
      'is still being asked': { ...waiting('a'), load: { phase: 'loading' as const } },
      'failed to answer': failing('a'),
      'is too old to say': old('a'),
      'could not read its containers': ready('a', { unread: ['containers'] }),
      'could not read a source this page does not know': ready('a', { unread: ['quotas'] }),
      'gave no new answer': { ...ready('a'), load: { phase: 'ready' as const, report: report(), at: T0, lag: 0, refreshError: 'timeout' } },
      'said so an hour ago': ready('a', {}, AN_HOUR_AGO),
    })) expect(say([server, ...others]), why).not.toBe('확인할 것이 없어요')
  })

  // The page was out of sight, on a phone or in another tab, and is back: its
  // answers are from before that, and the network may not be up yet.
  it('is checking again when what the servers said is too old to speak for now', () => {
    const before = ready('a', {}, AN_HOUR_AGO)
    expect(head([before, ready('b', {}, AN_HOUR_AGO)])).toEqual({ title: '확인하고 있어요', note: '' })
    expect(head([before, ...others])).toEqual({ title: '확인하고 있어요', note: '서버 6대 중 5대를 확인했어요' })
    expect(head([ready('', {}, AN_HOUR_AGO)])).toEqual({ title: '확인하고 있어요', note: '' })
    // Three minutes, as for every value a page shows.
    expect(say([ready('a', {}, T0 - 179_999)])).toBe('확인할 것이 없어요')
    expect(say([ready('a', {}, T0 - 180_000)])).toBe('확인하고 있어요')
    // Asked, and it did not answer: no longer waited for.
    expect(head([{ ...before, load: { phase: 'ready', report: report(), at: AN_HOUR_AGO, lag: 0, refreshError: 'timeout' } }, ...others])).toEqual({ title: '서버 6대 중 5대를 확인했어요', note: '' })
  })

  it('still counts what there was, and says that it is checking', () => {
    const then = ready('a', { problems: [item('disk_full')] }, AN_HOUR_AGO)
    expect(head([then, ready('b', {}, AN_HOUR_AGO)])).toEqual({ title: '확인할 것이 1개 있어요', note: '확인하고 있어요' })
    expect(head([then, ...others])).toEqual({ title: '확인할 것이 1개 있어요', note: '서버 6대 중 5대를 확인했어요' })
  })

  it('says how many were checked when some could not be, and says it once', () => {
    expect(head([failing('a'), ...others])).toEqual({ title: '서버 6대 중 5대를 확인했어요', note: '' })
    expect(say([old('a'), failing('b')], {}, te)).toBe('Checked 0 of 2 servers')
    expect(head(others)).toEqual({ title: '확인할 것이 없어요', note: '' })
  })

  it('is still checking while a first answer is on its way, with how far it has come', () => {
    expect(head([waiting('a'), ...others])).toEqual({ title: '확인하고 있어요', note: '서버 6대 중 5대를 확인했어요' })
    expect(head(others.map((s) => waiting(s.id)))).toEqual({ title: '확인하고 있어요', note: '' })
  })

  // No problem comes from it, and it is not in for the first minutes of every
  // panel start.
  it('does not wait for the updates to be counted', () => {
    expect(head([ready('a', { unread: ['updates'] }), ...others])).toEqual({ title: '확인할 것이 없어요', note: '' })
  })

  // No problem comes from the sessions either, but they are the other half of
  // what the page is opened for: one may be waiting there.
  it('says under it that the sessions of a server could not be read', () => {
    const blind = ready('a', { unread: ['updates', 'sessions'] })
    expect(head([blind, ...others])).toEqual({ title: '확인할 것이 없어요', note: '서버 1대의 세션을 확인하지 못했어요' })
    expect(head([ready('', { unread: ['sessions'] })])).toEqual({ title: '확인할 것이 없어요', note: '이 서버의 세션을 확인하지 못했어요' })
    // Beside how many were checked, where that is not all of them.
    expect(head([blind, failing('b'), ready('c')])).toEqual({ title: '서버 3대 중 2대를 확인했어요', note: '서버 1대의 세션을 확인하지 못했어요' })
    expect(head([blind, failing('b'), ready('c', { problems: [item('disk_full')] })]))
      .toEqual({ title: '확인할 것이 1개 있어요', note: '서버 3대 중 2대를 확인했어요 · 서버 1대의 세션을 확인하지 못했어요' })
    // One that missed more than its sessions is counted once, among the servers not checked.
    expect(head([ready('a', { unread: ['raid', 'sessions'] }), ...others])).toEqual({ title: '서버 6대 중 5대를 확인했어요', note: '' })
  })

  it('leaves a server that is joining out', () => {
    expect(say([{ ...waiting('new'), joining: true }, ...others])).toBe('확인할 것이 없어요')
    expect(coverage([{ ...waiting('new'), joining: true }, ...others], T0).total).toBe(5)
  })

  // Switched off on purpose and put aside: expected of it is no answer, and a
  // headline that could never again say "nothing" is a warning nobody can clear.
  it('does not wait for a server whose silence was put aside', () => {
    const off = { since: ago(600), dismissed: true }
    expect(say([failing('a', { silent: off }), ...others])).toBe('확인할 것이 없어요')
    expect(say([{ ...waiting('a'), silent: off }, ...others])).toBe('확인할 것이 없어요')
    expect(say([failing('a', { silent: { ...off, dismissed: false } }), ...others])).toBe('확인할 것이 1개 있어요')
    // Back, and with something to say.
    expect(head([{ ...ready('a', { unread: ['raid'] }), silent: off }, ...others]).title).toBe('서버 6대 중 5대를 확인했어요')
  })

  it('counts what there is, whoever has not answered, and says of how many servers it speaks', () => {
    const two = ready('a', { problems: [item('disk_full'), item('raid_degraded')] })
    expect(head([two, failing('b'), ready('c')])).toEqual({ title: '확인할 것이 2개 있어요', note: '서버 3대 중 2대를 확인했어요' })
    expect(head([two, ready('b')])).toEqual({ title: '확인할 것이 2개 있어요', note: '' })
    expect(say([ready('a', { problems: [item('disk_full')] })], {}, te)).toBe('1 thing needs attention')
  })

  it('without a leader says so before anything else, and what that means', () => {
    expect(say([ready('a', { problems: [item('disk_full')] })], { list: 'noLeader' })).toBe('매니저 과반과 끊겼어요. 이동안 알림이 오지 않아요')
  })

  // With no list only the attached server was asked: it speaks for itself.
  it('without a list of servers claims nothing for the others', () => {
    expect(say([ready('a')], { list: 'failed' })).toBe('서버 목록을 불러오지 못했어요')
    expect(say([ready('a')], { list: 'loading' })).toBe('확인하고 있어요')
    expect(say([], { list: 'ready' })).not.toBe('확인할 것이 없어요')
    expect(say([ready('a', { problems: [item('disk_full')] })], { list: 'failed' })).toBe('확인할 것이 1개 있어요')
  })

  // The count alone read as the count of all servers.
  it('that counts the problems of the one server asked says under it that the list did not come', () => {
    const one = ready('a', { problems: [item('disk_full')] })
    expect(head([one], { list: 'failed' })).toEqual({ title: '확인할 것이 1개 있어요', note: '서버 목록을 불러오지 못했어요' })
    expect(head([ready('a', { problems: [item('disk_full')], unread: ['raid'] })], { list: 'failed' }).note).toBe('서버 목록을 불러오지 못했어요 · 이 서버의 상태를 다 읽지 못했어요')
  })

  // The panel is a member of a cluster that did not start: it speaks for
  // itself alone, and the others may have anything.
  it('of a member whose cluster did not start never says that there is nothing', () => {
    expect(head([ready('')], { list: 'notStarted' })).toEqual({ title: '이 서버의 클러스터가 시작되지 않았어요', note: '다른 서버는 확인하지 못했어요' })
    expect(head([ready('', { problems: [item('disk_full')] })], { list: 'notStarted' }, te)).toEqual({ title: "This server's cluster did not start", note: 'The other servers were not checked' })
    expect(head([failing('')], { list: 'notStarted' }).note).toBe('다른 서버는 확인하지 못했어요 · 이 서버의 상태를 다 읽지 못했어요')
  })

  it('of a panel that is one server speaks of that server', () => {
    expect(say([ready('')])).toBe('확인할 것이 없어요')
    expect(say([failing('')])).toBe('이 서버의 상태를 다 읽지 못했어요')
    expect(say([ready('', { unread: ['raid'] })])).toBe('이 서버의 상태를 다 읽지 못했어요')
    expect(say([old('')])).toBe('이 서버를 업데이트하면 확인할 것이 보여요')
    expect(head([waiting('')])).toEqual({ title: '확인하고 있어요', note: '' })
    expect(head([ready('', { problems: [item('disk_full')], unread: ['raid'] })])).toEqual({ title: '확인할 것이 1개 있어요', note: '이 서버의 상태를 다 읽지 못했어요' })
  })
})

describe('a stack in trouble', () => {
  const of = (stack: string, subject: string, minutes: number, kind = 'container_failed') => item(kind, { subject, since: ago(minutes), data: { stack, container: subject } })

  it('is one line, where the worst of its containers stands, and is put aside as one', () => {
    const servers = [
      ready('a', { problems: [of('shop', 'web', 10), of('shop', 'db', 20, 'container_unhealthy'), of('blog', 'blog', 5), item('disk_full', { subject: '/' }), item('container_failed', { subject: 'alone', since: ago(1) })] }),
      ready('b', { problems: [of('shop', 'web', 30)] }),
    ]
    const lines = fleetProblems(servers)
    const shop = lines.filter((l) => l.stack === 'shop')
    expect(shop).toHaveLength(1)
    expect(sayings(shop[0]).map((l) => l.item.subject).sort()).toEqual(['db', 'web'])
    expect(lineText(shop[0], tk).title).toBe('스택의 컨테이너 2개에 문제가 있어요')
    expect(whereText(shop[0])).toEqual(['shop', 'a'])
    expect(linePath(shop[0])).toBe('/docker/stacks/shop?node=a')
    // One of a stack, and one of the same stack's name on another server, stay as they are.
    expect(lines.filter((l) => !l.stack).map((l) => l.item.subject).sort()).toEqual(['/', 'alone', 'blog', 'web'])
  })
})
