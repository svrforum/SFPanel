// Log parser utilities for structured log viewing
// Parses raw log lines into structured entries for auth.log, ufw.log, etc.

// --- Types ---

export interface ParsedLogEntry {
  parsed: true
  timestamp: string
  rawLine: string
}

export interface RawLogEntry {
  parsed: false
  rawLine: string
}

export type LogEntry = ParsedLogEntry | RawLogEntry

export type AuthEvent = 'success' | 'failure' | 'sudo' | 'session' | 'other'

export interface AuthLogEntry extends ParsedLogEntry {
  service: string
  pid: string
  event: AuthEvent
  sourceIP: string | null
  user: string | null
  details: string
}


export interface ColumnDef<T extends ParsedLogEntry> {
  key: string
  i18nKey: string
  width?: string
  // flex marks the free-width text column (no fixed width): the viewer gives
  // it ellipsis/title overflow handling and applies search-match highlighting.
  flex?: boolean
  render: (entry: T) => { text: string; color?: string; pill?: boolean }
}

export interface LogParser<T extends ParsedLogEntry> {
  parse: (line: string) => T | RawLogEntry
  columns: ColumnDef<T>[]
}

// --- Syslog prefix ---

// Matches both traditional "Feb 27 20:43:56" and ISO 8601 "2026-02-27T20:43:56.123+09:00"
const SYSLOG_RE = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d+[+-]\d{2}:?\d{2}|\w{3}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+(\S+)\s+(.*)/

// Shorten ISO 8601 timestamp: "2026-02-27T20:43:56.123+09:00" → "02-27 20:43:56"
function shortTimestamp(ts: string): string {
  if (ts.includes('T')) {
    const m = ts.match(/\d{4}-(\d{2}-\d{2})T(\d{2}:\d{2}:\d{2})/)
    return m ? `${m[1]} ${m[2]}` : ts
  }
  return ts
}

// --- auth.log parser ---

const SERVICE_RE = /^(\S+?)(?:\[(\d+)\])?:\s+(.*)/

/** What a JSON line says: its message, then the rest of it as key=value. */
function jsonText(fields: Record<string, unknown>, told: string[]): string {
  const rest = Object.entries(fields)
    .filter(([key, value]) => !told.includes(key) && value !== '' && value !== null)
    .map(([key, value]) => `${key}=${typeof value === 'string' ? value : JSON.stringify(value)}`)
  return [fields.msg, ...rest].filter(Boolean).join(' ')
}

function jsonLine(text: string): Record<string, unknown> | null {
  if (!text.startsWith('{')) return null
  try {
    return JSON.parse(text) as Record<string, unknown>
  } catch {
    return null
  }
}

// --- syslog and kern.log parser ---

export interface SyslogEntry extends ParsedLogEntry {
  service: string
  message: string
}

/** The prefix every line starts with, taken apart: without it the message began past the edge of a phone. The host's name goes, it is this server's. */
function parseSyslogLine(line: string): SyslogEntry | RawLogEntry {
  const m = SYSLOG_RE.exec(line)
  if (!m) return { parsed: false, rawLine: line }
  const from = SERVICE_RE.exec(m[3])
  const text = from ? from[3] : m[3]
  const json = jsonLine(text)
  return {
    parsed: true,
    timestamp: m[1],
    rawLine: line,
    service: from ? from[1] : '',
    message: json && typeof json.msg === 'string' ? jsonText(json, ['msg', 'time', 'level']) : text,
  }
}

const syslogColumns: ColumnDef<SyslogEntry>[] = [
  { key: 'timestamp', i18nKey: 'logs.col.timestamp', width: '140px', render: (e) => ({ text: shortTimestamp(e.timestamp) }) },
  { key: 'service', i18nKey: 'logs.col.service', width: '140px', render: (e) => ({ text: e.service }) },
  { key: 'details', i18nKey: 'logs.col.details', flex: true, render: (e) => ({ text: e.message }) },
]

