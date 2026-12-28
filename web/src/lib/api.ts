import type {
  HostInfo,
  Metrics,
  Container,
  DockerImage,
  DockerVolume,
  DockerNetwork,
  FileEntry,
  CronJob,
  NetworkInterfaceInfo,
  InterfaceConfig,
  PackageUpdate,
  PackageSearchResult,
  DockerStatus,
  AptTransaction,
  BlockDevice,
  SmartInfo,
  DiskUsageEntry,
  Filesystem,
  ExpandCandidate,
  PhysicalVolume,
  VolumeGroup,
  LogicalVolume,
  LVMReport,
  RAIDArray,
  SwapInfo,
  ServiceInfo,
  ServiceDeps,
  ServiceSettled,
  DashboardOverview,
  NetworkStatus,
  UpdateCheckResult,
  AuditLogsResponse,
  TuningStatus,
  AppStoreCategory,
  AppStoreApp,
  AppStoreAppDetail,
  HealthcheckSpec,
  HealthcheckTestResult,
  ProcessInfo,
  ClusterStatus,
  ClusterOverview,
  ClusterUpdateEvent,
  ClusterExitResponse,
  ClusterNodesResponse,
  ClusterConvertResponse,
  ClusterPromoteResponse,
  ClusterRotationStatus,
  CARotation,
  ClusterTokenResponse,
  ClusterTokenInfo,
  MigratePreflightReport,
  MigratePhaseEvent,
  MigrateDisposition,
  TerminalSession,
  TerminalInfo,
  FileKind,
  TrashEntry,
  TLSStatus,
  ClusterEventsResponse,
  ClusterInterfacesResponse,
  ClusterInitResponse,
  ContainerMetricPoint,
  ContainerEvent,
  DiffResult,
  ImportRequest,
  PortMapRow,
  NetworkShare,
  NetworkShareInput,
  NetworkShareTools,
  AITool,
  AISession,
  AILaunchOptions,
  AITools,
  TerminalPrefs,
  TerminalSnippet,
  AIDirs,
  AIProfile,
  AIProfiles,
  TaskView,
  TaskModel,
  TaskValidation,
  TaskRunRequest,
  TaskPlan,
  RunRecord,
  TaskRunDetail,
  TaskRunStreamEvent,
  TaskJobView,
  TaskImportSource,
  TaskImportRequest,
  TaskImportPreview,
  TaskImportResult,
  AgentInstallRequest,
  AgentInstallTailnet,
  AgentInstallLogin,
  AgentInstallLoginBody,
  AgentStatus,
  AgentSettingsInput,
  AgentSettingsView,
  RestoreAnswer,
  AttentionItem,
  AttentionReport,
  MutedAttention,
  AlertConnection,
  AlertConnectionInput,
  AlertConnectionPatch,
  TelegramChats,
} from '@/types/api'
import type { TFunction } from 'i18next'
import { settleNodes } from './clusterNodes'
import { CODE_DEFAULTS, CODE_DETAIL_FORMATS, CODE_MESSAGES } from './codeMessages'
import { heldWhile, holding } from './pageHold'
import type { ApiWarning } from './warnings'

const API_PATH = '/api/v1'

// An LVM list as a node answers it: the items with LVM's warnings, or the
// bare list from a node older than the warnings.
type LVMList<T> = T[] | { items?: T[] | null; warnings?: string[] | null } | null

function lvmReport<T>(data: LVMList<T>): LVMReport<T> {
  if (Array.isArray(data)) return { items: data, warnings: [] }
  return { items: data?.items ?? [], warnings: data?.warnings ?? [] }
}

// Every server's answer is drawn beside the others': one that leaves a list
// out, or holds what is no item, is read for the rest of it rather than taking
// the page down.
const listOf = <T>(list: T[] | null | undefined, kind: 'object' | 'string' = 'object'): T[] =>
  (Array.isArray(list) ? list.filter((entry) => entry !== null && typeof entry === kind) : [])
const itemsOf = (list: AttentionItem[] | null | undefined) => listOf(list).map((item) => ({ ...item, data: item.data ?? {} }))

function attentionReport(data: Partial<AttentionReport> | null): AttentionReport {
  return {
    ...data,
    now: data?.now ?? new Date().toISOString(),
    problems: itemsOf(data?.problems),
    suggestions: itemsOf(data?.suggestions),
    dismissed: itemsOf(data?.dismissed),
    sessions: listOf(data?.sessions),
    working: data?.working ?? 0,
    guessing: data?.guessing ?? 0,
    muted: listOf(data?.muted),
    unread: listOf(data?.unread, 'string'),
  }
}

// readCookie returns the value of a non-httpOnly cookie by name. Only used
// for sfpanel_csrf (the refresh cookie is httpOnly and never reachable from
// JS — that's the point). Returns null when the cookie isn't set so the
// caller can skip CSRF header injection on the very first request.
function readCookie(name: string): string | null {
  const target = `${name}=`
  for (const part of document.cookie.split(';')) {
    const trimmed = part.trim()
    if (trimmed.startsWith(target)) {
      return decodeURIComponent(trimmed.slice(target.length))
    }
  }
  return null
}

// The panel is unreachable, in English, for the moment before i18n has handed
// this module a translator (and for the tests, which import it on its own).
const NETWORK_ERROR_FALLBACK = 'Could not reach the panel. Check the network or the reverse proxy in front of it.'

// Same, for the request that reached the panel and got no answer in time.
const TIMEOUT_ERROR_FALLBACK = 'The panel did not answer in time. Try again.'
const STREAM_CUT_FALLBACK = 'The connection was lost, so whether this finished is not known.'

// translate is how this module reaches i18next. The client runs outside React,
// so it has no useTranslation(); the i18n bootstrap calls setApiTranslator once
// at startup and every message below goes through here.
type Translator = (key: string, fallback: string, params?: Record<string, string>) => string

let translate: Translator = (_key, fallback) => fallback

export function setApiTranslator(fn: Translator) {
  translate = fn
}

// Error codes the panel words itself live in ./codeMessages.

// codeText words an error by its code when the panel knows the code: the
// details fill the message's placeholders, put in words first where
// CODE_DETAIL_FORMATS says how, and CODE_DEFAULTS fills any they leave out
// (or that do not read). Any other code keeps the server's sentence. A worded
// message can still carry that sentence as {{serverMessage}}, where it holds
// something the code alone does not: which tool is missing and the package
// that brings it.
function codeText(code: string | undefined, sent: string, details?: Record<string, string>): string {
  if (!code || !CODE_MESSAGES[code]) return sent
  const defaults = Object.fromEntries(Object.entries(CODE_DEFAULTS[code] ?? {}).map(([name, key]) => [name, translate(key, key)]))
  return translate(CODE_MESSAGES[code], sent, { serverMessage: sent, ...defaults, ...formatDetails(code, details) })
}

// The module's translator as the i18next t a detail formatter takes: a key
// with no entry reads as the key, as i18next has it.
const detailT = ((key: string, params?: Record<string, string>) => translate(key, key, params)) as unknown as TFunction

function formatDetails(code: string, details?: Record<string, string>): Record<string, string> {
  const formats = CODE_DETAIL_FORMATS[code] ?? {}
  const out: Record<string, string> = {}
  for (const [name, value] of Object.entries(details ?? {})) {
    const format = Object.hasOwn(formats, name) ? formats[name] : undefined
    const worded = format ? format(value, detailT) : value
    if (worded !== null) out[name] = worded
  }
  return out
}

// An error the server refused with: the HTTP status and the envelope's code and
// details ride on it, so callers can react to a specific refusal (a 409
// firewall-lockout guard) without parsing the message. serverMessage is the
// envelope's own sentence: a worded code replaces the message, and a refusal
// whose reason lives only in that sentence (how many voters a leave would
// leave) still has it.
export type ApiError = Error & { status?: number; code?: string; details?: Record<string, string>; serverMessage?: string }

// apiErrorFrom reads the { success:false, error:{ code, message, details } }
// envelope. A body that is not one — a reverse proxy's 502 page, an Echo
// default error — says only its status.
export function apiErrorFrom(status: number, body: unknown): ApiError {
  const envelope = body && typeof body === 'object' && (body as { success?: unknown }).success === false
    ? (body as { error?: { code?: string; message?: string; details?: Record<string, string> } })
    : undefined
  if (!envelope) return Object.assign(new Error(translate('common.httpError', `HTTP ${status}`, { status: String(status) })), { status }) as ApiError
  const code = envelope.error?.code
  const sent = envelope.error?.message || 'Unknown error'
  const details = envelope.error?.details
  const message = codeText(code, sent, details)
  const err = new Error(message) as ApiError
  err.status = status
  err.code = code
  err.details = details
  err.serverMessage = envelope.error?.message
  return err
}

// errorFromResponse is apiErrorFrom for a fetch the caller made itself — a
// stream or a download — so its refusal reads like any request()'s.
export async function errorFromResponse(res: Response): Promise<ApiError> {
  let body: unknown
  try {
    body = await res.json()
  } catch {
    // not JSON: the status is all there is
  }
  return apiErrorFrom(res.status, body)
}


/**
 * How long to wait for the operations the server itself bounds at five minutes.
 *
 * Every request used to abort after thirty seconds, which is shorter than the
 * work several handlers deliberately allow for: mkfs on a large volume, a
 * `docker compose down`, an apt install, and `dd` writing a swap file — whose
 * comment reads "so pathologically slow disks still complete". The subprocess
 * is bound to the request context, so the browser giving up killed it midway.
 * For swap that was worse than a failure: the partial file it left behind was
 * then refused by the handler's own overwrite guard.
 *
 * Slightly under the server's five minutes, so the server's own error is what
 * the operator sees rather than a bare timeout.
 */
const LONG_OP_TIMEOUT = 290_000

/**
 * Cross-tab serialisation of the boot refresh.
 *
 * The refresh cookie rotates on every use and the server reads a replay of an
 * already-consumed token as theft: it deletes the whole family and answers
 * "Session revoked" (`internal/feature/auth/refresh.go`). Two cold tabs opened
 * together — a bookmark folder opened at once, two windows launched by the
 * session restore of the browser itself — both start with empty sessionStorage
 * and would both present the same cookie, so the second one would destroy the
 * session this bootstrap exists to bring back, and log the operator out with a
 * false theft warning in the panel log.
 *
 * Holding a lock across the attempt means the tab behind presents the cookie
 * the tab ahead rotated to, and both come back with a session. It does not
 * dedupe the two calls: sessionStorage is per-tab, so the second tab genuinely
 * needs its own access token.
 *
 * Web Locks where the browser offers them — atomic, and released for us when a
 * tab dies mid-refresh. It is a secure-context API, so a panel served over
 * plain http (still the default) has no LockManager at all; there the lease
 * below stands in.
 */
const BOOT_LOCK_NAME = 'sfpanel_session_bootstrap'
/**
 * How long a tab waits for the one ahead of it before asking anyway. It bounds
 * what a wedged holder can do: a refresh that never returns must not pin every
 * other tab on a spinner, and one risky refresh beats a page that never
 * resolves.
 */
const BOOT_LOCK_WAIT = 5000
/** Poll interval while waiting for the tab ahead to release the lease. */
const BOOT_LOCK_POLL = 50
/**
 * A localStorage write is not a compare-and-swap, so a tab re-reads the key
 * this long after writing it: two tabs that wrote in the same moment both see
 * the later write, and only its author proceeds.
 */
const BOOT_LOCK_SETTLE = 50
const BOOT_LOCK_KEY = 'sfpanel_bootstrap_lock'
/**
 * How long the refresh itself may take. BOOT_LOCK_WAIT bounds only the wait
 * for another tab; this bounds the request. A front end that accepts the
 * connection and never answers — a wedged reverse proxy — would otherwise hold
 * the boot open forever, and the route guard renders a bare spinner until it
 * resolves. Falling through to the login form is the honest answer there.
 */
const REFRESH_TIMEOUT = 10000

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

// A unit the server holds until its name is typed (SERVICE_CONFIRM_REQUIRED)
// goes ahead when the request carries that name back as ?confirm=<unit>.
const confirmQuery = (unit?: string) => (unit ? `?confirm=${encodeURIComponent(unit)}` : '')

// Under /auth/ a 401 is also how a wrong password or 2FA code is answered.
// Only the middleware's own codes say the access token was refused.
async function tokenRefused(res: Response): Promise<boolean> {
  const body = (await res.clone().json().catch(() => null)) as { error?: { code?: string } } | null
  return body?.error?.code === 'INVALID_TOKEN' || body?.error?.code === 'MISSING_TOKEN'
}

type RequestOptions = RequestInit & { local?: boolean; node?: string; timeout?: number; _retried?: boolean }

class ApiClient {
  private token: string | null = null
  private refreshToken: string | null = null
  private turnPromise: Promise<boolean> | null = null
  private _currentNode: string | null = null
  private _serverUrl: string | null = null
  // refreshPromise dedupes concurrent 401s into a single /auth/refresh call.
  // Without this, ten parallel requests racing into the unauthorized branch
  // would each fire their own POST /auth/refresh — the first one rotates
  // and the others find the token gone.
  private refreshPromise: Promise<boolean> | null = null
  // bootstrapPromise holds the single boot-time refresh attempt. See
  // bootstrapSession() — it is kept even after it resolves false, so a page
  // load asks at most once.
  private bootstrapPromise: Promise<boolean> | null = null

  constructor() {
    // Tokens live in sessionStorage so a closed tab → fresh login. XSS still
    // gets the token of an *open* tab, but the impact window shrinks from
    // "indefinite background tab" to "active session". One-time migration
    // from the old localStorage location so existing logins survive the
    // upgrade.
    const migrate = (k: string) => {
      const legacy = localStorage.getItem(k)
      if (legacy !== null && sessionStorage.getItem(k) === null) {
        sessionStorage.setItem(k, legacy)
        localStorage.removeItem(k)
      }
    }
    migrate('token')
    migrate('refresh_token')

    this.token = sessionStorage.getItem('token')
    this.refreshToken = sessionStorage.getItem('refresh_token')
    this._currentNode = localStorage.getItem('sfpanel_current_node')
    this._serverUrl = localStorage.getItem('sfpanel_server_url')
  }

  get currentNode(): string | null {
    return this._currentNode
  }

  setCurrentNode(nodeId: string | null) {
    this._currentNode = nodeId
    if (nodeId) {
      localStorage.setItem('sfpanel_current_node', nodeId)
    } else {
      localStorage.removeItem('sfpanel_current_node')
    }
  }

  private setToken(token: string) {
    this.token = token
    sessionStorage.setItem('token', token)
  }

  private setRefreshToken(token: string | null) {
    this.refreshToken = token
    if (token) {
      sessionStorage.setItem('refresh_token', token)
    } else {
      sessionStorage.removeItem('refresh_token')
    }
  }

  // setTokenPair stores both access and refresh tokens from a login /
  // setup / refresh response. Refresh tokens are optional in the response
  // shape (older servers won't return one) — null is fine.
  setTokenPair(token: string, refreshToken?: string | null) {
    this.setToken(token)
    if (refreshToken !== undefined) {
      this.setRefreshToken(refreshToken)
    }
  }

  private readonly signedOut = new Set<() => void>()

  /** `fn` is called when the session is ended here, and not when its token is renewed: the same person goes on working. */
  onSignOut(fn: () => void): void {
    this.signedOut.add(fn)
  }

