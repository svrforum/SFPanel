import { useState, useEffect, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api, type ApiError } from '@/lib/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { useServerScope } from '@/hooks/useServerScope'
import { ListLoadState } from '@/components/ListLoadState'
import { formatBytes } from '@/lib/utils'
import type { TuningStatus, TuningCategory } from '@/types/api'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { ChevronDown, ChevronRight, Check, Minus, RotateCcw, Zap, Shield, HardDrive, Cpu, MemoryStick, Network, Info, AlertTriangle, Timer } from 'lucide-react'
import { LoadingBlock } from '@/components/LoadingBlock'

const CATEGORY_META: Record<string, { icon: typeof Network; color: string }> = {
  network:    { icon: Network,    color: 'var(--primary)' },
  memory:     { icon: MemoryStick, color: 'var(--success)' },
  filesystem: { icon: HardDrive,  color: 'var(--warning)' },
  security:   { icon: Shield,     color: 'var(--destructive)' },
}

/**
 * Performance tuning: System's fifth tab. Swappiness is also set in Disks ›
 * Swap, and each place links to the other.
 */
export default function Tuning() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const { href } = useServerScope()
  const [status, setStatus] = useState<TuningStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [applying, setApplying] = useState<string | null>(null) // category name or 'all'
  const [resetting, setResetting] = useState(false)
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  // Why the status could not be read: drawn in place of the panel, with a
  // retry, when there is nothing to show yet (it used to vanish after a toast).
  const [loadError, setLoadError] = useState<string | null>(null)
  const [countdown, setCountdown] = useState(0) // rollback countdown seconds
  const [confirming, setConfirming] = useState(false)
  const countdownRef = useRef<ReturnType<typeof setInterval> | null>(null)

  const startCountdown = useCallback((seconds: number) => {
    if (countdownRef.current) clearInterval(countdownRef.current)
    // To a moment, not by ticks: a phone that was locked runs no timers, and
    // came back to seconds that had long passed on the server.
    const deadline = Date.now() + seconds * 1000
    setCountdown(seconds)
    countdownRef.current = setInterval(() => {
      const left = Math.ceil((deadline - Date.now()) / 1000)
      if (left > 0) {
        setCountdown(left)
        return
      }
      if (countdownRef.current) clearInterval(countdownRef.current)
      countdownRef.current = null
      setCountdown(0)
      // Rollback happened on server — reload status
      loadStatus()
      toast.error(t('settings.tuning.rollbackTriggered'))
    }, 1000)
    // Empty deps pin the first-render closure on purpose. loadStatus is NOT
    // module-scope — it is re-declared every render, so the pinned copy is the
    // first-render one (with `countdown` frozen at 0). That still behaves,
    // because the interval only invokes loadStatus right after the countdown
    // hits 0 (matching the frozen value) and everything else the closure
    // touches (setters, the api singleton, toast) is identity-stable. Adding
    // other state reads to loadStatus would turn this into a real
    // stale-closure bug — revisit the deps then.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    loadStatus()
    return () => {
      if (countdownRef.current) clearInterval(countdownRef.current)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  async function loadStatus() {
    setLoading(true)
    try {
      const data = await api.getTuningStatus()
      setStatus(data)
      setLoadError(null)
      // Restore countdown if there's a pending rollback on the server
      if (data.pending_rollback && data.rollback_remaining > 0 && countdown === 0) {
        startCountdown(data.rollback_remaining)
      }
    } catch (err: unknown) {
      setLoadError(err instanceof Error ? err.message : String(err))
      // With nothing loaded yet the page itself shows the failure; a toast on
      // top of it said the same thing twice.
      if (status) toast.error(t('settings.tuning.loadFailed'))
    } finally {
      setLoading(false)
    }
  }

  async function handleApply(categories?: string[]) {
    const key = categories?.[0] || 'all'
    setApplying(key)
    try {
      const result = await api.applyTuning(categories)
      toast.success(t('settings.tuning.applySuccess'))
      // Start countdown for auto-rollback
      if (result.timeout) {
        startCountdown(result.timeout)
      }
      await loadStatus()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('settings.tuning.applyFailed')
      toast.error(message)
    } finally {
      setApplying(null)
    }
  }

  async function handleConfirm() {
    setConfirming(true)
    try {
      await api.confirmTuning()
      if (countdownRef.current) clearInterval(countdownRef.current)
      countdownRef.current = null
      setCountdown(0)
      toast.success(t('settings.tuning.confirmSuccess'))
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('settings.tuning.confirmFailed')
      toast.error(message)
      if ((err as ApiError).code === 'TUNING_NOT_PENDING') {
        if (countdownRef.current) clearInterval(countdownRef.current)
        countdownRef.current = null
        setCountdown(0)
        await loadStatus()
      }
    } finally {
      setConfirming(false)
    }
  }

  async function handleReset() {
    if (!(await confirm({
      title: t('settings.tuning.resetConfirm'),
      confirmLabel: t('settings.tuning.resetDefaults'),
      danger: true,
    }))) return
    setResetting(true)
    try {
      await api.resetTuning()
      toast.success(t('settings.tuning.resetSuccess'))
      await loadStatus()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('settings.tuning.resetFailed')
      toast.error(message)
    } finally {
      setResetting(false)
    }
  }

  function toggleExpand(name: string) {
    setExpanded(prev => ({ ...prev, [name]: !prev[name] }))
  }

  // The page's name stays while the status loads or fails to.
  const head = (
    <div>
      <h2 className="text-heading font-semibold">{t('tuning.title')}</h2>
      <p className="text-body text-muted-foreground mt-1">{t('tuning.subtitle')}</p>
    </div>
  )
  const swapLink = (
    <Link to={href('/disk/swap')} className="text-primary hover:underline">{t('settings.tuning.openSwap')}</Link>
  )

  if (loading) {
    return (
      <div className="space-y-6">
        {head}
        <LoadingBlock shape="rows" />
      </div>
    )
  }

  if (!status) {
    return (
      <div className="space-y-6">
        {head}
        {loadError && <ListLoadState loading={false} error={loadError} errorTitle={t('settings.tuning.loadFailed')} onRetry={loadStatus} />}
      </div>
    )
  }

  const overallPercent = status.total_params > 0
    ? Math.round((status.applied / status.total_params) * 100)
    : 0

  return (
    <div className="space-y-6">
      {head}

      {/* System Specs */}
      <div className="bg-card rounded-2xl p-5">
        <div className="flex items-center gap-2 mb-4">
          <Cpu className="h-4 w-4 text-muted-foreground" />
          <h3 className="text-heading font-semibold">{t('settings.tuning.systemSpecs')}</h3>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
          <div className="space-y-1">
            <p className="text-caption text-muted-foreground uppercase tracking-wider">CPU</p>
            <p className="text-body font-medium">{status.system_info.cpu_cores} {t('settings.tuning.cores')}</p>
          </div>
          <div className="space-y-1">
            <p className="text-caption text-muted-foreground uppercase tracking-wider">RAM</p>
            <p className="text-body font-medium">{formatBytes(status.system_info.total_ram)}</p>
          </div>
          <div className="space-y-1">
            <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.tuning.kernel')}</p>
            <p className="text-body font-medium">{status.system_info.kernel}</p>
          </div>
        </div>
      </div>

      {/* Overall Progress */}
      <div className="bg-card rounded-2xl p-5">
        <div className="flex items-center justify-between mb-3">
          <div className="flex items-center gap-2">
            <Zap className="h-4 w-4 text-primary" />
            <h3 className="text-heading font-semibold">{t('settings.tuning.optimizationStatus')}</h3>
          </div>
          <span className="text-body font-semibold text-primary">
            {status.applied} / {status.total_params}
          </span>
        </div>
        <div className="h-2 rounded-full bg-secondary overflow-hidden mb-4">
          <div
            className="h-full rounded-full transition-[width] duration-500"
            style={{
              width: `${overallPercent}%`,
              backgroundColor: overallPercent === 100 ? 'var(--success)' : overallPercent > 50 ? 'var(--primary)' : 'var(--warning)',
            }}
          />
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            onClick={() => handleApply()}
            disabled={applying !== null || countdown > 0 || status.applied === status.total_params}
           
          >
            <Zap className="h-4 w-4 mr-2" />
            {applying === 'all' ? t('settings.tuning.applying') : t('settings.tuning.applyAll')}
          </Button>
          <Button
            variant="outline"
            onClick={handleReset}
            disabled={resetting || countdown > 0}
           
          >
            <RotateCcw className="h-4 w-4 mr-2" />
            {resetting ? t('settings.tuning.resettingDefaults') : t('settings.tuning.resetDefaults')}
          </Button>
        </div>

        {/* Rollback Countdown Banner */}
        {countdown > 0 && (
          <div className="mt-4 bg-warning/10 border border-warning/30 rounded-xl p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-3">
                <Timer className="h-5 w-5 text-warning animate-pulse" />
                <div>
                  <p className="text-body font-semibold">{t('settings.tuning.rollbackCountdown', { seconds: countdown })}</p>
                  <p className="text-caption text-muted-foreground">{t('settings.tuning.rollbackHint')}</p>
                </div>
              </div>
              {/* The plain primary button: white on the bright success fill
                  was 2.3:1, on the one button that stops the rollback. */}
              <Button
                onClick={handleConfirm}
                disabled={confirming}
                className="shrink-0"
              >
                <Check className="h-4 w-4 mr-2" />
                {confirming ? t('settings.tuning.confirming') : t('settings.tuning.keepChanges')}
              </Button>
            </div>
            <div className="mt-3 h-1.5 rounded-full bg-secondary overflow-hidden">
              <div
                className="h-full rounded-full bg-warning transition-[width] duration-1000"
                style={{ width: `${(countdown / 60) * 100}%` }}
              />
            </div>
          </div>
        )}
      </div>

      {/* What Proxmox's admin guide warns of, beyond sysctl */}
      {status.advisories?.map(advisory => (
        <div key={advisory.id} role="alert" className="bg-card rounded-2xl p-5 flex items-start gap-3">
          <div className="p-2 rounded-xl bg-secondary">
            <AlertTriangle className="h-4 w-4 text-warning" />
          </div>
          <div className="min-w-0">
            <h3 className="text-heading font-semibold">{t(`settings.tuning.advisory.${advisory.id}.title`)}</h3>
            <p className="text-caption text-muted-foreground mt-0.5">
              {t(`settings.tuning.advisory.${advisory.id}.body`, { device: advisory.detail })}
              {advisory.id === 'swap_on_zvol' && <>{' '}{swapLink}</>}
            </p>
          </div>
        </div>
      ))}

      {/* Left to Proxmox VE: shown, never tuned */}
      {status.managed && status.managed.length > 0 && (
        <div className="bg-card rounded-2xl overflow-hidden">
          <div className="p-5 flex items-start gap-3">
            <div className="p-2 rounded-xl bg-secondary">
              <Info className="h-4 w-4 text-muted-foreground" />
            </div>
            <div className="min-w-0">
              <h3 className="text-heading font-semibold">{t('settings.tuning.managedTitle')}</h3>
              <p className="text-caption text-muted-foreground mt-0.5">{t('settings.tuning.managedDesc')}</p>
            </div>
          </div>
          <div className="divide-y divide-border border-t border-border">
            {status.managed.map(param => (
              <div key={param.key} className="px-5 py-3 flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                <div className="min-w-0 flex-1 basis-48">
                  <code className="text-caption font-mono text-foreground/80 break-all">{param.key}</code>
                  <p className="text-caption text-muted-foreground mt-0.5">{param.description}</p>
                </div>
                <span className="text-caption text-muted-foreground break-all">{param.current || '-'}</span>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Set in the host's own sysctl files: shown with the file, never tuned over */}
      {status.operator && status.operator.length > 0 && (
        <div className="bg-card rounded-2xl overflow-hidden">
          <div className="p-5 flex items-start gap-3">
            <div className="p-2 rounded-xl bg-secondary">
              <Info className="h-4 w-4 text-muted-foreground" />
            </div>
            <div className="min-w-0">
              <h3 className="text-heading font-semibold">{t('settings.tuning.operatorTitle')}</h3>
              <p className="text-caption text-muted-foreground mt-0.5">{t('settings.tuning.operatorDesc')}</p>
            </div>
          </div>
          <div className="divide-y divide-border border-t border-border">
            {status.operator.map(param => (
              <div key={param.key} className="px-5 py-3 flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                <div className="min-w-0 flex-1 basis-48">
                  <code className="text-caption font-mono text-foreground/80 break-all">{param.key}</code>
                  <p className="text-caption text-muted-foreground mt-0.5">{t('settings.tuning.operatorSetIn', { file: param.file, value: param.value })}</p>
                </div>
                <span className="text-caption text-muted-foreground break-all">{param.current || '-'}</span>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Category Cards */}
      {status.categories.map((cat: TuningCategory) => {
        const meta = CATEGORY_META[cat.name] || { icon: Zap, color: 'var(--primary)' }
        const Icon = meta.icon
        const isExpanded = expanded[cat.name] || false
        const allApplied = cat.applied === cat.total

        return (
          <div key={cat.name} className="bg-card rounded-2xl overflow-hidden">
            {/* Category Header. The toggle is a real button holding the title
                and stretched over the row (after:inset-0), and Apply is its
                sibling above that layer: the row used to be a role="button"
                div with the Apply button inside it, which hid Apply from
                assistive tech and said nothing about being expanded. */}
            <div className="relative flex items-center justify-between gap-3 p-5 hover:bg-secondary/30 transition-colors">
              <div className="flex min-w-0 items-center gap-3">
                <div
                  className="h-8 w-8 shrink-0 rounded-lg flex items-center justify-center"
                  style={{ backgroundColor: `${meta.color}15` }}
                >
                  <Icon className="h-4 w-4" style={{ color: meta.color }} />
                </div>
                <div className="min-w-0">
                  <h3 className="text-heading font-semibold">
                    <button
                      type="button"
                      aria-expanded={isExpanded}
                      aria-controls={isExpanded ? `tuning-params-${cat.name}` : undefined}
                      onClick={() => toggleExpand(cat.name)}
                      className="cursor-pointer text-left outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:ring-2 focus-visible:after:ring-inset focus-visible:after:ring-ring"
                    >
                      {t(`settings.tuning.cat.${cat.name}`)}
                    </button>
                  </h3>
                  <p className="text-caption text-muted-foreground">
                    {t(`settings.tuning.catDesc.${cat.name}`)}
                  </p>
                </div>
              </div>

              <div className="flex shrink-0 items-center gap-3">
                {allApplied ? (
                  <span className="inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium bg-success/10 text-success">
                    <Check className="h-3 w-3 mr-1" />
                    {t('settings.tuning.optimized')}
                  </span>
                ) : (
                  <>
                    <span className="text-caption text-muted-foreground">
                      {cat.applied}/{cat.total}
                    </span>
                    <Button
                      size="sm"
                      variant="outline"
                      className="relative z-10 rounded-lg h-7 text-caption"
                      disabled={applying !== null}
                      onClick={() => handleApply([cat.name])}
                    >
                      {applying === cat.name ? t('settings.tuning.applying') : t('settings.tuning.apply')}
                    </Button>
                  </>
                )}
                {isExpanded
                  ? <ChevronDown className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
                  : <ChevronRight className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
                }
              </div>
            </div>

            {/* Parameter List */}
            {isExpanded && (
              <div id={`tuning-params-${cat.name}`} className="border-t border-border">
                {/* Benefit & Caution */}
                <div className="px-5 py-3 bg-secondary/20 space-y-2">
                  <div className="flex items-start gap-2">
                    <Info className="h-3.5 w-3.5 text-primary mt-0.5 shrink-0" />
                    <p className="text-caption text-foreground/80">{t(`settings.tuning.${cat.benefit}`)}</p>
                  </div>
                  <div className="flex items-start gap-2">
                    <AlertTriangle className="h-3.5 w-3.5 text-warning mt-0.5 shrink-0" />
                    <p className="text-caption text-foreground/80">{t(`settings.tuning.${cat.caution}`)}</p>
                  </div>
                </div>
                <div className="divide-y divide-border">
                  {cat.params.map(param => (
                    // Wraps on a phone: a long value ("4096 87380 6291456")
                    // could not shrink and ran out past the clipped edge.
                    <div key={param.key} className="px-5 py-3 flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                      <div className="min-w-0 flex-1 basis-48">
                        <div className="flex items-center gap-2">
                          <code className="text-caption font-mono text-foreground/80 break-all">{param.key}</code>
                          {param.applied ? (
                            <Check className="h-3.5 w-3.5 text-success shrink-0" />
                          ) : (
                            <Minus className="h-3.5 w-3.5 text-warning shrink-0" />
                          )}
                        </div>
                        <p className="text-caption text-muted-foreground mt-0.5">{param.description}</p>
                        {param.key === 'vm.swappiness' && <p className="text-caption mt-0.5">{swapLink}</p>}
                      </div>
                      <div className="min-w-0 text-right ms-auto">
                        <div className="flex flex-wrap items-center justify-end gap-x-2 text-caption">
                          <span className="text-muted-foreground break-all">{param.current || '-'}</span>
                          <span className="text-muted-foreground/50">→</span>
                          <span className={`break-all ${param.applied ? 'text-success font-medium' : 'text-primary font-medium'}`}>
                            {param.recommended}
                          </span>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}
