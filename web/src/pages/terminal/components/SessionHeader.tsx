import { useEffect, useRef, useState, type ReactNode, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { Eraser, Maximize2, Minimize2, Minus, MoreHorizontal, PanelLeft, Paperclip, Plus, Search, ShieldAlert, User as UserIcon, X } from 'lucide-react'
import type { TerminalInfo } from '@/types/api'
import { TOOL_META, canRerun, dangerousFlagFor, launchSummary, onlyGuesses } from '@/lib/aiSessions'
import { activeKey, type RailItem } from '@/lib/sessionRail'
import { cn } from '@/lib/utils'
import { IS_MAC } from '@/lib/terminalKeys'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import type { RailAction } from '@/pages/terminal/components/SessionRail'

export interface SessionSearch {
  open: boolean
  query: string
  /** "3/17", "No results", or nothing yet */
  status: string
  /** what the search could not reach, when it could not reach everything */
  hint: string
  inputRef: RefObject<HTMLInputElement | null>
  onToggle: () => void
  onQuery: (q: string) => void
  onNext: () => void
  onPrev: () => void
  onClose: () => void
}

export interface SessionHeaderProps {
  item: RailItem | null
  hostInfo: TerminalInfo | null
  fontSize: number
  /** the active session's width at that size; null while there is none */
  cols?: number | null
  onFontSize: (delta: number) => void
  search: SessionSearch
  onClear: () => void
  onSelectText: () => void
  onRename: (item: RailItem, title: string) => void
  onAction: (action: RailAction, item: RailItem) => void
  /** the session an action is on its way for: it takes no second one */
  busy: string | null
  /** the compact layout (lib/terminalLayout): a finger's targets, not a mouse's */
  compact?: boolean
  /** present in the compact layout: the drawer trigger with the waiting count */
  drawer?: { onOpen: () => void; waiting: number }
  /** present on a desktop: the app sidebar's width given to the terminal, or back */
  focus?: { on: boolean; onToggle: () => void }
  /** present on a desktop where the session takes files: a picker, beside
   *  dropping a file on the terminal and pasting one, which a pointer that
   *  cannot drag had no way to (WCAG 2.5.7) */
  onAttachFiles?: (files: File[]) => void
  /** in a cluster: the server the terminal runs on, as the control that
   *  picks another — in this row, which costs the terminal no lines */
  serverChip?: ReactNode
}

const ICON = 'h-7 w-7 p-0 text-console-muted hover:text-console-foreground hover:bg-console-foreground/10'

/**
 * The strip above the pane: who this session is, the toolbar the old
 * terminal page kept in its tab bar (font size, search, clear), the
 * user@host badge, and one menu holding the same actions as the rail row —
 * so every action exists somewhere visible, and on a phone (where the rail
 * is in a drawer) the Android app can open them through [data-session-menu].
 */
export function SessionHeader({ item, hostInfo, fontSize, cols, onFontSize, search, onClear, onSelectText, onRename, onAction, compact, drawer, focus, onAttachFiles, serverChip, busy }: SessionHeaderProps) {
  const { t } = useTranslation()
  const fileRef = useRef<HTMLInputElement>(null)
  // The toolbar shows from the md width up, which a tablet has: 36px there, as
  // 28 is a mouse's target.
  const icon = cn(ICON, compact && 'h-9 w-9')
  const focusLabel = focus?.on ? t('terminal.focus.exit') : t('terminal.focus.enter')
  const colsLabel = cols ? t('terminal.cols', { n: cols }) : undefined
  // Destructured once, not read as `search.…` through the JSX: the search
  // object carries the input's ref, and react-hooks/refs treats every
  // property read on an object holding one as a ref access during render.
  // Taking the fields apart here is the same read the rule allows for a
  // local ref — nothing dereferences `.current` in render either way.
  const { open: searchOpen, query: searchQuery, status: searchStatus, hint: searchHint, inputRef: searchInputRef,
    onToggle: onSearchToggle, onQuery: onSearchQuery, onNext: onSearchNext,
    onPrev: onSearchPrev, onClose: onSearchClose } = search
  // The rename in progress is keyed to the session it started on, so a
  // switch to another session ends it without an effect having to notice.
  const [editingKey, setEditingKey] = useState<string | null>(null)
  const [name, setName] = useState('')
  const editRef = useRef<HTMLInputElement>(null)
  const key = item ? activeKey(item) : null
  const editing = key !== null && editingKey === key
  useEffect(() => { if (editing) editRef.current?.select() }, [editing])

  const s = item?.kind === 'tmux' ? item.session : null
  const meta = s ? (TOOL_META[s.tool] ?? TOOL_META.shell) : TOOL_META.shell
  const title = !item ? '' : item.kind === 'tmux' ? item.session.title : item.tab.title
  const launch = s ? launchSummary(s.tool, s.launch, t) : ''
  const dangerLabel = s ? t('ai.tabs.dangerousLaunch', { flag: dangerousFlagFor(s.tool) }) : ''
  const startEditing = () => { if (item && !s?.unknown) { setName(title); setEditingKey(key) } }
  const commit = () => {
    setEditingKey(null)
    if (item && name.trim()) onRename(item, name.trim())
  }
  const user = item?.kind === 'pty' ? (hostInfo?.shell_user ?? t('terminal.header.temporaryUser')) : s?.run_as
  const isRoot = item?.kind === 'pty' ? hostInfo?.is_root === true : s?.run_as === 'root'

  return (
    <header data-terminal-chrome className="relative shrink-0 border-b border-console-border text-console-foreground">
      <div className="flex items-center gap-2 h-11 px-2 md:px-3">
        {drawer && (
          // The count is in the name: an aria-label on the badge inside a
          // labelled button was dropped from it. It stands there as a word of
          // its own, so the number the badge shows is found in the name.
          <button type="button" onClick={drawer.onOpen}
            aria-label={drawer.waiting > 0 ? t('terminal.rail.sessionsWaiting', { n: drawer.waiting }) : t('terminal.rail.sessions')}
            className="relative flex items-center justify-center h-8 w-8 rounded-lg text-console-muted hover:text-console-foreground hover:bg-console-foreground/10 outline-none focus-visible:ring-2 focus-visible:ring-ring">
            <PanelLeft className="h-4 w-4" aria-hidden="true" />
            {drawer.waiting > 0 && (
              <span className="absolute -top-0.5 -right-0.5 min-w-4 h-4 px-1 rounded-full bg-warning text-warning-foreground text-[10px] font-semibold flex items-center justify-center"
                aria-hidden="true">{drawer.waiting}</span>
            )}
          </button>
        )}
        {serverChip}
        {item && (
          <span className="h-[18px] w-[18px] rounded-md flex items-center justify-center text-[12px] font-bold shrink-0"
            style={{ backgroundColor: `${meta.color}1a`, color: meta.color }} aria-hidden="true">{meta.initial}</span>
        )}
        <div className="min-w-0 flex-1">
          {item ? (
            editing ? (
              <input ref={editRef} value={name} onChange={(e) => setName(e.target.value)} onBlur={commit}
                onKeyDown={(e) => { if (e.key === 'Enter') commit(); if (e.key === 'Escape') setEditingKey(null); e.stopPropagation() }}
                className="w-full max-w-xs bg-transparent border-b border-primary outline-none text-base md:text-[14px] font-semibold text-console-foreground" maxLength={64} autoFocus />
            ) : (
              <button type="button" onClick={startEditing} title={t('ai.tabs.rename')}
                className="block max-w-full truncate text-[14px] font-semibold text-left outline-none rounded focus-visible:ring-2 focus-visible:ring-ring">{title}</button>
            )
          ) : (
            <span className="text-[14px] font-semibold text-console-muted">{t('terminal.header.noSession')}</span>
          )}
          {item && !editing && (
            <div className="hidden md:flex items-center gap-1.5 text-[12px] text-console-muted min-w-0">
              {s ? (
                <>
                  <span className="font-mono">{s.run_as}</span>
                  <span aria-hidden="true">·</span>
                  <span className="font-mono truncate" title={s.cwd}>{s.cwd}</span>
                  {s.profile && <span className="px-1 rounded bg-console-foreground/10 font-mono" title={`${t('ai.profiles.label')}: ${s.profile}`}>{s.profile}</span>}
                  {launch && <><span aria-hidden="true">·</span><span className="truncate" title={launch}>{launch}</span></>}
                  {s.launch?.dangerous && s.state !== 'ended' && (
                    <span className="shrink-0 flex items-center" role="img" aria-label={dangerLabel} title={dangerLabel}>
                      <ShieldAlert className="h-3 w-3 text-destructive" aria-hidden="true" />
                    </span>
                  )}
                </>
              ) : (
                <span>{t('terminal.header.temporaryLifetime')}</span>
              )}
            </div>
          )}
        </div>

        <div className="hidden md:flex items-center gap-0.5 shrink-0">
          <Button variant="ghost" size="sm" className={icon} onClick={() => onFontSize(-1)} title={t('terminal.fontSmaller')} aria-label={t('terminal.fontSmaller')}><Minus className="h-3 w-3" /></Button>
          <span className="text-[12px] text-console-muted min-w-[20px] text-center" title={colsLabel}>{fontSize}</span>
          <Button variant="ghost" size="sm" className={icon} onClick={() => onFontSize(1)} title={t('terminal.fontLarger')} aria-label={t('terminal.fontLarger')}><Plus className="h-3 w-3" /></Button>
          <div className="w-px h-4 bg-console-border mx-1" aria-hidden="true" />
          <Button variant="ghost" size="sm" className={cn(icon, searchOpen && 'text-primary')} onClick={onSearchToggle} title={`${t('terminal.search')} (${IS_MAC ? '⌘F' : 'Ctrl+Shift+F'})`} aria-label={t('terminal.search')}><Search className="h-3.5 w-3.5" /></Button>
          <Button variant="ghost" size="sm" className={icon} onClick={onClear} title={t('terminal.clear')} aria-label={t('terminal.clear')}><Eraser className="h-3.5 w-3.5" /></Button>
          {onAttachFiles && (
            <>
              <Button variant="ghost" size="sm" className={icon} onClick={() => fileRef.current?.click()} title={t('terminal.input.attach')} aria-label={t('terminal.input.attach')}><Paperclip className="h-3.5 w-3.5" /></Button>
              <input ref={fileRef} type="file" multiple hidden data-terminal-header-attach
                onChange={(e) => { const files = Array.from(e.target.files ?? []); e.target.value = ''; if (files.length > 0) onAttachFiles(files) }} />
            </>
          )}
          {focus && (
            <Button variant="ghost" size="sm" className={cn(icon, focus.on && 'text-primary')} onClick={focus.onToggle} aria-pressed={focus.on} title={focusLabel} aria-label={focusLabel}>
              {focus.on ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
            </Button>
          )}
        </div>

        {item && user && (
          <div className={cn('hidden lg:flex items-center gap-1.5 shrink-0 px-2 py-1 rounded-md border text-[12px] font-mono',
            isRoot ? 'bg-warning/10 border-warning/30 text-warning' : 'bg-console-foreground/5 border-transparent text-console-muted')}
            title={isRoot
              ? t('terminal.shellBadgeRootHint', { host: hostInfo?.hostname ?? '', defaultValue: 'Running as root on {{host}} — commands here are unrestricted' })
              : t('terminal.shellBadgeHint', { user, host: hostInfo?.hostname ?? '', defaultValue: 'Connected as {{user}} on {{host}}' })}>
            {isRoot ? <ShieldAlert className="h-3 w-3 shrink-0" aria-hidden="true" /> : <UserIcon className="h-3 w-3 shrink-0" aria-hidden="true" />}
            <span className="truncate max-w-[22ch]">{user}{hostInfo?.hostname ? `@${hostInfo.hostname}` : ''}</span>
          </div>
        )}

        {item && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="sm" className={ICON} data-session-menu title={t('terminal.header.menu')} aria-label={t('terminal.header.menu')}>
                <MoreHorizontal className="h-4 w-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-60">
              <DropdownMenuItem onSelect={onSelectText}>{t('terminal.selectText.menu')}</DropdownMenuItem>
              <DropdownMenuItem className="md:hidden" onSelect={onSearchToggle}>{t('terminal.search')}</DropdownMenuItem>
              <DropdownMenuItem className="md:hidden" onSelect={onClear}>{t('terminal.clear')}</DropdownMenuItem>
              {/* One row that stays open: each step is a tap, where it was the
                  menu opened again. The width says what a size comes to. */}
              <div role="group" aria-label={t('terminal.fontSize')} className="md:hidden flex items-center gap-1 pl-2 pr-1 py-1">
                <span className="flex-1 min-w-0 text-sm">
                  {t('terminal.fontSize')}
                  {colsLabel && <span className="text-muted-foreground"> · {colsLabel}</span>}
                </span>
                <DropdownMenuItem className="size-11 shrink-0 justify-center p-0" aria-label={t('terminal.fontSmaller')}
                  onSelect={(e) => { e.preventDefault(); onFontSize(-1) }}><Minus className="h-4 w-4" aria-hidden="true" /></DropdownMenuItem>
                <span className="min-w-6 text-center text-sm tabular-nums" data-font-size>{fontSize}</span>
                <DropdownMenuItem className="size-11 shrink-0 justify-center p-0" aria-label={t('terminal.fontLarger')}
                  onSelect={(e) => { e.preventDefault(); onFontSize(1) }}><Plus className="h-4 w-4" aria-hidden="true" /></DropdownMenuItem>
              </div>
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={startEditing} disabled={s?.unknown}>{t('ai.tabs.rename')}</DropdownMenuItem>
              {s ? (
                <>
                  <DropdownMenuItem onSelect={() => onAction('info', item)}>{t('ai.tabs.info')}</DropdownMenuItem>
                  <DropdownMenuSeparator />
                  {onlyGuesses(s) && <DropdownMenuLabel className="text-caption font-normal text-muted-foreground">{t('terminal.header.guesses')}</DropdownMenuLabel>}
                  {canRerun(s) && (
                    <DropdownMenuItem disabled={busy === s.id} onSelect={() => onAction('rerun', item)}>{t('ai.tabs.rerun')}</DropdownMenuItem>
                  )}
                  {s.state === 'ended' ? (
                    <>
                      <DropdownMenuItem disabled={busy === s.id} onSelect={() => onAction('restart', item)}>{t('ai.tabs.restart')}</DropdownMenuItem>
                      <DropdownMenuItem disabled={busy === s.id} onSelect={() => onAction('removeEnded', item)}>{t('ai.tabs.removeEnded')}</DropdownMenuItem>
                    </>
                  ) : (
                    <DropdownMenuItem disabled={busy === s.id} className="text-destructive" onSelect={() => onAction('kill', item)}>{t('ai.tabs.close')}</DropdownMenuItem>
                  )}
                </>
              ) : (
                <DropdownMenuItem className="text-destructive" onSelect={() => onAction('closeTab', item)}>{t('terminal.rail.closeTab')}</DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>

      {/* Over the pane's top corner, not a row of the header: a row took its
          height from the terminal, and the resize that followed redrew the
          program in it — and closed the history view the search had opened. */}
      {searchOpen && (
        <div data-terminal-search className="absolute right-2 top-full z-20 mt-1 flex w-[min(30rem,calc(100%-1rem))] flex-wrap items-center gap-x-1.5 gap-y-1 rounded-xl border border-console-border bg-console px-2 py-1.5 shadow-md">
          <Search className="h-3.5 w-3.5 text-console-muted" aria-hidden="true" />
          <Input ref={searchInputRef} value={searchQuery} onChange={(e) => onSearchQuery(e.target.value)}
            onKeyDown={(e) => {
              // Towards the older output, as a terminal's search goes: it starts on the newest match.
              if (e.key === 'Enter') { e.preventDefault(); if (e.shiftKey) onSearchNext(); else onSearchPrev() }
              if (e.key === 'Escape') onSearchClose()
            }}
            placeholder={t('terminal.searchPlaceholder')} aria-label={t('terminal.search')}
            className="h-7 text-base md:text-xs bg-card border-border text-foreground flex-1 min-w-0" autoFocus />
          {/* The visible label is an arrow on a phone, so the name has to be
              on the button rather than in its text. */}
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs text-console-muted hover:text-console-foreground hover:bg-console-foreground/10" onClick={onSearchPrev} aria-label={t('terminal.prev')}>
            <span className="hidden md:inline" aria-hidden="true">{t('terminal.prev')}</span><span className="md:hidden" aria-hidden="true">↑</span>
          </Button>
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs text-console-muted hover:text-console-foreground hover:bg-console-foreground/10" onClick={onSearchNext} aria-label={t('terminal.next')}>
            <span className="hidden md:inline" aria-hidden="true">{t('terminal.next')}</span><span className="md:hidden" aria-hidden="true">↓</span>
          </Button>
          <Button variant="ghost" size="sm" className={ICON} onClick={onSearchClose} aria-label={t('common.close')}><X className="h-3.5 w-3.5" /></Button>
          <span data-search-status role="status" className="min-w-10 text-[12px] tabular-nums text-console-muted">{searchStatus}</span>
          {searchHint && <span data-search-hint className="basis-full text-[12px] text-console-muted md:basis-auto">{searchHint}</span>}
        </div>
      )}
    </header>
  )
}
