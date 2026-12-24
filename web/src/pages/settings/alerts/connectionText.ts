import type { TFunction } from 'i18next'
import type { ApiError } from '@/lib/api'
import type { AlertChannelKind, AlertConnection } from '@/types/api'

// What the alert connection says of itself, and the few rules its form has:
// kept from the components, so that each can be tested by itself.

export type Connected = Extract<AlertConnection, { connected: true }>

/** An answer that is no connection is none: a page is not to fail over it. */
export function connectedOf(connection: AlertConnection | null): Connected | null {
  return connection?.connected ? connection : null
}

export function serviceName(kind: AlertChannelKind, t: TFunction): string {
  switch (kind) {
    case 'telegram': return 'Telegram'
    case 'discord': return 'Discord'
    case 'webhook': return t('settings.alerts.connection.webhook')
  }
}

// -------------------------------------------------------- what went wrong --

export interface Sender {
  kind: AlertChannelKind
  /** The server that sends; '' when there is none. */
  sender: string
}

/** Why a message was not taken: the reasons the server gives (channels.SendError). */
export function reasonText(reason: string, { kind, sender }: Sender, t: TFunction): string {
  const service = serviceName(kind, t)
  switch (reason) {
    case 'token': return t('settings.alerts.connection.reason.token')
    case 'chat': return t('settings.alerts.connection.reason.chat')
    case 'blocked': return t('settings.alerts.connection.reason.blocked')
    case 'busy': return t('settings.alerts.connection.reason.busy')
    case 'link': return t('settings.alerts.connection.reason.link')
    case 'url': return t('settings.alerts.connection.reason.url')
    case 'rate': return t('settings.alerts.connection.reason.rate', { service })
    case 'network':
      return sender
        ? t('settings.alerts.connection.reason.network', { service, server: sender })
        : t('settings.alerts.connection.reason.networkBare', { service })
    default: return t('settings.alerts.connection.reason.other', { service })
  }
}

/** Where in the form a refusal is put right. send: nowhere, so it stands by the button. */
export type RefusedAt = 'secret' | 'chat' | 'address' | 'send'

export interface Refusal {
  at: RefusedAt
  reason: string
  text: string
  /** Of a bot whose messages another program reads: it can still be written to, by the chat's ID. */
  bot: string
}

const REFUSED_AT: Record<string, RefusedAt> = { token: 'secret', url: 'secret', chat: 'chat', blocked: 'chat', busy: 'chat', link: 'address' }

export function refusal(err: unknown, from: Sender, t: TFunction): Refusal {
  const { status, code, details, message } = (err ?? {}) as Partial<ApiError>
  const none = { at: 'send', reason: '', bot: '' } as const
  if (code === 'ALERT_CONNECTION_REFUSED' || code === 'ALERT_CONNECTION_UNREACHABLE') {
    const reason = details?.reason ?? ''
    return { at: REFUSED_AT[reason] ?? 'send', reason, text: reasonText(reason, from, t), bot: details?.bot ?? '' }
  }
  // The leader answers these, and its panel can be older than this page.
  if (status === 404) return { ...none, text: from.sender ? t('settings.alerts.connection.oldLeader', { server: from.sender }) : t('settings.alerts.connection.oldLeaderBare') }
  if (status === 503) return { ...none, text: t('settings.alerts.connection.noLeaderNow') }
  return { ...none, text: message || t('settings.alerts.connection.reason.other', { service: serviceName(from.kind, t) }) }
}

// ----------------------------------------------------------- what is sent --

export interface KindGroup {
  id: string
  /** The kinds of messages one switch turns on and off. */
  kinds: string[]
  label: string
  note?: string
}

/** The switches. A panel on its own is not told of its own silence: nobody would be there to say it. */
export function kindGroups(cluster: boolean, t: TFunction): KindGroup[] {
  return [
    ...(cluster ? [{ id: 'servers', kinds: ['server_offline', 'server_unread'], label: t('settings.alerts.connection.kinds.servers') }] : []),
    { id: 'containers', kinds: ['container_failed', 'container_restarting', 'container_unhealthy'], label: t('settings.alerts.connection.kinds.containers') },
    { id: 'services', kinds: ['service_failed'], label: t('settings.alerts.connection.kinds.services') },
    {
      id: 'disks', kinds: ['disk_full', 'raid_degraded', 'share_down'],
      label: t('settings.alerts.connection.kinds.disks'), note: t('settings.alerts.connection.kinds.disksNote'),
    },
    { id: 'backup', kinds: ['backup_failed'], label: t('settings.alerts.connection.kinds.backup') },
    { id: 'certificate', kinds: ['cert_expiring'], label: t('settings.alerts.connection.kinds.certificate') },
    {
      id: 'sessionAsks', kinds: ['session_asks'],
      label: t('settings.alerts.connection.kinds.sessionAsks'), note: t('settings.alerts.connection.kinds.sessionAsksNote'),
    },
    { id: 'sessionDone', kinds: ['session_done'], label: t('settings.alerts.connection.kinds.sessionDone') },
  ]
}

/** On while anything of the group is sent. */
export function isSent(off: string[], { kinds }: Pick<KindGroup, 'kinds'>): boolean {
  return kinds.some((kind) => !off.includes(kind))
}

/** off with the group's kinds taken out or put in. What else it lists, a kind this page does not know included, stays off. */
export function offWith(off: string[], { kinds }: Pick<KindGroup, 'kinds'>, sent: boolean): string[] {
  const others = off.filter((kind) => !kinds.includes(kind))
  return sent ? others : [...others, ...kinds]
}

export const DONE_AFTER = [2, 10, 30] as const
export type DoneAfter = (typeof DONE_AFTER)[number]

/** One of the choices there are; the usual one for a value that is none of them. */
export function doneAfter(minutes: number | undefined): DoneAfter {
  return DONE_AFTER.find((choice) => choice === minutes) ?? 10
}

// ------------------------------------------------------ what cannot be told --

/**
 * What makes the alerts stop. Most of the managers must be there for one to
 * lead and send, so it takes half of them, or the bigger half, to silence the
 * rest; each of those then says that much itself.
 */
export function silence(managers: number, cluster: boolean, t: TFunction): string {
  if (managers > 1) return t('settings.alerts.connection.limits.managers', { managers, lost: Math.ceil(managers / 2) })
  return cluster ? t('settings.alerts.connection.limits.oneManager') : t('settings.alerts.connection.limits.oneServer')
}

// --------------------------------------------------------------- the links --

/** The address this panel is open at, for the links in the messages: '' for an app's own, which leads nowhere. */
export function panelAddress(serverUrl: string | null, origin: string): string {
  try {
    const url = new URL(serverUrl ?? origin)
    return /^https?:$/.test(url.protocol) ? url.origin : ''
  } catch {
    return ''
  }
}

/** Whether only the machine it is typed on can open address: no phone can. */
export function onlyHere(address: string): boolean {
  try {
    return /^(localhost|.*\.localhost|127\.\d+\.\d+\.\d+|\[::1\])$/.test(new URL(address.trim()).hostname)
  } catch {
    return false
  }
}

/** Whether two addresses are one origin: whose certificate a message's link meets. */
export function sameOrigin(a: string, b: string): boolean {
  try {
    return new URL(a).origin === new URL(b).origin
  } catch {
    return false
  }
}