// Strip "(uid=N)" suffix from usernames: "root(uid=0)" → "root"
function cleanUser(raw: string | null): string | null {
  if (!raw) return null
  return raw.replace(/\(uid=\d+\)$/, '') || raw
}

// Strip pam_unix(...) prefix: "pam_unix(cron:session): session opened ..." → "session opened ..."
function cleanDetails(message: string): string {
  return message.replace(/^pam_unix\([^)]*\):\s*/, '')
}

function parseAuthEvent(service: string, message: string): {
  event: AuthEvent
  sourceIP: string | null
  user: string | null
  details: string
} {
  const msgLower = message.toLowerCase()

  // SSH accepted
  if (msgLower.startsWith('accepted')) {
    const m = message.match(/Accepted\s+(\S+)\s+for\s+(\S+)\s+from\s+(\S+)/)
    return {
      event: 'success',
      user: m?.[2] ?? null,
      sourceIP: m?.[3] ?? null,
      details: m ? `${m[1]} login from ${m[3]}` : cleanDetails(message),
    }
  }

  // SSH failed
  if (msgLower.startsWith('failed password') || msgLower.startsWith('authentication failure')) {
    const mFailed = message.match(/for\s+(?:invalid\s+user\s+)?(\S+)\s+from\s+(\S+)/)
    return {
      event: 'failure',
      user: mFailed?.[1] ?? null,
      sourceIP: mFailed?.[2] ?? null,
      details: cleanDetails(message),
    }
  }

  // Invalid user (pre-auth)
  if (msgLower.startsWith('invalid user')) {
    const mInvalid = message.match(/Invalid user\s+(\S+)\s+from\s+(\S+)/)
    return {
      event: 'failure',
      user: mInvalid?.[1] ?? null,
      sourceIP: mInvalid?.[2] ?? null,
      details: cleanDetails(message),
    }
  }

  // Connection closed by authenticating user (failed)
  if (msgLower.includes('connection closed by authenticating user')) {
    const mClosed = message.match(/user\s+(\S+)\s+(\S+)/)
    return {
      event: 'failure',
      user: mClosed?.[1] ?? null,
      sourceIP: mClosed?.[2] ?? null,
      details: cleanDetails(message),
    }
  }

  // sudo
  if (service === 'sudo' || msgLower.includes('sudo')) {
    const mSudo = message.match(/(\S+)\s*:.*COMMAND=(.*)/)
    return {
      event: 'sudo',
      user: cleanUser(mSudo?.[1] ?? null),
      sourceIP: null,
      details: mSudo ? mSudo[2].trim() : cleanDetails(message),
    }
  }

  // Session opened/closed
  if (msgLower.includes('session opened') || msgLower.includes('session closed') || msgLower.includes('new session') || msgLower.includes('removed session')) {
    const mUser = message.match(/for\s+(?:user\s+)?(\S+)/)
    const action = msgLower.includes('opened') || msgLower.includes('new') ? 'opened' : 'closed'
    return {
      event: 'session',
      user: cleanUser(mUser?.[1] ?? null),
      sourceIP: null,
      details: `session ${action}`,
    }
  }

  return { event: 'other', user: null, sourceIP: null, details: cleanDetails(message) }
}

function parseAuthLine(line: string): AuthLogEntry | RawLogEntry {
  const sysMatch = SYSLOG_RE.exec(line)
  if (!sysMatch) return { parsed: false, rawLine: line }

  const [, timestamp, , rest] = sysMatch
  const svcMatch = SERVICE_RE.exec(rest)
  if (!svcMatch) return { parsed: false, rawLine: line }

  const [, service, pid, message] = svcMatch
  const { event, sourceIP, user, details } = parseAuthEvent(service, message)

  return {
    parsed: true,
    timestamp,
    rawLine: line,
    service,
    pid: pid || '-',
    event,
    sourceIP,
    user,
    details,
  }
}

const AUTH_EVENT_COLORS: Record<AuthEvent, string> = {
  success: '#00c471',
  failure: '#f04452',
  sudo: '#f59e0b',
  session: '#3182f6',
  other: '#6b7280',
}

