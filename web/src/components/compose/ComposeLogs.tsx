import { useState, useEffect, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { Search, X, ChevronUp, ChevronDown, Download, ArrowDownToLine, Circle } from 'lucide-react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import '@xterm/xterm/css/xterm.css'
import { api } from '@/lib/api'
import { attachXtermTouchScroll } from '@/lib/xtermTouchScroll'
import { MIN_CONTRAST } from '@/lib/terminalFont'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

interface ComposeLogsProps {
  project: string
  serviceNames: string[]
  /** Whether anything writes to it still: the log of what is stopped ends, and says it is the last one. */
  running?: boolean
}

const TAIL_OPTIONS = [100, 500, 1000, 0]

export default function ComposeLogs({ project, serviceNames, running = true }: ComposeLogsProps) {
  const { t } = useTranslation()
  const runningRef = useRef(running)
  useEffect(() => { runningRef.current = running }, [running])
  const terminalRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  const wsRef = useRef<WebSocket | null>(null)
  const fitAddonRef = useRef<FitAddon | null>(null)
  const searchAddonRef = useRef<SearchAddon | null>(null)
  const logLinesRef = useRef<string[]>([])
  const [searchOpen, setSearchOpen] = useState(false)
  const [searchQuery, setSearchQuery] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [connected, setConnected] = useState(false)
  const [autoScroll, setAutoScroll] = useState(true)
  const [selectedService, setSelectedService] = useState('')
  const [tail, setTail] = useState(100)

  const handleSearchNext = useCallback(() => {
    if (searchAddonRef.current && searchQuery) {
      searchAddonRef.current.findNext(searchQuery)
    }
  }, [searchQuery])

  const handleSearchPrev = useCallback(() => {
    if (searchAddonRef.current && searchQuery) {
      searchAddonRef.current.findPrevious(searchQuery)
    }
  }, [searchQuery])

  const handleDownload = useCallback(() => {
    const content = logLinesRef.current.join('\n')
    const blob = new Blob([content], { type: 'text/plain' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `${project}${selectedService ? `-${selectedService}` : ''}-logs.txt`
    a.click()
    URL.revokeObjectURL(url)
  }, [project, selectedService])

  useEffect(() => {
    if (!terminalRef.current) return

    const term = new Terminal({
      cursorBlink: false,
      disableStdin: true,
      fontSize: 12,
      fontFamily: '"SF Mono", Menlo, Monaco, "Courier New", monospace',
      lineHeight: 1.4,
      minimumContrastRatio: MIN_CONTRAST,
      theme: {
        background: '#0a0a0a',
        foreground: '#e5e5e5',
        selectionBackground: '#3182f644',
        selectionForeground: '#ffffff',
      },
      convertEol: true,
      scrollback: 10000,
    })

    const fitAddon = new FitAddon()
    const searchAddon = new SearchAddon()
    term.loadAddon(fitAddon)
    term.loadAddon(searchAddon)
    term.open(terminalRef.current)
    fitAddon.fit()
    termRef.current = term
    fitAddonRef.current = fitAddon
    searchAddonRef.current = searchAddon
    logLinesRef.current = []
    const detachTouch = attachXtermTouchScroll(terminalRef.current, term)

    const token = api.getToken()
    if (!token) {
      term.writeln(`\x1b[31m${t('terminal.notAuthenticated')}\x1b[0m`)
      return () => { detachTouch(); term.dispose() }
    }

    const wsPath = `/ws/docker/compose/${encodeURIComponent(project)}/logs`
    const extraParams: Record<string, string> = {}
    // 0 is All: what the server and this viewer hold at most. Left out, the
    // server gave its own hundred.
    extraParams.tail = String(tail || 10000)
    if (selectedService) extraParams.service = selectedService

    let disposed = false
    let wsRefLocal: WebSocket | null = null

    void (async () => {
      const wsUrl = await api.buildWsUrl(wsPath, extraParams)
      if (disposed) return
      const ws = new WebSocket(wsUrl)
      wsRef.current = ws
      wsRefLocal = ws

      ws.onopen = () => {
        setConnected(true)
      }

      ws.onmessage = (event) => {
        if (disposed) return
        // A frame carries one or more newline-terminated lines: the server
        // coalesces a burst into frames of up to 16 KB instead of sending
        // one per line, so split here rather than treat a frame as a line.
        const lines = (event.data as string).split('\n')
        if (lines[lines.length - 1] === '') lines.pop()
        for (const line of lines) logLinesRef.current.push(line)
        if (logLinesRef.current.length > 10000) logLinesRef.current.splice(0, logLinesRef.current.length - 10000)
        term.write(lines.join('\n') + '\n')
      }

      ws.onerror = () => {
        term.writeln(`\r\n\x1b[31m${t('terminal.wsError')}\x1b[0m`)
      }

      ws.onclose = () => {
        if (disposed) return
        setConnected(false)
        // Docker ends the log of what does not run after its last line: that is no lost connection.
        if (runningRef.current) term.writeln(`\r\n\x1b[2m${t('terminal.disconnected')}\x1b[0m`)
      }
    })().catch(() => { if (!disposed) { setConnected(false); term.writeln(t('terminal.wsError')) } })

    const handleResize = () => {
      fitAddon.fit()
    }
    window.addEventListener('resize', handleResize)

    return () => {
      disposed = true
      window.removeEventListener('resize', handleResize)
      detachTouch()
      wsRefLocal?.close()
      term.dispose()
    }
  }, [project, selectedService, tail, t, attempt])

  useEffect(() => {
    if (searchAddonRef.current && searchQuery) {
      searchAddonRef.current.findNext(searchQuery)
    }
  }, [searchQuery])

  useEffect(() => {
    if (!termRef.current || !autoScroll) return
    const term = termRef.current
    const disposable = term.onWriteParsed(() => {
      term.scrollToBottom()
    })
    return () => disposable.dispose()
  }, [autoScroll])

  return (
    <div className="dark bg-[#0a0a0a] rounded-2xl overflow-hidden">
      {!connected && running && <Button variant="outline" className="m-2" onClick={() => setAttempt(n => n + 1)}>{t('docker.improvements.reconnect')}</Button>}
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-y-1 px-3 py-2 bg-[#111111] border-b border-white/[0.06]">
        <div className="flex flex-wrap items-center gap-3">
          {!running && !connected ? (
            <span className="text-caption text-white/70 font-medium">{t('docker.containers.lastLog')}</span>
          ) : (
            <div className="flex items-center gap-1.5">
              <Circle className={`h-2 w-2 fill-current ${connected ? 'text-success' : 'text-destructive'}`} />
              <span className="text-caption text-white/70 font-medium">
                {connected ? t('terminal.connected') : t('terminal.disconnected')}
              </span>
            </div>
          )}

          {/* Service filter */}
          <select
            aria-label={t('docker.stacks.services')}
            value={selectedService}
            onChange={(e) => setSelectedService(e.target.value)}
            className="h-8 md:h-6 px-2 text-base md:text-caption bg-white/[0.06] border border-white/[0.08] text-white/70 rounded-md focus:outline-none focus:ring-1 focus:ring-ring"
          >
            <option value="">{t('docker.stacks.allServices', 'All services')}</option>
            {serviceNames.map(name => (
              <option key={name} value={name}>{name}</option>
            ))}
          </select>

          {/* Tail selector */}
          <select
            aria-label={t('logs.lines')}
            value={tail}
            onChange={(e) => setTail(Number(e.target.value))}
            className="h-8 md:h-6 px-2 text-base md:text-caption bg-white/[0.06] border border-white/[0.08] text-white/70 rounded-md focus:outline-none focus:ring-1 focus:ring-ring"
          >
            {TAIL_OPTIONS.map(n => (
              <option key={n} value={n}>
                {n === 0 ? t('docker.stacks.allLogs', 'All') : t('logs.lineCount', { n })}
              </option>
            ))}
          </select>
        </div>
        <div className="flex items-center gap-0.5">
          <Button
            variant="ghost"
            size="icon-xs"
            className="text-white/40 hover:text-white hover:bg-white/10"
            title={t('logs.autoScroll')}
            aria-label={t('logs.autoScroll')}
            aria-pressed={autoScroll}
            onClick={() => {
              setAutoScroll(!autoScroll)
              if (!autoScroll) termRef.current?.scrollToBottom()
            }}
          >
            <ArrowDownToLine className="h-3.5 w-3.5" />
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            className="text-white/40 hover:text-white hover:bg-white/10"
            title={t('terminal.search')}
            aria-label={t('terminal.search')}
            aria-pressed={searchOpen}
            onClick={() => {
              setSearchOpen(!searchOpen)
              if (searchOpen) {
                setSearchQuery('')
                searchAddonRef.current?.clearDecorations()
              }
            }}
          >
            <Search className="h-3.5 w-3.5" />
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            className="text-white/40 hover:text-white hover:bg-white/10"
            title={t('logs.download')}
            aria-label={t('logs.download')}
            onClick={handleDownload}
          >
            <Download className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>

      {/* Search bar */}
      {searchOpen && (
        <div className="flex items-center gap-1.5 px-3 py-1.5 bg-[#111111] border-b border-white/[0.06]">
          <div className="relative flex-1">
            <Search className="absolute left-2.5 top-1/2 -translate-y-1/2 h-3 w-3 text-white/30" />
            <Input
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  if (e.shiftKey) handleSearchPrev()
                  else handleSearchNext()
                } else if (e.key === 'Escape') {
                  setSearchOpen(false)
                  setSearchQuery('')
                  searchAddonRef.current?.clearDecorations()
                }
              }}
              aria-label={t('terminal.search')}
              placeholder={t('terminal.searchPlaceholder')}
              className="h-7 pl-7 text-base md:text-caption bg-white/[0.06] border-white/[0.08] text-white placeholder:text-white/30 rounded-lg focus-visible:ring-ring"
              autoFocus
            />
          </div>
          <Button variant="ghost" size="icon-xs" onClick={handleSearchPrev}
            className="text-white/40 hover:text-white hover:bg-white/10" title={t('terminal.prev')} aria-label={t('terminal.prev')}>
            <ChevronUp className="h-3.5 w-3.5" />
          </Button>
          <Button variant="ghost" size="icon-xs" onClick={handleSearchNext}
            className="text-white/40 hover:text-white hover:bg-white/10" title={t('terminal.next')} aria-label={t('terminal.next')}>
            <ChevronDown className="h-3.5 w-3.5" />
          </Button>
          <Button
            variant="ghost"
            size="icon-xs"
            className="text-white/40 hover:text-white hover:bg-white/10"
            aria-label={t('common.close')}
            onClick={() => {
              setSearchOpen(false)
              setSearchQuery('')
              searchAddonRef.current?.clearDecorations()
            }}
          >
            <X className="h-3.5 w-3.5" />
          </Button>
        </div>
      )}

      {/* Terminal */}
      <div
        ref={terminalRef}
        className="h-[500px] w-full px-1 pt-1 touch-none"
      />
    </div>
  )
}
