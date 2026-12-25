import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { HardDrive, Activity, ThermometerSun, RefreshCw, Info, CheckCircle2, XCircle } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import type { SmartInfo } from '@/types/api'

function getSmartAttrStatus(value: number, worst: number, threshold: number): string {
  if (threshold === 0) return 'ok'
  if (value <= threshold || worst <= threshold) return 'fail'
  const margin = (value - threshold) / threshold
  if (margin < 0.1) return 'warn'
  return 'ok'
}

function smartStatusStyle(status: string | undefined, value?: number, worst?: number, threshold?: number) {
  const computed = status || (value !== undefined && worst !== undefined && threshold !== undefined
    ? getSmartAttrStatus(value, worst, threshold)
    : 'ok')
  const base = 'inline-flex items-center px-1.5 py-0 rounded-full text-caption font-medium'
  switch (computed) {
    case 'ok':
    case 'passed':
      return { className: `${base} bg-success/10 text-success`, level: 'ok' }
    case 'warn':
      return { className: `${base} bg-warning/10 text-warning`, level: 'warn' }
    default:
      return { className: `${base} bg-destructive/10 text-destructive`, level: 'fail' }
  }
}

/**
 * SMART detail viewer for a single disk: health summary, self-test controls
 * and log, and the raw attribute table. Loads its own data when a disk is
 * selected; a fetch failure toasts and closes the dialog (previous behaviour).
 */