const authColumns: ColumnDef<AuthLogEntry>[] = [
  {
    key: 'timestamp',
    i18nKey: 'logs.col.timestamp',
    width: '140px',
    render: (e) => ({ text: shortTimestamp(e.timestamp) }),
  },
  {
    key: 'service',
    i18nKey: 'logs.col.service',
    width: '100px',
    render: (e) => ({ text: e.service }),
  },
  {
    key: 'event',
    i18nKey: 'logs.col.event',
    width: '80px',
    render: (e) => ({ text: e.event, color: AUTH_EVENT_COLORS[e.event], pill: true }),
  },
  {
    key: 'sourceIP',
    i18nKey: 'logs.col.sourceIP',
    width: '130px',
    render: (e) => ({ text: e.sourceIP || '-' }),
  },
  {
    key: 'user',
    i18nKey: 'logs.col.user',
    width: '100px',
    render: (e) => ({ text: e.user || '-' }),
  },
  {
    key: 'details',
    i18nKey: 'logs.col.details',
    flex: true,
    render: (e) => ({ text: e.details }),
  },
]

// --- Firewall unified parser (UFW + DOCKER-USER) ---

// Matches both UFW and DOCKER-USER kernel log entries
const UFW_ACTION_RE = /\[UFW\s+(BLOCK|ALLOW|AUDIT|LIMIT)\]/
const DOCKER_FW_ACTION_RE = /\[DOCKER-USER\s+(DROP|ACCEPT)\]/
// The host port the LOG rule's prefix names: HP= since #117, HPORT= before —
// which iptables cut short past three digits, so a five-digit port lost its last.
const DOCKER_FW_HPORT_RE = /\bH(?:PORT|P)=(\d+)/

export type FirewallSource = 'UFW' | 'Docker'
export type FirewallAction = 'BLOCK' | 'ALLOW' | 'AUDIT' | 'LIMIT' | 'DROP' | 'ACCEPT'

export interface FirewallLogEntry extends ParsedLogEntry {
  source: FirewallSource
  action: FirewallAction
  sourceIP: string
  destPort: string
  protocol: string
  iface: string
}

function extractKV(text: string, key: string): string {
  const re = new RegExp(`${key}=(\\S+)`)
  const m = re.exec(text)
  return m?.[1] ?? '-'
}

// Kernel firewall lines carry the interface as IN= for inbound and OUT= for
// outbound, with the unused one present but empty. extractKV yields the '-'
// placeholder for both "absent" and "empty", so the two have to be compared
// against it explicitly — a plain `IN || OUT` always stops at IN's '-' and
// outbound entries lose their interface.
function extractIface(text: string): string {
  const inIface = extractKV(text, 'IN')
  if (inIface !== '-') return inIface
  return extractKV(text, 'OUT')
}

export function parseFirewallLine(line: string): FirewallLogEntry | RawLogEntry {
  const sysMatch = SYSLOG_RE.exec(line)
  if (!sysMatch) return { parsed: false, rawLine: line }

  const [, timestamp, , rest] = sysMatch

  // Try UFW first
  const ufwMatch = UFW_ACTION_RE.exec(rest)
  if (ufwMatch) {
    return {
      parsed: true,
      timestamp,
      rawLine: line,
      source: 'UFW',
      action: ufwMatch[1] as FirewallAction,
      sourceIP: extractKV(rest, 'SRC'),
      destPort: extractKV(rest, 'DPT'),
      protocol: extractKV(rest, 'PROTO').toUpperCase(),
      iface: extractIface(rest),
    }
  }

  // Try DOCKER-USER
  const dockerMatch = DOCKER_FW_ACTION_RE.exec(rest)
  if (dockerMatch) {
    // Prefer HPORT (host port from LOG prefix) over DPT (container port after DNAT)
    const hportMatch = DOCKER_FW_HPORT_RE.exec(rest)
    const destPort = hportMatch ? hportMatch[1] : extractKV(rest, 'DPT')
    return {
      parsed: true,
      timestamp,
      rawLine: line,
      source: 'Docker',
      action: dockerMatch[1] as FirewallAction,
      sourceIP: extractKV(rest, 'SRC'),
      destPort,
      protocol: extractKV(rest, 'PROTO').toUpperCase(),
      iface: extractIface(rest),
    }
  }

  return { parsed: false, rawLine: line }
}

