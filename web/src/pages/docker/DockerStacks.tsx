import { useState, useEffect, useCallback, useMemo, useRef, lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams, useNavigate, useSearchParams, useLocation } from 'react-router-dom'
import {
  Plus, Play, Square, RotateCw, RefreshCw,
  Trash2, ScrollText, FileCode, Loader2, MoreHorizontal, PackageMinus,
  CheckCircle2, XCircle, Download, Undo2, Search, ChevronLeft,
  ArrowRightLeft, AlertCircle, SquareTerminal,
} from 'lucide-react'
import { HealthcheckComposerDialog } from '@/components/compose/HealthcheckComposerDialog'
import { MigrateStackDialog } from '@/pages/docker/components/MigrateStackDialog'
import { StackGrid } from '@/pages/docker/components/StackGrid'
import { StackServices } from '@/pages/docker/components/StackServices'
import { useStackProgress } from '@/pages/docker/useStackProgress'
import { ServicesDownError } from '@/pages/docker/stackStream'
import { toast } from 'sonner'
import { PageActions } from '@/components/PageActions'
import ResourceStatus from '@/components/ResourceStatus'
import { SearchField } from '@/components/SearchField'
import { StatusPill } from '@/components/StatusPill'
import { usePortHost } from '@/hooks/usePortHost'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { useServerScope } from '@/hooks/useServerScope'
import { terminalDirHref } from '@/lib/serverLinks'
import { api } from '@/lib/api'
import { createDrafts } from '@/lib/pageHold'
import { nodeContents } from '@/lib/running'
import { isRiskyRefusal, riskLines } from '@/lib/composeRisk'
import { changedLines, stackNeedsLook, stackTally } from '@/pages/docker/stackList'
import { stackWord } from '@/pages/running/words'
import { useConfirm } from '@/components/ConfirmDialog'
import type { ComposeProjectWithStatus, ComposeService, Container, ImageUpdateStatus, StackUpdateCheck, RollbackInfo } from '@/types/api'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import ComposeLogs from '@/components/compose/ComposeLogs'
import ContainerLogs from '@/components/docker/ContainerLogs'
import ContainerShell from '@/components/docker/ContainerShell'
import ContainerInspect from '@/components/docker/ContainerInspect'
import { LoadingBlock } from '@/components/LoadingBlock'

function statusIcon(status: string) {
  switch (status) {
    case 'running':
      return <span className="inline-block w-2 h-2 rounded-full bg-success" />
    case 'partial':
      return <span className="inline-block w-2 h-2 rounded-full bg-warning" />
    default:
      return <span className="inline-block w-2 h-2 rounded-full bg-muted-foreground/40" />
  }
}

// Load-failure banner for the stack list (docker-family error-state pattern,
// narrow-panel layout).
function ListErrorBanner({ message, onRetry }: { message: string; onRetry: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="bg-destructive/10 text-destructive rounded-xl p-3 space-y-2">
      <div className="flex items-start gap-2">
        <AlertCircle className="h-4 w-4 mt-0.5 shrink-0" />
        <div className="min-w-0 flex-1">
          <p className="text-body font-medium">{t('docker.stacks.loadError', 'Failed to load stacks')}</p>
          <p className="text-caption opacity-80 mt-0.5 break-words">{message}</p>
        </div>
      </div>
      <Button variant="outline" size="sm" className="w-full" onClick={onRetry}>
        <RefreshCw className="h-3.5 w-3.5" />
        {t('common.retry')}
      </Button>
    </div>
  )
}

/**
 * Everything that carries the compose editor arrives when it is opened.
 *
 * All three of these pull in Monaco and its language workers — 3.5 MB — and
 * static imports put that in this page's chunk, so listing stacks fetched the
 * whole editor before knowing whether anything would be edited. Measured after
 * the same fix landed on the file manager: this page transferred 5.18 MB
 * against 1.19 MB for the file manager beside it.
 */
const CreateStackDialog = lazy(() =>
  import('@/pages/docker/components/CreateStackDialog').then((m) => ({ default: m.CreateStackDialog })),
)
const StackEditorPanel = lazy(() =>
  import('@/pages/docker/components/StackEditorPanel').then((m) => ({ default: m.StackEditorPanel })),
)
const DiffSheet = lazy(() =>
  import('@/components/compose/DiffSheet').then((m) => ({ default: m.DiffSheet })),
)

// Edits not saved yet, by server and stack. They go with the session they were
// made in: hung on its token instead, they were gone once it was renewed.
const stackDrafts = createDrafts<{ yaml: string; env: string; diskYaml: string; diskEnv: string }>()
api.onSignOut(stackDrafts.clear)
const stackDraftKey = (name: string) => `${api.currentNode ?? 'local'}:${name}`

