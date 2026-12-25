import { useDeferredValue, useEffect, useRef, useState, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useSearchParams } from 'react-router-dom'
import { api } from '@/lib/api'
import { cn, downloadBlob } from '@/lib/utils'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { ArrowDown, Check, ChevronDown, ChevronRight, Download, FileText, Plus, Radio, RefreshCw, Trash2, WrapText } from 'lucide-react'
import { Input } from '@/components/ui/input'
import { hasParsedView } from '@/lib/logParsers'
import { pickLogSource } from '@/lib/logSources'
import { useConfirm } from '@/components/ConfirmDialog'
import { useServerScope } from '@/hooks/useServerScope'
import { useIsMobile } from '@/hooks/useIsMobile'
import { PageActions } from '@/components/PageActions'
import { SearchField } from '@/components/SearchField'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ListLoadState } from '@/components/ListLoadState'
import { LiveLogSocket } from '@/components/logviewer/LiveLogSocket'
import { LogTable } from '@/components/logviewer/LogTable'
import { useLogViewer } from '@/components/logviewer/useLogViewer'
import { appendLogLines, getLogLevel, joinLive, LINE_STEPS } from '@/components/logviewer/logViewUtils'

interface LogSource {
  id: string
  name: string
  path: string
  size: number
  exists: boolean
  custom: boolean
  custom_id?: number
  // Read from the journal: the file is absent (no rsyslog) and path is the
  // journalctl selection.
  journal?: boolean
}

interface LogResponse {
  source: string
  lines: string[]
  total_lines: number
  searched?: boolean
}

