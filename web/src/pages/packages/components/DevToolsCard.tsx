import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { CheckCircle2, Package, Settings2 } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { Button } from '@/components/ui/button'
import { streamErrorMessage, StreamReportedError, type SSEOutput } from '@/components/OutputDialog'
import { DevToolCard } from '@/pages/packages/components/DevToolCard'
import { NodeVersionDialog } from '@/pages/packages/components/NodeVersionDialog'
import { useServerScope } from '@/hooks/useServerScope'

export interface DevToolStatus {
  installed: boolean
  version: string
  [key: string]: unknown
}

type ToolId = 'node'

const STATUS_CALLS: Record<ToolId, () => Promise<DevToolStatus>> = {
  node: () => api.getNodeStatus(),
}

const TOOLS: {
  id: ToolId
  title: string
  subtitle: string
  color: string
  initial: string
  path: string
  installingKey: string
  successKey: string
  installKey: string
  requiresNode?: boolean
}[] = [
  { id: 'node', title: 'Node.js', subtitle: 'NVM + LTS', color: '#68a063', initial: 'N', path: '/packages/install-node', installingKey: 'packages.installingNode', successKey: 'packages.nodeInstallSuccess', installKey: 'packages.installNode' },
]

// Dev tools grid (Node) + the NVM version dialog. Installs stream into the
// shared output dialog via postTextStream (keeps ?node=). Claude/Codex/Gemini
// left this card for the AI page, which installs them per account.
export function DevToolsCard({ output }: { output: SSEOutput }) {
  const { t } = useTranslation()
  const { href } = useServerScope()
  const [statuses, setStatuses] = useState<Record<ToolId, DevToolStatus | null>>({
    node: null,
  })
  const [checking, setChecking] = useState<Record<ToolId, boolean>>({
    node: false,
  })
  // Why a status could not be read. Shown in place of the install button: a
  // failed check is not "not installed", and offering to install a tool that
  // is there would run its installer again.
  const [statusErrors, setStatusErrors] = useState<Record<ToolId, string | null>>({
    node: null,
  })
  const [installing, setInstalling] = useState<ToolId | null>(null)
  const [nodeVersionDialog, setNodeVersionDialog] = useState(false)

  const fetchStatus = useCallback(async (id: ToolId) => {
    setChecking((prev) => ({ ...prev, [id]: true }))
    try {
      const data = await STATUS_CALLS[id]()
      setStatuses((prev) => ({ ...prev, [id]: data }))
      setStatusErrors((prev) => ({ ...prev, [id]: null }))
    } catch (err) {
      setStatusErrors((prev) => ({ ...prev, [id]: err instanceof Error ? err.message : '' }))
    } finally {
      setChecking((prev) => ({ ...prev, [id]: false }))
    }
  }, [])

  useEffect(() => {
    TOOLS.forEach((tool) => fetchStatus(tool.id))
  }, [fetchStatus])

  const handleInstall = useCallback(async (id: ToolId) => {
    const tool = TOOLS.find((td) => td.id === id)
    if (!tool) return
    setInstalling(id)
    output.openOutput(t(tool.installingKey))
    try {
      await output.runStream(tool.path)
      toast.success(t(tool.successKey))
      output.finishOutput()
      await fetchStatus(id)
    } catch (err: unknown) {
      const message = streamErrorMessage(err, t('packages.streamStartFailed'))
      const reported = err instanceof StreamReportedError
      if (!reported) output.appendOutput('\n' + t('packages.error') + ': ' + message + '\n')
      output.finishOutput()
      toast.error(message)
      // The stream ran, and may have left part of the install behind.
      if (reported) await fetchStatus(id)
    } finally {
      setInstalling(null)
    }
  }, [output, fetchStatus, t])

  const nodeStatus = statuses.node
  const npmVersion = (nodeStatus as (DevToolStatus & { npm_version?: string }) | null)?.npm_version

  // Node.js installed state carries extras: npm version + the manage button.
  const nodeInstalledExtra = (
    <div className="space-y-2">
      <div className="flex items-center justify-between">
        <div className="space-y-1">
          <div className="flex items-center gap-1.5">
            <CheckCircle2 className="h-3.5 w-3.5 text-success" aria-hidden="true" />
            <span className="text-caption font-medium font-mono">{nodeStatus?.version}</span>
          </div>
          {npmVersion && (
            <p className="text-caption text-muted-foreground">npm {npmVersion}</p>
          )}
        </div>
        <Button
          variant="ghost"
          size="sm"
          className="h-7 w-7 p-0"
          onClick={() => setNodeVersionDialog(true)}
          title={t('packages.nodeVersionManage')}
          aria-label={t('packages.nodeVersionManage')}
        >
          <Settings2 className="h-3.5 w-3.5" />
        </Button>
      </div>
    </div>
  )

  return (
    <div className="bg-card rounded-2xl card-shadow">
      <div className="px-6 pt-5 pb-4">
        <h3 className="text-heading font-semibold flex items-center gap-2">
          <Package className="h-4 w-4" aria-hidden="true" />
          {t('packages.devTools')}
        </h3>
        <p className="text-body text-muted-foreground mt-1">
          {t('packages.devToolsDescription')}{' '}
          <Link to={href('/terminal')} className="text-primary hover:underline">{t('packages.devToolsAiLink')}</Link>
        </p>
      </div>
      <div className="px-6 pb-5 grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-2 gap-4">
        {TOOLS.map((tool) => {
          const status = statuses[tool.id]
          const nodeMissing = !!tool.requiresNode && !nodeStatus?.installed
          return (
            <DevToolCard
              key={tool.id}
              title={tool.title}
              subtitle={tool.subtitle}
              accentColor={tool.color}
              initial={tool.initial}
              checking={checking[tool.id]}
              installed={!!status?.installed}
              statusError={statusErrors[tool.id]}
              onRetry={() => fetchStatus(tool.id)}
              version={status?.version}
              installLabel={t(tool.installKey)}
              installing={installing === tool.id}
              onInstall={() => handleInstall(tool.id)}
              installDisabled={nodeMissing}
              footnote={nodeMissing ? t('packages.nodeRequired') : undefined}
              installedExtra={tool.id === 'node' ? nodeInstalledExtra : undefined}
            />
          )
        })}
      </div>

      <NodeVersionDialog
        open={nodeVersionDialog}
        onOpenChange={setNodeVersionDialog}
        nodeStatus={nodeStatus}
        nvmInstalling={installing === 'node'}
        onInstallNvm={() => handleInstall('node')}
        onNodeChanged={() => fetchStatus('node')}
        output={output}
      />
    </div>
  )
}
