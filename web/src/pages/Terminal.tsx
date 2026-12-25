import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useOutletContext, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ChevronDown } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { AISession, AITools, TerminalInfo, TerminalSession as TerminalSessionInfo } from '@/types/api'
import { aiErrorMessage, sessionInfoLine, stripTitlePrefix, titlePrefix, waitingCount } from '@/lib/aiSessions'
import { activeKey, buildRail, findItem, parseActiveKey, pickActive, type RailItem } from '@/lib/sessionRail'
import { cn } from '@/lib/utils'
import { dirParam, sessionParam } from '@/lib/serverLinks'
import { OutputDialog, useSSEOutput } from '@/components/OutputDialog'
import { useConfirm } from '@/components/ConfirmDialog'
import type { LayoutOutletContext } from '@/components/Layout'
import { ServerSwitcher } from '@/components/server/ServerSwitcher'
import { useServerScope } from '@/hooks/useServerScope'
import { keyboardDismissed, useTerminalCompact, useTerminalFocus } from '@/lib/terminalLayout'
import { DEFAULT_FONT_SIZE, FONT_SIZE_EVENT, GRID_EVENT, MAX_FONT_SIZE, MIN_FONT_SIZE, clampFontSize } from '@/lib/terminalFont'
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet'
import type { TerminalSessionElement } from '@/pages/terminal/components/TerminalSession'
import { SessionRail, type RailAction } from '@/pages/terminal/components/SessionRail'
import { SessionHeader } from '@/pages/terminal/components/SessionHeader'
import { SessionPane } from '@/pages/terminal/components/SessionPane'
import { TerminalInput } from '@/pages/terminal/components/TerminalInput'
import { keysetKind } from '@/lib/terminalKeysets'
import { attachedText, carriedFiles } from '@/lib/terminalAttach'
import { PtyPane } from '@/pages/terminal/components/PtyPane'
import { ToolsSheet } from '@/pages/terminal/components/ToolsSheet'
import { TmuxBanner } from '@/pages/terminal/components/TmuxBanner'
import { NewSessionDialog } from '@/pages/terminal/components/NewSessionDialog'
import { SelectTextDialog } from '@/pages/terminal/components/SelectTextDialog'
import { bufferText, SELECT_TEXT_EVENT } from '@/lib/terminalText'
import { SEARCH_RESULTS_EVENT, type SearchDirection, type SearchOutcome } from '@/lib/terminalSearch'
import { useAISessions } from '@/pages/terminal/hooks/useAISessions'
import { usePtyTabs } from '@/pages/terminal/hooks/usePtyTabs'

const nodeSuffix = () => api.currentNode || 'local'
const accountKey = () => `sfpanel_ai_account:${nodeSuffix()}`
// The key the PTY-only page used for its active tab; the value is now
// namespaced, and only a `tmux:` one is restored (see parseActiveKey).
const activeStorageKey = () => `sfpanel_terminal_active:${nodeSuffix()}`
const RAIL_KEY = 'sfpanel_terminal_rail'
const FONT_SIZE_KEY = 'sfpanel_terminal_fontsize'

function readLS(key: string): string {
  try { return localStorage.getItem(key) || '' } catch { return '' }
}
function writeLS(key: string, value: string) {
  try { localStorage.setItem(key, value) } catch { /* private mode */ }
}
function loadFontSize(): number {
  const n = parseInt(readLS(FONT_SIZE_KEY), 10)
  return Number.isFinite(n) && n >= MIN_FONT_SIZE && n <= MAX_FONT_SIZE ? n : DEFAULT_FONT_SIZE
}

// The active pane's session element — search / clear / key forwarding reach
// into the DOM contract TerminalSession exposes (data-terminal-session + __refs).
function forEachActiveSession(fn: (el: TerminalSessionElement) => void) {
  document.querySelectorAll('[data-terminal-session="active"]').forEach((el) => fn(el as TerminalSessionElement))
}

/**
 * The one terminal page. Sessions are tmux sessions (shell or an AI tool)
 * listed in a rail grouped by directory; the PTY engine is the fallback when
 * tmux is missing or too old, and the temporary-shell door in the tools
 * panel. The rail <aside> is always the first child of [data-ai-workspace]
 * and is empty in the compact layout (a phone, a tablet: lib/terminalLayout),
 * where the rail lives in a drawer — see the spec's §2 and §10 for what the
 * Android app and the e2e fixtures select on.
 */
