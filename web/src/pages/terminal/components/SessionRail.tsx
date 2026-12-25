import { Fragment, useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { AlertTriangle, ChevronDown, ChevronsLeft, ChevronsRight, HelpCircle, History, House, Menu, Plus, ShieldAlert, Wrench } from 'lucide-react'
import type { TerminalSession as TerminalSessionInfo } from '@/types/api'
import { TOOL_META, canRerun, dangerousFlagFor, moodOf, stateDotClass, stateText } from '@/lib/aiSessions'
import { HOME } from '@/lib/landing'
import { activeKey, railNote, rowTitle, type RailGroup, type RailItem } from '@/lib/sessionRail'
import { cn } from '@/lib/utils'
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuSeparator, ContextMenuTrigger } from '@/components/ui/context-menu'

export type RailAction = 'info' | 'rerun' | 'restart' | 'removeEnded' | 'kill' | 'closeTab'

export interface SessionRailProps {
  groups: RailGroup[]
  active: string | null
  collapsed: boolean
  fallback: boolean
  reattachable: TerminalSessionInfo[]
  onSelect: (key: string) => void
  onNew: () => void
  onReattach: (sessionId: string) => void
  onOpenTools: () => void
  /** absent inside the mobile drawer, which has nothing to collapse */
  onToggleCollapsed?: () => void
  /** in the drawer: the way out of the terminal, which shows no app navigation
   *  in the compact layout */
  homeLink?: boolean
  /** in the drawer: the app's menu over the terminal, which stays open under it */
  onOpenMenu?: () => void
  onRename: (item: RailItem, title: string) => void
  onAction: (action: RailAction, item: RailItem) => void
  /** the session an action is on its way for: it takes no second one */
  busy: string | null
}

const ROW = 'relative flex items-center gap-2 h-10 w-full text-left select-none outline-none cursor-pointer transition-colors focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring'

/**
 * The left rail: one primary action, the sessions grouped by directory, the
 * temporary (PTY) group last, and the tools entry. Each group's rows are a
 * vertical tablist — one row is showing in the pane — named by the group, and
 * holding its rows alone: the group's heading and the 다시 연결 buttons sit
 * outside it, which a tablist may not contain. Arrow keys move between rows
 * across the groups, and the Android app finds the active row by
 * [role=tab][aria-selected=true].
 */