// Exported so the Dashboard's firewall mini-table shares the exact palette
// instead of redefining it (the two copies had already been maintained
// separately).
export const FIREWALL_ACTION_COLORS: Record<string, string> = {
  BLOCK: '#f04452',
  DROP: '#f04452',
  ALLOW: '#00c471',
  ACCEPT: '#00c471',
  AUDIT: '#3182f6',
  LIMIT: '#f59e0b',
}

const FIREWALL_SOURCE_COLORS: Record<FirewallSource, string> = {
  UFW: '#3182f6',
  Docker: '#f59e0b',
}

const firewallColumns: ColumnDef<FirewallLogEntry>[] = [
  {
    key: 'timestamp',
    i18nKey: 'logs.col.timestamp',
    width: '140px',
    render: (e) => ({ text: shortTimestamp(e.timestamp) }),
  },
  {
    key: 'source',
    i18nKey: 'logs.col.source',
    width: '70px',
    render: (e) => ({ text: e.source, color: FIREWALL_SOURCE_COLORS[e.source], pill: true }),
  },
  {
    key: 'action',
    i18nKey: 'logs.col.action',
    width: '80px',
    render: (e) => ({ text: e.action, color: FIREWALL_ACTION_COLORS[e.action], pill: true }),
  },
  {
    key: 'sourceIP',
    i18nKey: 'logs.col.sourceIP',
    width: '130px',
    render: (e) => ({ text: e.sourceIP }),
  },
  {
    key: 'destPort',
    i18nKey: 'logs.col.destPort',
    width: '80px',
    render: (e) => ({ text: e.destPort }),
  },
  {
    key: 'protocol',
    i18nKey: 'logs.col.protocol',
    width: '80px',
    render: (e) => ({ text: e.protocol }),
  },
  {
    key: 'iface',
    i18nKey: 'logs.col.interface',
    width: '80px',
    render: (e) => ({ text: e.iface }),
  },
]

// --- sfpanel.log parser ---

// SFPanel logs come in two formats:
// 1. Echo JSON: {"time":"...","method":"GET","uri":"/api/...","status":200,...}
// 2. Go log: "2026/02/27 21:53:11 Some message"

export type SFPanelLogType = 'request' | 'startup' | 'other'

export interface SFPanelLogEntry extends ParsedLogEntry {
  /** A request the panel answered; anything else it wrote has a level instead. */
  request: boolean
  level: string
  method: string
  status: number
  latency: string
  remoteIP: string
  message: string
}

function statusColor(status: number): string {
  if (status >= 500) return '#f04452'
  if (status >= 400) return '#f59e0b'
  if (status >= 300) return '#3182f6'
  if (status >= 200) return '#00c471'
  return '#6b7280'
}

function methodColor(method: string): string {
  switch (method) {
    case 'GET': return '#3182f6'
    case 'POST': return '#00c471'
    case 'PUT': return '#f59e0b'
    case 'DELETE': return '#f04452'
    default: return '#6b7280'
  }
}

const SFPANEL_LEVEL_COLORS: Record<string, string> = { WARN: '#f59e0b', ERROR: '#f04452' }

// The panel's own lines are slog's: {"time":…,"level":…,"msg":…}, and
// "request" with method, path, status, duration_ms and ip.
function parseSFPanelLine(line: string): SFPanelLogEntry | RawLogEntry {
  const json = jsonLine(line)
  if (!json || typeof json.time !== 'string' || typeof json.msg !== 'string') return { parsed: false, rawLine: line }
  const request = json.msg === 'request' && typeof json.path === 'string'
  return {
    parsed: true,
    timestamp: json.time,
    rawLine: line,
    request,
    level: typeof json.level === 'string' ? json.level : '',
    method: request ? String(json.method ?? '') : '',
    status: request ? Number(json.status) || 0 : 0,
    latency: request && json.duration_ms !== undefined ? `${json.duration_ms} ms` : '',
    remoteIP: request ? String(json.ip ?? '') : '',
    message: request
      ? [json.path, jsonText({ ...json, msg: '' }, ['time', 'level', 'msg', 'method', 'path', 'status', 'duration_ms', 'ip'])].filter(Boolean).join(' ')
      : jsonText(json, ['time', 'level', 'msg']),
  }
}