  clearToken() {
    this.forgetToken()
    for (const fn of this.signedOut) fn()
  }

  private forgetToken() {
    this.token = null
    this.refreshToken = null
    // The boot attempt's answer is cached for the page's lifetime, and a
    // logout does not reload the page: leaving a resolved-true promise behind
    // would let the next client-side navigation into a protected route render
    // it with no token at all.
    this.bootstrapPromise = Promise.resolve(false)
    sessionStorage.removeItem('token')
    sessionStorage.removeItem('refresh_token')
    // Also wipe the legacy localStorage entries in case the migration missed
    // them (e.g. logout immediately after upgrade).
    localStorage.removeItem('token')
    localStorage.removeItem('refresh_token')
  }

  // logout asks the backend to revoke the refresh cookie and clear the CSRF
  // cookie, then wipes any local state. Best-effort — even if the backend
  // is unreachable, local state is cleared so the UI returns to login.
  async logout(): Promise<void> {
    try {
      await this.request('/auth/logout', { method: 'POST' })
    } catch {
      // ignore — clearing local state below is the important part
    }
    this.clearToken()
  }

  getToken(): string | null {
    return this.token
  }

  isAuthenticated(): boolean {
    return !!this.token
  }

  /**
   * Restores a session at page load. The access token lives in
   * sessionStorage — deliberately, so a closed tab drops it — while the
   * server issues a 7-day httpOnly refresh cookie that JavaScript cannot
   * read and an XSS cannot steal. Before this, a returning browser was sent
   * to the login form with that cookie unused, which is what made the panel
   * feel like it forgets you every restart (issue #54). One attempt per page
   * load, shared by concurrent callers — and serialised against the other tabs
   * booting alongside this one, see BOOT_LOCK_NAME.
   */
  bootstrapSession(): Promise<boolean> {
    if (this.token) return Promise.resolve(true)
    if (!this.bootstrapPromise) {
      this.bootstrapPromise = this.refreshInTurn().catch(() => false)
    }
    return this.bootstrapPromise
  }

  // refreshInTurn runs a refresh under the cross-tab lock described at
  // BOOT_LOCK_NAME, at boot and after a 401 alike. Two tabs woken together
  // after the token ran out sent the same refresh token at once; the server
  // reads a second use as theft and ends the session of both.
  private refreshInTurn(): Promise<boolean> {
    this.turnPromise ??= this.takeTurn().finally(() => { this.turnPromise = null })
    return this.turnPromise
  }

  private async takeTurn(): Promise<boolean> {
    const locks: LockManager | undefined = globalThis.navigator?.locks
    if (!locks) return this.leasedRefresh()

    const controller = new AbortController()
    const timer = setTimeout(() => controller.abort(), BOOT_LOCK_WAIT)
    try {
      return await locks.request(BOOT_LOCK_NAME, { signal: controller.signal }, () => this.tryRefresh())
    } catch (err) {
      // The signal only cancels the wait — once the lock is granted the
      // callback's own outcome is what surfaces here — so an AbortError means
      // the tab ahead outlasted BOOT_LOCK_WAIT and we ask on our own.
      if ((err as { name?: string } | null)?.name !== 'AbortError') throw err
      return this.tryRefresh()
    } finally {
      clearTimeout(timer)
    }
  }

  // leasedRefresh is the path for browsers without Web Locks: a timestamped
  // lease in localStorage, which every tab of one panel shares. Best-effort by
  // construction — it fails open after BOOT_LOCK_WAIT, and a browser that
  // refuses storage refreshes unserialised, which is what every build before
  // this one did.
  private async leasedRefresh(): Promise<boolean> {
    const stamp = `${Date.now()}:${Math.random().toString(36).slice(2)}`
    const held = await this.claimBootLease(stamp)
    try {
      return await this.tryRefresh()
    } finally {
      if (held) {
        try {
          if (localStorage.getItem(BOOT_LOCK_KEY) === stamp) localStorage.removeItem(BOOT_LOCK_KEY)
        } catch {
          // Storage went away mid-flight; the lease ages out on its own.
        }
      }
    }
  }

  // claimBootLease returns once it is this tab's turn to send the refresh.
  // true means the lease is ours to release, false means we gave up waiting
  // (or have no storage) and the caller proceeds unserialised.
  private async claimBootLease(stamp: string): Promise<boolean> {
    const deadline = Date.now() + BOOT_LOCK_WAIT
    for (;;) {
      try {
        const held = localStorage.getItem(BOOT_LOCK_KEY)
        const since = held ? Number(held.split(':')[0]) : NaN
        // Free, or a lease a tab that died mid-refresh left behind. The
        // comparison is written to claim on NaN too, so a hand-edited value
        // cannot wedge every tab for BOOT_LOCK_WAIT.
        if (!(Date.now() - since < BOOT_LOCK_WAIT)) {
          localStorage.setItem(BOOT_LOCK_KEY, stamp)
          await sleep(BOOT_LOCK_SETTLE)
          if (localStorage.getItem(BOOT_LOCK_KEY) === stamp) return true
        }
      } catch {
        return false
      }
      if (Date.now() >= deadline) return false
      await sleep(BOOT_LOCK_POLL)
    }
  }

  get serverUrl(): string | null {
    return this._serverUrl
  }

  setServerUrl(url: string | null) {
    this._serverUrl = url
    if (url) {
      localStorage.setItem('sfpanel_server_url', url)
    } else {
      localStorage.removeItem('sfpanel_server_url')
    }
  }

  get apiBase(): string {
    return this._serverUrl ? `${this._serverUrl}${API_PATH}` : API_PATH
  }

  get isTauri(): boolean {
    return '__TAURI_INTERNALS__' in window
  }

  isConnected(): boolean {
    return !this.isTauri || !!this._serverUrl
  }

  // withNode builds an absolute API URL and appends the cluster ?node=
  // parameter when one is selected. Use this for fetch/XHR calls that
  // can't go through request() (binary blobs, multipart uploads, SSE
  // streams) — without it, calls land on the local node even though the
  // user is browsing a remote one.
  withNode(path: string): string {
    let url = `${this.apiBase}${path}`
    if (this._currentNode) {
      const sep = url.includes('?') ? '&' : '?'
      url += `${sep}node=${encodeURIComponent(this._currentNode)}`
    }
    return url
  }

  // streamHeaders builds request headers for the raw fetch/XHR call sites that
  // bypass request() (SSE streams, binary blobs, multipart uploads). Those code
  // paths still need the same auth the normal client sends: the Bearer token AND
  // the CSRF double-submit token. CSRFProtect rejects any non-GET without an
  // X-CSRF-Token header with 403 — so streaming POSTs that omit it (system
  // update, backup/restore, image pull, compose deploy, installs, uploads) fail
  // before reaching the handler. Always route streaming headers through here.
  streamHeaders(base: Record<string, string> = {}): Record<string, string> {
    const headers = { ...base }
    if (this.token) headers['Authorization'] = `Bearer ${this.token}`
    const csrf = readCookie('sfpanel_csrf')
    if (csrf) headers['X-CSRF-Token'] = csrf
    return headers
  }

  // node names the node one call is for, in place of the selected one: a page
  // that reads several nodes at once (the running board) cannot move the
  // selection the rest of the panel follows. A manager answers its own id
  // itself, so the local node may be named too.
  //
  // A write holds the page until it is answered (lib/pageHold), as the streams
  // and uploads below do: the server ends the work of a request whose page has
  // gone.
  request<T>(path: string, options: RequestOptions = {}): Promise<T> {
    const answer = this.exchange<T>(path, options)
    return options.method && options.method !== 'GET' ? heldWhile(answer) : answer
  }

  private async exchange<T>(path: string, options: RequestOptions): Promise<T> {
    const { local, node, timeout = 30000, signal, _retried, ...fetchOptions } = options
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...((fetchOptions.headers as Record<string, string>) || {}),
    }

    if (this.token) {
      headers['Authorization'] = `Bearer ${this.token}`
    }

    // Double-submit CSRF: every state-changing request echoes the
    // sfpanel_csrf cookie via X-CSRF-Token. The backend middleware compares
    // the two; a cross-site attacker can't read the cookie so can't forge
    // the header.
    const method = (fetchOptions.method || 'GET').toUpperCase()
    if (method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS') {
      const csrf = readCookie('sfpanel_csrf')
      if (csrf) headers['X-CSRF-Token'] = csrf
    }

    let url = `${this.apiBase}${path}`
    // Cluster routes are answered by the manager this browser is attached to,
    // whatever node is selected: with ?node= an agent refused them (409) and
    // another manager ran them as itself — "leave" took that manager out.
    const target = node ?? this._currentNode
    // The account's routes too: signing out while another server was selected
    // was sent there, and the login stayed on the manager that holds it.
    if (target && !local && !path.startsWith('/cluster/') && !path.startsWith('/auth/')) {
      const separator = url.includes('?') ? '&' : '?'
      url += `${separator}node=${encodeURIComponent(target)}`
    }

    // The deadline and the caller's own signal end the one request. Not
    // AbortSignal.any: the app's WebView can be older than it.
    const controller = new AbortController()
    const abort = () => controller.abort()
    const timer = setTimeout(abort, timeout)
    if (signal?.aborted) abort()
    signal?.addEventListener('abort', abort)