export function SmartInfoDialog({ diskName, onOpenChange }: {
  /** Device to inspect; null keeps the dialog closed. */
  diskName: string | null
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const [smartData, setSmartData] = useState<SmartInfo | null>(null)
  const [loading, setLoading] = useState(false)
  const [runningTest, setRunningTest] = useState(false)
  const [toolMissing, setToolMissing] = useState(false)
  const [installing, setInstalling] = useState(false)

  // Reset before paint when a new disk opens (adjust-state-during-render, same
  // pattern as TypeToConfirmDialog) so stale data never flashes.
  const [prevDisk, setPrevDisk] = useState<string | null>(diskName)
  if (prevDisk !== diskName) {
    setPrevDisk(diskName)
    if (diskName) {
      setSmartData(null)
      setToolMissing(false)
      setLoading(true)
    }
  }

  const fetchSmart = async (name: string) => {
    setLoading(true)
    try {
      const data = await api.getDiskSmart(name)
      setSmartData(data)
    } catch (err: unknown) {
      if ((err as { code?: string }).code === 'TOOL_NOT_INSTALLED') {
        setToolMissing(true)
        return
      }
      const message = err instanceof Error ? err.message : t('disk.smart.fetchFailed')
      toast.error(message)
      onOpenChange(false)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    if (diskName) void fetchSmart(diskName)
    // fetchSmart is not memoized; the load is keyed to the selected disk only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [diskName])

  const install = async () => {
    setInstalling(true)
    try {
      await api.installSmartmontools()
      setToolMissing(false)
      if (diskName) await fetchSmart(diskName)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('disk.overview.installFailed'))
    } finally {
      setInstalling(false)
    }
  }

  // The drive is running a self-test (it reported one); none can start now.
  const driveBusy = !!smartData?.self_test_running

  const handleRunSmartTest = async (type: 'short' | 'long') => {
    if (!diskName) return
    setRunningTest(true)
    try {
      const result = await api.runSmartTest(diskName, type)
      toast.success(result.minutes
        ? t('disk.smart.selfTest.startedMinutes', { minutes: result.minutes })
        : t('disk.smart.selfTest.started'))
      await fetchSmart(diskName)
    } catch (err: unknown) {
      // A test the drive is still running refuses a new one; say so, and show
      // how far along it is.
      if ((err as { code?: string }).code === 'SMART_TEST_IN_PROGRESS') {
        toast.info(t('disk.smart.selfTest.alreadyRunning'))
        await fetchSmart(diskName)
      } else {
        toast.error(err instanceof Error ? err.message : String(err))
      }
    } finally {
      setRunningTest(false)
    }
  }

  return (
    <Dialog open={!!diskName} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl max-h-[85vh]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Activity className="h-4 w-4" />
            {t('disk.smart.title')} - {diskName}
          </DialogTitle>
          <DialogDescription>{t('disk.smart.description')}</DialogDescription>
        </DialogHeader>
        {loading ? (
          <div className="flex items-center justify-center py-8 text-muted-foreground">
            {t('common.loading')}
          </div>
        ) : toolMissing ? (
          <div className="space-y-3 py-4">
            <p className="text-body">{t('disk.smart.toolMissing')}</p>
            <Button loading={installing} onClick={() => void install()}>{t('disk.overview.installSmartmontools')}</Button>
          </div>
        ) : smartData ? (
          <div className="space-y-4 max-h-[500px] overflow-y-auto pr-1">
            {/* Health Summary */}
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <div className="bg-secondary/30 rounded-xl py-3 px-4 text-center">
                <div className="flex items-center justify-center gap-1.5 mb-1">
                  <Info className="h-3.5 w-3.5 text-primary" aria-hidden="true" />
                  <span className="text-caption text-muted-foreground">{t('disk.smart.health')}</span>
                </div>
                <span className={`text-lg font-bold ${
                  smartData.healthy === null
                    ? 'text-muted-foreground'
                    : smartData.healthy
                      ? 'text-success'
                      : 'text-destructive'
                }`}>
                  {smartData.healthy === null
                    ? t('disk.smart.notSupported')
                    : smartData.healthy
                      ? t('disk.smart.healthy')
                      : t('disk.smart.unhealthy')}
                </span>
              </div>
              <div className="bg-secondary/30 rounded-xl py-3 px-4 text-center">
                <div className="flex items-center justify-center gap-1.5 mb-1">
                  <ThermometerSun className="h-3.5 w-3.5 text-warning" aria-hidden="true" />
                  <span className="text-caption text-muted-foreground">{t('disk.smart.temperature')}</span>
                </div>
                <span className={`text-lg font-bold ${smartData.temperature > 50 ? 'text-destructive' : smartData.temperature > 40 ? 'text-warning' : ''}`}>
                  {/* A drive that reports none answers 0. */}
                  {smartData.temperature > 0 ? `${smartData.temperature}°C` : '—'}
                </span>
              </div>
              <div className="bg-secondary/30 rounded-xl py-3 px-4 text-center">
                <div className="flex items-center justify-center gap-1.5 mb-1">
                  <HardDrive className="h-3.5 w-3.5 text-primary" aria-hidden="true" />
                  <span className="text-caption text-muted-foreground">{t('disk.smart.powerOnHours')}</span>
                </div>
                <span className="text-lg font-bold">
                  {smartData.power_on_hours > 0 ? `${smartData.power_on_hours.toLocaleString()}h` : '—'}
                </span>
              </div>
            </div>

            {/* Self-Test Controls */}
            <div className="bg-secondary/30 rounded-xl p-4 space-y-2.5">
              <div className="flex items-center justify-between gap-3 flex-wrap">
                <h4 className="text-body font-semibold">{t('disk.smart.selfTest.runTitle')}</h4>
                <div className="flex items-center gap-2">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => handleRunSmartTest('short')}
                    disabled={runningTest || driveBusy}
                   
                  >
                    {runningTest && <RefreshCw className="h-3.5 w-3.5 animate-spin" />}
                    {t('disk.smart.selfTest.short')}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => handleRunSmartTest('long')}
                    disabled={runningTest || driveBusy}
                   
                  >
                    {runningTest && <RefreshCw className="h-3.5 w-3.5 animate-spin" />}
                    {t('disk.smart.selfTest.long')}
                  </Button>
                </div>
              </div>
              <p className="text-caption text-muted-foreground">
                {smartData.self_test_remaining
                  ? t('disk.smart.selfTest.inProgress', { remaining: smartData.self_test_remaining })
                  : runningTest || driveBusy ? t('disk.smart.selfTest.running') : t('disk.smart.selfTest.hint')}
              </p>
            </div>

            {/* Self-Test Log */}
            <div>
              <h4 className="text-body font-semibold mb-2">{t('disk.smart.selfTest.logTitle')}</h4>
              {smartData.self_tests && smartData.self_tests.length > 0 ? (
                <div className="bg-card rounded-2xl overflow-hidden overflow-x-auto">
                  <Table>
                    <TableHeader>
                      <TableRow className="border-border/50">
                        <TableHead className="text-caption">{t('disk.smart.selfTest.colType')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.selfTest.colStatus')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.selfTest.colResult')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.selfTest.colWhen')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {smartData.self_tests.map((test, idx) => (
                        <TableRow key={`${test.type}-${test.lifetime_hours}-${idx}`}>
                          <TableCell className="text-caption">{test.type}</TableCell>
                          <TableCell className="text-caption text-muted-foreground">{test.status}</TableCell>
                          <TableCell>
                            {test.passed ? (
                              <span className="inline-flex items-center gap-1 text-caption font-medium text-success">
                                <CheckCircle2 className="h-3.5 w-3.5" />
                                {t('disk.smart.selfTest.passed')}
                              </span>
                            ) : (
                              <span className="inline-flex items-center gap-1 text-caption font-medium text-destructive">
                                <XCircle className="h-3.5 w-3.5" />
                                {t('disk.smart.selfTest.failed')}
                              </span>
                            )}
                          </TableCell>
                          <TableCell className="font-mono text-caption">@ {test.lifetime_hours.toLocaleString()} h</TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              ) : (
                <p className="text-caption text-muted-foreground">{t('disk.smart.selfTest.empty')}</p>
              )}
            </div>

            {/* SMART Attributes Table */}
            {smartData.attributes && smartData.attributes.length > 0 && (
              <div>
                <h4 className="text-body font-semibold mb-2">{t('disk.smart.attributes')}</h4>
                <div className="bg-card rounded-2xl overflow-hidden overflow-x-auto">
                  <Table>
                    <TableHeader>
                      <TableRow className="border-border/50">
                        <TableHead className="text-caption">ID</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.attrName')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.attrValue')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.attrWorst')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.attrThreshold')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.attrRaw')}</TableHead>
                        <TableHead className="text-caption">{t('disk.smart.attrStatus')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {smartData.attributes.map((attr) => {
                        const statusInfo = smartStatusStyle(attr.status, attr.value, attr.worst, attr.threshold)
                        return (
                          <TableRow key={attr.id}>
                            <TableCell className="font-mono text-caption">{attr.id}</TableCell>
                            <TableCell className="text-caption">{attr.name}</TableCell>
                            <TableCell className="font-mono text-caption">{attr.value}</TableCell>
                            <TableCell className="font-mono text-caption">{attr.worst}</TableCell>
                            <TableCell className="font-mono text-caption">{attr.threshold}</TableCell>
                            <TableCell className="font-mono text-caption">{attr.raw_value}</TableCell>
                            <TableCell>
                              <span className={statusInfo.className}>
                                {statusInfo.level === 'ok' ? t('disk.smart.attrOk') : statusInfo.level === 'warn' ? t('disk.smart.attrWarn') : t('disk.smart.attrFail')}
                              </span>
                            </TableCell>
                          </TableRow>
                        )
                      })}
                    </TableBody>
                  </Table>
                </div>
              </div>
            )}
          </div>
        ) : (
          <div className="flex items-center justify-center py-8 text-muted-foreground">
            {t('disk.smart.noData')}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