const sfpanelColumns: ColumnDef<SFPanelLogEntry>[] = [
  { key: 'timestamp', i18nKey: 'logs.col.timestamp', width: '140px', render: (e) => ({ text: shortTimestamp(e.timestamp) }) },
  {
    key: 'status',
    i18nKey: 'logs.col.status',
    width: '80px',
    render: (e) => (e.request
      ? { text: String(e.status), color: statusColor(e.status), pill: true }
      : { text: e.level, color: SFPANEL_LEVEL_COLORS[e.level] ?? '#6b7280', pill: true }),
  },
  { key: 'method', i18nKey: 'logs.col.method', width: '80px', render: (e) => (e.request ? { text: e.method, color: methodColor(e.method), pill: true } : { text: '' }) },
  { key: 'latency', i18nKey: 'logs.col.latency', width: '90px', render: (e) => ({ text: e.latency }) },
  { key: 'remoteIP', i18nKey: 'logs.col.sourceIP', width: '130px', render: (e) => ({ text: e.remoteIP }) },
  { key: 'details', i18nKey: 'logs.col.details', flex: true, render: (e) => ({ text: e.message }) },
]

// --- fail2ban.log parser ---

// Format with jail: "2026-03-09 21:19:54,123 fail2ban.filter [12345]: INFO [sshd] Found 192.168.1.100"
// Format without jail: "2026-03-09 21:19:54,123 fail2ban.server [12345]: INFO Starting Fail2ban"
const FAIL2BAN_RE = /^(\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}:\d{2}),\d+\s+fail2ban\.(\S+)\s+\[\d+\]:\s+(\S+)\s+\[(\S+)\]\s+(.*)/
const FAIL2BAN_NOJAIL_RE = /^(\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}:\d{2}),\d+\s+fail2ban\.(\S+)\s+\[\d+\]:\s+(\S+)\s+(.*)/

export type Fail2banAction = 'Found' | 'Ban' | 'Unban' | 'Restore' | 'Ignore' | 'other'

export interface Fail2banLogEntry extends ParsedLogEntry {
  module: string
  level: string
  jail: string
  action: Fail2banAction
  ip: string
  message: string
}

function classifyFail2banAction(message: string): { action: Fail2banAction; ip: string } {
  const ipMatch = message.match(/(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})/)
  const ip = ipMatch?.[1] ?? '-'

  if (message.startsWith('Found')) return { action: 'Found', ip }
  if (message.startsWith('Ban') || message.startsWith('Restore Ban')) return { action: 'Ban', ip }
  if (message.startsWith('Unban')) return { action: 'Unban', ip }
  if (message.startsWith('Restore')) return { action: 'Restore', ip }
  if (message.startsWith('Ignore')) return { action: 'Ignore', ip }
  return { action: 'other', ip }
}

function parseFail2banLine(line: string): Fail2banLogEntry | RawLogEntry {
  // Try format with [jail] first
  const m = FAIL2BAN_RE.exec(line)
  if (m) {
    const [, timestamp, module, level, jail, message] = m
    const { action, ip } = classifyFail2banAction(message)
    return {
      parsed: true,
      timestamp,
      rawLine: line,
      module,
      level,
      jail,
      action,
      ip,
      message,
    }
  }

  // Try format without [jail] (server, database, observer logs)
  const m2 = FAIL2BAN_NOJAIL_RE.exec(line)
  if (m2) {
    const [, timestamp, module, level, message] = m2
    return {
      parsed: true,
      timestamp,
      rawLine: line,
      module,
      level,
      jail: '-',
      action: 'other',
      ip: '-',
      message,
    }
  }

  return { parsed: false, rawLine: line }
}