    let res: Response
    try {
      res = await fetch(url, {
        ...fetchOptions,
        headers,
        // Browsers send cookies so the refresh + CSRF cookies planted by the
        // server arrive on subsequent requests; credentials:'include' is
        // needed when the dev proxy or reverse-proxy crosses origins. Under
        // Tauri the API origin differs from the webview origin and the
        // server's CORS does not set AllowCredentials — 'include' would fail
        // the preflight in spec-compliant webviews, and the API origin's
        // cookies are unreadable from the webview anyway. Auth there is the
        // Bearer header alone (the backend CSRF check exempts
        // bearer-without-cookie requests).
        credentials: this.isTauri ? 'omit' : 'include',
        signal: controller.signal,
      })
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') {
        // Translated like the network failure below: both reach the operator
        // as a toast, and one of the pair being English was an accident.
        throw new Error(translate('common.requestTimeout', TIMEOUT_ERROR_FALLBACK), { cause: err })
      }
      // fetch rejects only when the request never completed at all — DNS, TLS,
      // a reverse proxy that dropped it, a cross-origin redirect. The browser's
      // own wording for that is "TypeError: Failed to fetch", which reaches the
      // operator as a toast that names nothing to check (issue #54). Keep the
      // original as `cause` so the console still shows it.
      throw new Error(translate('common.networkError', NETWORK_ERROR_FALLBACK), { cause: err })
    } finally {
      clearTimeout(timer)
      signal?.removeEventListener('abort', abort)
    }

    if (res.status === 401 && (!path.startsWith('/auth/') || (await tokenRefused(res)))) {
      // Try silent refresh once. _retried guards against an infinite loop if
      // the new access token also gets 401 immediately (e.g. user deleted
      // mid-refresh).
      if (!_retried && this.refreshToken) {
        const ok = await this.refreshInTurn()
        if (ok) {
          return this.request<T>(path, { ...options, _retried: true })
        }
      }
      // Not clearToken: nobody signed out. What is being written stays held,
      // and the browser asks before it goes with the page.
      this.forgetToken()
      window.location.href = this.isTauri ? '/connect' : '/login'
      throw new Error('Session expired')
    }

    // A reverse proxy answers for a panel that is down with a page of its own.
    // Read as JSON, that reached the operator as "Unexpected token '<'": the
    // status is what there is to say.
    let json: { success?: boolean; data?: unknown }
    try {
      json = await res.json()
    } catch {
      throw apiErrorFrom(res.status, undefined)
    }

    if (!json.success) throw apiErrorFrom(res.status, json)

    return json.data as T
  }

  // tryRefresh exchanges the current refresh token for a fresh access +
  // refresh pair. Concurrent 401s share a single in-flight refresh via
  // refreshPromise. Returns true on success; false on any failure (caller
  // should treat as "session ended").
  //
  // A missing this.refreshToken is NOT a reason to skip the call: the server
  // prefers the httpOnly sfpanel_refresh cookie over the body and that cookie
  // is invisible here, so bailing out early is exactly what left a returning
  // browser at the login form (issue #54). The body is the fallback for
  // clients that hold the token but not the cookie — the desktop wrapper.
  // Callers that only want a token-backed retry check refreshToken first.
  private tryRefresh(): Promise<boolean> {
    if (this.refreshPromise) return this.refreshPromise

    const controller = new AbortController()
    const timer = setTimeout(() => controller.abort(), REFRESH_TIMEOUT)
    this.refreshPromise = (async () => {
      try {
        // No credentials option: fetch defaults to 'same-origin', which is
        // what sends the refresh cookie on the panel's own origin. 'include'
        // would also send it cross-origin, where the server sets no
        // Access-Control-Allow-Credentials and the request would fail outright.
        const res = await fetch(`${this.apiBase}/auth/refresh`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ refresh_token: this.refreshToken }),
          // The controller+timer pattern request() uses, for the same reason:
          // fetch has no deadline of its own, and this one gates first paint.
          signal: controller.signal,
        })
        if (!res.ok) return false
        const json = await res.json()
        if (!json.success) return false
        const data = json.data as { token: string; refresh_token?: string }
        if (!data?.token) return false
        this.setTokenPair(data.token, data.refresh_token ?? null)
        return true
      } catch {
        // An abort lands here too, so a hang becomes the same false a
        // rejected cookie gives: one attempt, then the login form.
        return false
      } finally {
        clearTimeout(timer)
        this.refreshPromise = null
      }
    })()
    return this.refreshPromise
  }

  // Auth
  login(username: string, password: string, totpCode?: string, recoveryCode?: string) {
    return this.request<{ token: string; refresh_token?: string; expires_in?: number }>('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password, totp_code: totpCode, recovery_code: recoveryCode }),
    })
  }

  getSetupStatus() {
    return this.request<{ setup_required: boolean; setup_allowed_from_here?: boolean }>('/auth/setup-status')
  }

  setupAdmin(username: string, password: string) {
    return this.request<{ token: string; refresh_token?: string; expires_in?: number }>('/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    })
  }

  changePassword(currentPassword: string, newPassword: string) {
    return this.request('/auth/change-password', {
      method: 'POST',
      body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
    })
  }

  /** Where the account is signed in on the manager this page came from. */
  getLoginDevices() {
    return this.request<import('@/types/api').LoginDevice[]>('/auth/sessions').then((d) => listOf(d))
  }

  endLoginDevice(id: string) {
    return this.request(`/auth/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }

  endOtherLoginDevices() {
    return this.request('/auth/sessions', { method: 'DELETE' })
  }

  get2FAStatus() {
    return this.request<{ enabled: boolean }>('/auth/2fa/status')
  }

  setup2FA() {
    return this.request<{ secret: string; url: string }>('/auth/2fa/setup', { method: 'POST' })
  }

  verify2FA(secret: string, code: string) {
    return this.request('/auth/2fa/verify', {
      method: 'POST',
      body: JSON.stringify({ secret, code }),
    })
  }

  get2FARecoveryStatus() {
    return this.request<{ generated: boolean; remaining: number }>('/auth/2fa/recovery/status')
  }

  regenerate2FARecoveryCodes() {
    return this.request<{ codes: string[] }>('/auth/2fa/recovery', { method: 'POST' })
  }

  disable2FA(password: string, totpCode?: string) {
    return this.request<{ message: string }>('/auth/2fa', {
      method: 'DELETE',
      body: JSON.stringify({ password, totp_code: totpCode }),
    })
  }

  // Settings
  getSettings() {
    return this.request<Record<string, string>>('/settings')
  }

  updateSettings(settings: Record<string, string>) {
    return this.request('/settings', {
      method: 'PUT',
      body: JSON.stringify({ settings }),
    })
  }

  // Audit Logs
  getAuditLogs(page: number, limit: number, { kind }: { kind: import('@/types/api').AuditKind }) {
    const qs = new URLSearchParams({ page: String(page), limit: String(limit), kind })
    return this.request<AuditLogsResponse>(`/audit/logs?${qs.toString()}`)
  }

  clearAuditLogs(scope: { days?: number } = {}) {
    const qs = scope.days ? `?days=${scope.days}` : ''
    return this.request(`/audit/logs${qs}`, { method: 'DELETE' })
  }

  // Alerts. Row shapes live in types/api.ts alongside every other resource.
  getAlertChannels() {
    return this.request<import('@/types/api').AlertChannel[]>('/alerts/channels')
  }

  createAlertChannel(body: { name: string; type: string; config: Record<string, string>; enabled: boolean }) {
    return this.request('/alerts/channels', { method: 'POST', body: JSON.stringify(body) })
  }

  // Partial update — UpdateChannel uses NULLIF/COALESCE server-side, so
  // omitted fields keep their DB values (callers rely on this to avoid
  // round-tripping masked channel secrets).
  updateAlertChannel(id: number, body: { enabled?: boolean }) {
    return this.request(`/alerts/channels/${id}`, { method: 'PUT', body: JSON.stringify(body) })
  }

  deleteAlertChannel(id: number) {
    return this.request(`/alerts/channels/${id}`, { method: 'DELETE' })
  }

  testAlertChannel(id: number) {
    return this.request(`/alerts/channels/${id}/test`, { method: 'POST' })
  }

  getAlertRules() {
    return this.request<import('@/types/api').AlertRule[]>('/alerts/rules')
  }

  createAlertRule(body: {
    name: string
    type: string
    condition: string // JSON payload per rule type (see RulesSection.buildConditionForSubmit)
    channel_ids: string // JSON number array
    severity: string
    cooldown: number
    node_scope: string
    node_ids: string // JSON string array
    enabled: boolean
  }) {
    return this.request('/alerts/rules', { method: 'POST', body: JSON.stringify(body) })
  }

  updateAlertRule(id: number, body: { enabled?: boolean }) {
    return this.request(`/alerts/rules/${id}`, { method: 'PUT', body: JSON.stringify(body) })
  }

  deleteAlertRule(id: number) {
    return this.request(`/alerts/rules/${id}`, { method: 'DELETE' })
  }

  getAlertHistory(page: number, limit: number) {
    return this.request<{ items: import('@/types/api').AlertHistoryEntry[]; total: number }>(
      `/alerts/history?page=${page}&limit=${limit}`
    )
  }

  clearAlertHistory() {
    return this.request('/alerts/history', { method: 'DELETE' })
  }

  // System
  getSystemInfo() {
    return this.request<{ host: HostInfo; metrics: Metrics; version?: string; last_update?: import('@/types/api').LastUpdate | null }>('/system/info')
  }

  getTopProcesses() {
    return this.request<Array<{ pid: number; name: string; cpu: number; memory: number; status: string }>>('/system/processes')
  }

  // The range reaches the server. It always accepted one — GetOverview reads
  // ?range= and hands it to GetHistoryRange — but the client never sent it, so
  // every request got the 24h series downsampled to ~120 points and the "1h"
  // tab drew the five of them that fell inside the hour. Asking for the range
  // being displayed gets 60 one-minute points instead.
  getDashboardOverview(range?: string) {
    const q = range ? `?range=${encodeURIComponent(range)}` : ''
    return this.request<DashboardOverview>(`/system/overview${q}`)
  }

  // Just the series, for when the range changes and the host info has not.
  getMetricsHistory(range: string) {
    return this.request<import('@/types/api').MetricsPoint[]>(
      `/system/metrics-history?range=${encodeURIComponent(range)}`
    )
  }

  // System tuning
  getTuningStatus() {
    return this.request<TuningStatus>('/system/tuning')
  }

  applyTuning(categories?: string[]) {
    return this.request<{ message: string; output: string; timeout: number }>('/system/tuning/apply', {
      method: 'POST',
      body: JSON.stringify({ categories: categories || [] }),
    })
  }

  confirmTuning() {
    return this.request<{ message: string }>('/system/tuning/confirm', {
      method: 'POST',
    })
  }

  resetTuning() {
    return this.request<{ message: string; restored?: number }>('/system/tuning/reset', {
      method: 'POST',
    })
  }

  // System update
  checkUpdate() {
    return this.request<UpdateCheckResult>('/system/update-check')
  }

  // A node already on the latest release answers 200 with plain JSON and no
  // stream: that resolves 'up_to_date'. A refusal before the stream (another
  // update running, the quorum guard, a downgrade, an agent relay's code)
  // rejects with its code like any request(). An event with no step is the
  // cluster relay's `event: error` when the node's stream broke.
  runUpdateStream = holding(async (
    onProgress: (event: { step?: string; message: string }) => void
  ): Promise<'up_to_date' | 'streamed'> => {
    const res = await fetch(this.withNode('/system/update'), {
      method: 'POST',
      headers: this.streamHeaders({ 'Content-Type': 'application/json' }),
    })
    if (!res.ok) throw await errorFromResponse(res)
    if (res.headers.get('Content-Type')?.includes('application/json')) {
      const body = await res.json().catch(() => null) as { data?: { status?: string } } | null
      if (body?.data?.status === 'up_to_date') return 'up_to_date'
    }
    await this.readSSEStream<{ step?: string; message: string }>(res, onProgress)
    return 'streamed'
  })

  /**
   * POST to a raw-text streaming endpoint and hand chunks to the caller as
   * they arrive. Pages used to hand-roll this reader loop (and, worse, hit
   * `apiBase` directly — dropping the ?node= scope, so remote-node package
   * installs silently ran on the local node). The proxy's streaming allowlist
   * already covers these paths, so withNode is safe here.
   */
  postTextStream = holding(async (
    path: string,
    onChunk: (text: string) => void,
    opts: { body?: BodyInit | null; headers?: Record<string, string>; signal?: AbortSignal } = {}
  ): Promise<void> => {
    const res = await fetch(this.withNode(path), {
      method: 'POST',
      headers: this.streamHeaders(opts.headers ?? {}),
      body: opts.body ?? null,
      signal: opts.signal,
    })
    if (!res.ok) throw new Error(`Stream failed (${res.status})`)
    const reader = res.body?.getReader()
    if (!reader) throw new Error('No stream')
    const decoder = new TextDecoder()
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      onChunk(decoder.decode(value, { stream: true }))
    }
  })

  // System backup/restore
  downloadBackup = holding(async (): Promise<Blob> => {
    const res = await fetch(this.withNode('/system/backup'), {
      method: 'POST',
      headers: this.streamHeaders(),
    })
    if (!res.ok) throw await errorFromResponse(res)
    return res.blob()
  })

  getBackupSchedule() {
    return this.request<{
      schedule: import('@/types/api').BackupScheduleConfig
      files: import('@/types/api').BackupFile[]
      dir?: string
    }>('/system/backup/schedule')
  }

  updateBackupSchedule(cfg: { enabled: boolean; interval_hours: number; retention: number }, node?: string) {
    return this.request<{ message: string }>('/system/backup/schedule', {
      method: 'PUT',
      body: JSON.stringify(cfg),
      node,
    })
  }

  runBackupNow() {
    return this.request<{ message: string; name: string }>('/system/backup/schedule/run', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  async downloadBackupFile(name: string): Promise<Blob> {
    const res = await fetch(this.withNode(`/system/backup/files/download?name=${encodeURIComponent(name)}`), {
      headers: this.streamHeaders(),
    })
    if (!res.ok) throw await errorFromResponse(res)
    return res.blob()
  }

  // <img src> cannot carry an Authorization header, so the thumbnail route is
  // reached the same way plain-link downloads are. withNode keeps a grid on a
  // remote node showing that node's files.
  thumbnailUrl(path: string, size = 192) {
    const url = this.withNode(`/files/thumbnail?path=${encodeURIComponent(path)}&size=${size}`)
    // An <img> cannot carry an Authorization header, so the token rides in the
    // query the way the download link already does. See allowsQueryToken in
    // internal/api/middleware/auth.go for what that costs.
    return this.token ? `${url}&token=${encodeURIComponent(this.token)}` : url
  }

  listTrash() {
    return this.request<{ entries: TrashEntry[]; retentionDays: number }>('/files/trash')
  }

  restoreFromTrash(id: string, to?: string) {
    return this.request<{ restored: string }>('/files/trash/restore', {
      method: 'POST',
      body: JSON.stringify({ id, to }),
    })
  }

  /** Omit the id to empty the trash entirely. */
  purgeTrash(id?: string) {
    const q = id ? `?id=${encodeURIComponent(id)}` : ''
    return this.request<{ purged: string }>(`/files/trash${q}`, { method: 'DELETE' })
  }

  chmodPath(path: string, mode: string, recursive = false) {
    return this.request<{ path: string; mode: string }>('/files/chmod', {
      method: 'POST',
      body: JSON.stringify({ path, mode, recursive }),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  // Names or numeric ids both work: the container uid that caused the problem
  // is usually the one with no passwd entry, which is exactly when a name
  // cannot be used.
  chownPath(path: string, owner: { user?: string; group?: string }, recursive = false) {
    return this.request<{ path: string; uid: number; gid: number }>('/files/chown', {
      method: 'POST',
      body: JSON.stringify({ path, user: owner.user, group: owner.group, recursive }),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  createArchive(paths: string[], dest: string, format: 'tar.gz' | 'zip') {
    return this.request<{ dest: string }>('/files/archive', {
      method: 'POST',
      body: JSON.stringify({ paths, dest, format }),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  // Without overwrite, files already in dest answer 409 DESTINATION_EXISTS
  // with their number and the first of their names, and nothing is written.
  extractArchive(path: string, dest: string, opts?: { overwrite?: boolean }) {
    // skipped: links and devices, which extraction refuses to make.
    return this.request<{ dest: string; entries: number; skipped?: number }>('/files/extract', {
      method: 'POST',
      body: JSON.stringify({ path, dest, overwrite: opts?.overwrite || undefined }),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  /** local: of the panel this page came from, whatever server is selected. */
  getTLSStatus({ local = false } = {}) {
    return this.request<TLSStatus>('/system/tls', { local })
  }

  // The CA is a PEM, not JSON, so it cannot go through request(). withNode()
  // is what keeps it node-aware: each node runs its own authority, so browsing
  // a remote node must download THAT node's CA, not the local one's.
  async downloadCACert({ local = false } = {}): Promise<Blob> {
    const path = '/system/tls/ca.crt'
    const res = await fetch(local ? `${this.apiBase}${path}` : this.withNode(path), {
      headers: this.streamHeaders(),
    })
    if (!res.ok) throw await errorFromResponse(res)
    return res.blob()
  }

  // Restore from an archive the panel already holds. The upload path stays
  // for archives kept elsewhere.
  // saveFirst=false restores although the present state could not be backed up
  // (RESTORE_SAVE_FIRST_FAILED). An older server ignores it and never backs up.
  restoreBackupFile(name: string, saveFirst = true) {
    return this.request<RestoreAnswer>(`/system/restore/file${saveFirst ? '' : '?save_first=0'}`, {
      method: 'POST',
      body: JSON.stringify({ name }),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  deleteBackupFile(name: string) {
    return this.request<{ message: string }>(`/system/backup/files?name=${encodeURIComponent(name)}`, {
      method: 'DELETE',
    })
  }

  restoreBackup = holding(async (file: File, saveFirst = true): Promise<RestoreAnswer> => {
    const formData = new FormData()
    formData.append('backup', file)
    const res = await fetch(this.withNode(`/system/restore${saveFirst ? '' : '?save_first=0'}`), {
      method: 'POST',
      headers: this.streamHeaders(),
      body: formData,
    })
    // Read like request(): a refusal for the node's role is worded by its code.
    if (!res.ok) throw await errorFromResponse(res)
    return (await res.json()).data ?? {}
  })

  listProcesses() {
    return this.request<{ processes: ProcessInfo[]; total: number }>(
      '/system/processes/list'
    )
  }

  killProcess(pid: number, signal: string = 'TERM') {
    return this.request(`/system/processes/${pid}/kill`, {
      method: 'POST',
      body: JSON.stringify({ signal }),
    })
  }

  reniceProcess(pid: number, nice: number) {
    return this.request<{ message: string; pid: number; nice: number }>(`/system/processes/${pid}/renice`, {
      method: 'POST',
      body: JSON.stringify({ nice }),
    })
  }

  getPortMap(node?: string) {
    return this.request<PortMapRow[]>(`/system/portmap`, { node })
  }

  // The networks a node may scan, a scan that is running and the last result
  // of each network. 404 from a node older than the route.
  getLanScan(node?: string) {
    return this.request<import('@/types/api').LanScanStatus>('/network/scan', { node })
  }

  // Starts a scan of one of the node's own networks: the node runs nmap and
  // getLanScan says when it is done. LAN_SCAN_IN_PROGRESS while one runs,
  // TOOL_NOT_INSTALLED without nmap.
  startLanScan(network: string, ports: boolean, node?: string) {
    return this.request<{ started: boolean }>('/network/scan', { method: 'POST', body: JSON.stringify({ network, ports }), node })
  }

  cancelLanScan(node?: string) {
    return this.request<{ cancelled: boolean }>('/network/scan', { method: 'DELETE', node })
  }

  // What the operator writes of a device, kept by MAC on the node. One label
  // is written to several nodes with the same labelled_at, and a node keeps
  // the newer of what it has and what it is sent. LAN_DEVICE_INVALID names
  // the field.
  saveLanDevice(mac: string, label: { name: string; note: string; kind: string; watch: boolean; labelled_at: string }, node?: string) {
    return this.request<import('@/types/api').LanDevice>(`/network/devices/${encodeURIComponent(mac)}`, { method: 'PUT', body: JSON.stringify(label), node })
  }

  ackLanDevice(mac: string, node?: string) {
    return this.request<{ acked: boolean }>(`/network/devices/${encodeURIComponent(mac)}/ack`, { method: 'POST', node })
  }

  forgetLanDevice(mac: string, node?: string) {
    return this.request<{ deleted: boolean }>(`/network/devices/${encodeURIComponent(mac)}`, { method: 'DELETE', node })
  }

  // Has the node send a Wake-on-LAN packet for a device of its registry, on
  // one of its own networks. Whether the device woke is for the next scan to say.
  wakeLanDevice(mac: string, network: string, node?: string) {
    return this.request<{ sent: number }>(`/network/devices/${encodeURIComponent(mac)}/wake`, { method: 'POST', body: JSON.stringify({ network }), node })
  }

  // The racks a node keeps: drawings of what sits at which height, made in
  // the page. 404 from a node older than them.
  getRacks(node?: string) {
    return this.request<{ racks: import('@/types/api').LanRack[] }>('/network/racks', { node })
  }

  // One rack, written to several nodes with one updated_at; a node keeps the
  // newer of what it has and what it is sent. LAN_RACK_INVALID names the field.
  saveRack(id: string, doc: import('@/types/api').LanRackDoc, updated_at: string, node?: string) {
    return this.request<import('@/types/api').LanRack>(`/network/racks/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify({ doc, updated_at }), node })
  }

  // How often a node scans one of its networks by itself (0 = never), and
  // what it is told of the cluster's nodes there so it can stop when an
  // address is in conflict.
  setLanSchedule(schedule: { network: string; interval_minutes: number; ports_daily: boolean; known: import('@/types/api').LanKnownNode[] }, node?: string) {
    return this.request<import('@/types/api').LanSchedule>('/network/scan/schedule', { method: 'PUT', body: JSON.stringify(schedule), node })
  }

  // A Proxmox VE node's virtual machines and LXC containers; [] on any other
  // node. PVE_GUESTS_ERROR when Proxmox could not list them, 404 from a node
  // older than the route.
  getGuests(node?: string) {
    return this.request<import('@/types/api').PveGuest[]>('/system/guests', { node })
  }

  // Docker Containers
  getContainers(node?: string) {
    return this.request<Container[]>('/docker/containers', { node })
  }

  createContainer(spec: import('@/types/api').CreateContainerSpec) {
    // Pulls the image when it is not there.
    return this.request<{ id: string; message: string }>('/docker/containers', {
      method: 'POST',
      body: JSON.stringify(spec),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  startContainer(id: string) {
    return this.request(`/docker/containers/${id}/start`, { method: 'POST' })
  }

  stopContainer(id: string) {
    return this.request(`/docker/containers/${id}/stop`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  restartContainer(id: string) {
    return this.request(`/docker/containers/${id}/restart`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  inspectContainer(id: string) {
    return this.request<import('@/types/api').ContainerInspectDetail>(`/docker/containers/${id}/inspect`)
  }

  containerStats(id: string) {
    return this.request<{
      cpu_percent: number
      mem_usage: number
      mem_limit: number
      mem_percent: number
    }>(`/docker/containers/${id}/stats`)
  }

  containerStatsBatch() {
    return this.request<import('@/types/api').ContainerStatsResult[]>('/docker/containers/stats/batch')
  }

  removeContainer(id: string) {
    return this.request(`/docker/containers/${id}`, { method: 'DELETE', timeout: LONG_OP_TIMEOUT })
  }

  pauseContainer(id: string) {
    return this.request(`/docker/containers/${encodeURIComponent(id)}/pause`, { method: 'POST' })
  }

  unpauseContainer(id: string) {
    return this.request(`/docker/containers/${encodeURIComponent(id)}/unpause`, { method: 'POST' })
  }

  getContainerMetrics(id: string, range: '1h' | '6h' | '24h' = '1h') {
    return this.request<ContainerMetricPoint[]>(`/docker/containers/${id}/metrics?range=${range}`)
  }

  getContainerEvents(id: string, opts: { limit?: number; before?: number } = {}) {
    const qs = new URLSearchParams()
    if (opts.limit) qs.set('limit', String(opts.limit))
    if (opts.before) qs.set('before', String(opts.before))
    return this.request<ContainerEvent[]>(`/docker/containers/${id}/events?${qs.toString()}`)
  }

  // Docker Images
  getImages() {
    return this.request<DockerImage[]>('/docker/images')
  }

  pullImageStream = holding(async (
    imageName: string,
    onProgress: (event: { status?: string; progress?: string; id?: string; error?: string }) => void
  ): Promise<void> => {
    const res = await fetch(this.withNode('/docker/images/pull'), {
      method: 'POST',
      headers: this.streamHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ image: imageName }),
    })
    if (!res.ok) throw await errorFromResponse(res)
    // The answer is 200 before the pull has begun: how it went is in the
    // stream, and a stream that just ends is a pull that was cut off.
    let failure: string | null = null
    let complete = false
    await this.readSSEStream(res, (event: { status?: string; progress?: string; id?: string; error?: string }) => {
      if (event.error) failure = event.error
      else if (event.status === 'complete' && !event.id) complete = true
      else onProgress(event)
    })
    if (failure !== null) throw new Error(failure)
    if (!complete) throw new Error(translate('docker.streamCut', STREAM_CUT_FALLBACK))
  })

  removeImage(id: string) {
    return this.request(`/docker/images/${encodeURIComponent(id)}`, { method: 'DELETE', timeout: LONG_OP_TIMEOUT })
  }

  checkImageUpdates() {
    return this.request<import('@/types/api').ImageUpdateStatus[]>('/docker/images/updates', { timeout: LONG_OP_TIMEOUT })
  }

  // Docker Volumes
  getVolumes() {
    return this.request<DockerVolume[]>('/docker/volumes')
  }

  createVolume(name: string) {
    return this.request('/docker/volumes', {
      method: 'POST',
      body: JSON.stringify({ name }),
    })
  }

  removeVolume(name: string) {
    return this.request(`/docker/volumes/${name}`, { method: 'DELETE', timeout: LONG_OP_TIMEOUT })
  }

  // Docker Networks
  getNetworks() {
    return this.request<DockerNetwork[]>('/docker/networks')
  }

  createNetwork(name: string, driver: string = 'bridge') {
    return this.request('/docker/networks', {
      method: 'POST',
      body: JSON.stringify({ name, driver }),
    })
  }

  removeNetwork(id: string) {
    return this.request(`/docker/networks/${id}`, { method: 'DELETE' })
  }

  changeNetworkConnection(id: string, container: string, operation: 'connect' | 'disconnect') {
    return this.request(`/docker/networks/${encodeURIComponent(id)}/${operation}`, { method: 'POST', body: JSON.stringify({ container }) })
  }

  inspectNetwork(id: string) {
    return this.request<import('@/types/api').NetworkInspectDetail>(`/docker/networks/${encodeURIComponent(id)}/inspect`)
  }

  // Docker - Prune
  pruneContainers() {
    return this.request<import('@/types/api').PruneReport>('/docker/prune/containers', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  pruneImages() {
    return this.request<import('@/types/api').PruneReport>('/docker/prune/images', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  pruneVolumes() {
    return this.request<import('@/types/api').PruneReport>('/docker/prune/volumes', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  pruneNetworks() {
    return this.request<import('@/types/api').PruneReport>('/docker/prune/networks', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  pruneAll() {
    return this.request<import('@/types/api').PruneAllReport>('/docker/prune/all', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  // Docker - Hub Search
  searchDockerHub(query: string, limit: number = 25) {
    return this.request<import('@/types/api').DockerHubSearchResult[]>(
      `/docker/images/search?q=${encodeURIComponent(query)}&limit=${limit}`
    )
  }

  // Docker Compose
  getComposeProjects(node?: string, options: Pick<RequestOptions, 'signal' | 'timeout'> = {}) {
    return this.request<import('@/types/api').ComposeProjectWithStatus[]>('/docker/compose', { ...options, node })
  }

  // acknowledgeRisks lifts the analyser's risky tier (docker.sock, privileged,
  // host namespaces, …) after the operator has been shown the findings; it
  // never lifts the forbidden tier. Sent only when true, so an ordinary save's
  // body is unchanged.
  createComposeProject(name: string, yaml: string, acknowledgeRisks = false) {
    return this.request('/docker/compose', {
      method: 'POST',
      body: JSON.stringify({ name, yaml, acknowledge_risks: acknowledgeRisks || undefined }),
    })
  }

  getComposeProject(project: string) {
    return this.request<{ project: import('@/types/api').ComposeProject; yaml: string }>(`/docker/compose/${project}`)
  }

  // acknowledgeRisks: see createComposeProject.
  updateComposeProject(project: string, yaml: string, acknowledgeRisks = false) {
    return this.request(`/docker/compose/${project}`, {
      method: 'PUT',
      body: JSON.stringify({ yaml, acknowledge_risks: acknowledgeRisks || undefined }),
    })
  }

  deleteComposeProject(project: string, options?: { removeImages?: boolean; removeVolumes?: boolean }) {
    const params = new URLSearchParams()
    if (options?.removeImages) params.set('removeImages', 'true')
    if (options?.removeVolumes) params.set('removeVolumes', 'true')
    const qs = params.toString()
    return this.request(`/docker/compose/${project}${qs ? '?' + qs : ''}`, { method: 'DELETE', timeout: LONG_OP_TIMEOUT })
  }

  composeUp(project: string) {
    return this.request(`/docker/compose/${project}/up`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  applyHealthcheck(
    project: string,
    service: string,
    spec: HealthcheckSpec,
    replace: boolean,
    baseYamlSha256: string,
  ) {
    return this.request<{ yaml: string; backup_path: string }>(
      `/docker/compose/${encodeURIComponent(project)}/healthcheck/${encodeURIComponent(service)}`,
      {
        method: 'PUT',
        body: JSON.stringify({ ...spec, replace, base_yaml_sha256: baseYamlSha256 }),
      },
    )
  }

  removeHealthcheck(project: string, service: string, baseYamlSha256: string) {
    return this.request<{ yaml: string; backup_path: string }>(
      `/docker/compose/${encodeURIComponent(project)}/healthcheck/${encodeURIComponent(service)}`,
      {
        method: 'DELETE',
        body: JSON.stringify({ base_yaml_sha256: baseYamlSha256 }),
      },
    )
  }

  testHealthcheck(project: string, service: string, spec: HealthcheckSpec) {
    return this.request<HealthcheckTestResult>(
      `/docker/compose/${encodeURIComponent(project)}/healthcheck/${encodeURIComponent(service)}/test`,
      {
        method: 'POST',
        body: JSON.stringify(spec),
      },
    )
  }

  composeUpStream = holding(async (
    project: string,
    onEvent: (event: { phase: string; line: string }) => void
  ): Promise<void> => {
    const nodeParam = this._currentNode ? `?node=${this._currentNode}` : ''
    const res = await fetch(`${this.apiBase}/docker/compose/${encodeURIComponent(project)}/up-stream${nodeParam}`, {
      method: 'POST', headers: this.streamHeaders({ 'Content-Type': 'application/json' }),
    })
    if (!res.ok) throw new Error('Deploy failed')
    await this.readSSEStream(res, onEvent)
  })

  updateStackStream = holding(async (
    project: string,
    onEvent: (event: { phase: string; line: string }) => void
  ): Promise<void> => {
    const nodeParam = this._currentNode ? `?node=${this._currentNode}` : ''
    const res = await fetch(`${this.apiBase}/docker/compose/${encodeURIComponent(project)}/update-stream${nodeParam}`, {
      method: 'POST', headers: this.streamHeaders({ 'Content-Type': 'application/json' }),
    })
    if (!res.ok) throw new Error('Update failed')
    await this.readSSEStream(res, onEvent)
  })

  // migratePreflight runs the source-side dry-run for a node-to-node migration,
  // on the current node, which is the source the stack lives on. Slow (sizes
  // volumes/images), so generous timeout.
  migratePreflight(project: string, body: { targetNodeId: string; overwriteAcked: boolean }) {
    const nodeId = this._currentNode
    const q = nodeId ? `?node=${encodeURIComponent(nodeId)}` : ''
    return this.request<MigratePreflightReport>(
      `/docker/compose/${encodeURIComponent(project)}/migrate/preflight${q}`,
      { method: 'POST', body: JSON.stringify(body), timeout: 120000, local: true },
    )
  }

  // migrateStream cold-migrates the stack to targetNodeId and streams phase
  // events (preflight → quiesce → package → transfer → restore → up →
  // healthcheck → finalize, or rollback/error on failure), from the current
  // node, which is the source the stack lives on. acknowledgedRisks
  // is the agent stack's host access the operator said yes to: the lines of
  // the pre-flight's compose-risky warning, as shown. The target refuses each
  // risky finding of an agent's stack that is not among them.
  migrateStream = holding(async (
    project: string,
    body: { targetNodeId: string; disposition: MigrateDisposition; overwriteAcked: boolean; acknowledgedRisks?: string[]; rateLimitMbps?: number },
    onEvent: (event: MigratePhaseEvent) => void,
  ): Promise<void> => {
    const nodeId = this._currentNode
    const nodeParam = nodeId ? `?node=${encodeURIComponent(nodeId)}` : ''
    const res = await fetch(`${this.apiBase}/docker/compose/${encodeURIComponent(project)}/migrate${nodeParam}`, {
      method: 'POST', headers: this.streamHeaders({ 'Content-Type': 'application/json' }), body: JSON.stringify(body),
    })
    if (!res.ok) throw await errorFromResponse(res)
    await this.readSSEStream<MigratePhaseEvent>(res, onEvent)
  })

  private async readSSEStream<T = { phase: string; line: string }>(
    res: Response,
    onEvent: (event: T) => void
  ): Promise<void> {
    const reader = res.body?.getReader()
    if (!reader) throw new Error('No stream')
    const decoder = new TextDecoder()
    let buffer = ''
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split('\n')
      buffer = lines.pop() || ''
      for (const line of lines) {
        if (line.startsWith('data: ')) {
          try { onEvent(JSON.parse(line.slice(6))) } catch { /* skip */ }
        }
      }
    }
  }

  composeDown(project: string) {
    return this.request(`/docker/compose/${project}/down`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  getComposeServices(project: string) {
    return this.request<import('@/types/api').ComposeService[]>(`/docker/compose/${project}/services`)
  }

  restartComposeService(project: string, service: string) {
    return this.request(`/docker/compose/${project}/services/${service}/restart`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  stopComposeService(project: string, service: string) {
    return this.request(`/docker/compose/${project}/services/${service}/stop`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  startComposeService(project: string, service: string) {
    return this.request(`/docker/compose/${project}/services/${service}/start`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  getComposeEnv(project: string) {
    return this.request<{ content: string }>(`/docker/compose/${project}/env`)
  }

  updateComposeEnv(project: string, content: string) {
    return this.request(`/docker/compose/${project}/env`, {
      method: 'PUT',
      body: JSON.stringify({ content }),
    })
  }

  composeStop(project: string) {
    return this.request(`/docker/compose/${encodeURIComponent(project)}/stop`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  validateCompose(project: string, yaml?: string) {
    return this.request<import('@/types/api').ComposeValidationResult>(`/docker/compose/${encodeURIComponent(project)}/validate`, { method: 'POST', body: yaml === undefined ? undefined : JSON.stringify({ yaml }) })
  }

  async checkStackUpdates(project: string) {
    const check = await this.request<import('@/types/api').StackUpdateCheck>(`/docker/compose/${encodeURIComponent(project)}/check-updates`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
    // A server older than 0.108 answers null for a stack without containers.
    return { ...check, images: check.images ?? [] }
  }

  rollbackStack(project: string) {
    return this.request<{ output: string }>(`/docker/compose/${encodeURIComponent(project)}/rollback`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  hasRollback(project: string) {
    return this.request<import('@/types/api').RollbackInfo>(`/docker/compose/${encodeURIComponent(project)}/has-rollback`)
  }

  diffStack(name: string, yaml: string) {
    return this.request<DiffResult>(`/docker/compose/${encodeURIComponent(name)}/diff`, {
      method: 'POST',
      body: JSON.stringify({ yaml }),
    })
  }

  // acknowledge_risks: see createComposeProject. It rides the request body
  // rather than ImportRequest because it is an answer to a refusal, not part
  // of what the form collects.
  importFromGit(req: ImportRequest & { acknowledge_risks?: boolean }) {
    return this.request<{ project_name: string }>(`/docker/compose/import`, {
      method: 'POST',
      body: JSON.stringify(req),
    })
  }

  // File Manager
  listFiles(path: string) {
    return this.request<FileEntry[]>(`/files?path=${encodeURIComponent(path)}`)
  }

  // Reads text only. A binary answers 415 with NOT_TEXT_FILE — the caller is
  // expected to route those to a preview or a download rather than an editor,
  // because handing invalid bytes to Monaco and back rewrites the file as
  // U+FFFD replacement characters.
  readFile(path: string) {
    return this.request<{ content: string; size: number; kind: FileKind; modTime: string }>(
      `/files/read?path=${encodeURIComponent(path)}`,
    )
  }

  // expectModTime carries the timestamp the editor read, so a save can be
  // refused when the file moved on since. createOnly refuses to touch an
  // existing file at all, which is what "New file" needs — sharing this route
  // without it truncated whatever was already there.
  writeFile(path: string, content: string, opts?: { expectModTime?: string; createOnly?: boolean }) {
    return this.request<{ path: string; modTime?: string }>('/files/write', {
      method: 'POST',
      body: JSON.stringify({
        path,
        content,
        expect_mod_time: opts?.expectModTime,
        create_only: opts?.createOnly,
      }),
    })
  }

  createDir(path: string) {
    return this.request('/files/mkdir', {
      method: 'POST',
      body: JSON.stringify({ path }),
    })
  }

  // Deletes move to the trash unless permanent is set. The response says
  // whether it actually landed there — an entry on a different filesystem
  // cannot be renamed into the trash and is removed outright.
  deletePath(path: string, permanent = false) {
    const q = permanent ? '&permanent=true' : ''
    return this.request<{ path: string; trashed: boolean }>(
      `/files?path=${encodeURIComponent(path)}${q}`,
      { method: 'DELETE', timeout: LONG_OP_TIMEOUT },
    )
  }

  // Also the move: the server takes two absolute paths and creates the missing
  // parent, so a different directory in newPath moves rather than renames.
  // Without overwrite an existing destination answers 409 DESTINATION_EXISTS.
  renamePath(oldPath: string, newPath: string, opts?: { overwrite?: boolean }) {
    return this.request('/files/rename', {
      method: 'POST',
      body: JSON.stringify({ old_path: oldPath, new_path: newPath, overwrite: opts?.overwrite }),
    })
  }

  // Without overwrite an existing destination answers 409 DESTINATION_EXISTS,
  // the same code rename and upload use for the same collision.
  copyPath(src: string, dst: string, opts?: { overwrite?: boolean }) {
    return this.request<{ message: string; src: string; dst: string }>('/files/copy', {
      method: 'POST',
      body: JSON.stringify({ src, dst, overwrite: opts?.overwrite || undefined }),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  searchFiles(path: string, q: string, limit = 200) {
    return this.request<{ results: FileEntry[]; count: number; truncated: boolean; timed_out?: boolean }>(
      `/files/search?path=${encodeURIComponent(path)}&q=${encodeURIComponent(q)}&limit=${limit}`
    )
  }

  uploadFile = holding((
    destPath: string,
    file: File,
    onProgress?: (percent: number) => void,
    opts?: { overwrite?: boolean; signal?: AbortSignal },
  ): Promise<void> => {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      // An upload used to be unstoppable short of reloading the page. The
      // abort here is what makes the Cancel button real.
      if (opts?.signal) {
        if (opts.signal.aborted) {
          reject(new DOMException('Aborted', 'AbortError'))
          return
        }
        opts.signal.addEventListener('abort', () => xhr.abort(), { once: true })
      }
      xhr.onabort = () => reject(new DOMException('Aborted', 'AbortError'))
      xhr.open('POST', this.withNode('/files/upload'))

      for (const [k, v] of Object.entries(this.streamHeaders())) {
        xhr.setRequestHeader(k, v)
      }

      xhr.upload.onprogress = (e) => {
        if (e.lengthComputable && onProgress) {
          onProgress(Math.round((e.loaded / e.total) * 100))
        }
      }

      // A refusal carries its status and code, as request()'s does: the page
      // asks before replacing on a 409, and a plain Error had neither.
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          resolve()
          return
        }
        let body: unknown
        try {
          body = JSON.parse(xhr.responseText)
        } catch {
          // not JSON: the status is all there is
        }
        reject(apiErrorFrom(xhr.status, body))
      }

      // Never reached the panel: said as request() says it, in the operator's language.
      xhr.onerror = () => reject(new Error(translate('common.networkError', NETWORK_ERROR_FALLBACK)))

      const formData = new FormData()
      formData.append('path', destPath)
      if (opts?.overwrite) formData.append('overwrite', 'true')
      formData.append('file', file)
      xhr.send(formData)
    })
  })

  async downloadFile(path: string): Promise<Blob> {
    const headers: Record<string, string> = {}
    if (this.token) {
      headers['Authorization'] = `Bearer ${this.token}`
    }
    const res = await fetch(this.withNode(`/files/download?path=${encodeURIComponent(path)}`), { headers })
    if (!res.ok) throw await errorFromResponse(res)
    return res.blob()
  }

  // Logs
  getLogSources() {
    return this.request<Array<{ id: string; name: string; path: string; size: number; exists: boolean; custom: boolean; custom_id?: number; journal?: boolean }>>('/logs/sources')
  }

  /** The last lines of a log, or with `find` the last of the lines that match it, out of the whole log. */
  readLog(source: string, lines: number = 100, find?: { text: string; errors: boolean }) {
    const query = new URLSearchParams({ source, lines: String(lines) })
    if (find?.text) query.set('q', find.text)
    if (find?.errors) query.set('errors', '1')
    // `searched` is missing from a server older than 0.112, which answers the last lines whatever is asked.
    return this.request<{ source: string; lines: string[]; total_lines: number; searched?: boolean }>(`/logs/read?${query}`)
  }

  addCustomLogSource(name: string, path: string) {
    return this.request<{ id: number; source: { id: string; name: string; path: string; size: number; exists: boolean; custom: boolean; custom_id: number } }>('/logs/custom-sources', {
      method: 'POST',
      body: JSON.stringify({ name, path }),
    })
  }

  deleteCustomLogSource(id: number) {
    return this.request<{ message: string }>(`/logs/custom-sources/${id}`, { method: 'DELETE' })
  }

  // Cron Jobs
  getCronJobs() {
    return this.request<CronJob[]>('/cron')
  }

  createCronJob(schedule: string, command: string) {
    return this.request('/cron', {
      method: 'POST',
      body: JSON.stringify({ schedule, command }),
    })
  }

  // A job's id is its line number, which moves when a line above it comes or
  // goes. Each call says which line it means and the server refuses another
  // (CRON_CONFLICT): without it, Delete took out whatever job stood there now.
  updateCronJob(job: CronJob, schedule: string, command: string, enabled: boolean) {
    return this.request(`/cron/${job.id}`, {
      method: 'PUT',
      body: JSON.stringify({ schedule, command, enabled, expected_raw: job.raw }),
    })
  }

  deleteCronJob(job: CronJob) {
    return this.request(`/cron/${job.id}?expected_raw=${encodeURIComponent(job.raw)}`, { method: 'DELETE' })
  }

  runCronJob(job: CronJob) {
    return this.request<{ output: string; success: boolean; error?: string }>(
      `/cron/${job.id}/run?expected_raw=${encodeURIComponent(job.raw)}`,
      { method: 'POST', timeout: LONG_OP_TIMEOUT }
    )
  }
  /** When cron last started each command, and the timers made on the server. 404 from an older one. */
  getCronRuns() {
    return this.request<import('@/types/api').CronRuns>('/cron/runs')
  }
  getCronLogs() {
    return this.request<{ source: string; content: string }>('/cron/logs')
  }

  // Network
  getNetworkStatus() {
    return this.request<NetworkStatus>('/network/status')
  }

  // Whether the panel may change this host's network: only where netplan
  // writes it, and never on Proxmox VE. Older nodes answer 404 and could.
  getNetworkCapabilities() {
    return this.request<{ stack: string; platform: string; writable: boolean; reason?: string }>('/network/capabilities')
  }

  getNetworkInterfaces(node?: string) {
    return this.request<NetworkInterfaceInfo[]>('/network/interfaces', { node })
  }

  // The interface's saved netplan config, which the list endpoint does not
  // carry. The config dialog needs it to prefill the gateway: it used to open
  // with the field blank and send that blank back, deleting the default route
  // on every save.
  getInterfaceDetail(name: string) {
    return this.request<import('@/types/api').InterfaceDetail>(
      `/network/interfaces/${encodeURIComponent(name)}`
    )
  }

  configureInterface(name: string, config: InterfaceConfig) {
    return this.request(`/network/interfaces/${encodeURIComponent(name)}`, {
      method: 'PUT',
      body: JSON.stringify(config),
    })
  }

  applyNetworkConfig() {
    return this.request<{
      message: string
      rollback_pending: boolean
      timeout?: number
      deadline?: number
      /** netplan reported this and may have done half of it; the countdown runs all the same. */
      apply_error?: string
    }>('/network/apply', { method: 'POST' })
  }

  // Reaching this proves the network still works, which is the one thing a
  // bad apply takes away. Without it the previous configuration comes back
  // after a minute.
  /** Whether an apply waits to be kept, or a save to be applied. `unapplied` is absent from an older server. */
  getNetworkApplyStatus() {
    return this.request<{ rollback_pending: boolean; deadline?: number; unapplied?: boolean }>('/network/apply/status')
  }

  confirmNetworkConfig() {
    return this.request<{ message: string; rollback_pending: boolean }>('/network/apply/confirm', {
      method: 'POST',
    })
  }

  configureDNS(config: { servers: string[] }) {
    return this.request('/network/dns', {
      method: 'PUT',
      body: JSON.stringify(config),
    })
  }

  createBond(data: { name: string; mode: string; slaves: string[]; primary?: string }) {
    return this.request('/network/bonds', {
      method: 'POST',
      body: JSON.stringify(data),
    })
  }

  deleteBond(name: string) {
    return this.request(`/network/bonds/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    })
  }

  // Packages
  /** What can be updated by the lists the server already has; nothing is fetched. 404 from an older server. */
  getPendingUpdates() {
    return this.request<{ updates: PackageUpdate[]; total: number; security: number; lists_at?: string; reboot_required_since?: string }>('/packages/pending')
  }

  checkUpdates() {
    return this.request<{ updates: PackageUpdate[]; total: number; last_checked: string; warnings?: ApiWarning[] }>(
      '/packages/updates', { timeout: LONG_OP_TIMEOUT },
    )
  }

  // The package transaction running on the node, or else the last one it ran.
  getAptTransaction() {
    return this.request<{ transaction: AptTransaction | null }>('/packages/transaction')
  }

  /**
   * Streams a package transaction's log: POST /packages/upgrade or
   * /packages/install-stream start one, GET /packages/transaction/stream
   * follows one again. Unlike postTextStream, a refusal before the stream
   * starts comes back worded by its code — "a transaction is already
   * running", "Docker is not installed on a Proxmox host" — and carries the
   * code and details, as request()'s errors do.
   */
  async aptTransactionStream(
    path: string,
    onChunk: (text: string) => void,
    opts: { method?: 'GET' | 'POST'; body?: unknown; signal?: AbortSignal } = {},
  ): Promise<void> {
    const res = await fetch(this.withNode(path), {
      method: opts.method ?? 'POST',
      headers: this.streamHeaders(opts.body !== undefined ? { 'Content-Type': 'application/json' } : {}),
      body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
      signal: opts.signal,
    })
    if (!res.ok) {
      let code: string | undefined
      let details: Record<string, string> | undefined
      let message = `Stream failed (${res.status})`
      try {
        const json = await res.json()
        code = json.error?.code
        details = json.error?.details
        const sent = json.error?.message || message
        message = codeText(code, sent, details)
      } catch {
        // not JSON: keep the status
      }
      const err = new Error(message) as Error & { status?: number; code?: string; details?: Record<string, string> }
      err.status = res.status
      err.code = code
      err.details = details
      throw err
    }
    const reader = res.body?.getReader()
    if (!reader) throw new Error('No stream')
    const decoder = new TextDecoder()
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      onChunk(decoder.decode(value, { stream: true }))
    }
  }

  installPackage(name: string, node?: string) {
    return this.request('/packages/install', {
      method: 'POST',
      body: JSON.stringify({ name }),
      timeout: LONG_OP_TIMEOUT,
      node,
    })
  }

  removePackage(name: string) {
    return this.request('/packages/remove', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify({ name }),
    })
  }

  searchPackages(query: string) {
    return this.request<{ packages: PackageSearchResult[]; total: number; found?: number; query: string }>(
      `/packages/search?q=${encodeURIComponent(query)}`,
    )
  }

  getDockerStatus() {
    return this.request<DockerStatus>('/packages/docker-status')
  }

  getNodeStatus() {
    return this.request<{ installed: boolean; version: string; nvm_installed: boolean; npm_version: string }>(
      '/packages/node-status',
    )
  }

  getNodeVersions() {
    return this.request<{ versions: { version: string; active: boolean; lts: boolean }[]; current: string; remote_lts: string[] }>(
      '/packages/node-versions',
    )
  }

  switchNodeVersion(version: string) {
    return this.request<{ switched: string; output: string }>('/packages/node-switch', {
      method: 'POST',
      body: JSON.stringify({ version }),
    })
  }

  uninstallNodeVersion(version: string) {
    return this.request<{ removed: string; output: string }>('/packages/node-uninstall-version', {
      method: 'POST',
      body: JSON.stringify({ version }),
    })
  }

  // AI workspace — tmux-backed CLI sessions (internal/feature/ai)
  getAITools(user: string) {
    return this.request<AITools>(`/ai/tools?user=${encodeURIComponent(user)}`)
  }

  getAIDirs(user: string) {
    return this.request<AIDirs>(`/ai/dirs?user=${encodeURIComponent(user)}`)
  }

  getAISessions(options: Pick<RequestOptions, 'node' | 'signal' | 'timeout'> = {}) {
    return this.request<AISession[]>('/ai/sessions', options)
  }

  getAIProfiles(user: string, tool: string) {
    return this.request<AIProfiles>(`/ai/profiles?user=${encodeURIComponent(user)}&tool=${encodeURIComponent(tool)}`)
  }

  createAIProfile(body: { user: string; tool: AITool; name: string }) {
    return this.request<AIProfile>('/ai/profiles', { method: 'POST', body: JSON.stringify(body) })
  }

  deleteAIProfile(user: string, tool: string, name: string) {
    return this.request<{ deleted: string; tool: string; account: string }>(
      `/ai/profiles/${encodeURIComponent(tool)}/${encodeURIComponent(name)}?user=${encodeURIComponent(user)}`,
      { method: 'DELETE' }
    )
  }

  // `launch` is omitted for a session with no options, so the body of an
  // untouched dialog is byte-for-byte the one every earlier panel sent.
  createAISession(body: { tool: AITool; cwd: string; run_as: string; title?: string; profile?: string; launch?: AILaunchOptions }) {
    return this.request<AISession>('/ai/sessions', { method: 'POST', body: JSON.stringify(body) })
  }

  renameAISession(id: string, title: string) {
    return this.request<{ id: string; title: string }>(`/ai/sessions/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ title }),
    })
  }

  rerunAISession(id: string) {
    return this.request<{ id: string; state: string }>(`/ai/sessions/${encodeURIComponent(id)}/rerun`, { method: 'POST' })
  }

  restartAISession(id: string) {
    return this.request<{ id: string; state: string }>(`/ai/sessions/${encodeURIComponent(id)}/restart`, { method: 'POST' })
  }

  deleteAISession(id: string) {
    return this.request<{ deleted: string }>(`/ai/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }

  // The session's history and screen as plain text (tmux keeps the history;
  // the browser holds only the screen).
  getAISessionText(id: string) {
    return this.request<{ text: string }>(`/ai/sessions/${encodeURIComponent(id)}/text`)
  }

  // The history view's copy: coloured, down to the screen's last row, with
  // the pane's size. None (empty text) for a program in the alternate screen
  // or a pane scrolled back in copy mode.
  getAISessionScrollback(id: string) {
    return this.request<{ alternate: boolean; copy_mode: boolean; cols: number; rows: number; text: string }>(`/ai/sessions/${encodeURIComponent(id)}/scrollback`)
  }

  // The terminal page's snippets and key rows. They belong to the operator,
  // not to a node's sessions: always asked of the node the page came from,
  // whichever node is being looked at.
  getTerminalPrefs() {
    return this.request<TerminalPrefs>('/ai/prefs', { local: true })
  }

  putTerminalSnippets(snippets: TerminalSnippet[]) {
    return this.request<{ snippets: TerminalSnippet[] }>('/ai/prefs/snippets', { method: 'PUT', body: JSON.stringify({ snippets }), local: true })
  }

  putTerminalKeysets(keysets: TerminalPrefs['keysets']) {
    return this.request<{ keysets: TerminalPrefs['keysets'] }>('/ai/prefs/keysets', { method: 'PUT', body: JSON.stringify({ keysets }), local: true })
  }

  // One file into the session's upload directory on the node it runs on
  // (POST /ai/sessions/:id/upload); answers with its absolute path there. The
  // error carries the server's code, for the page to say what went wrong.
  uploadAISessionFile = holding((id: string, file: File): Promise<{ path: string; name: string; size: number }> => {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      xhr.open('POST', this.withNode(`/ai/sessions/${encodeURIComponent(id)}/upload`))
      for (const [k, v] of Object.entries(this.streamHeaders())) xhr.setRequestHeader(k, v)
      const fail = (message: string, code = '') => reject(Object.assign(new Error(message), { code }))
      xhr.onload = () => {
        let json: { success?: boolean; data?: { path: string; name: string; size: number }; error?: { code?: string; message?: string } } = {}
        try { json = JSON.parse(xhr.responseText) } catch { /* not the panel's envelope */ }
        if (xhr.status >= 200 && xhr.status < 300 && json.success && json.data) resolve(json.data)
        else fail(json.error?.message || `Upload failed (${xhr.status})`, json.error?.code || (xhr.status === 413 ? 'FILE_TOO_LARGE' : ''))
      }
      xhr.onerror = () => fail('Network error')
      const form = new FormData()
      form.append('file', file)
      xhr.send(form)
    })
  })

  // Disk Management - Tool Status

  installSmartmontools() {
    return this.request<{ message: string; output: string }>('/disks/install-smartmontools', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
    })
  }

  // Disk Management - Overview
  getDiskOverview() {
    return this.request<BlockDevice[]>('/disks/overview')
  }

  getDiskSmart(device: string) {
    return this.request<SmartInfo>(`/disks/${encodeURIComponent(device)}/smart`)
  }

  runSmartTest(device: string, type: 'short' | 'long') {
    return this.request<{ message: string; type: string; minutes?: number; output: string }>(
      `/disks/${encodeURIComponent(device)}/smart/test`,
      { method: 'POST', body: JSON.stringify({ type }) }
    )
  }


  // The answer is a list of one: the folder, with what is in it as children.
  // Read as the folder itself, it had no size and no children, and every scan
  // came out as "0 B" and an empty folder.
  async getDiskUsage(path: string, depth: number = 1): Promise<DiskUsageEntry | null> {
    const answer = await this.request<DiskUsageEntry[] | DiskUsageEntry>('/disks/usage', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify({ path, depth }),
    })
    return Array.isArray(answer) ? answer[0] ?? null : answer
  }

  // Disk Management - Partitions
  createPartition(device: string, data: { start: string; end: string; fs_type: string; format?: boolean }) {
    return this.request(`/disks/${encodeURIComponent(device)}/partitions`, {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify(data),
    })
  }

  createPartitionTable(device: string) {
    return this.request(`/disks/${encodeURIComponent(device)}/partition-table`, { method: 'POST' })
  }

  deletePartition(device: string, partition: string) {
    return this.request(`/disks/${encodeURIComponent(device)}/partitions/${encodeURIComponent(partition)}`, {
      method: 'DELETE',
    })
  }

  // Disk Management - Filesystems
  getFilesystems() {
    return this.request<Filesystem[]>('/filesystems')
  }

  formatPartition(data: { device: string; fs_type: string; label?: string }) {
    return this.request('/filesystems/format', {
      method: 'POST',
      body: JSON.stringify(data),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  // persist writes an fstab entry so the mount survives a reboot. Network
  // shares always got one; block devices never did, so a data disk attached
  // here vanished on the next boot while an SMB share attached on the same
  // screen did not.
  mountFilesystem(data: {
    device: string
    mount_point: string
    fs_type?: string
    options?: string
    persist?: boolean
  }) {
    return this.request<{ message: string; persisted: boolean }>('/filesystems/mount', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify(data),
    })
  }

  // forget drops the fstab entry too. Without it, unmounting a persisted disk
  // looks like it worked and then undoes itself at the next restart.
  unmountFilesystem(mountPoint: string, forget = false) {
    return this.request<{ message: string; unmounted: boolean; forgot: boolean }>('/filesystems/unmount', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify({ mount_point: mountPoint, forget }),
    })
  }

  checkFilesystemExpand() {
    return this.request<ExpandCandidate[]>('/filesystems/expand-check')
  }

  // Network shares (SMB/NFS). Mutations post the mount point in the body
  // rather than the path — a filesystem path in a URL segment needs escaping
  // that buys nothing here, and /filesystems/unmount already works this way.
  getNetworkShares() {
    return this.request<{ shares: NetworkShare[] }>('/disks/network-shares')
  }

  addNetworkShare(data: NetworkShareInput) {
    return this.request<{ message: string; mount_point: string }>('/disks/network-shares', {
      method: 'POST',
      body: JSON.stringify(data),
    })
  }

  testNetworkShare(data: NetworkShareInput) {
    return this.request<{ ok: boolean; message?: string; warning?: string }>('/disks/network-shares/test', {
      method: 'POST',
      body: JSON.stringify(data),
    })
  }

  removeNetworkShare(mountPoint: string) {
    return this.request<{ message: string }>('/disks/network-shares/remove', {
      method: 'POST',
      body: JSON.stringify({ mount_point: mountPoint }),
    })
  }

  mountNetworkShare(mountPoint: string) {
    return this.request<{ message: string }>('/disks/network-shares/mount', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify({ mount_point: mountPoint }),
    })
  }

  unmountNetworkShare(mountPoint: string) {
    return this.request<{ message: string }>('/disks/network-shares/unmount', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify({ mount_point: mountPoint }),
    })
  }

  discoverNetworkShares(type: string, server: string, username?: string) {
    const q = new URLSearchParams({ type, server })
    if (username) q.set('username', username)
    return this.request<{ shares: string[] }>(`/disks/network-shares/discover?${q}`)
  }

  getNetworkShareTools() {
    return this.request<NetworkShareTools>('/disks/network-shares/tools')
  }

  installNetworkShareTools(type: string) {
    return this.request<{ message: string; output: string }>(
      `/disks/network-shares/tools/install?type=${encodeURIComponent(type)}`,
      { method: 'POST', timeout: LONG_OP_TIMEOUT },
    )
  }

  expandFilesystem(source: string) {
    return this.request<{ message: string; steps: string[] }>('/filesystems/expand', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify({ source }),
    })
  }

  // Disk Management - LVM. ?warnings=1 has the server answer with what LVM
  // printed beside its report; an older node ignores it and sends the bare list.
  getLVMPVs() {
    return this.request<LVMList<PhysicalVolume>>('/lvm/pvs?warnings=1').then(lvmReport)
  }

  getLVMVGs() {
    return this.request<LVMList<VolumeGroup>>('/lvm/vgs?warnings=1').then(lvmReport)
  }

  getLVMLVs() {
    return this.request<LVMList<LogicalVolume>>('/lvm/lvs?warnings=1').then(lvmReport)
  }

  // Without force a device that already holds something is refused with
  // DISK_NOT_EMPTY naming what is there.
  createPV(device: string, force = false) {
    return this.request('/lvm/pvs', {
      method: 'POST',
      body: JSON.stringify({ device, force }),
    })
  }

  createVG(name: string, pvs: string[]) {
    return this.request('/lvm/vgs', {
      method: 'POST',
      body: JSON.stringify({ name, pvs }),
    })
  }

  createLV(name: string, vg: string, size: string) {
    return this.request('/lvm/lvs', {
      method: 'POST',
      body: JSON.stringify({ name, vg, size }),
    })
  }

  // DELETE /lvm/vgs/:name has been registered and implemented since LVM
  // landed, with no caller — so an operator who created a volume group by
  // mistake could not remove it from the panel at all.
  removeVG(name: string) {
    return this.request(`/lvm/vgs/${encodeURIComponent(name)}`, { method: 'DELETE' })
  }

  removePV(name: string) {
    // LVM reports PVs as "/dev/sdb1"; an encoded slash in a path segment is
    // at best awkward to route, so the device name travels bare and the
    // handler puts the prefix back. It accepts either form regardless.
    const device = name.replace(/^\/dev\//, '')
    return this.request(`/lvm/pvs/${encodeURIComponent(device)}`, { method: 'DELETE' })
  }

  removeLV(vg: string, name: string) {
    return this.request(`/lvm/lvs/${encodeURIComponent(vg)}/${encodeURIComponent(name)}`, { method: 'DELETE' })
  }

  // shrink confirms a size smaller than the volume's; without it the server
  // answers LV_SHRINK_CONFIRM_REQUIRED.
  resizeLV(data: { vg: string; name: string; size: string; shrink?: boolean }) {
    return this.request('/lvm/lvs/resize', {
      method: 'POST',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify(data),
    })
  }

  // Disk Management - RAID
  getRAIDArrays() {
    return this.request<RAIDArray[]>('/raid')
  }

  createRAID(data: { name: string; level: string; devices: string[] }) {
    return this.request('/raid', {
      method: 'POST',
      body: JSON.stringify(data),
    })
  }

  deleteRAID(name: string) {
    return this.request(`/raid/${encodeURIComponent(name)}`, { method: 'DELETE' })
  }

  addRAIDDisk(name: string, device: string) {
    return this.request(`/raid/${encodeURIComponent(name)}/add`, {
      method: 'POST',
      body: JSON.stringify({ device }),
    })
  }

  removeRAIDDisk(name: string, device: string) {
    return this.request(`/raid/${encodeURIComponent(name)}/remove`, {
      method: 'POST',
      body: JSON.stringify({ device }),
    })
  }

  // Disk Management - Swap
  getSwapInfo() {
    return this.request<SwapInfo>('/swap')
  }

  // force writes swap over a device that holds data; without it the server
  // answers DISK_NOT_EMPTY naming what is there.
  createSwap(data: { type: string; path?: string; size_mb?: number; device?: string; force?: boolean }) {
    return this.request<{ message: string; persisted?: boolean }>('/swap', {
      method: 'POST',
      body: JSON.stringify(data),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  removeSwap(path: string) {
    return this.request<{ message: string; kept?: boolean }>('/swap', {
      method: 'DELETE',
      timeout: LONG_OP_TIMEOUT,
      body: JSON.stringify({ path }),
    })
  }


  checkSwapResize(path: string) {
    return this.request<{
      current_size_mb: number
      disk_free_mb: number
      max_size_mb: number
      swap_used_mb: number
      ram_free_mb: number
      swapoff_safe: boolean
    }>(`/swap/resize-check?path=${encodeURIComponent(path)}`)
  }

  resizeSwap(data: { path: string; new_size_mb: number }) {
    return this.request<{
      success: boolean
      steps: Array<{ name: string; status: string; output: string }>
      message?: string
    }>('/swap/resize', {
      method: 'PUT',
      body: JSON.stringify(data),
      timeout: LONG_OP_TIMEOUT,
    })
  }

  // WireGuard VPN
  getWireGuardStatus() {
    return this.request<import('@/types/api').WireGuardStatus>('/network/wireguard/status')
  }

  installWireGuard() {
    return this.request<{ message: string; warnings?: ApiWarning[] }>('/network/wireguard/install', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  getWireGuardInterfaces() {
    return this.request<import('@/types/api').WireGuardInterface[]>('/network/wireguard/interfaces')
  }

  wireGuardInterfaceUp(name: string) {
    return this.request<{ message: string }>(`/network/wireguard/interfaces/${encodeURIComponent(name)}/up`, { method: 'POST' })
  }

  wireGuardInterfaceDown(name: string) {
    return this.request<{ message: string }>(`/network/wireguard/interfaces/${encodeURIComponent(name)}/down`, { method: 'POST' })
  }

  createWireGuardConfig(name: string, content: string) {
    return this.request<{ message: string }>('/network/wireguard/configs', {
      method: 'POST',
      body: JSON.stringify({ name, content }),
    })
  }

  getWireGuardConfig(name: string) {
    return this.request<{ name: string; content: string ; keeps_key?: boolean }>(`/network/wireguard/configs/${encodeURIComponent(name)}`)
  }

  updateWireGuardConfig(name: string, content: string) {
    return this.request<{ message: string }>(`/network/wireguard/configs/${encodeURIComponent(name)}`, {
      method: 'PUT',
      body: JSON.stringify({ content }),
    })
  }

  deleteWireGuardConfig(name: string) {
    return this.request<{ message: string }>(`/network/wireguard/configs/${encodeURIComponent(name)}`, { method: 'DELETE' })
  }

  generateWireGuardKeypair() {
    return this.request<{ private_key: string; public_key: string }>('/network/wireguard/keypair', { method: 'POST' })
  }

  addWireGuardPeer(name: string, peer: {
    public_key: string
    preshared_key?: string
    allowed_ips: string[]
    endpoint?: string
    persistent_keepalive?: number
  }) {
    return this.request<{ message: string; public_key: string }>(
      `/network/wireguard/configs/${encodeURIComponent(name)}/peers`,
      { method: 'POST', body: JSON.stringify(peer) }
    )
  }

  removeWireGuardPeer(name: string, publicKey: string) {
    return this.request<{ message: string }>(
      `/network/wireguard/configs/${encodeURIComponent(name)}/peers?public_key=${encodeURIComponent(publicKey)}`,
      { method: 'DELETE' }
    )
  }

  setWireGuardAutostart(name: string, enabled: boolean) {
    return this.request<{ message: string; enabled: boolean }>(
      `/network/wireguard/configs/${encodeURIComponent(name)}/autostart`,
      { method: 'POST', body: JSON.stringify({ enabled }) }
    )
  }

  // Tailscale VPN
  getTailscaleStatus() {
    return this.request<import('@/types/api').TailscaleStatus>('/network/tailscale/status')
  }

  // installTailscale uses SSE streaming — call via fetch directly in component


  tailscaleUp(authKey?: string, exitNode?: string) {
    return this.request<{ message: string } | { needs_auth: boolean; auth_url: string }>('/network/tailscale/up', {
      method: 'POST',
      body: JSON.stringify({ auth_key: authKey, exit_node: exitNode }),
    })
  }

  tailscaleDown() {
    return this.request<{ message: string }>('/network/tailscale/down', { method: 'POST' })
  }

  tailscaleLogout() {
    return this.request<{ message: string }>('/network/tailscale/logout', { method: 'POST' })
  }

  getTailscalePeers() {
    return this.request<import('@/types/api').TailscalePeer[]>('/network/tailscale/peers')
  }

  // force accepts routes that overlap a network this host is on.
  setTailscalePreferences(options: { exit_node?: string; accept_routes?: boolean; advertise_exit_node?: boolean }, force = false) {
    return this.request<{ message: string }>(`/network/tailscale/preferences${force ? '?force=true' : ''}`, {
      method: 'PUT',
      body: JSON.stringify(options),
    })
  }

  // Firewall (UFW)
  // installed, manager and pve are absent from nodes older than Proxmox VE
  // support: read them as an installed ufw.
  getFirewallStatus() {
    return this.request<{
      active: boolean
      default_incoming: string
      default_outgoing: string
      installed?: boolean
      manager?: 'ufw' | 'pve-firewall' | 'none'
      pve?: { enabled: boolean; running: boolean; raw: string }
    }>('/firewall/status')
  }

  enableFirewall(force = false) {
    return this.request<{ message: string }>(`/firewall/enable${force ? '?force=true' : ''}`, { method: 'POST' })
  }

  disableFirewall() {
    return this.request<{ message: string }>('/firewall/disable', { method: 'POST' })
  }

  getFirewallRules() {
    return this.request<{ rules: Array<{ number: number; to: string; action: string; from: string; comment: string; v6: boolean }>; total: number; pending?: string[] }>('/firewall/rules')
  }

  addFirewallRule(data: { action: string; port: string; protocol: string; from: string; to: string; comment: string }, force = false) {
    return this.request<{ message: string; output: string }>(`/firewall/rules${force ? '?force=true' : ''}`, {
      method: 'POST',
      body: JSON.stringify(data),
    })
  }

  deleteFirewallRule(number: number, force = false) {
    return this.request<{ message: string }>(`/firewall/rules/${number}${force ? '?force=true' : ''}`, { method: 'DELETE' })
  }

  // Fail2ban
  getFail2banStatus() {
    return this.request<{ installed: boolean; running: boolean; version: string }>('/fail2ban/status')
  }

  installFail2ban() {
    return this.request<{ message: string; warnings?: ApiWarning[] }>('/fail2ban/install', { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  getFail2banTemplates() {
    return this.request<{ templates: Array<{ id: string; name: string; description: string; filter: string; log_path: string; max_retry: number; ban_time: number; find_time: number; available: boolean }> }>('/fail2ban/templates')
  }

  createFail2banJail(data: { id: string; max_retry: number; ban_time: number; find_time: number; log_path?: string; name?: string; filter?: string; ignoreip?: string }) {
    return this.request<{ message: string }>('/fail2ban/jails', {
      method: 'POST',
      body: JSON.stringify(data),
    })
  }

  deleteFail2banJail(name: string) {
    return this.request<{ message: string }>(`/fail2ban/jails/${encodeURIComponent(name)}`, { method: 'DELETE' })
  }

  getFail2banJails() {
    return this.request<{ jails: Array<{ name: string; enabled: boolean; filter: string; banned_count: number; total_banned: number; banned_ips: string[]; max_retry: number; ban_time: string; find_time: string; ignoreip: string }>; total: number }>('/fail2ban/jails')
  }

  getFail2banJailDetail(name: string) {
    return this.request<{ name: string; enabled: boolean; filter: string; banned_count: number; total_banned: number; banned_ips: string[]; max_retry: number; ban_time: string; find_time: string; ignoreip: string }>(`/fail2ban/jails/${encodeURIComponent(name)}`)
  }

  updateFail2banJailConfig(name: string, config: { max_retry?: number; ban_time?: string; find_time?: string; ignoreip?: string }) {
    return this.request<{ message: string }>(`/fail2ban/jails/${encodeURIComponent(name)}/config`, {
      method: 'PUT',
      body: JSON.stringify(config),
    })
  }

  enableFail2banJail(name: string) {
    return this.request<{ message: string }>(`/fail2ban/jails/${encodeURIComponent(name)}/enable`, { method: 'POST' })
  }

  disableFail2banJail(name: string) {
    return this.request<{ message: string }>(`/fail2ban/jails/${encodeURIComponent(name)}/disable`, { method: 'POST' })
  }

  unbanFail2banIP(jail: string, ip: string) {
    return this.request<{ message: string }>(`/fail2ban/jails/${encodeURIComponent(jail)}/unban`, {
      method: 'POST',
      body: JSON.stringify({ ip }),
    })
  }

  // Docker Firewall (DOCKER-USER chain)
  getDockerFirewall() {
    return this.request<{
      ports: Array<{
        container_name: string
        container_ip: string
        host_port: number
        container_port: number
        protocol: string
        host_ip: string
      }>
      rules: Array<{
        number: number
        port: number
        protocol: string
        source: string
        action: string
        /** Tied to a container's old address: it blocks nothing. */
        stale?: boolean
      }>
      // false when Docker is not installed and neither chain exists.
      docker_installed?: boolean
    }>('/firewall/docker')
  }

  addDockerUserRule(data: { port: number; protocol: string; source: string; action: string }) {
    return this.request<{ message: string }>('/firewall/docker/rules', {
      method: 'POST',
      body: JSON.stringify(data),
    })
  }

  deleteDockerUserRule(number: number) {
    return this.request<{ message: string }>(`/firewall/docker/rules/${number}`, { method: 'DELETE' })
  }

  // Systemd Services
  listServices() {
    return this.request<{ services: ServiceInfo[]; total: number }>('/system/services')
  }

  startService(name: string) {
    return this.request<ServiceSettled>(`/system/services/${name}/start`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  stopService(name: string, confirm?: string) {
    return this.request<ServiceSettled>(`/system/services/${name}/stop${confirmQuery(confirm)}`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  restartService(name: string, confirm?: string) {
    return this.request<ServiceSettled>(`/system/services/${name}/restart${confirmQuery(confirm)}`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  enableService(name: string) {
    return this.request<{ message: string }>(`/system/services/${name}/enable`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  disableService(name: string, confirm?: string) {
    return this.request<{ message: string }>(`/system/services/${name}/disable${confirmQuery(confirm)}`, { method: 'POST', timeout: LONG_OP_TIMEOUT })
  }

  getServiceLogs(name: string, lines?: number) {
    const qs = lines ? `?lines=${lines}` : ''
    return this.request<{ logs: string }>(`/system/services/${name}/logs${qs}`)
  }

  getServiceDeps(name: string) {
    return this.request<ServiceDeps>(`/system/services/${name}/deps`)
  }

  getServiceUnit(name: string) {
    return this.request<{ unit: string }>(`/system/services/${name}/cat`)
  }

  // App Store
  getAppStoreCategories() {
    return this.request<AppStoreCategory[]>('/appstore/categories')
  }

  getAppStoreApps(category?: string) {
    const query = category ? `?category=${category}` : ''
    return this.request<AppStoreApp[]>(`/appstore/apps${query}`)
  }

  getAppStoreApp(id: string) {
    return this.request<AppStoreAppDetail>(`/appstore/apps/${id}`)
  }

  refreshAppStore() {
    return this.request<{ message: string; apps: number; categories: number; stale?: boolean }>('/appstore/refresh', { method: 'POST' })
  }

  getAppStoreStatus() {
    return this.request<import('@/types/api').AppStoreStatus>('/appstore/status')
  }

  /**
   * Install an app-store app, streaming SSE progress events. Pre-flight
   * rejections (port/name conflicts, already installed) arrive as a JSON error
   * envelope before any SSE — surfaced as a thrown Error carrying the server
   * error `code` so callers can keep their code-specific toasts.
   */
  installAppStream = holding(async <T = { phase: string; line: string }>(
    appId: string,
    body: unknown,
    onEvent: (event: T) => void,
    signal?: AbortSignal
  ): Promise<void> => {
    const res = await fetch(this.withNode(`/appstore/apps/${encodeURIComponent(appId)}/install`), {
      method: 'POST',
      headers: this.streamHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
      signal,
    })
    if (!res.ok) {
      let errBody: { code?: string; message?: string } = {}
      try {
        errBody = (await res.json())?.error ?? {}
      } catch {
        // non-JSON error body — fall through with the bare status
      }
      const err = new Error(errBody.message || `Install failed (${res.status})`) as Error & {
        code?: string
      }
      err.code = errBody.code
      throw err
    }
    await this.readSSEStream<T>(res, onEvent)
  })

  // Cluster
  getClusterStatus() {
    return this.request<ClusterStatus>('/cluster/status')
  }

  getClusterInterfaces() {
    return this.request<ClusterInterfacesResponse>('/cluster/interfaces')
  }

  initCluster(name: string, advertiseAddress: string) {
    return this.request<ClusterInitResponse>('/cluster/init', {
      method: 'POST',
      body: JSON.stringify({ name, advertise_address: advertiseAddress }),
    })
  }

  joinCluster(leaderAddress: string, token: string, caPin: string, advertiseAddress?: string) {
    return this.request<{ message: string; cluster_name: string; node_id: string; restart: boolean }>('/cluster/join', {
      method: 'POST',
      body: JSON.stringify({ leader_address: leaderAddress, token, ca_pin: caPin, advertise_address: advertiseAddress }),
    })
  }

  getClusterOverview() {
    return this.request<ClusterOverview>('/cluster/overview').then(settleNodes)
  }

  getClusterNodes() {
    return this.request<ClusterNodesResponse>('/cluster/nodes').then(settleNodes)
  }

  createClusterToken(ttl?: string, kind: 'manager' | 'agent' = 'manager') {
    return this.request<ClusterTokenResponse>('/cluster/token', {
      method: 'POST',
      body: JSON.stringify({ ttl: ttl || '', kind }),
    })
  }

  /** force: the answer to a refusal with CLUSTER_QUORUM, once asked about. */
  removeClusterNode(nodeId: string, force = false) {
    return this.request<{ removed: string }>(`/cluster/nodes/${encodeURIComponent(nodeId)}${force ? '?force=true' : ''}`, {
      method: 'DELETE',
    })
  }

  listClusterTokens() {
    return this.request<{ tokens: ClusterTokenInfo[] }>('/cluster/tokens')
  }

  revokeClusterToken(id: string) {
    return this.request<{ revoked: string }>(`/cluster/tokens/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    })
  }

  updateClusterNodeAddress(nodeId: string, apiAddress: string, grpcAddress: string) {
    return this.request<{ node_id: string; api_address: string; grpc_address: string }>(
      `/cluster/nodes/${encodeURIComponent(nodeId)}/address`,
      {
        method: 'PATCH',
        body: JSON.stringify({ api_address: apiAddress, grpc_address: grpcAddress }),
      }
    )
  }

  leaveCluster(force = false) {
    const q = force ? '?force=true' : ''
    return this.request<ClusterExitResponse>(`/cluster/leave${q}`, { method: 'POST' })
  }

  getTerminalSessions() {
    return this.request<{ sessions: TerminalSession[] }>('/terminal/sessions')
  }

  getTerminalInfo() {
    return this.request<TerminalInfo>('/terminal/info')
  }

  getClusterEvents(limit?: number) {
    const params = limit ? `?limit=${limit}` : ''
    return this.request<ClusterEventsResponse>(`/cluster/events${params}`)
  }

  updateClusterNodeLabels(nodeId: string, labels: Record<string, string>) {
    return this.request<{ node_id: string; labels: Record<string, string> }>(`/cluster/nodes/${encodeURIComponent(nodeId)}/labels`, {
      method: 'PATCH',
      body: JSON.stringify({ labels }),
    })
  }

  renameCluster(name: string) {
    return this.request<{ name: string }>('/cluster/name', {
      method: 'PUT',
      body: JSON.stringify({ name }),
    })
  }

  transferClusterLeadership(targetNodeId: string) {
    return this.request<{ message: string; target_node_id: string }>('/cluster/leader-transfer', {
      method: 'POST',
      body: JSON.stringify({ target_node_id: targetNodeId }),
    })
  }

  // 202: the change has started. The node list says when it is done.
  convertClusterNode(id: string) {
    return this.request<ClusterConvertResponse>(`/cluster/nodes/${encodeURIComponent(id)}/convert`, { method: 'POST' })
  }

  promoteClusterNode(id: string) {
    return this.request<ClusterPromoteResponse>(`/cluster/nodes/${encodeURIComponent(id)}/promote`, { method: 'POST' })
  }

  disbandCluster() {
    return this.request<ClusterExitResponse>('/cluster/disband', {
      method: 'POST',
    })
  }

  // Secret rotations run on the leader (another manager passes them on) and
  // are followed through getClusterRotation. The JWT one answers 200 as the
  // last answer of this session: the server has ended every session.
  getClusterRotation() {
    return this.request<ClusterRotationStatus>('/cluster/rotation')
  }

  rotateClusterJWT() {
    return this.request<{ generation: number; message: string }>('/cluster/rotate/jwt', { method: 'POST' })
  }

  // 202: the leader moves it on a step at a time.
  rotateClusterProxy() {
    return this.request<{ generation: number; message: string }>('/cluster/rotate/proxy', { method: 'POST' })
  }

  rotateClusterAgentKeys() {
    return this.request<{ generation: number; message: string }>('/cluster/rotate/agent-keys', { method: 'POST' })
  }

  // phaseTimeout is a Go duration (15m, 1h); without one the leader allows 30 minutes.
  rotateClusterCA(phaseTimeout?: string) {
    return this.request<{ rotation: CARotation; message: string }>('/cluster/rotate/ca', {
      method: 'POST',
      body: JSON.stringify(phaseTimeout ? { phase_timeout: phaseTimeout } : {}),
    })
  }

  abortClusterCARotation() {
    return this.request<{ rotation: CARotation; message: string }>('/cluster/rotate/ca/abort', { method: 'POST' })
  }

  // leaderId targets the leader explicitly — the orchestration only runs
  // there — so the button works from any node, whichever node is selected.
  // agentsAtATime is the size of a wave; managers always go one by one.
  clusterUpdateStream = holding((onEvent: (e: ClusterUpdateEvent) => void, agentsAtATime: number, leaderId?: string): Promise<void> => {
    return new Promise((resolve, reject) => {
      if (!this.token) return reject(new Error('No token'))
      const target = leaderId ? `?node=${encodeURIComponent(leaderId)}` : ''
      fetch(`${this.apiBase}/cluster/update${target}`, {
        method: 'POST',
        headers: this.streamHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ mode: 'rolling', wave_size: agentsAtATime }),
      }).then(async resp => {
        if (!resp.ok) return reject(await errorFromResponse(resp))
        if (!resp.body) return reject(Object.assign(new Error(`HTTP ${resp.status}`), { status: resp.status }))
        const reader = resp.body.getReader()
        const decoder = new TextDecoder()
        let buffer = ''
        const pump = (): Promise<void> => reader.read().then(({ done, value }) => {
          if (done) { resolve(); return }
          buffer += decoder.decode(value, { stream: true })
          const lines = buffer.split('\n')
          buffer = lines.pop() || ''
          for (const line of lines) {
            if (line.startsWith('data: ')) {
              try { onEvent(JSON.parse(line.slice(6))) } catch { /* skip */ }
            }
          }
          return pump()
        })
        pump().catch(reject)
      }).catch(reject)
    })
  })

  // ---- Group tasks ----
  // Every manager answers these from its own replicated state and passes the
  // writes and previews on to the leader, so they go to the manager this
  // browser is attached to: request() sends no ?node= with /cluster/ paths.
  // A path carries a task ID escaped once (builtin/command is
  // builtin%2Fcommand); a body carries it as it is.

  listTasks() {
    return this.request<TaskView[]>('/cluster/tasks')
  }

  getTask(id: string) {
    return this.request<TaskView>(`/cluster/tasks/${encodeURIComponent(id)}`)
  }

  // 200 with the problems: a save refused with TASK_INVALID carries them in
  // data, which an error from request() does not keep.
  validateTask(yaml: string) {
    return this.request<TaskValidation>('/cluster/tasks/validate', { method: 'POST', body: JSON.stringify({ yaml }) })
  }

  // The model written back as a document, for the editor's YAML view.
  formatTask(task: TaskModel) {
    return this.request<{ yaml: string }>('/cluster/tasks/format', { method: 'POST', body: JSON.stringify({ task }) })
  }

  createTask(yaml: string) {
    return this.request<TaskView>('/cluster/tasks', { method: 'POST', body: JSON.stringify({ yaml }) })
  }

  updateTask(id: string, yaml: string) {
    return this.request<TaskView>(`/cluster/tasks/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify({ yaml }) })
  }

  deleteTask(id: string) {
    return this.request<{ id: string }>(`/cluster/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }

  // The preview asks every node for its verdicts, 16 at a time and up to
  // 10 s each, which outlasts the default 30 s on a large cluster.
  planTaskRun(req: TaskRunRequest) {
    return this.request<TaskPlan>('/cluster/task-runs/plan', { method: 'POST', body: JSON.stringify(req), timeout: LONG_OP_TIMEOUT })
  }

  // 202 once the run is recorded. A 502 or 504 from a follower's forward
  // does not mean nothing was recorded: read the runs before starting again.
  startTaskRun(req: TaskRunRequest) {
    return this.request<{ run_id: string }>('/cluster/task-runs', { method: 'POST', body: JSON.stringify(req) })
  }

  // Heads only, newest first.
  listTaskRuns() {
    return this.request<RunRecord[]>('/cluster/task-runs')
  }

  getTaskRun(id: string) {
    return this.request<TaskRunDetail>(`/cluster/task-runs/${encodeURIComponent(id)}`)
  }

  // Answers the head; stopping an ended run answers it unchanged.
  stopTaskRun(id: string, force: boolean) {
    return this.request<RunRecord>(`/cluster/task-runs/${encodeURIComponent(id)}/stop`, { method: 'POST', body: JSON.stringify({ force }) })
  }

  // Every node that did not succeed, or the nodes named. 202 with the new run.
  rerunTaskRun(id: string, which: { onlyFailed: true } | { nodes: string[] }) {
    const path = `/cluster/task-runs/${encodeURIComponent(id)}/rerun`
    // left: nodes asked for that the new run does not take (offline, busy…).
    type Answer = { run_id: string; left?: TaskPlan['left'] }
    if ('onlyFailed' in which) return this.request<Answer>(`${path}?only=failed`, { method: 'POST' })
    return this.request<Answer>(path, { method: 'POST', body: JSON.stringify({ nodes: which.nodes }) })
  }

  // skip is the next_skip of the previous answer (0 at first), never a count
  // of the text received.
  getTaskStepOutput(runId: string, nodeId: string, step: number, skip: number) {
    return this.request<TaskJobView>(
      `/cluster/task-runs/${encodeURIComponent(runId)}/nodes/${encodeURIComponent(nodeId)}/steps/${step}/output?skip=${skip}`,
    )
  }

  // Both Git routes run on the leader and wait on GitHub.
  previewTaskImport(req: TaskImportSource) {
    return this.request<TaskImportPreview>('/cluster/tasks/import/preview', { method: 'POST', body: JSON.stringify(req), timeout: LONG_OP_TIMEOUT })
  }

  importTasks(req: TaskImportRequest) {
    return this.request<TaskImportResult>('/cluster/tasks/import', { method: 'POST', body: JSON.stringify(req), timeout: LONG_OP_TIMEOUT })
  }

  // ---- Agent install over SSH ----
  // Every route is the leader's: the browser's manager forwards it there
  // (request() sends no ?node= with /cluster/ paths). The SSH secrets ride in
  // a body alone, the start's or a saved login's, never in a path or a query,
  // and the client keeps no copy. An SSH login the server refused is a row's
  // reason, never a 401, which would sign the operator out.

  // 202 once the run is recorded; its progress is the task run's stream.
  startAgentInstall(req: AgentInstallRequest) {
    return this.request<{ run_id: string }>('/cluster/agent-installs', { method: 'POST', body: JSON.stringify(req) })
  }

  // The leader's tailnet, for the form to pick servers from. A leader that
  // cannot read it answers 500 AGENT_INSTALL_TAILNET_FAILED.
  agentInstallTailnet() {
    return this.request<AgentInstallTailnet>('/cluster/agent-installs/tailnet')
  }

  // Saved logins, kept by the cluster for the form to pick from. The leader
  // answers from its own state, so a page reads its own write. No answer
  // holds a secret, only whether each is stored; the secrets go in the POST
  // and PUT bodies alone, as the start's do.
  async agentInstallLogins() {
    const data = await this.request<{ logins?: AgentInstallLogin[] | null } | null>('/cluster/agent-installs/logins')
    return data?.logins ?? []
  }

  // 201 with the login as saved, under a new ID. 409 AGENT_INSTALL_LOGIN_EXISTS
  // for a name another login has (case aside), AGENT_INSTALL_LOGIN_LIMIT at 32.
  // This and the PUT take a body up to 64 KiB; over it, a 413 with no code.
  async createAgentInstallLogin(body: AgentInstallLoginBody) {
    const data = await this.request<{ login: AgentInstallLogin }>('/cluster/agent-installs/logins', { method: 'POST', body: JSON.stringify(body) })
    return data.login
  }

  // A secret left out of the body keeps the stored one where the method uses it.
  async updateAgentInstallLogin(id: string, body: AgentInstallLoginBody) {
    const data = await this.request<{ login: AgentInstallLogin }>(`/cluster/agent-installs/logins/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(body) })
    return data.login
  }

  // An install under way with the login keeps its own copy of it.
  deleteAgentInstallLogin(id: string) {
    return this.request<{ id: string }>(`/cluster/agent-installs/logins/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }

  // fingerprint is the row's host_key as shown. Refusing it stops that server.
  answerHostKey(runId: string, key: string, fingerprint: string, accept: boolean) {
    return this.request<null>(`${this.installRow(runId, key)}/host-key`, { method: 'POST', body: JSON.stringify({ fingerprint, accept }) })
  }

  // accept turns the standalone panel on the server into an agent; refusing
  // skips that server.
  confirmStandalone(runId: string, key: string, accept: boolean) {
    return this.request<null>(`${this.installRow(runId, key)}/standalone`, { method: 'POST', body: JSON.stringify({ accept }) })
  }

  // Every server held for review goes on to install.
  proceedAgentInstall(runId: string) {
    return this.request<null>(`/cluster/agent-installs/${encodeURIComponent(runId)}/proceed`, { method: 'POST' })
  }

  // Both for a server that registered and then failed its connection check.
  recheckAgentInstall(runId: string, key: string) {
    return this.request<null>(`${this.installRow(runId, key)}/recheck`, { method: 'POST' })
  }

  revertAgentInstall(runId: string, key: string) {
    return this.request<null>(`${this.installRow(runId, key)}/revert`, { method: 'POST' })
  }

  private installRow(runId: string, key: string) {
    return `/cluster/agent-installs/${encodeURIComponent(runId)}/servers/${encodeURIComponent(key)}`
  }

  // ---- Server agents ----
  // A node's own agents, read on that node: every node answers it, and one
  // older than the route answers 404.
  getAgentStatus(node?: string) {
    return this.request<AgentStatus>('/agents/status', { node })
  }

  // The cluster's connection values: any manager answers from its replicated
  // state, and passes a write on to the leader, so neither carries ?node=.
  // A refused value is 400 SERVER_AGENT_SETTINGS_INVALID with details.field.
  getAgentSettings() {
    return this.request<AgentSettingsView>('/agents/settings', { local: true })
  }

  putAgentSettings(settings: AgentSettingsInput) {
    return this.request<AgentSettingsView>('/agents/settings', { method: 'PUT', body: JSON.stringify(settings), local: true })
  }

  // ---- What needs the operator ----
  // Every server answers for itself; null is one older than the route. A page
  // about all servers names the server on every call, the attached one by its
  // own id: without a node the call goes to the server picked last. signal
  // lets go of the connection when the page is left.
  async getAttention(node?: string, signal?: AbortSignal): Promise<AttentionReport | null> {
    try {
      return attentionReport(await this.request<Partial<AttentionReport> | null>('/system/attention', { node, signal, timeout: 10_000 }))
    } catch (err) {
      if ((err as ApiError).status === 404) return null
      throw err
    }
  }

  // Both answer with the server's report as it stands after them. always hides
  // the item for good. 409 ATTENTION_ITEM_GONE: it is over, or happened anew.
  async dismissAttention(id: string, node?: string, always?: boolean) {
    const body = always ? { id, always } : { id }
    return attentionReport(await this.request<Partial<AttentionReport> | null>('/system/attention/dismiss', { method: 'POST', body: JSON.stringify(body), node }))
  }

  // An item put aside by its id, one hidden for good by its kind and subject.
  async restoreAttention(item: string | MutedAttention, node?: string) {
    const body = typeof item === 'string' ? { id: item } : { kind: item.kind, subject: item.subject }
    return attentionReport(await this.request<Partial<AttentionReport> | null>('/system/attention/restore', { method: 'POST', body: JSON.stringify(body), node }))
  }

  // A server that is off cannot keep that its line was put aside: the leader
  // does, until it hears from the server again.
  dismissOffline(id: string) {
    return this.request<unknown>(`/cluster/nodes/${encodeURIComponent(id)}/dismiss-offline`, { method: 'POST' })
  }

  restoreOffline(id: string) {
    return this.request<unknown>(`/cluster/nodes/${encodeURIComponent(id)}/dismiss-offline`, { method: 'DELETE' })
  }

  // ---- The alert connection ----
  // One for the cluster, on managers only: the attached manager answers from
  // its own copy and passes a write on to the leader, so none carries ?node=.
  getAlertConnection() {
    return this.request<AlertConnection>('/alerts/connection', { local: true })
  }

  putAlertConnection(body: AlertConnectionInput) {
    return this.request<AlertConnection>('/alerts/connection', { method: 'PUT', body: JSON.stringify(body), local: true })
  }

  patchAlertConnection(body: AlertConnectionPatch) {
    return this.request<AlertConnection>('/alerts/connection', { method: 'PATCH', body: JSON.stringify(body), local: true })
  }

  deleteAlertConnection() {
    return this.request<AlertConnection>('/alerts/connection', { method: 'DELETE', local: true })
  }

  testAlertConnection() {
    return this.request<AlertConnection>('/alerts/connection/test', { method: 'POST', local: true })
  }

  findTelegramChats(botToken: string) {
    return this.request<TelegramChats>('/alerts/connection/telegram', { method: 'POST', body: JSON.stringify({ bot_token: botToken }), local: true })
  }

  // The run's progress, from the manager this browser is attached to: built on
  // apiBase like clusterUpdateStream, never with withNode(), since any manager
  // answers it and a relay would cut it at five minutes. A refusal before the
  // stream (404 TASK_RUN_NOT_FOUND) rejects with its code. It resolves when
  // the stream closes, after an end event or without one (a panel shutting
  // down): the caller tells the two apart and opens it again.
  async taskRunStream(id: string, onEvent: (e: TaskRunStreamEvent) => void, signal?: AbortSignal): Promise<void> {
    const res = await fetch(`${this.apiBase}/cluster/task-runs/${encodeURIComponent(id)}/stream`, {
      headers: this.streamHeaders(),
      signal,
    })
    if (!res.ok) throw await errorFromResponse(res)
    await this.readSSEStream<TaskRunStreamEvent>(res, onEvent)
  }

  // Build a WebSocket URL using a short-lived single-use ticket instead of
  // putting the JWT directly in the query string. Backend POST /auth/ws-ticket
  // mints a 60s ticket on demand; that ticket lands in the URL, never the
  // JWT. Callers must await.
  //
  // Without a ticket the address carries no credential at all: the panel
  // refuses the socket and the caller's own close handling tries again. The
  // JWT is never put there instead — a remote panel refuses ?token= anyway, and
  // a reverse proxy in front of it writes the address to its access log.
  //
  // `path` must NOT carry a query string — this appends `?${params}`
  // unconditionally, so an inline query would swallow the ticket into its last
  // value and 401 the socket. Endpoint options go through extraParams.
  //
  // opts.local pins the socket to THIS node (no ?node=), for datacenter-wide
  // endpoints like /ws/cluster/overview whose payload already covers every
  // node — relaying those to a peer would just proxy an identical stream.
  async buildWsUrl(
    path: string,
    extraParams?: Record<string, string>,
    opts?: { local?: boolean }
  ): Promise<string> {
    let host: string
    let protocol: string
    if (this._serverUrl) {
      const url = new URL(this._serverUrl)
      host = url.host
      protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
    } else {
      host = window.location.host
      protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    }
    const params = new URLSearchParams()
    try {
      // local: the WS always connects to THIS node and the cluster relay wrapper
      // authenticates the ticket here before relaying to ?node=. Minting it on a
      // remote node (proxied via ?node=) would yield a ticket this node can't
      // validate — a 401 on every remote-node WS (metrics, logs, terminal, exec).
      const t = await this.request<{ ticket: string }>('/auth/ws-ticket', { method: 'POST', local: true })
      if (t?.ticket) params.set('ticket', t.ticket)
    } catch {
      // Said above: the refused socket is what the caller already handles.
    }
    if (this._currentNode && !opts?.local) params.set('node', this._currentNode)
    if (extraParams) {
      for (const [k, v] of Object.entries(extraParams)) {
        params.set(k, v)
      }
    }
    return `${protocol}//${host}${path}?${params.toString()}`
  }
}

export const api = new ApiClient()
