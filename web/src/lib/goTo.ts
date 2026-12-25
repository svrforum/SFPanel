import type { LucideIcon } from 'lucide-react'
import { navFor, settingsEntry } from '@/lib/navigation'
import { baseName } from '@/lib/sessionRail'
import { hrefWithNode } from '@/lib/serverScope'
import { SETTINGS_TABS, TAB_LABEL, TAB_WORDS } from '@/lib/settingsTabs'
import type { AISession, ClusterNode } from '@/types/api'

export const GO_KINDS = ['page', 'server', 'session', 'stack'] as const
export type GoKind = (typeof GO_KINDS)[number]

/** One thing "Go to" can open. */
export interface GoTarget {
  id: string
  kind: GoKind
  name: string
  to: string
  /** Beside the name: a session's folder. */
  detail?: string
  /** At the right: the entry a tab belongs to, or the server a session or a stack is on. */
  note?: string
  icon?: LucideIcon
  /** A server's. */
  status?: string
  /** What the typed text is looked for in, folded; the first is the name. */
  words: string[]
  /** Only for one who types for it: a session that ended. */
  quiet?: boolean
}

/** Of each kind, so that what comes after it stays in sight. */
export const GO_LIMIT = 5

/** "앱 스토어" and "앱스토어" are one name. */
export const foldText = (text: string) => text.normalize('NFC').toLowerCase().replace(/\s+/g, '')

/** A name in the language shown and in the other one: a page is found by either. */
export type NameOf = (key: string) => { shown: string; every: string[] }

/** Every page of the menu, its tabs, and the settings' tabs. */
export function pageTargets(cluster: boolean, nameOf: NameOf, href: (to: string) => string): GoTarget[] {
  const page = (to: string, key: string, icon: LucideIcon, entryKey: string | null, words = '', also: string[] = []): GoTarget => {
    const name = nameOf(key)
    return {
      id: `page:${to}:${key}`, kind: 'page', name: name.shown, to: href(to), icon,
      note: entryKey ? nameOf(entryKey).shown : undefined,
      words: [name.shown, ...name.every, ...also, ...words.split(' ')].filter(Boolean).map(foldText),
    }
  }
  return navFor(cluster).flatMap((entry) => {
    const tabs = (entry.tabs ?? []).filter((tab) => (cluster ? !tab.standaloneOnly : !tab.clusterOnly))
    // A tab at its entry's own address, or under its name, is that page again: found by its name, listed once.
    const same = tabs.filter((tab) => !tab.ownTitle && (tab.to === entry.to || tab.labelKey === entry.labelKey))
    const settings = entry.to !== settingsEntry.to ? [] : SETTINGS_TABS.map((tab) =>
      page(`${entry.to}?tab=${tab}`, TAB_LABEL[tab], entry.icon, entry.labelKey, TAB_WORDS[tab]))
    return [
      page(entry.to, entry.labelKey, entry.icon, null, entry.words, same.flatMap((tab) => nameOf(tab.labelKey).every)),
      ...tabs.filter((tab) => !same.includes(tab)).map((tab) => page(tab.to, tab.labelKey, tab.icon, entry.labelKey, tab.words)),
      ...settings,
    ]
  })
}

export function serverTargets(nodes: ClusterNode[]): GoTarget[] {
  return nodes.map((n) => ({
    id: `server:${n.id}`, kind: 'server', name: n.name, status: n.status, to: hrefWithNode('/dashboard', n.id), words: [foldText(n.name)],
  }))
}

/** What one server answered. */
export interface ServerHas {
  sessions: AISession[]
  stacks: string[]
}

/** The sessions, last looked at first, and the stacks of the servers asked; a single server's carry no server. */
export function heldTargets(servers: { id: string; name: string }[], held: ReadonlyMap<string, ServerHas>): GoTarget[] {
  const at = (s: AISession) => Date.parse(s.last_attached_at || s.created_at) || 0
  const link = (to: string, id: string) => (id ? hrefWithNode(to, id) : to)
  const sessions = servers.flatMap((server) => (held.get(server.id)?.sessions ?? []).map((s) => ({ s, server })))
    .sort((a, b) => at(b.s) - at(a.s))
    .map(({ s, server }): GoTarget => {
      const name = s.title || baseName(s.cwd)
      return {
        id: `session:${server.id}:${s.id}`, kind: 'session', name, detail: s.cwd, note: server.name || undefined,
        to: link(`/terminal?session=${encodeURIComponent(s.id)}`, server.id), words: [name, s.cwd].map(foldText), quiet: s.state === 'ended',
      }
    })
  const stacks = servers.flatMap((server) => (held.get(server.id)?.stacks ?? []).map((name): GoTarget => ({
    id: `stack:${server.id}:${name}`, kind: 'stack', name, note: server.name || undefined,
    to: link(`/docker/stacks/${encodeURIComponent(name)}`, server.id), words: [foldText(name)],
  })))
  return [...sessions, ...stacks]
}

export interface GoGroup {
  kind: GoKind
  targets: GoTarget[]
}

/**
 * What is listed for the text typed: of each kind the few that have it, those
 * whose name starts with it first. For none yet: the last sessions, then the
 * servers, so that Enter alone is the way back to the last session; on a
 * single server without either, the pages.
 */
export function findTargets(typed: string, targets: GoTarget[]): GoGroup[] {
  const text = foldText(typed)
  const group = (kind: GoKind, found: GoTarget[]): GoGroup[] => (found.length ? [{ kind, targets: found.slice(0, GO_LIMIT) }] : [])
  const of = (kind: GoKind) => targets.filter((target) => target.kind === kind)
  if (!text) {
    const near = [...group('session', of('session').filter((target) => !target.quiet)), ...group('server', of('server'))]
    return near.length ? near : group('page', of('page'))
  }
  const rank = (target: GoTarget) => (target.words[0].startsWith(text) ? 0 : target.words.some((w) => w.startsWith(text)) ? 1 : 2)
  return GO_KINDS.flatMap((kind) => group(kind,
    of(kind).filter((target) => target.words.some((w) => w.includes(text)))
      .map((target, i) => ({ target, i, r: rank(target) }))
      .sort((a, b) => a.r - b.r || a.i - b.i)
      .map(({ target }) => target)))
}

/**
 * Whether a key press opens "Go to". Ctrl+K is the shell's own ("cut to the end
 * of the line") and the editor's first of two, so there only Ctrl+Shift+K does;
 * ⌘K is nobody's. By the key's place too: with a Korean layout on, K is ㅏ.
 */
export function opensGoTo(e: Pick<KeyboardEvent, 'ctrlKey' | 'metaKey' | 'shiftKey' | 'altKey' | 'code' | 'key'>, mac: boolean, typing: boolean): boolean {
  if (e.altKey || (e.code !== 'KeyK' && e.key.toLowerCase() !== 'k')) return false
  if (mac && e.metaKey && !e.ctrlKey && !e.shiftKey) return true
  return e.ctrlKey && !e.metaKey && (e.shiftKey || !typing)
}

export const isMac = () => /Mac|iPhone|iPad/.test(navigator.platform)