const FAIL2BAN_ACTION_COLORS: Record<Fail2banAction, string> = {
  Found: '#3182f6',
  Ban: '#f04452',
  Unban: '#00c471',
  Restore: '#f59e0b',
  Ignore: '#6b7280',
  other: '#6b7280',
}

const FAIL2BAN_LEVEL_COLORS: Record<string, string> = {
  WARNING: '#f59e0b',
  NOTICE: '#3182f6',
  INFO: '#6b7280',
  ERROR: '#f04452',
}

const fail2banColumns: ColumnDef<Fail2banLogEntry>[] = [
  {
    key: 'timestamp',
    i18nKey: 'logs.col.timestamp',
    width: '140px',
    render: (e) => ({ text: shortTimestamp(e.timestamp) }),
  },
  {
    key: 'level',
    i18nKey: 'logs.col.level',
    width: '80px',
    render: (e) => ({ text: e.level, color: FAIL2BAN_LEVEL_COLORS[e.level] ?? '#6b7280', pill: true }),
  },
  {
    key: 'jail',
    i18nKey: 'logs.col.jail',
    width: '90px',
    render: (e) => ({ text: e.jail }),
  },
  {
    key: 'action',
    i18nKey: 'logs.col.action',
    width: '80px',
    render: (e) => ({ text: e.action, color: FAIL2BAN_ACTION_COLORS[e.action], pill: true }),
  },
  {
    key: 'ip',
    i18nKey: 'logs.col.sourceIP',
    width: '130px',
    render: (e) => ({ text: e.ip }),
  },
  {
    key: 'details',
    i18nKey: 'logs.col.details',
    flex: true,
    render: (e) => ({ text: e.message }),
  },
]

// --- Registry ---

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const LOG_PARSERS: Record<string, LogParser<any>> = {
  'syslog': { parse: parseSyslogLine, columns: syslogColumns },
  'kern': { parse: parseSyslogLine, columns: syslogColumns },
  'auth': { parse: parseAuthLine, columns: authColumns },
  'firewall': { parse: parseFirewallLine, columns: firewallColumns },
  'fail2ban': { parse: parseFail2banLine, columns: fail2banColumns },
  'sfpanel': { parse: parseSFPanelLine, columns: sfpanelColumns },
}

// Own-property lookups only: source ids reach these from the log-source list,
// and a plain object literal would answer `in`/index access for inherited
// names ('constructor', 'toString', …) — hasParsedView would claim a parsed
// view exists and getParser would hand back Object.prototype's member, which
// then blows up on .parse(). Not reachable today (the backend prefixes custom
// sources with `custom-`), but the lookups shouldn't depend on that.
export function hasParsedView(sourceId: string | null): boolean {
  if (!sourceId) return false
  return Object.hasOwn(LOG_PARSERS, sourceId)
}

export function getParser(sourceId: string): LogParser<ParsedLogEntry> | null {
  return Object.hasOwn(LOG_PARSERS, sourceId) ? LOG_PARSERS[sourceId] : null
}

/** An entry as two lines tell it: when, who and what kind on one, the message on the other. */
export function entryWords(parser: LogParser<ParsedLogEntry> | null, entry: LogEntry): { meta: string; message: string } {
  if (!parser || !entry.parsed) return { meta: '', message: entry.rawLine }
  const cells = parser.columns.map((c) => ({ flex: !!c.flex, text: c.render(entry).text }))
  return {
    meta: cells.filter((c) => !c.flex && c.text && c.text !== '-').map((c) => c.text).join(' · '),
    message: cells.find((c) => c.flex)?.text || entry.rawLine,
  }
}

export function parseLogLines(sourceId: string, lines: string[]): LogEntry[] {
  const parser = getParser(sourceId)
  if (!parser) return lines.map((l) => ({ parsed: false, rawLine: l }))
  return lines.map((l) => parser.parse(l))
}