export default function Logs() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const { href } = useServerScope()
  const [searchParams, setSearchParams] = useSearchParams()

  // Sources
  const [sources, setSources] = useState<LogSource[]>([])
  const [sourcesLoading, setSourcesLoading] = useState(true)
  // A failed first load: an empty list would read as "no sources".
  const [sourcesError, setSourcesError] = useState<string | null>(null)

  // Log state
  const [selectedSource, setSelectedSource] = useState<string | null>(null)
  const [logLines, setLogLines] = useState<string[]>([])
  const [isLive, setIsLive] = useState(false)
  const [lineCount, setLineCount] = useState(LINE_STEPS[0])
  const [logLoading, setLogLoading] = useState(false)
  const [totalLines, setTotalLines] = useState(0)
  // A failed read: the empty viewer would read as "no log entries".
  const [logError, setLogError] = useState<string | null>(null)

  // View mode
  const [viewMode, setViewMode] = useState<'raw' | 'parsed'>('parsed')

  // Custom source dialog
  const [addDialogOpen, setAddDialogOpen] = useState(false)
  const [newSourceName, setNewSourceName] = useState('')
  const [newSourcePath, setNewSourcePath] = useState('')
  const [addingSource, setAddingSource] = useState(false)
  // Set by the first press of Add: a field left empty says so from then on.
  const [addTried, setAddTried] = useState(false)

  // Live WebSocket state (connection itself lives in <LiveLogSocket />)
  const [wsConnected, setWsConnected] = useState(false)

  // What is looked for, in the whole log and by the server. The text is asked
  // for once the typing rests.
  const [searchText, setSearchText] = useState('')
  const [findText, setFindText] = useState('')
  const [errorsOnly, setErrorsOnly] = useState(false)
  useEffect(() => {
    const id = setTimeout(() => setFindText(searchText.trim()), 400)
    return () => clearTimeout(id)
  }, [searchText])
  const finding = findText !== '' || errorsOnly
  // A server from before the search answered its last lines: they were searched here.
  const [partly, setPartly] = useState(false)

  const isMobile = useIsMobile()
  const viewer = useLogViewer({ sourceId: selectedSource, lines: logLines, viewMode, stacked: isMobile, highlight: useDeferredValue(findText) })

  // Ctrl+F is the page's own search: the browser's sees only the lines drawn.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key === 'f') {
        e.preventDefault()
        document.querySelector<HTMLInputElement>('#log-search input')?.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // Fetch log sources on mount
  useEffect(() => {
    loadSources()
    // We intentionally only run loadSources on mount; including it as a dep
    // would cause re-fetches every render because the function is redefined.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  async function loadSources() {
    setSourcesLoading(true)
    setSourcesError(null)
    try {
      const data = await api.getLogSources()
      setSources(data)
      // The source the address asks for, else the first one this server has
      if (!selectedSource) {
        const picked = pickLogSource(data, searchParams.get('source'))
        if (picked) {
          setSelectedSource(picked)
          setViewMode(hasParsedView(picked) ? 'parsed' : 'raw')
        }
        setSourceParam(picked)
      }
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('logs.loadSourcesFailed')
      if (sources.length === 0) setSourcesError(message)
      else toast.error(message)
    } finally {
      setSourcesLoading(false)
    }
  }

  // Fetch log content when source or lineCount changes
  useEffect(() => {
    if (selectedSource) {
      loadLog(selectedSource, lineCount)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedSource, lineCount, findText, errorsOnly])

  // The server names its own sources in English; one added by hand keeps the
  // name it was given.
  const sourceName = (source: LogSource) => source.custom ? source.name : t(`logs.sourceNames.${source.id}`, { defaultValue: source.name })

  // Counts the reads asked for: an answer to any but the last is another
  // source's log, and was shown under this one's name.
  const readAsked = useRef(0)
  // Live lines that arrive while a read is under way; null when none is.
  const liveMeanwhile = useRef<string[] | null>(null)

  async function loadLog(source: string, lines: number, live = false) {
    const asked = ++readAsked.current
    liveMeanwhile.current = []
    setLogLoading(true)
    setLogError(null)
    try {
      const data: LogResponse = await api.readLog(source, lines, finding ? { text: findText, errors: errorsOnly } : undefined)
      // Live lines are handed over a frame after they came. One that came before
      // this answer and is in it too was put behind it, there twice.
      if (live) await new Promise((done) => { requestAnimationFrame(done); setTimeout(done, 100) })
      if (asked !== readAsked.current) return
      const older = finding && !data.searched
      const text = findText.toLowerCase()
      const found = older ? data.lines.filter((l) => l.toLowerCase().includes(text) && (!errorsOnly || getLogLevel(l) === 'error')) : data.lines
      setPartly(older)
      setLogLines(joinLive(found, liveMeanwhile.current ?? []))
      setTotalLines(older ? found.length : data.total_lines)
    } catch (err: unknown) {
      if (asked !== readAsked.current) return
      setLogError(err instanceof Error ? err.message : String(err))
      setLogLines([])
      setTotalLines(0)
    } finally {
      if (asked === readAsked.current) {
        liveMeanwhile.current = null
        setLogLoading(false)
      }
    }
  }

  // The stream carries what is written from now on, so what came before it (or
  // while it was down) is read when it opens.
  function handleLiveConnected(connected: boolean) {
    setWsConnected(connected)
    if (connected && selectedSource) void loadLog(selectedSource, lineCount, true)
  }

  // Append live-tail batches (capped by the shared slack window)
  const handleLiveLines = useCallback((batch: string[]) => {
    // Lines are arriving: the read that failed earlier no longer describes what
    // there is to show, and its block would hide them.
    setLogError(null)
    if (liveMeanwhile.current) {
      liveMeanwhile.current.push(...batch)
      return
    }
    setLogLines((prev) => appendLogLines(prev, batch))
  }, [])

  function handleToggleLive() {
    if (isLive) {
      setIsLive(false)
      setWsConnected(false)
    } else {
      if (!selectedSource) {
        toast.error(t('logs.selectSourceFirst'))
        return
      }
      setIsLive(true)
    }
  }

  // The live tail is one source's, and has every line of it: it ends with the
  // source and with a search.
  useEffect(() => {
    setIsLive(false)
    setWsConnected(false)
  }, [selectedSource, finding])

  // The address says which source is open. Replaced, not pushed, and only
  // `source`: every other parameter stays as it was.
  function setSourceParam(id: string | null) {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev)
      if (id) next.set('source', id)
      else next.delete('source')
      return next
    }, { replace: true })
  }

  // A bare address (the menu's own Logs link while a source is open) takes the
  // open source back. A different `source` in the address is not followed.
  const sourceParam = searchParams.get('source')
  useEffect(() => {
    if (selectedSource && !sourceParam) setSourceParam(selectedSource)
    // setSourceParam is redefined every render; the two values are what matter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedSource, sourceParam])

  function handleSourceSelect(sourceId: string) {
    const source = sources.find((s) => s.id === sourceId)
    if (source && !source.exists) return
    setSelectedSource(sourceId)
    setLineCount(LINE_STEPS[0])
    setSourceParam(sourceId)
    setViewMode(hasParsedView(sourceId) ? 'parsed' : 'raw')
  }

  function handleRefresh() {
    if (selectedSource) loadLog(selectedSource, lineCount)
  }

  // Said under the field, not in a toast after the press.
  const sourceNameError = addTried && !newSourceName.trim()
  const sourcePathError = newSourcePath.trim() ? !newSourcePath.trim().startsWith('/') : addTried

  function openAddDialog(open: boolean) {
    setAddDialogOpen(open)
    if (open) setAddTried(false)
  }

  async function handleAddSource() {
    const name = newSourceName.trim()
    const path = newSourcePath.trim()
    setAddTried(true)
    if (!name) {
      document.getElementById('log-source-name')?.focus()
      return
    }
    if (!path.startsWith('/')) {
      document.getElementById('log-source-path')?.focus()
      return
    }
    setAddingSource(true)
    try {
      await api.addCustomLogSource(name, path)
      toast.success(t('logs.sourceAdded'))
      setAddDialogOpen(false)
      setNewSourceName('')
      setNewSourcePath('')
      loadSources()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('logs.addSourceFailed')
      toast.error(message)
    } finally {
      setAddingSource(false)
    }
  }

  async function handleDeleteSource(source: LogSource) {
    if (!source.custom || !source.custom_id) return
    const ok = await confirm({
      title: t('logs.deleteSource'),
      description: t('logs.deleteSourceConfirm', { name: source.name, path: source.path }),
      confirmLabel: t('logs.deleteSource'),
      danger: true,
    })
    if (!ok) return
    try {
      await api.deleteCustomLogSource(source.custom_id)
      toast.success(t('logs.sourceDeleted'))
      if (selectedSource === source.id) {
        setSelectedSource(null)
        setSourceParam(null)
        setLogLines([])
      }
      loadSources()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('logs.deleteSourceFailed')
      toast.error(message)
    }
  }

  const selectedSourceData = sources.find((s) => s.id === selectedSource)

  // The whole file where the log is one; what is shown where it is a part of
  // one, the journal's, or what was found.
  const wholeFile = selectedSourceData && !selectedSourceData.journal && selectedSourceData.id !== 'firewall' && !finding
  const handleDownload = async () => {
    if (!selectedSourceData) return
    const name = `${selectedSourceData.id}-${new Date().toISOString().slice(0, 19).replace(/:/g, '-')}.log`
    if (!wholeFile) {
      downloadBlob(new Blob([logLines.join('\n')], { type: 'text/plain' }), name)
      return
    }
    try {
      downloadBlob(await api.downloadFile(selectedSourceData.path), name)
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('logs.loadLogFailed'))
    }
  }

  const earlier = LINE_STEPS.find((n) => n > lineCount)
  const canGoBack = earlier !== undefined && totalLines > logLines.length || (earlier !== undefined && !!selectedSourceData?.journal && logLines.length >= lineCount)

  // Records kept elsewhere. Each is the server's own, so in a cluster it opens on the one shown.
  const otherRecords = [
    { to: '/docker/containers', label: t('docker.sidebar.containers') },
    { to: '/services', label: t('layout.nav.services') },
    { to: '/cron', label: t('layout.nav.cron') },
    { to: '/settings?tab=audit', label: t('settings.tabAuditLog') },
  ]

  return (
    <div className="space-y-4">
      <PageActions menu={(
        <>
          <DropdownMenuItem disabled={!selectedSource || finding} onSelect={handleToggleLive}><Radio />{isLive ? t('logs.liveStop') : t('logs.live')}</DropdownMenuItem>
          <DropdownMenuItem disabled={!selectedSource || logLoading} onSelect={handleRefresh}><RefreshCw />{t('logs.refresh')}</DropdownMenuItem>
          {hasParsedView(selectedSource) && (
            <DropdownMenuItem onSelect={() => setViewMode(viewMode === 'raw' ? 'parsed' : 'raw')}><WrapText />{viewMode === 'raw' ? t('logs.showParsed') : t('logs.showRaw')}</DropdownMenuItem>
          )}
          <DropdownMenuItem disabled={logLines.length === 0} onSelect={() => void handleDownload()}><Download />{wholeFile ? t('logs.download') : t('logs.saveShown')}</DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={() => openAddDialog(true)}><Plus />{t('logs.addSource')}</DropdownMenuItem>
          {selectedSourceData?.custom && (
            <DropdownMenuItem variant="destructive" onSelect={() => void handleDeleteSource(selectedSourceData)}><Trash2 />{t('logs.deleteSource')}</DropdownMenuItem>
          )}
        </>
      )} />

      {/* Live tail connection (mounted only while live mode is on) */}
      {isLive && selectedSource && (
        <LiveLogSocket
          source={selectedSource}
          onLines={handleLiveLines}
          onConnectedChange={handleLiveConnected}
        />
      )}

      <div className="flex flex-col gap-6 lg:flex-row">
        {/* The logs, at the left where there is the room and in a menu where there is not. */}
        <div className="hidden w-60 shrink-0 lg:block">
          <h2 className="mb-1 px-3 text-caption font-semibold text-muted-foreground">{t('logs.sources')}</h2>
          {sourcesLoading && sources.length === 0 ? (
            <div className="space-y-2">
              {[1, 2, 3].map((i) => <div key={i} className="h-11 animate-pulse rounded-xl bg-secondary" />)}
            </div>
          ) : sourcesError && sources.length === 0 ? (
            <ListLoadState loading={false} error={sourcesError} errorTitle={t('logs.loadSourcesFailed')} onRetry={loadSources} />
          ) : sources.length === 0 ? (
            <p className="px-3 py-2 text-body text-muted-foreground">{t('logs.noSources')}</p>
          ) : (
            <ul>
              {sources.map((source) => (
                <li key={source.id}>
                  <button
                    type="button"
                    onClick={() => handleSourceSelect(source.id)}
                    disabled={!source.exists}
                    aria-current={selectedSource === source.id ? 'true' : undefined}
                    title={source.path}
                    className={cn(
                      'flex min-h-11 w-full items-center justify-between gap-2 rounded-xl px-3 text-left text-body font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring',
                      selectedSource === source.id ? 'bg-primary/10 text-primary' : source.exists ? 'hover:bg-secondary' : 'text-muted-foreground opacity-60',
                    )}
                  >
                    <span className="min-w-0 truncate">{sourceName(source)}</span>
                    {(source.journal || !source.exists) && <span className="shrink-0 text-caption font-normal text-muted-foreground">{source.exists ? t('logs.journal') : t('logs.notFound')}</span>}
                  </button>
                </li>
              ))}
            </ul>
          )}

          {/* Shown whatever became of the list above. Named by its heading, so
              a screen reader says the name once. */}
          <nav aria-labelledby="log-other-records" className="pt-4">
            <h2 id="log-other-records" className="mb-1 px-3 text-caption font-semibold text-muted-foreground">
              {t('logs.otherRecords')}
            </h2>
            <ul>
              {otherRecords.map((link) => (
                <li key={link.to}>
                  <Link
                    to={href(link.to)}
                    className="flex min-h-11 items-center justify-between gap-2 rounded-xl px-3 text-body font-medium text-foreground outline-none hover:bg-secondary focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    {link.label}
                    <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />
                  </Link>
                </li>
              ))}
            </ul>
          </nav>
        </div>

        <div className="min-w-0 flex-1 space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" className="min-w-0 flex-1 justify-between md:max-w-60 lg:hidden">
                  <span className="truncate">{selectedSourceData ? sourceName(selectedSourceData) : t('logs.selectSource')}</span>
                  <ChevronDown />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" className="w-(--radix-dropdown-menu-trigger-width) min-w-56">
                {sources.map((source) => (
                  <DropdownMenuItem key={source.id} disabled={!source.exists} onSelect={() => handleSourceSelect(source.id)}>
                    <span className="min-w-0 flex-1 truncate">{sourceName(source)}</span>
                    {selectedSource === source.id && <Check />}
                  </DropdownMenuItem>
                ))}
                <DropdownMenuSeparator />
                {otherRecords.map((link) => (
                  <DropdownMenuItem key={link.to} asChild><Link to={href(link.to)}><span className="flex-1">{link.label}</span><ChevronRight /></Link></DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
            <Button variant="outline" className="shrink-0" aria-pressed={errorsOnly} disabled={!selectedSource} onClick={() => setErrorsOnly((on) => !on)}>{t('logs.errorsOnly')}</Button>
            <div id="log-search" className="min-w-0 basis-full md:flex-1 md:basis-0">
              <SearchField label={t('logs.searchAll')} placeholder={t('logs.searchAll')} maxLength={200} value={searchText} onChange={setSearchText} />
            </div>
          </div>

          {(finding || isLive) && (
            <p role="status" className="text-caption text-muted-foreground">
              {isLive ? (wsConnected ? t('logs.liveOn') : t('logs.connecting'))
                : logLoading ? t('logs.searching')
                : partly ? t('logs.foundPartly', { count: totalLines })
                : totalLines > logLines.length ? t('logs.foundLast', { count: totalLines, total: totalLines.toLocaleString(), shown: logLines.length.toLocaleString() })
                : t('logs.found', { count: totalLines, total: totalLines.toLocaleString() })}
            </p>
          )}

          {sourcesError && sources.length === 0 && (
            <div className="lg:hidden"><ListLoadState loading={false} error={sourcesError} errorTitle={t('logs.loadSourcesFailed')} onRetry={loadSources} /></div>
          )}
          {selectedSource && logError ? (
            <ListLoadState loading={false} error={logError} errorTitle={t('logs.loadLogFailed')} onRetry={handleRefresh} />
          ) : selectedSource ? (
            <div className="relative">
              <LogTable
                viewer={viewer}
                label={selectedSourceData ? sourceName(selectedSourceData) : t('layout.nav.logs')}
                lines={logLines}
                loading={logLoading}
                loadingText={t('logs.loading')}
                emptyText={errorsOnly && !findText ? t('logs.noErrors') : finding ? t('logs.notInLog') : t('logs.empty')}
                className="h-[calc(var(--app-h,100dvh)-20.5rem)] md:h-[calc(var(--app-h,100dvh)-14.5rem)] lg:h-[calc(var(--app-h,100dvh)-12.5rem)]"
                header={canGoBack && (
                  <div className="sticky left-0 w-fit p-2">
                    <Button variant="outline" size="sm" loading={logLoading} onClick={() => setLineCount(earlier!)}>{t('logs.earlier')}</Button>
                  </div>
                )}
              />
              {!viewer.atEnd && logLines.length > 0 && (
                <Button size="sm" className="absolute bottom-3 left-1/2 -translate-x-1/2 shadow-md" onClick={viewer.toEnd}><ArrowDown />{t('logs.toEnd')}</Button>
              )}
            </div>
          ) : !sourcesLoading && !sourcesError && (
            <div className="flex flex-col items-center gap-2 py-16 text-center text-body text-muted-foreground"><FileText className="size-10" /><p>{t('logs.noSources')}</p></div>
          )}
        </div>
      </div>

      {/* Add Custom Source Dialog */}
      <Dialog open={addDialogOpen} onOpenChange={openAddDialog}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t('logs.addSourceTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-4 pt-2">
            <div className="space-y-2">
              <label htmlFor="log-source-name" className="text-body font-medium">{t('logs.sourceName')}</label>
              <Input
                id="log-source-name"
                value={newSourceName}
                onChange={(e) => setNewSourceName(e.target.value)}
                placeholder={t('logs.sourceNamePlaceholder')}
                aria-invalid={sourceNameError || undefined}
                aria-describedby={sourceNameError ? 'log-source-name-error' : undefined}
                className="h-9 rounded-xl text-base md:text-body"
              />
              {sourceNameError && (
                <p id="log-source-name-error" className="text-caption text-destructive">{t('logs.nameRequired')}</p>
              )}
            </div>
            <div className="space-y-2">
              <label htmlFor="log-source-path" className="text-body font-medium">{t('logs.sourcePath')}</label>
              <Input
                id="log-source-path"
                value={newSourcePath}
                onChange={(e) => setNewSourcePath(e.target.value)}
                placeholder={t('logs.sourcePathPlaceholder')}
                aria-invalid={sourcePathError || undefined}
                aria-describedby={sourcePathError ? 'log-source-path-error' : undefined}
                className="h-9 rounded-xl text-base md:text-body font-mono"
              />
              {sourcePathError && (
                <p id="log-source-path-error" className="text-caption text-destructive">{t('logs.pathInvalid')}</p>
              )}
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button variant="outline" onClick={() => openAddDialog(false)}>
                {t('common.cancel')}
              </Button>
              <Button
                onClick={handleAddSource}
                disabled={addingSource}
               
              >
                {addingSource ? t('common.saving') : t('logs.addSource')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  )
}