export function SessionRail({ groups, active, collapsed, fallback, reattachable, onSelect, onNew, onReattach, onOpenTools, onToggleCollapsed, homeLink, onOpenMenu, onRename, onAction, busy }: SessionRailProps) {
  const { t } = useTranslation()
  const [editing, setEditing] = useState<string | null>(null)
  const [editingName, setEditingName] = useState('')
  const editRef = useRef<HTMLInputElement>(null)
  // Not remembered: what has ended is looked for now and then.
  const [endedOpen, setEndedOpen] = useState(false)
  useEffect(() => { if (editing) editRef.current?.select() }, [editing])

  const startRename = (item: RailItem) => {
    setEditing(activeKey(item))
    setEditingName(item.kind === 'tmux' ? item.session.title : item.tab.title)
  }
  const commitRename = (item: RailItem) => {
    const name = editingName.trim()
    setEditing(null)
    if (name) onRename(item, name)
  }

  // Roving focus over every row, across groups. The rename input stops
  // propagation of its own keys, so editing a name never moves focus.
  const onListKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return
    const rows = Array.from(e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]'))
    if (rows.length === 0) return
    const i = rows.indexOf(document.activeElement as HTMLElement)
    const next = e.key === 'Home' ? 0
      : e.key === 'End' ? rows.length - 1
      : e.key === 'ArrowDown' ? Math.min(i + 1, rows.length - 1)
      : Math.max(i - 1, 0)
    e.preventDefault()
    rows[next].focus()
  }

  const newLabel = fallback ? t('terminal.rail.newTemporary') : t('terminal.rail.newSession')

  return (
    <div className="flex flex-col h-full min-h-0 text-console-foreground">
      <div className={cn('shrink-0 pt-3 pb-2', collapsed ? 'px-2' : 'px-3')}>
        <button type="button" onClick={onNew} title={newLabel} aria-label={newLabel}
          className={cn('flex items-center justify-center gap-1.5 h-9 w-full rounded-xl bg-primary text-primary-foreground text-[13px] font-medium hover:bg-primary/90 outline-none focus-visible:ring-2 focus-visible:ring-ring')}>
          <Plus className="h-4 w-4" aria-hidden="true" />
          {!collapsed && newLabel}
        </button>
      </div>

      <div onKeyDown={onListKeyDown} className="flex-1 min-h-0 overflow-y-auto no-scrollbar pb-2">
        {groups.map((g) => {
          // Never folded over the row on screen, which is the one the keyboard enters the list by.
          const folded = g.kind === 'ended' && !endedOpen && !g.items.some((i) => activeKey(i) === active)
          return (
          <div key={g.key}>
            <div className={cn('pt-3 pb-1', collapsed ? 'px-2' : 'px-3')}>
              {g.kind === 'ended' ? (
                <button type="button" aria-expanded={!folded} onClick={() => setEndedOpen(folded)} title={collapsed ? g.label : undefined} aria-label={g.label}
                  className="flex min-h-8 w-full items-center gap-1 rounded-md text-caption font-semibold text-console-muted hover:text-console-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring">
                  {!collapsed && <span className="min-w-0 truncate">{g.label}</span>}
                  <ChevronDown aria-hidden="true" className={cn('h-3.5 w-3.5 shrink-0 transition-transform motion-reduce:transition-none', collapsed ? 'mx-auto' : 'ml-auto', !folded && 'rotate-180')} />
                </button>
              ) : collapsed ? (
                <div className="h-px bg-console-border" aria-hidden="true" />
              ) : (
                <>
                  <div className="text-[13px] font-semibold truncate">{g.label}</div>
                  {/* Wrapped after a slash, not inside a folder's name. */}
                  {g.path && (
                    <div className="text-[12px] font-mono text-console-muted [overflow-wrap:anywhere]">
                      {g.path.split('/').map((part, i) => <Fragment key={i}>{i > 0 && <>/<wbr /></>}{part}</Fragment>)}
                    </div>
                  )}
                  {g.kind === 'pty' && <div className="text-[12px] text-console-muted">{t('terminal.rail.temporaryHint')}</div>}
                </>
              )}
            </div>

            {g.items.length > 0 && !folded && (
            <div role="tablist" aria-orientation="vertical" aria-label={g.label}>
            {g.items.map((item) => {
              const key = activeKey(item)
              const isActive = key === active
              const s = item.kind === 'tmux' ? item.session : null
              const meta = s ? (TOOL_META[s.tool] ?? TOOL_META.shell) : TOOL_META.shell
              const title = rowTitle(item, collapsed ? 'waiting' : g.kind)
              const note = s ? railNote(s) : null
              const noteText = s && note === 'state' ? stateText(s, t) : note === 'toolExited' ? t('terminal.rail.toolExited') : ''
              const dangerLabel = s ? t('ai.tabs.dangerousLaunch', { flag: dangerousFlagFor(s.tool) }) : ''
              return (
                <ContextMenu key={key}>
                  <ContextMenuTrigger asChild>
                    <div role="tab" aria-selected={isActive} tabIndex={isActive ? 0 : -1} data-rail-key={key}
                      title={collapsed ? `${title}${noteText ? ' · ' + noteText : ''}` : undefined}
                      className={cn(ROW, collapsed ? 'justify-center px-0' : 'px-3',
                        isActive ? 'bg-console-foreground/10' : 'hover:bg-console-foreground/5',
                        s?.state === 'ended' && 'text-console-muted')}
                      onClick={() => onSelect(key)}
                      onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onSelect(key) } }}
                      onDoubleClick={() => { if (!s?.unknown) startRename(item) }}>
                      {isActive && <span aria-hidden="true" className="absolute left-0 top-2 bottom-2 w-0.5 rounded-full" style={{ backgroundColor: meta.color }} />}
                      {/* The dot is a picture of the state, not a live region:
                          role="status" makes every screen reader announce the
                          whole rail again whenever any row's state changes. */}
                      <span className={cn('h-1.5 w-1.5 rounded-full shrink-0 motion-reduce:animate-none', s ? stateDotClass(moodOf(s), isActive) : 'bg-console-muted')}
                        role="img" aria-label={s ? stateText(s, t) : t('terminal.rail.temporarySession')} />
                      <span className="h-[18px] w-[18px] rounded-md flex items-center justify-center text-[12px] font-bold shrink-0"
                        style={{ backgroundColor: `${meta.color}1a`, color: meta.color }} aria-hidden="true">{meta.initial}</span>
                      {/* Collapsed, the row shows no title, and its name was the
                          state alone: every tab read "Working" or "Shell". */}
                      {collapsed && <span className="sr-only">{title}</span>}
                      {!collapsed && (
                        <div className="min-w-0 flex-1">
                          {editing === key ? (
                            <input ref={editRef} value={editingName} onChange={(e) => setEditingName(e.target.value)}
                              onBlur={() => commitRename(item)}
                              onKeyDown={(e) => { if (e.key === 'Enter') commitRename(item); if (e.key === 'Escape') setEditing(null); e.stopPropagation() }}
                              onClick={(e) => e.stopPropagation()}
                              /* double-click selects a word in the field; the row would
                                 read it as "rename" and restart the edit, losing the text */
                              onDoubleClick={(e) => e.stopPropagation()}
                              className="w-full bg-transparent border-b border-primary outline-none text-base md:text-[13px] text-console-foreground" maxLength={64} autoFocus />
                          ) : (
                            <div className="flex items-center gap-1.5 min-w-0">
                              <span className="text-[13px] font-medium truncate">{title}</span>
                              {s?.profile && (
                                <span className="px-1 rounded bg-console-foreground/10 text-[12px] font-mono max-w-[10ch] truncate shrink-0"
                                  title={`${t('ai.profiles.label')}: ${s.profile}`}>{s.profile}</span>
                              )}
                              {s?.persistence === 'process' && s.state !== 'ended' && (
                                <AlertTriangle className="h-3 w-3 text-warning shrink-0" aria-label={t('ai.tabs.processMode')} />
                              )}
                              {s?.launch?.dangerous && s.state !== 'ended' && (
                                <span className="shrink-0 flex items-center" role="img" aria-label={dangerLabel} title={dangerLabel}>
                                  <ShieldAlert className="h-3 w-3 text-destructive" aria-hidden="true" />
                                </span>
                              )}
                              {s?.unknown && <HelpCircle className="h-3 w-3 shrink-0" aria-label={t('ai.tabs.unknown')} />}
                            </div>
                          )}
                          {noteText && editing !== key && <div aria-hidden={note === 'state' || undefined} className="text-[12px] text-console-muted truncate">{noteText}</div>}
                        </div>
                      )}
                    </div>
                  </ContextMenuTrigger>
                  <ContextMenuContent>
                    {s ? (
                      <>
                        <ContextMenuItem onSelect={() => startRename(item)} disabled={s.unknown}>{t('ai.tabs.rename')}</ContextMenuItem>
                        <ContextMenuItem onSelect={() => onAction('info', item)}>{t('ai.tabs.info')}</ContextMenuItem>
                        <ContextMenuSeparator />
                        {canRerun(s) && (
                          <ContextMenuItem disabled={busy === s.id} onSelect={() => onAction('rerun', item)}>{t('ai.tabs.rerun')}</ContextMenuItem>
                        )}
                        {s.state === 'ended' ? (
                          <>
                            <ContextMenuItem disabled={busy === s.id} onSelect={() => onAction('restart', item)}>{t('ai.tabs.restart')}</ContextMenuItem>
                            <ContextMenuItem disabled={busy === s.id} onSelect={() => onAction('removeEnded', item)}>{t('ai.tabs.removeEnded')}</ContextMenuItem>
                          </>
                        ) : (
                          <ContextMenuItem disabled={busy === s.id} className="text-destructive" onSelect={() => onAction('kill', item)}>{t('ai.tabs.close')}</ContextMenuItem>
                        )}
                      </>
                    ) : (
                      <>
                        <ContextMenuItem onSelect={() => startRename(item)}>{t('ai.tabs.rename')}</ContextMenuItem>
                        <ContextMenuItem className="text-destructive" onSelect={() => onAction('closeTab', item)}>{t('terminal.rail.closeTab')}</ContextMenuItem>
                      </>
                    )}
                  </ContextMenuContent>
                </ContextMenu>
              )
            })}
            </div>
            )}

            {g.kind === 'pty' && reattachable.length > 0 && !collapsed && (
              <>
                <div className="px-3 pt-2 pb-1 text-[12px] text-console-muted">{t('terminal.rail.reattach')}</div>
                {reattachable.map((r) => (
                  <button key={r.session_id} type="button" onClick={() => onReattach(r.session_id)}
                    className={cn(ROW, 'h-9 px-3 hover:bg-console-foreground/5 text-[12px]')}>
                    <History className="h-3.5 w-3.5 shrink-0 text-console-muted" aria-hidden="true" />
                    <span className="font-mono truncate">{r.session_id.slice(0, 12)}</span>
                    <span className="ml-auto text-[12px] text-console-muted shrink-0">{new Date(r.last_use).toLocaleTimeString()}</span>
                  </button>
                ))}
              </>
            )}
          </div>
          )
        })}
      </div>

      <div className={cn('shrink-0 flex items-center gap-1 border-t border-console-border py-2', collapsed ? 'flex-col px-2' : 'px-2')}>
        {/* Home and Menu as wide as their words; the tools take the rest. */}
        {homeLink && (
          <Link to={HOME}
            className="flex shrink-0 items-center gap-2 h-8 px-2 rounded-lg text-[12px] text-console-muted hover:text-console-foreground hover:bg-console-foreground/5 outline-none focus-visible:ring-2 focus-visible:ring-ring">
            <House className="h-3.5 w-3.5" aria-hidden="true" />
            {t('layout.nav.home')}
          </Link>
        )}
        {onOpenMenu && (
          <button type="button" onClick={onOpenMenu}
            className="flex shrink-0 items-center gap-2 h-8 px-2 rounded-lg text-[12px] text-console-muted hover:text-console-foreground hover:bg-console-foreground/5 outline-none focus-visible:ring-2 focus-visible:ring-ring">
            <Menu className="h-3.5 w-3.5" aria-hidden="true" />
            {t('layout.mobileNav.menu')}
          </button>
        )}
        <button type="button" onClick={onOpenTools} title={t('terminal.rail.tools')} aria-label={t('terminal.rail.tools')}
          className={cn('flex items-center gap-2 h-8 rounded-lg text-[12px] text-console-muted hover:text-console-foreground hover:bg-console-foreground/5 outline-none focus-visible:ring-2 focus-visible:ring-ring', collapsed ? 'w-8 justify-center' : 'flex-1 px-2')}>
          <Wrench className="h-3.5 w-3.5" aria-hidden="true" />
          {!collapsed && t('terminal.rail.tools')}
        </button>
        {onToggleCollapsed && (
          <button type="button" onClick={onToggleCollapsed} title={collapsed ? t('terminal.rail.expand') : t('terminal.rail.collapse')} aria-label={collapsed ? t('terminal.rail.expand') : t('terminal.rail.collapse')}
            className="flex items-center justify-center h-8 w-8 rounded-lg text-console-muted hover:text-console-foreground hover:bg-console-foreground/5 outline-none focus-visible:ring-2 focus-visible:ring-ring">
            {collapsed ? <ChevronsRight className="h-3.5 w-3.5" aria-hidden="true" /> : <ChevronsLeft className="h-3.5 w-3.5" aria-hidden="true" />}
          </button>
        )}
      </div>
    </div>
  )
}