export default function DockerStacks() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const host = usePortHost()
  const { name: selectedName } = useParams()
  const navigate = useNavigate()
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const { href } = useServerScope()
  const basePath = '/docker/stacks'

  const [updatedAt, setUpdatedAt] = useState<number | null>(null)
  const [projects, setProjects] = useState<ComposeProjectWithStatus[]>([])
  const [containers, setContainers] = useState<Container[]>([])
  const [loading, setLoading] = useState(true)
  const [listError, setListError] = useState<string | null>(null)
  const [services, setServices] = useState<ComposeService[]>([])
  const [servicesLoading, setServicesLoading] = useState(false)
  const [actionLoading, setActionLoading] = useState<string | null>(null)

  // Create dialog
  const [createOpen, setCreateOpen] = useState(false)

  // Node-to-node migration, from the server the page is on.
  const [migrateOpen, setMigrateOpen] = useState(false)
  const [migrateProject, setMigrateProject] = useState('')
  const [clusterNodeCount, setClusterNodeCount] = useState(0)
  useEffect(() => {
    // local: cluster membership is the same from any node; don't proxy this to a
    // remote currentNode just to count nodes.
    api.getClusterStatus()
      .then((s) => setClusterNodeCount(s.enabled ? (s.node_count ?? 0) : 0))
      .catch(() => setClusterNodeCount(0))
  }, [])

  const openMigrate = (project: string) => {
    setMigrateProject(project)
    setMigrateOpen(true)
  }

  // Editor state
  const [editYaml, setEditYaml] = useState('')
  // diskYaml mirrors what's actually on disk — kept separate from the
  // Monaco buffer so server-side SHA preconditions (e.g. the healthcheck
  // composer) hash the same content the server will read with os.ReadFile.
  // Using editYaml here would fail the precondition whenever the operator
  // has unsaved edits in the editor.
  const [diskYaml, setDiskYaml] = useState('')
  const [editEnv, setEditEnv] = useState('')
  const [diskEnv, setDiskEnv] = useState('')
  const [editorLoading, setEditorLoading] = useState(true)
  const [editorError, setEditorError] = useState<string | null>(null)
  const [editorAttempt, setEditorAttempt] = useState(0)
  const [servicesError, setServicesError] = useState<string | null>(null)
  const [stackSearch, setStackSearch] = useState('')
  const [loadedDraftKey, setLoadedDraftKey] = useState('')
  const draftKey = stackDraftKey(selectedName ?? '')
  const editorDirty = editYaml !== diskYaml || editEnv !== diskEnv
  useEffect(() => {
    if (!selectedName || loadedDraftKey !== draftKey || editorLoading || editorError) return
    if (editorDirty) stackDrafts.keep(draftKey, { yaml: editYaml, env: editEnv, diskYaml, diskEnv })
    else stackDrafts.drop(draftKey)
  }, [loadedDraftKey, draftKey, selectedName, editorLoading, editorError, editorDirty, editYaml, editEnv, diskYaml, diskEnv])
  const [editorTab, setEditorTab] = useState<'compose' | 'env'>('compose')
  const [mainTab, setMainTab] = useState<'services' | 'editor' | 'logs'>('services')
  // Deploy flow (save + up-stream) — the panel's own Save has separate state.
  const [editSaving, setEditSaving] = useState(false)
  const [diffOpen, setDiffOpen] = useState(false)

  // Delete dialog
  const [deleteTarget, setDeleteTarget] = useState<ComposeProjectWithStatus | null>(null)
  const [deleteImages, setDeleteImages] = useState(false)
  const [deleteVolumes, setDeleteVolumes] = useState(false)

  // Image update check
  // Which images have a newer one, for every stack at once; null until asked.
  const [allUpdates, setAllUpdates] = useState<ImageUpdateStatus[] | null>(null)
  const [checkingAll, setCheckingAll] = useState(false)
  const [updateCheck, setUpdateCheck] = useState<StackUpdateCheck | null>(null)
  const [checkingUpdates, setCheckingUpdates] = useState(false)
  const [rollingBack, setRollingBack] = useState(false)
  const [rollbackInfo, setRollbackInfo] = useState<RollbackInfo | null>(null)
  const [healthcheckTarget, setHealthcheckTarget] = useState<ComposeService | null>(null)
  // It writes the saved file and loads that into the editor, over whatever was
  // being typed there.
  const openHealthcheck = async (svc: ComposeService) => {
    if (editorDirty && !(await confirm({
      title: t('docker.stacks.healthcheckUnsavedTitle'),
      description: t('docker.stacks.healthcheckUnsaved'),
      confirmLabel: t('docker.stacks.healthcheckUnsavedAction'),
      danger: true,
    }))) return
    setHealthcheckTarget(svc)
  }

  // Deploy/update progress modal (shared stream handler)
  const { progress, runProgressStream } = useStackProgress()

  // Service logs/shell dialogs
  const [logService, setLogService] = useState<ComposeService | null>(null)
  const [shellService, setShellService] = useState<ComposeService | null>(null)
  const [inspectService, setInspectService] = useState<ComposeService | null>(null)

  const selectedProject = projects.find(p => p.name === selectedName)
  const contents = useMemo(() => nodeContents(projects, containers, host), [projects, containers, host])
  const selectedStack = contents.stacks.find((s) => s.managed && s.name === selectedName)

  const fetchProjects = useCallback(async (showLoading = true) => {
    try {
      if (showLoading) setLoading(true)
      setListError(null)
      // Both at once: the tiles say what runs in a stack and on which port.
      const [data, all] = await Promise.all([api.getComposeProjects(), api.getContainers()])
      setProjects(data || [])
      setContainers(all || [])
      setUpdatedAt(Date.now())
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('docker.compose.fetchFailed')
      setListError(msg)
      toast.error(msg)
    } finally {
      // Any answer ends the loading state: the first list arrives in the
      // background, and the list starts out loading.
      setLoading(false)
    }
  }, [t])

  // The first list after mount says whether this server has the stack the
  // address names. Switching servers remounts the page, so a stack the new
  // server lacks opens the list instead of an empty detail. Only that list
  // judges, and only when it loaded: a stack opened right after it was created
  // is never sent back.
  const detailChecked = useRef(false)
  useEffect(() => {
    if (detailChecked.current || (updatedAt === null && listError === null)) return
    detailChecked.current = true
    if (listError !== null || !selectedName || projects.some((p) => p.name === selectedName)) return
    navigate({ pathname: basePath, search: location.search }, { replace: true })
  }, [updatedAt, listError, projects, selectedName, navigate, location.search])

  // Tracks the latest stack the user is looking at, so that in-flight fetches for
  // a previously-selected stack don't overwrite the services list when they resolve
  // late (rapid stack switching produced a visible mix of two stacks' services).
  const latestSelectedRef = useRef<string>('')
  const serviceRequest = useRef(0)

  const fetchServices = useCallback(async (name: string) => {
    const identity = latestSelectedRef.current
    if (!identity.endsWith(`:${name}`)) return
    const request = ++serviceRequest.current
    try {
      setServicesLoading(true)
      const data = await api.getComposeServices(name)
      if (latestSelectedRef.current !== identity || serviceRequest.current !== request) return
      setServices(data || [])
      setServicesError(null)
    } catch (err) {
      if (latestSelectedRef.current !== identity || serviceRequest.current !== request) return
      setServicesError(err instanceof Error ? err.message : String(err))
    } finally {
      if (latestSelectedRef.current === identity && serviceRequest.current === request) setServicesLoading(false)
    }
  }, [])

  useEffect(() => {
    if (searchParams.get('new') === '1') {
      setCreateOpen(true)
      // Only `new` goes: the server the address names stays.
      const next = new URLSearchParams(searchParams)
      next.delete('new')
      setSearchParams(next, { replace: true })
    }
  }, [searchParams, setSearchParams])

  useEffect(() => {
    let cancelled = false
    latestSelectedRef.current = draftKey
    setServices([])
    setServicesError(null)
    setEditYaml('')
    setEditEnv('')
    setDiskYaml('')
    setDiskEnv('')
    setEditorError(null)
    setEditorLoading(true)
    setLoadedDraftKey('')
    if (selectedName) {
      void fetchServices(selectedName)
      const draft = stackDrafts.read(draftKey)
      if (draft) {
        setLoadedDraftKey(draftKey)
        setEditYaml(draft.yaml); setEditEnv(draft.env)
        setDiskYaml(draft.diskYaml); setDiskEnv(draft.diskEnv)
        setEditorLoading(false)
      } else {
        Promise.all([api.getComposeProject(selectedName), api.getComposeEnv(selectedName)]).then(([data, env]) => {
          if (cancelled) return
          setLoadedDraftKey(draftKey)
          setEditYaml(data.yaml); setDiskYaml(data.yaml)
          setEditEnv(env.content); setDiskEnv(env.content)
        }).catch(err => {
          if (!cancelled) setEditorError(err instanceof Error ? err.message : String(err))
        }).finally(() => { if (!cancelled) setEditorLoading(false) })
      }
    }
    return () => { cancelled = true; latestSelectedRef.current = '' }
  }, [selectedName, fetchServices, draftKey, editorAttempt])

  useVisibleInterval(() => {
    void fetchProjects(false)
    if (selectedName) void fetchServices(selectedName)
  }, 15000)

  // Started, or updated, and not staying up: the toast names what is down and
  // opens its log, here or, from another page, on the containers page.
  const showStreamError = (err: unknown, updated: boolean, fallback: string) => {
    if (!(err instanceof ServicesDownError)) {
      toast.error(err instanceof Error ? err.message : fallback)
      return
    }
    const names = err.message
    const [first] = err.down
    toast.error(updated ? t('docker.stacks.updatedButDown', { names }) : t('docker.stacks.startedButDown', { names }), {
      // The log of the command stands over it, and its button waits until that is closed.
      duration: 60_000,
      action: first.containerId ? {
        label: t('docker.containers.logs'),
        onClick: () => navigate(href(`/docker/containers?container=${encodeURIComponent(first.containerId)}&tab=logs`)),
      } : undefined,
    })
  }

  const handleUp = async (name: string) => {
    try {
      await runProgressStream(t('docker.stacks.deploying'), name, (onEvent) => api.composeUpStream(name, onEvent))
      toast.success(t('docker.compose.upSuccess', { name }))
    } catch (err: unknown) {
      showStreamError(err, false, t('docker.compose.upFailed'))
    } finally {
      // Failed or not: a start that stopped halfway left some containers up.
      await Promise.all([
        fetchProjects(false),
        selectedName === name ? fetchServices(name) : Promise.resolve(),
      ])
    }
  }

  // The same confirmation the containers screen asks before stopping a stack.
  const handleDown = async (name: string) => {
    if (!await confirm({
      title: t('docker.containers.stackDownTitle', { name }),
      description: t('docker.containers.stackDownConfirm'),
      confirmLabel: t('docker.containers.stackDown'),
      danger: true,
    })) return
    setActionLoading(name)
    try {
      await api.composeStop(name)
      toast.success(t('docker.compose.downSuccess', { name }))
      await Promise.all([
        fetchProjects(false),
        selectedName === name ? fetchServices(name) : Promise.resolve(),
      ])
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.compose.downFailed'))
    } finally {
      setActionLoading(null)
    }
  }

  const handleTeardown = async () => {
    if (!selectedName || !await confirm({ title: t('docker.improvements.teardownTitle', { name: selectedName }), description: t('docker.improvements.teardownConfirm'), confirmLabel: t('docker.improvements.teardownAction'), danger: true })) return
    setActionLoading(selectedName)
    try {
      await api.composeDown(selectedName)
      toast.success(t('docker.stacks.teardownDone', { name: selectedName }))
      await Promise.all([fetchProjects(false), fetchServices(selectedName)])
    } catch (err) { toast.error(err instanceof Error ? err.message : String(err)) }
    finally { setActionLoading(null) }
  }

  const handleDelete = async () => {
    if (!deleteTarget) return
    setActionLoading(deleteTarget.name)
    try {
      await api.deleteComposeProject(deleteTarget.name, {
        removeImages: deleteImages,
        removeVolumes: deleteVolumes,
      })
      toast.success(t('docker.compose.deleted'))
      // Its unsaved edit goes with it: the next stack of that name would open with it.
      stackDrafts.drop(stackDraftKey(deleteTarget.name))
      setDeleteTarget(null)
      setDeleteImages(false)
      setDeleteVolumes(false)
      if (selectedName === deleteTarget.name) navigate(basePath)
      await fetchProjects()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.compose.deleteFailed'))
    } finally {
      setActionLoading(null)
    }
  }

  const handleDeploy = async () => {
    if (!selectedName || !editYaml.trim()) return
    const identity = latestSelectedRef.current
    setEditSaving(true)
    try {
      // First: validating and deploying read the saved one.
      if (editEnv !== diskEnv) {
        await api.updateComposeEnv(selectedName, editEnv)
        if (latestSelectedRef.current !== identity) { setEditSaving(false); return }
        setDiskEnv(editEnv)
      }
      const validation = await api.validateCompose(selectedName, editYaml)
      if (latestSelectedRef.current !== identity) { setEditSaving(false); return }
      if (!validation.valid) { toast.error(validation.message); setEditSaving(false); return }
      await api.updateComposeProject(selectedName, editYaml)
    } catch (err: unknown) {
      // A risky refusal is the one the operator can lift: show what the stack
      // asks for once, save again with the acknowledgement, and go on to the
      // deploy stream exactly as a first-attempt save would have.
      if (!isRiskyRefusal(err)) {
        toast.error(err instanceof Error ? err.message : t('docker.stacks.saveFailed'))
        setEditSaving(false)
        return
      }
      const ok = await confirm({
        title: t('docker.stacks.risky.title'),
        description: (
          <span>
            {t('docker.stacks.risky.body')}
            <span className="mt-2 block space-y-1 font-mono text-caption text-muted-foreground">
              {riskLines(err).map((line, index) => (
                <span key={`${index}-${line}`} className="block">{line}</span>
              ))}
            </span>
          </span>
        ),
        confirmLabel: t('docker.stacks.risky.confirm'),
        danger: true,
      })
      if (!ok || latestSelectedRef.current !== identity) {
        setEditSaving(false)
        return
      }
      try {
        await api.updateComposeProject(selectedName, editYaml, true)
      } catch (retryErr: unknown) {
        toast.error(retryErr instanceof Error ? retryErr.message : t('docker.stacks.saveFailed'))
        setEditSaving(false)
        return
      }
    }
    if (latestSelectedRef.current !== identity) { setEditSaving(false); return }
    setDiskYaml(editYaml)
    setEditSaving(false)

    // Open progress modal and stream
    try {
      await runProgressStream(t('docker.stacks.deploying'), selectedName, (onEvent) => api.composeUpStream(selectedName, onEvent))
      toast.success(t('docker.stacks.deploySuccess'))
    } catch (err: unknown) {
      showStreamError(err, false, t('docker.stacks.deployFailed'))
    } finally {
      await Promise.all([fetchProjects(false), fetchServices(selectedName)])
    }
  }

  // Reset update check and rollback when the stack changes
  useEffect(() => {
    let cancelled = false
    setUpdateCheck(null)
    setRollbackInfo(null)
    if (selectedName) {
      api.hasRollback(selectedName).then(r => { if (!cancelled) setRollbackInfo(r) }).catch(() => {})
    } else {
      setRollbackInfo(null)
    }
    return () => { cancelled = true }
  }, [selectedName])

  const handleCheckUpdates = async () => {
    if (!selectedName) return
    const identity = latestSelectedRef.current
    setCheckingUpdates(true)
    setUpdateCheck(null)
    try {
      const result = await api.checkStackUpdates(selectedName)
      if (latestSelectedRef.current !== identity) return
      setUpdateCheck(result)
      const unchecked = result.images.filter((img) => img.error).length
      if (unchecked > 0) toast.warning(t('docker.images.updatesUnchecked', { count: unchecked }))
      if (result.has_updates) {
        toast.info(t('docker.stacks.updateAvailable'))
      } else if (unchecked === 0) {
        toast.success(t('docker.stacks.upToDate'))
      }
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.stacks.updateFailed'))
    } finally {
      setCheckingUpdates(false)
    }
  }

  // The tile of a stack with a new image, and the app store, lead here with
  // the question already asked.
  const askedFor = searchParams.get('update') === '1' ? selectedName : undefined
  useEffect(() => {
    if (!askedFor) return
    const next = new URLSearchParams(searchParams)
    next.delete('update')
    setSearchParams(next, { replace: true })
    void handleCheckUpdates()
    // Once per arrival: the parameter goes with it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [askedFor])

  const handleCheckAll = async () => {
    setCheckingAll(true)
    try {
      const results = await api.checkImageUpdates() ?? []
      setAllUpdates(results)
      // An image listed by its id has no name to ask a registry about: its
      // stack counts it as new by itself.
      const unchecked = results.filter((r) => r.error && !r.image.startsWith('sha256:')).length
      if (unchecked > 0) toast.warning(t('docker.images.updatesUnchecked', { count: unchecked }))
      const count = results.filter((r) => r.has_update).length
      if (count > 0) toast.info(t('docker.images.updatesFound', { count }))
      else if (unchecked === 0) toast.success(t('docker.images.upToDate'))
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.images.updateCheckFailed'))
    } finally {
      setCheckingAll(false)
    }
  }

  const handleUpdate = async () => {
    if (!selectedName) return
    const identity = latestSelectedRef.current
    try {
      await runProgressStream(t('docker.stacks.updating'), selectedName, (onEvent) => api.updateStackStream(selectedName, onEvent))
      toast.success(t('docker.stacks.updateSuccess'))
      // What was found for it before is what it runs now.
      setAllUpdates((found) => found && found.filter((u) => !selectedStack?.containers.some((c) => c.image === u.image)))
    } catch (err: unknown) {
      showStreamError(err, true, t('docker.stacks.updateFailed'))
    } finally {
      // An update that failed has still written its rollback point (the server
      // records it before it pulls) and may have recreated some services: the
      // rollback button and the lists must show that, not the state before.
      // All of it is this stack's: another may have been opened meanwhile, and
      // was then offered this one's rollback.
      const here = () => latestSelectedRef.current === identity
      if (here()) {
        setUpdateCheck(null)
        api.hasRollback(selectedName).then(r => { if (here()) setRollbackInfo(r) }).catch(() => {})
      }
      await Promise.all([fetchProjects(false), here() ? fetchServices(selectedName) : undefined])
    }
  }

  const handleRollback = async () => {
    if (!selectedName) return
    const detailLines = rollbackInfo?.details?.map(e => {
      const prev = e.prev_image_id.substring(7, 19)
      const curr = e.curr_image_id ? e.curr_image_id.substring(7, 19) : '?'
      return `  ${e.service}: ${curr} → ${prev}`
    }).join('\n') || ''
    if (!(await confirm({
      title: t('docker.stacks.rollbackTitle', { name: selectedName }),
      description: (
        <span>
          {t('docker.stacks.confirmRollback')}
          {detailLines && <span className="mt-2 block whitespace-pre-wrap font-mono text-caption">{detailLines}</span>}
        </span>
      ),
      confirmLabel: t('docker.stacks.rollback'),
      danger: true,
    }))) return
    setRollingBack(true)
    try {
      await api.rollbackStack(selectedName)
      toast.success(t('docker.stacks.rollbackSuccess'))
      setUpdateCheck(null)
      setRollbackInfo(null)
      await Promise.all([fetchProjects(false), fetchServices(selectedName)])
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.stacks.rollbackFailed'))
    } finally {
      setRollingBack(false)
    }
  }

  const handleServiceAction = async (action: 'restart' | 'stop' | 'start', service: string) => {
    if (!selectedName) return
    setActionLoading(service)
    try {
      if (action === 'restart') await api.restartComposeService(selectedName, service)
      else if (action === 'stop') await api.stopComposeService(selectedName, service)
      else if (action === 'start') await api.startComposeService(selectedName, service)
      toast.success(t(`docker.stacks.${action}Success`))
      await Promise.all([fetchServices(selectedName), fetchProjects(false)])
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.stacks.actionFailed'))
    } finally {
      setActionLoading(null)
    }
  }

  // Nothing is offered to a stack whose state is not known yet: a running one
  // showed Start until the list answered, and for good when it failed.
  const known = selectedStack && selectedProject?.real_status !== 'unknown' ? selectedStack : undefined
  const idle = known?.running === 0
  const wrong = known !== undefined && stackNeedsLook(known)
  const word = known && stackWord(known, wrong, t)
  const busy = actionLoading === selectedName
  const visible = projects.filter((p) => p.name.toLowerCase().includes(stackSearch.trim().toLowerCase()))

  const rollbackIcon = rollingBack ? <Loader2 className="animate-spin" /> : <Undo2 />
  const checkIcon = checkingUpdates ? <Loader2 className="animate-spin" /> : <Search />

  return (
    <div className="flex h-full flex-col gap-4 md:flex-row">
      <PageActions main={(
        <Button size="sm" onClick={() => setCreateOpen(true)}><Plus />{t('docker.compose.createTitle')}</Button>
      )} />

      {/* The other stacks, beside the open one where there is the room. */}
      {selectedName && (
        <div className="hidden w-[220px] shrink-0 space-y-2 md:block">
          <SearchField label={t('docker.stacks.search')} value={stackSearch} onChange={setStackSearch} />
          <ResourceStatus resource={{ loading, error: false, updatedAt, retry: () => { void fetchProjects(false) } }} />
          {listError && !loading && <ListErrorBanner message={listError} onRetry={() => fetchProjects()} />}
          <div className="space-y-1">
            {visible.map((p) => (
              <button
                key={p.name}
                type="button"
                aria-current={selectedName === p.name ? 'true' : undefined}
                className={`flex w-full items-center gap-2 rounded-xl px-3 py-2 text-left outline-none transition duration-200 focus-visible:ring-2 focus-visible:ring-ring ${
                  selectedName === p.name ? 'bg-primary/10 ring-1 ring-primary' : 'hover:bg-secondary/50'
                }`}
                onClick={() => navigate(`${basePath}/${p.name}`)}
              >
                {statusIcon(p.real_status)}
                <span className="min-w-0 flex-1 truncate text-body font-medium">{p.name}</span>
                <span className="shrink-0 text-caption text-muted-foreground">{stackTally(p)}</span>
              </button>
            ))}
          </div>
        </div>
      )}

      <div className="min-w-0 flex-1">
        {!selectedName ? (
          <div className="space-y-4">
            <div className="flex items-center gap-2">
              <SearchField className="min-w-0 flex-1 sm:max-w-xs" label={t('docker.stacks.search')} placeholder={t('docker.stacks.search')} value={stackSearch} onChange={setStackSearch} />
              <Button variant="outline" size="sm" className="shrink-0" disabled={checkingAll || !contents.stacks.length} onClick={() => void handleCheckAll()}>
                {checkingAll ? <Loader2 className="animate-spin" /> : <RefreshCw />}
                {t('docker.images.checkUpdates')}
              </Button>
            </div>
            <ResourceStatus resource={{ loading, error: false, updatedAt, retry: () => { void fetchProjects(false) } }} />
            {listError && !loading && <ListErrorBanner message={listError} onRetry={() => fetchProjects()} />}
            {updatedAt !== null ? <StackGrid contents={contents} query={stackSearch} updates={allUpdates} />
              : !listError && <LoadingBlock shape="rows" count={4} />}
          </div>
        ) : (
          <div className="space-y-4">
            <div className="space-y-2">
              <div className="flex min-w-0 items-center gap-2">
                <Button variant="ghost" size="icon-sm" className="-ml-2 shrink-0" aria-label={t('docker.stacks.backToList')} title={t('docker.stacks.backToList')} onClick={() => navigate(basePath)}>
                  <ChevronLeft />
                </Button>
                <h2 className="min-w-0 truncate text-heading font-bold" title={selectedName}>{selectedName}</h2>
                {word && <StatusPill tone={word.tone} className="shrink-0">{word.text}</StatusPill>}
              </div>
              {/* The two things a stack is opened for, and the way back when an
                  update broke it; the rest is one press further. */}
              <div className="flex flex-wrap items-center gap-2">
                {idle && (
                  <Button size="sm" disabled={busy} onClick={() => handleUp(selectedName)}>
                    {busy ? <Loader2 className="animate-spin" /> : <Play />}
                    {t('docker.compose.up')}
                  </Button>
                )}
                {!idle && (
                  <Button variant="outline" size="sm" disabled={checkingUpdates} onClick={handleCheckUpdates}>
                    {checkIcon}{t('docker.stacks.checkUpdates')}
                  </Button>
                )}
                {known && !idle && (
                  <Button variant="outline" size="sm" disabled={busy} onClick={() => handleDown(selectedName)}>
                    {busy ? <Loader2 className="animate-spin" /> : <Square />}
                    {t('docker.improvements.stop')}
                  </Button>
                )}
                {wrong && rollbackInfo?.has_rollback && (
                  <Button variant="outline" size="sm" disabled={rollingBack} onClick={handleRollback}>
                    {rollbackIcon}{t('docker.stacks.rollback')}
                  </Button>
                )}
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button variant="ghost" size="icon-sm" aria-label={t('docker.containers.moreFor', { name: selectedName })} title={t('common.moreActions')}><MoreHorizontal /></Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="start">
                    {idle && <DropdownMenuItem disabled={checkingUpdates} onSelect={handleCheckUpdates}><Search />{t('docker.stacks.checkUpdates')}</DropdownMenuItem>}
                    {known && !idle && <DropdownMenuItem disabled={busy} onSelect={() => handleUp(selectedName)}><RotateCw />{t('docker.stacks.redeploy')}</DropdownMenuItem>}
                    {selectedProject && (
                      <DropdownMenuItem asChild>
                        <Link to={href(terminalDirHref(selectedProject.path))}><SquareTerminal />{t('terminal.openHere')}</Link>
                      </DropdownMenuItem>
                    )}
                    {!wrong && rollbackInfo?.has_rollback && (
                      <DropdownMenuItem disabled={rollingBack} onSelect={handleRollback}><Undo2 />{t('docker.stacks.rollback')}</DropdownMenuItem>
                    )}
                    {clusterNodeCount > 1 && <DropdownMenuItem onSelect={() => openMigrate(selectedName)}><ArrowRightLeft />{t('docker.migrate.action')}</DropdownMenuItem>}
                    <DropdownMenuSeparator />
                    <DropdownMenuItem disabled={!!actionLoading} onSelect={handleTeardown}><PackageMinus />{t('docker.improvements.teardown')}</DropdownMenuItem>
                    <DropdownMenuItem variant="destructive" disabled={!selectedProject} onSelect={() => setDeleteTarget(selectedProject ?? null)}><Trash2 />{t('docker.compose.deleteAction')}</DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            </div>

            {/* Update check results */}
            {updateCheck && (
              <div className={`rounded-xl p-4 ${
                updateCheck.has_updates
                  ? 'bg-primary/5 ring-1 ring-primary/20'
                  : 'bg-success/5 ring-1 ring-success/20'
              }`}>
                <div className="flex items-center justify-between mb-2">
                  <span className="text-body font-semibold">
                    {t('docker.stacks.imageUpdates')}
                  </span>
                  {updateCheck.has_updates && (
                    <Button
                      size="sm" className="bg-primary hover:bg-primary/90 text-primary-foreground"
                      disabled={progress.open && !progress.done}
                      onClick={handleUpdate}
                    >
                      {progress.open && !progress.done ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Download className="h-3.5 w-3.5" />
                      )}
                      {t('docker.stacks.updateAll')}
                    </Button>
                  )}
                </div>
                <div className="space-y-1">
                  {updateCheck.images.map(img => (
                    <div key={img.image} className="flex items-center gap-2 text-body min-w-0">
                      {img.error && !img.pulled ? (
                        <>
                          <XCircle className="h-3.5 w-3.5 text-destructive shrink-0" />
                          <span className="font-mono text-caption truncate min-w-0 flex-1" title={img.image}>{img.image}</span>
                          <span className="text-caption text-destructive shrink-0">{t('docker.stacks.registryError')}</span>
                        </>
                      ) : img.has_update ? (
                        <div className="flex flex-col gap-0.5 min-w-0 flex-1">
                          <div className="flex items-center gap-2 min-w-0">
                            <span className="inline-block w-2 h-2 rounded-full bg-primary shrink-0" />
                            <span className="font-mono text-caption truncate min-w-0 flex-1" title={img.image}>{img.image}</span>
                            <span className="inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium bg-primary/10 text-primary shrink-0">
                              {t(img.pulled ? 'docker.stacks.updatePulled' : 'docker.stacks.updateAvailable')}
                            </span>
                          </div>
                          {!img.pulled && img.current_digest && img.remote_digest && (
                            <span className="pl-4 font-mono text-caption text-muted-foreground truncate">
                              {img.current_digest} → {img.remote_digest}
                            </span>
                          )}
                        </div>
                      ) : (
                        <>
                          <CheckCircle2 className="h-3.5 w-3.5 text-success shrink-0" />
                          <span className="font-mono text-caption truncate min-w-0 flex-1" title={img.image}>{img.image}</span>
                          <span className="text-caption text-muted-foreground shrink-0">{t('docker.stacks.upToDate')}</span>
                        </>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* Tabs */}
            <Tabs value={mainTab} onValueChange={(v) => setMainTab(v as 'services' | 'editor' | 'logs')}>
              <TabsList>
                <TabsTrigger value="services">
                  <Play className="h-3.5 w-3.5 mr-1" />
                  {t('docker.stacks.services')}
                </TabsTrigger>
                <TabsTrigger value="editor">
                  <FileCode className="h-3.5 w-3.5 mr-1" />
                  {t('docker.stacks.editor')}
                </TabsTrigger>
                <TabsTrigger value="logs">
                  <ScrollText className="h-3.5 w-3.5 mr-1" />
                  {t('docker.stacks.logs')}
                </TabsTrigger>
              </TabsList>

              <TabsContent value="services">
                {servicesError && <ListErrorBanner message={servicesError} onRetry={() => selectedName && void fetchServices(selectedName)} />}
                {servicesLoading && services.length === 0 ? <LoadingBlock shape="rows" count={3} />
                  : !(servicesError && services.length === 0) && (
                    <StackServices
                      services={services}
                      containers={containers}
                      host={host}
                      busy={actionLoading}
                      onAction={handleServiceAction}
                      onHealthcheck={(svc) => void openHealthcheck(svc)}
                      onInspect={setInspectService}
                      onLogs={setLogService}
                      onShell={setShellService}
                    />
                  )}
              </TabsContent>

              <TabsContent value="editor">
                <p className="mb-3 text-sm text-muted-foreground empty:hidden" role="status">{editorDirty && t('docker.improvements.unsaved')}</p>
                {editorDirty && <Button variant="outline" className="mb-3" onClick={async () => { if (await confirm({ title: t('docker.improvements.discard'), description: t('docker.improvements.discardConfirm'), confirmLabel: t('docker.improvements.discard'), danger: true })) { stackDrafts.drop(draftKey); setEditYaml(diskYaml); setEditEnv(diskEnv); setEditorAttempt(n => n + 1) } }}>{t('docker.improvements.discard')}</Button>}
                {editorLoading ? <p>{t('common.loading')}</p> : editorError ? <ListErrorBanner message={editorError} onRetry={() => setEditorAttempt(n => n + 1)} /> : <>
                {/* Only once the editor tab is the active one — a TabsContent
                    that is not selected still mounts its children. */}
                <Suspense fallback={<LoadingBlock shape="lines" count={6} />}>
                <StackEditorPanel
                  key={draftKey}
                  project={selectedName}
                  onYamlSaved={yaml => { if (latestSelectedRef.current === draftKey) setDiskYaml(yaml) }}
                  composeFileName={selectedProject?.compose_file || 'docker-compose.yml'}
                  yaml={editYaml}
                  onYamlChange={setEditYaml}
                  env={editEnv}
                  onEnvChange={setEditEnv}
                  tab={editorTab}
                  onTabChange={setEditorTab}
                  deploying={editSaving}
                  onDeploy={() => setDiffOpen(true)}
                  onEnvSaved={() => { if (latestSelectedRef.current === draftKey) setDiskEnv(editEnv); void fetchProjects(false) }}
                />
                </Suspense>
                </>}
              </TabsContent>

              <TabsContent value="logs">
                {selectedName && (
                  <ComposeLogs
                    project={selectedName}
                    serviceNames={services.map(s => s.name)}
                    running={!idle}
                  />
                )}
              </TabsContent>
            </Tabs>
          </div>
        )}
      </div>

      {/* Create project dialog. Mounted only when open, so the editor it
          carries is not fetched by the stack list. */}
      {createOpen && (
        <Suspense fallback={null}>
          <CreateStackDialog
            open={createOpen}
            onOpenChange={setCreateOpen}
            stacksRoot={projects[0]?.path ? projects[0].path.slice(0, projects[0].path.lastIndexOf('/')) || '/' : undefined}
            onCreated={async (projectName) => {
              await fetchProjects()
              navigate(`${basePath}/${projectName}`)
            }}
          />
        </Suspense>
      )}

      {/* Delete dialog */}
      <Dialog open={!!deleteTarget} onOpenChange={(open) => {
        if (!open) {
          setDeleteTarget(null)
          setDeleteImages(false)
          setDeleteVolumes(false)
        }
      }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle className="break-all">{t('docker.compose.deleteTitle', { name: deleteTarget?.name ?? '' })}</DialogTitle>
            <DialogDescription>{t('docker.compose.deleteConfirm')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 py-2">
            <label className="flex items-center gap-3 cursor-pointer group">
              <input
                type="checkbox"
                checked={deleteImages}
                onChange={(e) => setDeleteImages(e.target.checked)}
                className="h-4 w-4 rounded border-border accent-destructive"
              />
              <div>
                <p className="text-body font-medium group-hover:text-foreground transition-colors">{t('docker.compose.deleteImages')}</p>
                <p className="text-caption text-muted-foreground">{t('docker.compose.deleteImagesDesc')}</p>
              </div>
            </label>
            <label className="flex items-center gap-3 cursor-pointer group">
              <input
                type="checkbox"
                checked={deleteVolumes}
                onChange={(e) => setDeleteVolumes(e.target.checked)}
                className="h-4 w-4 rounded border-border accent-destructive"
              />
              <div>
                <p className="text-body font-medium group-hover:text-foreground transition-colors">{t('docker.compose.deleteVolumes')}</p>
                <p className="text-caption text-muted-foreground">{t('docker.compose.deleteVolumesDesc')}</p>
              </div>
            </label>
            {/* The checkbox above only ever governed named volumes, but it was
                the dialog's only mention of data — so unchecking it read as
                "keep my data" while the stack folder, bind mounts and all,
                went regardless. Say what actually happens. */}
            <p className="rounded-xl bg-secondary/60 px-3 py-2 text-caption leading-relaxed text-muted-foreground">
              {t('docker.stacks.deleteDataNote', { path: deleteTarget?.path ?? deleteTarget?.name ?? '' })}
            </p>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteTarget(null)}>{t('common.cancel')}</Button>
            <Button variant="destructive" onClick={handleDelete} disabled={actionLoading === deleteTarget?.name}>
              {t('docker.compose.deleteAction')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Service logs dialog */}
      <Dialog open={!!logService} onOpenChange={(open) => !open && setLogService(null)}>
        <DialogContent className="h-[90vh] sm:max-w-3xl md:h-[80vh]">
          <DialogHeader>
            <DialogTitle className="truncate">{logService?.name} — {t('docker.stacks.logs')}</DialogTitle>
          </DialogHeader>
          {logService?.container_id && <ContainerLogs containerId={logService.container_id} running={services.find((s) => s.name === logService.name)?.state !== 'exited'} />}
        </DialogContent>
      </Dialog>

      {/* Service shell dialog */}
      <Dialog open={!!inspectService} onOpenChange={(open) => !open && setInspectService(null)}>
        <DialogContent className="overflow-x-hidden sm:max-w-4xl sm:max-h-[90vh]">
          <DialogHeader className="min-w-0">
            <DialogTitle className="truncate">{inspectService?.name} — {t('docker.containers.inspect')}</DialogTitle>
          </DialogHeader>
          {inspectService?.container_id && <ContainerInspect containerId={inspectService.container_id} />}
        </DialogContent>
      </Dialog>

      <Dialog open={!!shellService} onOpenChange={(open) => !open && setShellService(null)}>
        <DialogContent className="h-[90vh] sm:max-w-3xl md:h-[80vh]">
          <DialogHeader>
            <DialogTitle className="truncate">{shellService?.name} — {t('docker.containers.shell')}</DialogTitle>
          </DialogHeader>
          {shellService?.container_id && <ContainerShell containerId={shellService.container_id} />}
        </DialogContent>
      </Dialog>


      {/* Diff preview sheet */}
      {selectedName && diffOpen && (
        <Suspense fallback={null}>
        <DiffSheet
          key={draftKey}
          allowUnchanged
          open={diffOpen}
          onOpenChange={setDiffOpen}
          projectName={selectedName}
          proposedYaml={editYaml}
          envChanged={changedLines(diskEnv, editEnv)}
          onApply={() => {
            setDiffOpen(false)
            handleDeploy()
          }}
        />
        </Suspense>
      )}

      {/* Healthcheck composer */}
      {selectedName && healthcheckTarget && (
        <HealthcheckComposerDialog
          open={!!healthcheckTarget}
          onOpenChange={(open) => !open && setHealthcheckTarget(null)}
          project={selectedName}
          service={healthcheckTarget.name}
          baseYaml={diskYaml}
          onApplied={(newYaml) => {
            setEditYaml(newYaml)
            setDiskYaml(newYaml)
            setMainTab('editor')
            setEditorTab('compose')
            setHealthcheckTarget(null)
            // Refresh services so the HeartPulse indicator color reflects the new state.
            void fetchServices(selectedName)
          }}
        />
      )}

      <MigrateStackDialog
        open={migrateOpen}
        onOpenChange={setMigrateOpen}
        project={migrateProject}
        onMigrated={() => {
          // Stack moved off this node — refresh the list, and if it was the open
          // stack clear the now-stale detail route (matches the delete flow).
          stackDrafts.drop(stackDraftKey(migrateProject))
          void fetchProjects(false)
          if (migrateProject && migrateProject === selectedName) navigate(basePath)
        }}
      />
    </div>
  )
}