export default function TerminalPage() {
  const { t } = useTranslation()
  const compact = useTerminalCompact()
  const [focus, setFocus] = useTerminalFocus()
  const output = useSSEOutput()
  const confirm = useConfirm()
  const openMore = useOutletContext<LayoutOutletContext | undefined>()?.openMore
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const { clusterEnabled, currentName, status: clusterStatus, selected, localId } = useServerScope()
  const [account, setAccount] = useState<string>(() => readLS(accountKey()))
  const [tools, setTools] = useState<AITools | null>(null)
  const [toolsError, setToolsError] = useState(false)
  // The session the address names (?session=, from Home and from a message),
  // as a key. From the first render on: the remembered session would be
  // attached first, and be taken for looked at. Null once it is found, or once
  // the operator has asked for another in its place.
  const [linked, setLinked] = useState<string | null>(() => {
    const id = sessionParam(location.search)
    return id && `tmux:${id}`
  })
  const [active, setActive] = useState<string | null>(() => linked ?? parseActiveKey(readLS(activeStorageKey()) || null))
  const [collapsed, setCollapsed] = useState(() => readLS(RAIL_KEY) === 'collapsed')
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [toolsOpen, setToolsOpen] = useState(() => document.documentElement.hasAttribute('data-ai-tools-open'))
  const [launcherOpen, setLauncherOpen] = useState(false)
  // The folder the address asks a new session to start in (?dir=, from the
  // file manager and the Docker stacks). Read on the first render only.
  const [pendingDir, setPendingDir] = useState(() => dirParam(location.search))
  const [fontSize, setFontSize] = useState(loadFontSize)
  const [searchOpen, setSearchOpen] = useState(false)
  const [searchQuery, setSearchQuery] = useState('')
  const [hostInfo, setHostInfo] = useState<TerminalInfo | null>(null)
  const searchInputRef = useRef<HTMLInputElement>(null)
  const { sessions, loaded, error: sessionsError, refresh } = useAISessions()
  const pty = usePtyTabs()
  // `pty` is a fresh object every render, so the memos and the fetch below
  // depend on these three values rather than on the hook's result.
  const { adopt: adoptPty, note: notePty, tabs: ptyTabs } = pty

  // Promise callbacks rather than await: the effect kicks this off on mount
  // and an async body would trip react-hooks/set-state-in-effect. First load
  // asks with an empty user, which the server answers for its own account.
  const loadTools = useCallback(() => {
    api.getAITools(account).then((data) => {
      setTools(data)
      setToolsError(false)
      if (!account && data.account !== data.panel_account) setAccount(data.panel_account)
    }).catch(() => {
      setToolsError(true)
    })
  }, [account])
  useEffect(() => { loadTools() }, [loadTools])
  useEffect(() => { if (account) writeLS(accountKey(), account) }, [account])
  useEffect(() => { writeLS(FONT_SIZE_KEY, String(fontSize)) }, [fontSize])
  useEffect(() => { writeLS(RAIL_KEY, collapsed ? 'collapsed' : 'open') }, [collapsed])
  // A stored key that is not `tmux:` names a temporary tab — the bare id the
  // PTY-only page wrote, or the `pty:` key the effect below wrote before the
  // last reload — and no temporary tab survives a page load. `parseActiveKey`
  // has already refused to restore it, which is what lets the removal stick:
  // a value still held in `active` would be written straight back. The old
  // page's tab LIST goes too; nothing reads a tab back from storage.
  useEffect(() => {
    try {
      const raw = localStorage.getItem(activeStorageKey())
      if (raw && !raw.startsWith('tmux:')) localStorage.removeItem(activeStorageKey())
      localStorage.removeItem(`sfpanel_terminal_tabs:${nodeSuffix()}`)
    } catch { /* private mode */ }
  }, [])
  useEffect(() => { if (active && active !== linked) writeLS(activeStorageKey(), active) }, [active, linked])

  // Who the PTY engine runs as, for the badge. One fetch per mount: the page
  // is scoped to a node and remounts on a node switch.
  useEffect(() => {
    let cancelled = false
    api.getTerminalInfo().then((info) => { if (!cancelled) setHostInfo(info) }).catch(() => { if (!cancelled) setHostInfo(null) })
    return () => { cancelled = true }
  }, [])

  const fallback = tools !== null && !tools.tmux.supported
  // Which session was on screen when the list came. Rows are moved by a new
  // list alone: lifted or put back at a press, one would move from under the
  // finger, and the count in the title is the number of rows on top.
  const [listed, setListed] = useState({ sessions, active })
  if (listed.sessions !== sessions) setListed({ sessions, active })
  const onScreen = listed.active?.startsWith('tmux:') ? listed.active.slice('tmux:'.length) : null
  const groups = useMemo(
    () => buildRail(sessions, ptyTabs, {
      fallback, onScreen, temporaryLabel: t('terminal.rail.temporary'),
      waitingLabel: (n) => t('terminal.rail.waitingCount', { n }), endedLabel: (n) => t('terminal.rail.endedCount', { n }),
    }),
    [sessions, ptyTabs, fallback, onScreen, t],
  )
  const activeItem = findItem(groups, active)

  // Keep the active item valid once the server's list has landed. The
  // realignment fires only when the stored key and the rail disagree, so the
  // cascading-render risk the rule guards is bounded (same shape as before).
  useEffect(() => {
    if (!loaded) return
    // The session a link names is not swapped for another when it is gone.
    if (linked && active === linked) {
       
      if (findItem(groups, linked)) setLinked(null)
      return
    }
    const next = pickActive(groups, active)
     
    if (next !== active) {
      setActive(next)
      // Nobody pressed: the row need not stay, and what is on screen is not waited for.
      setListed({ sessions, active: next })
    }
  }, [groups, sessions, active, loaded, linked])

  // "(n) SFPanel" while something waits in a session that is not on screen.
  // The cleanup takes the prefix off the title as it is then, rather than
  // putting back the one found here: the shell may have renamed the page
  // since (the server's name comes with the node list), and the old title
  // would take that name away again.
  const waiting = waitingCount(sessions, onScreen)
  useEffect(() => {
    document.title = titlePrefix(waiting) + stripTitlePrefix(document.title)
    return () => { document.title = stripTitlePrefix(document.title) }
  }, [waiting])

  // The Android app opens the tools panel by toggling <html data-ai-tools-open>;
  // the attribute and the sheet's state follow each other both ways.
  useEffect(() => {
    const root = document.documentElement
    const observer = new MutationObserver(() => setToolsOpen(root.hasAttribute('data-ai-tools-open')))
    observer.observe(root, { attributes: true, attributeFilter: ['data-ai-tools-open'] })
    return () => observer.disconnect()
  }, [])
  const setToolsOpenBoth = useCallback((open: boolean) => {
    setToolsOpen(open)
    document.documentElement.toggleAttribute('data-ai-tools-open', open)
  }, [])

  // The server's PTY sessions — authoritative for both the 다시 연결 list and,
  // in fallback mode, for which temporary tabs exist at all (see usePtyTabs:
  // tabs are never read back from storage).
  const [ptySessions, setPtySessions] = useState<TerminalSessionInfo[]>([])
  const ptyFetchSeq = useRef(0)
  // Adopting happens on the FIRST successful list only. A later list still
  // reports the session behind a tab the operator has just closed — closing a
  // tab does not end its PTY — so adopting again would put that tab straight
  // back instead of offering the shell under 다시 연결.
  const adopted = useRef(false)
  const tabCount = ptyTabs.length
  const loadPtySessions = useCallback(() => {
    const seq = ++ptyFetchSeq.current
    api.getTerminalSessions()
      .then((r) => {
        const list = r.sessions || []
        // Before the seq guard on purpose: `note` only ever raises the id
        // counter, so even a superseded answer is worth having, and an id the
        // generator has not been told about is one it can hand out twice.
        notePty(list.map((s) => s.session_id))
        if (seq !== ptyFetchSeq.current) return
        setPtySessions(list)
        if (fallback && !adopted.current) {
          adopted.current = true
          adoptPty(list.map((s) => s.session_id))
        }
      })
      .catch(() => { if (seq === ptyFetchSeq.current) setPtySessions([]) })
  }, [fallback, adoptPty, notePty])
  // Issued at mount in BOTH modes, and re-issued whenever the tab COUNT
  // changes. At mount because the id generator restarts at zero on every page
  // load while the server's sessions outlive it: tmux mode never adopts, so
  // without this first answer the temporary shell the operator opens asks for
  // `term-1` and the server hands back the one an earlier page load — or
  // another device — left running (see usePtyTabs `note`). On a count change
  // because closing a tab does not end its PTY session, and a session opened
  // after the last fetch is missing from ptySessions, so the shell just closed
  // would be listed nowhere. The count and not `ptyTabs`, so a rename fetches
  // nothing; in fallback mode `fallback` flipping true costs one more fetch,
  // which is the one that adopts.
  useEffect(() => { loadPtySessions() }, [tabCount, loadPtySessions])
  // Listed inside the temporary group: the sessions this browser has no tab
  // for. Filtered at render, so the list narrows the instant a tab opens and
  // does not wait on the refetch above.
  const reattachable = useMemo(
    () => ptySessions.filter((s) => !ptyTabs.some((tb) => tb.id === s.session_id)),
    [ptySessions, ptyTabs],
  )

  const act = useCallback(async (fn: () => Promise<unknown>) => {
    try { await fn() } catch (err: unknown) { toast.error(aiErrorMessage(err, t)) }
    await refresh()
  }, [refresh, t])

  const openTemporaryShell = useCallback(() => {
    const id = pty.add()
    setActive(`pty:${id}`)
    setDrawerOpen(false)
  }, [pty])
  const onNew = useCallback(() => {
    if (fallback) openTemporaryShell()
    else { setLauncherOpen(true); setDrawerOpen(false) }
  }, [fallback, openTemporaryShell])
  // A ?dir= is taken off the address as soon as it is seen, valid or not, by
  // replace and keeping every other value, so neither a reload nor Back opens
  // the dialog again. Every time it is seen: the shell may write the address
  // back with ?node= from before this ran. A ?session= goes with it, in the
  // same write, once the shell knows which server is shown: on a first visit it
  // finds that ?node= is the attached one and mounts this page again, which
  // reads the address anew. One that comes while the page is open is followed.
  const scopeKnown = clusterEnabled === false || (clusterStatus !== null && selected !== localId)
  useEffect(() => {
    const hasSession = searchParams.has('session') && loaded && scopeKnown
    if (!searchParams.has('dir') && !hasSession) return
    // Just after another server was picked the router may still hold the old address.
    if (window.location.search !== location.search) return
    const next = new URLSearchParams(searchParams)
    next.delete('dir')
    if (hasSession) {
      const id = sessionParam(location.search)
      next.delete('session')
      if (id) {
         
        setLinked(`tmux:${id}`)
        setActive(`tmux:${id}`)
      }
    }
    setSearchParams(next, { replace: true })
  }, [searchParams, setSearchParams, location.search, loaded, scopeKnown])
  // The folder opens the new-session dialog once tmux is known to be there.
  // The temporary shell does not start in a folder, so on the fallback the
  // ask is dropped rather than kept for a later tmux, and said, once (by its
  // id): "Open a terminal here" would otherwise seem to do nothing.
  useEffect(() => {
    if (pendingDir === null || tools === null) return
    if (fallback) {
       
      setPendingDir(null)
      toast.info(t('terminal.dirNeedsTmux'), { id: 'terminal-dir-needs-tmux' })
    } else setLauncherOpen(true)
  }, [pendingDir, tools, fallback, t])
  const onReattach = useCallback((sessionId: string) => {
    setActive(`pty:${pty.reattach(sessionId)}`)
    setDrawerOpen(false)
  }, [pty])

  const onRename = useCallback((item: RailItem, title: string) => {
    if (item.kind === 'pty') pty.rename(item.id, title)
    else void act(() => api.renameAISession(item.id, title))
  }, [act, pty])

  // The session something is being done to: until that is answered, a second
  // pick was refused as "cannot do that in this state".
  const [busy, setBusy] = useState<string | null>(null)
  const actOn = useCallback(async (id: string, fn: () => Promise<unknown>) => {
    setBusy(id)
    try { await act(fn) } finally { setBusy(null) }
  }, [act])

  const onAction = useCallback(async (action: RailAction, item: RailItem) => {
    if (item.kind === 'pty') {
      if (action === 'closeTab') pty.close(item.id)
      return
    }
    const s: AISession = item.session
    switch (action) {
      // Until it is closed: on a phone this is the only place the session's
      // directory and account are shown, and four seconds was not enough to read them.
      case 'info': toast.info(sessionInfoLine(s, t), { duration: Infinity, closeButton: true }); break
      case 'rerun': await actOn(s.id, () => api.rerunAISession(s.id)); break
      case 'restart': await actOn(s.id, () => api.restartAISession(s.id)); break
      // Asked first: with the record goes the restart with the same settings.
      case 'removeEnded':
        if (await confirm({ title: t('ai.tabs.removeEndedConfirmTitle', { title: s.title }), description: t('ai.tabs.removeEndedConfirmDesc'), confirmLabel: t('ai.tabs.removeEnded') })) {
          await actOn(s.id, () => api.deleteAISession(s.id))
        }
        break
      case 'kill':
        if (await confirm({ title: t('ai.tabs.closeConfirmTitle'), description: t('ai.tabs.closeConfirmDesc', { title: s.title }), danger: true, confirmLabel: t('ai.tabs.close') })) {
          await actOn(s.id, () => api.deleteAISession(s.id))
        }
        break
      default: break
    }
  }, [actOn, confirm, pty, t])

  // Toolbar: font size applies to every mounted session; search and clear
  // reach the active one.
  const adjustFontSize = useCallback((delta: number) => {
    setFontSize((prev) => clampFontSize(prev + delta))
  }, [])
  // A session's pinch ends on a size of its own choosing, and the active
  // session says how many columns the size in use comes to (lib/terminalFont).
  const [cols, setCols] = useState<number | null>(null)
  useEffect(() => {
    const onSize = (e: Event) => setFontSize(clampFontSize((e as CustomEvent<number>).detail))
    const onGrid = (e: Event) => setCols((e as CustomEvent<{ cols: number }>).detail.cols)
    window.addEventListener(FONT_SIZE_EVENT, onSize)
    window.addEventListener(GRID_EVENT, onGrid)
    return () => {
      window.removeEventListener(FONT_SIZE_EVENT, onSize)
      window.removeEventListener(GRID_EVENT, onGrid)
    }
  }, [])
  // Search goes through the session (__search): a tmux session's history is
  // not in the browser, and the session knows where it is. The outcome says
  // whether anything matched and how far the search reached; the count comes
  // on its own, once the matches are marked.
  const [searchOutcome, setSearchOutcome] = useState<SearchOutcome | null>(null)
  const [searchCount, setSearchCount] = useState<{ index: number; count: number } | null>(null)
  const searchSeq = useRef(0)
  const runSearch = useCallback((query: string, direction: SearchDirection) => {
    const seq = ++searchSeq.current
    if (!query) {
      forEachActiveSession((el) => el.__searchEnd?.())
      setSearchOutcome(null)
      setSearchCount(null)
      return
    }
    forEachActiveSession((el) => {
      void el.__search?.(query, direction).then((outcome) => {
        if (seq !== searchSeq.current) return
        setSearchOutcome(outcome)
        if (!outcome.found) setSearchCount(null)
      })
    })
  }, [])
  useEffect(() => {
    const onResults = (e: Event) => setSearchCount((e as CustomEvent<{ index: number; count: number }>).detail)
    window.addEventListener(SEARCH_RESULTS_EVENT, onResults)
    return () => window.removeEventListener(SEARCH_RESULTS_EVENT, onResults)
  }, [])
  const handleSearch = useCallback((query: string) => {
    setSearchQuery(query)
    setSearchCount(null)
    runSearch(query, 'older')
  }, [runSearch])
  const handleSearchNext = useCallback(() => runSearch(searchQuery, 'newer'), [runSearch, searchQuery])
  const handleSearchPrev = useCallback(() => runSearch(searchQuery, 'older'), [runSearch, searchQuery])
  const closeSearch = useCallback(() => {
    setSearchOpen(false)
    setSearchQuery('')
    runSearch('', 'older')
    // The keyboard goes back to the terminal; not on a phone, where that
    // raises the on-screen one.
    if (!window.matchMedia('(pointer: coarse)').matches) forEachActiveSession((el) => el.__termRef?.current?.focus())
  }, [runSearch])
  const toggleSearch = useCallback(() => {
    if (searchOpen) closeSearch()
    else { setSearchOpen(true); setTimeout(() => searchInputRef.current?.focus(), 0) }
  }, [searchOpen, closeSearch])
  // Another session has another history: the search does not carry over.
  const onSelect = useCallback((key: string) => {
    if (searchOpen) closeSearch()
    setActive(key)
    setDrawerOpen(false)
  }, [searchOpen, closeSearch])
  const clearTerminal = useCallback(() => {
    forEachActiveSession((el) => {
      if (el.__termRef?.current) el.__termRef.current.clear()
      if (el.__wsRef?.current && el.__wsRef.current.readyState === WebSocket.OPEN) {
        // Ctrl-L: the one "clear screen" every TUI interprets correctly.
        el.__wsRef.current.send(new TextEncoder().encode('\x0c'))
      }
    })
  }, [])
  // The active session's output as selectable text, opened from the header
  // menu, a long press on the terminal, or the Android app. A tmux session's
  // history lives in tmux — the browser holds only its screen — so it is asked
  // for; the screen stands in if that fails. null while it loads.
  const [selectOpen, setSelectOpen] = useState(false)
  const [selectText, setSelectText] = useState<string | null>(null)
  const selectRequest = useRef(0)
  const activeTmuxId = activeItem?.kind === 'tmux' ? activeItem.id : null
  const openSelectText = useCallback(() => {
    let screen = ''
    forEachActiveSession((el) => {
      const term = el.__termRef?.current
      if (term && !screen) screen = bufferText(term.buffer.active)
    })
    const request = ++selectRequest.current
    setSelectOpen(true)
    if (!activeTmuxId) {
      setSelectText(screen)
      return
    }
    setSelectText(null)
    api.getAISessionText(activeTmuxId)
      .then((r) => { if (selectRequest.current === request) setSelectText(r.text) })
      .catch(() => { if (selectRequest.current === request) setSelectText(screen) })
  }, [activeTmuxId])
  useEffect(() => {
    window.addEventListener(SELECT_TEXT_EVENT, openSelectText)
    return () => window.removeEventListener(SELECT_TEXT_EVENT, openSelectText)
  }, [openSelectText])
  // A key from the input area's row. The focus stays where it was — the
  // composer or the terminal — so the keyboard does not come and go with keys.
  const sendKey = useCallback((data: string) => {
    forEachActiveSession((el) => {
      if (el.__wsRef?.current && el.__wsRef.current.readyState === WebSocket.OPEN) {
        el.__wsRef.current.send(new TextEncoder().encode(data))
      }
    })
  }, [])
  // What the composer wrote, to the program: on its live screen (a pane
  // scrolled back in copy mode would take the text as that mode's keys), as a
  // paste — bracketed when the program asked, so the lines of a prompt are not
  // each an Enter — and then the Enter that submits it, a moment later so it
  // is not read as the paste's last line.
  // Whether it went out: with the session reconnecting there is nothing to take
  // it, and the composer keeps what was written.
  const submit = useCallback((text: string, enter: boolean): boolean => {
    let sent = false
    forEachActiveSession((el) => {
      const term = el.__termRef?.current
      if (!term || el.__wsRef?.current?.readyState !== WebSocket.OPEN) return
      sent = true
      el.__latest?.()
      term.paste(text)
      if (!enter) return
      const sock = el.__wsRef?.current
      setTimeout(() => {
        if (sock && sock.readyState === WebSocket.OPEN) sock.send(new TextEncoder().encode('\r'))
      }, 40)
    })
    if (!sent) toast.error(t('terminal.input.notConnected'))
    return sent
  }, [t])

  // Attachments. A terminal carries text: a screenshot on the clipboard or a
  // file from a folder cannot be pasted into a program on another machine. It
  // is uploaded to the session's node instead, and its path there is what is
  // typed — into the composer's draft on a touch device, straight into the
  // terminal where a file is dropped on it or an image pasted into it.
  // Not for a session that has ended: there is no program to give the path to.
  const canAttach = activeItem?.kind === 'tmux' && activeItem.session.state !== 'ended' && tools?.session_uploads === true
  const attachFile = useCallback((file: File) => api.uploadAISessionFile(activeTmuxId ?? '', file).then((r) => r.path), [activeTmuxId])
  const activeTmuxIdRef = useRef(activeTmuxId)
  useEffect(() => { activeTmuxIdRef.current = activeTmuxId }, [activeTmuxId])
  const [dropping, setDropping] = useState(false)
  const attachToTerminal = useCallback(async (files: File[]) => {
    const id = activeTmuxId
    const paths: string[] = []
    for (const file of files) {
      try {
        paths.push(await attachFile(file))
      } catch (err: unknown) {
        const tooLarge = (err as { code?: string }).code === 'FILE_TOO_LARGE'
        toast.error(t(tooLarge ? 'terminal.input.attachTooLarge' : 'terminal.input.attachFailed', { name: file.name || t('terminal.input.attachUnnamed') }))
      }
    }
    if (paths.length === 0) return
    // Another session is on screen by now: the paths are not typed into it.
    if (activeTmuxIdRef.current !== id) {
      toast(t('terminal.input.attachedElsewhere', { paths: paths.join(' ') }), { duration: 15000 })
      return
    }
    forEachActiveSession((el) => {
      const term = el.__termRef?.current
      if (!term) return
      el.__latest?.()
      term.paste(attachedText(paths, ''))
      term.focus()
    })
  }, [activeTmuxId, attachFile, t])
  const carriesFiles = (e: React.DragEvent) => canAttach && Array.from(e.dataTransfer.types).includes('Files')

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      // Ctrl+Shift+F and ⌘F from anywhere (the terminal leaves them to this
      // handler); plain Ctrl+F from anywhere but the terminal, whose key it is.
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault()
        setSearchOpen(true)
        setTimeout(() => searchInputRef.current?.focus(), 0)
      }
      if (e.key === 'Escape' && searchOpen) closeSearch()
    }
    window.addEventListener('keydown', handler)
    return () => window.removeEventListener('keydown', handler)
  }, [searchOpen, closeSearch])

  // The on-screen keyboard put away is the terminal's or the composer's field
  // let go of: left holding the focus it is a keyboard waiting to come back,
  // and in an Android WebView the next tap on the page — a key of the key row
  // — brings it (lib/terminalLayout focusesUnasked).
  useEffect(() => {
    const vv = window.visualViewport
    if (!compact || !vv) return
    let before = { width: vv.width, height: vv.height }
    const onResize = () => {
      const after = { width: vv.width, height: vv.height }
      const dismissed = keyboardDismissed(before, after)
      before = after
      if (!dismissed) return
      const el = document.activeElement
      if (el instanceof HTMLElement && el.closest('[data-terminal-session], [data-terminal-composer]')) el.blur()
    }
    vv.addEventListener('resize', onResize)
    return () => vv.removeEventListener('resize', onResize)
  }, [compact])

  const railProps = {
    groups, active, fallback, reattachable,
    onSelect, onNew, onReattach, onRename, onAction, busy,
    onOpenTools: () => { setDrawerOpen(false); setToolsOpenBoth(true) },
  }
  const searchStatus = !searchQuery || !searchOutcome ? ''
    : !searchOutcome.found ? t('terminal.searchNone')
    : !searchCount || searchCount.count === 0 ? ''
    : searchCount.index < 0 ? String(searchCount.count)
    : `${searchCount.index + 1}/${searchCount.count}`
  const search = {
    open: searchOpen, query: searchQuery, inputRef: searchInputRef, status: searchStatus,
    hint: searchQuery && searchOutcome?.scope === 'screen' ? t('terminal.searchScreenOnly') : '',
    onToggle: toggleSearch, onQuery: handleSearch, onNext: handleSearchNext, onPrev: handleSearchPrev, onClose: closeSearch,
  }
  const shownAccount = account || tools?.panel_account || ''
  // In a cluster the header names the server the sessions run on, and picks
  // another without leaving the terminal; each server keeps its own sessions.
  // On a desktop the menu beside it names the server, unless it is put away.
  const serverChip = clusterEnabled === true && (compact || focus) ? (
    <ServerSwitcher>
      <button type="button" data-line={compact ? '' : undefined} aria-label={`${t('layout.server.pick')}: ${currentName}`}
        className={cn('flex max-w-full items-center gap-1 text-[12px] font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring',
          // Under the title on a phone, where beside it it took the title's room.
          compact ? 'h-5 rounded text-console-muted after:absolute after:inset-0' : 'h-8 max-w-[40%] shrink-0 rounded-lg border border-console-border px-2 text-console-foreground hover:bg-console-foreground/10')}>
        <span className="truncate">{currentName}</span>
        <ChevronDown className="h-3.5 w-3.5 shrink-0 text-console-muted" aria-hidden="true" />
      </button>
    </ServerSwitcher>
  ) : undefined

  return (
    <div data-ai-workspace data-select-text className={cn('flex h-full overflow-hidden', !compact && 'p-4')}>
      {/* Always the first child, empty in the compact layout: see the component comment. */}
      <aside className={cn(compact ? 'hidden' : 'flex', 'flex-col shrink-0 bg-console border border-r-0 border-console-border rounded-l-2xl overflow-hidden', collapsed ? 'w-14' : 'w-[272px]')}>
        {!compact && <SessionRail {...railProps} collapsed={collapsed} onToggleCollapsed={() => setCollapsed((c) => !c)} />}
      </aside>

      <div className={cn('flex-1 flex flex-col min-h-0 min-w-0 overflow-clip bg-console', !compact && 'rounded-r-2xl border border-console-border')}>
        {/* The page's heading, for a screen reader's list of them; the
            session's title in the header below is what is seen. Inside this
            column, not beside the rail: the rail stays the first child. */}
        <h1 className="sr-only">{t('layout.nav.terminal')}</h1>
        <SessionHeader item={activeItem} hostInfo={hostInfo} fontSize={fontSize} cols={activeItem ? cols : null} onFontSize={adjustFontSize} search={search}
          onClear={clearTerminal} onSelectText={openSelectText} onRename={onRename} onAction={onAction} busy={busy}
          compact={compact}
          drawer={compact ? { onOpen: () => setDrawerOpen(true), waiting } : undefined}
          focus={compact ? undefined : { on: focus, onToggle: () => setFocus(!focus) }}
          onAttachFiles={!compact && canAttach ? (files) => { void attachToTerminal(files) } : undefined}
          serverChip={serverChip} />
        {fallback && tools && (
          <div className="shrink-0 px-3 pt-3 space-y-2">
            <p className="text-[12px] text-console-muted">{t('terminal.fallback.banner')}</p>
            <TmuxBanner tools={tools} onChanged={loadTools} />
          </div>
        )}
        <div className="flex-1 min-h-0 relative" data-terminal-drop={dropping ? '' : undefined}
          onPasteCapture={(e) => {
            // Before the terminal's own handler, which would paste the nothing
            // an image has for text.
            const files = canAttach ? carriedFiles(e.clipboardData) : []
            if (files.length === 0) return
            e.preventDefault()
            e.stopPropagation()
            void attachToTerminal(files)
          }}
          onDragEnter={(e) => { if (carriesFiles(e)) { e.preventDefault(); setDropping(true) } }}
          onDragOver={(e) => { if (carriesFiles(e)) { e.preventDefault(); e.dataTransfer.dropEffect = 'copy' } }}
          onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDropping(false) }}
          onDrop={(e) => {
            if (!carriesFiles(e)) return
            e.preventDefault()
            setDropping(false)
            // Every file of a drop, text beside them or not: a file manager
            // hands over the paths as text too, and a drop on a terminal is
            // nothing else's to handle. (Only a paste is left alone for its text.)
            const files = Array.from(e.dataTransfer.files)
            if (files.length === 0) toast(t('terminal.input.dropNothing'))
            void attachToTerminal(files)
          }}>
          {dropping && (
            <div className="pointer-events-none absolute inset-2 z-20 flex items-center justify-center rounded-xl border-2 border-dashed border-primary bg-console/85 px-6 text-center text-[14px] font-medium text-console-foreground">
              {t('terminal.input.dropHere')}
            </div>
          )}
          {activeItem?.kind !== 'pty' && (
            <SessionPane session={activeItem?.kind === 'tmux' ? activeItem.session : null} fallback={fallback} fontSize={fontSize}
              loaded={loaded} loadError={sessionsError} onRetry={() => { void refresh() }}
              touchScroll={tools?.touch_scroll === true}
              touchHistory={tools?.touch_history === true}
              attachLatest={tools?.attach_latest === true} attachVisible={tools?.attach_visible === true}
              gone={linked !== null && active === linked} onOther={() => setLinked(null)}
              busy={activeItem !== null && busy === activeItem.id} onNew={onNew}
              onRestart={(s) => { void onAction('restart', { kind: 'tmux', id: s.id, session: s }) }}
              onRemoveEnded={(s) => { void onAction('removeEnded', { kind: 'tmux', id: s.id, session: s }) }} />
          )}
          <PtyPane tabs={ptyTabs} activeId={activeItem?.kind === 'pty' ? activeItem.id : null} fontSize={fontSize} />
        </div>
        {compact && (
          <TerminalInput kind={keysetKind(activeItem?.kind === 'tmux' ? activeItem.session.tool : undefined)}
            sessionKey={activeItem && !(activeItem.kind === 'tmux' && activeItem.session.state === 'ended') ? activeKey(activeItem) : null}
            onSendKey={sendKey} onSubmit={submit}
            onAttach={canAttach ? attachFile : undefined} />
        )}
      </div>

      {compact && (
        <Sheet open={drawerOpen} onOpenChange={setDrawerOpen}>
          <SheetContent side="left" className="w-[85vw] max-w-sm p-0 gap-0 bg-console text-console-foreground border-console-border" showCloseButton={false}>
            <SheetTitle className="sr-only">{t('terminal.rail.sessions')}</SheetTitle>
            <SessionRail {...railProps} collapsed={false} homeLink
              onOpenMenu={openMore ? () => { setDrawerOpen(false); openMore({ fromTerminal: true }) } : undefined} />
          </SheetContent>
        </Sheet>
      )}

      <SelectTextDialog open={selectOpen} text={selectText} onClose={() => setSelectOpen(false)}
        returnFocus={() => forEachActiveSession((el) => el.__termRef?.current?.focus())} />
      {/* Focus the new session only once the list containing it has landed;
          setting the key first would be undone by the realignment above. */}
      <NewSessionDialog open={launcherOpen} account={shownAccount} tools={tools} initialDir={pendingDir ?? undefined}
        onOpenChange={(open) => { setLauncherOpen(open); if (!open) setPendingDir(null) }}
        onCreated={(s) => { void refresh().then(() => setActive(`tmux:${s.id}`)) }}
        onOpenTools={() => setToolsOpenBoth(true)} />
      <ToolsSheet open={toolsOpen} onOpenChange={setToolsOpenBoth} tools={tools} toolsError={toolsError} account={shownAccount}
        onAccountChange={(a) => { setTools(null); setAccount(a) }} onChanged={loadTools} onSessionsChanged={() => { void refresh() }}
        output={output} onOpenTemporaryShell={openTemporaryShell} />
      <OutputDialog state={output.state} onClose={output.closeOutput} />
    </div>
  )
}
