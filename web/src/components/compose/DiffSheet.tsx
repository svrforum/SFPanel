import { useCallback, useEffect, useState, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { DiffEditor } from '@monaco-editor/react'
import '@/lib/monaco' // configures the bundled (non-CDN) Monaco; lazy so it stays out of the entry bundle
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Skeleton } from '@/components/ui/skeleton'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import type { DiffResult } from '@/types/api'
import { DiffSummaryHeader } from './DiffSummaryHeader'
import { DiffCategoryList } from './DiffCategoryList'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  projectName: string
  proposedYaml: string
  /** How many lines of .env are saved along with it. */
  envChanged?: number
  onApply: () => void
  allowUnchanged?: boolean
}

export function DiffSheet({ open, onOpenChange, projectName, proposedYaml, envChanged = 0, onApply, allowUnchanged = false }: Props) {
  const { t } = useTranslation()
  const [data, setData] = useState<DiffResult | null>(null)
  const [deployedYaml, setDeployedYaml] = useState<string>('')
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)

  const versionRef = useRef(0)
  const retireRequests = useCallback(() => { versionRef.current++ }, [])
  const loadDiff = useCallback(async () => {
    const version = ++versionRef.current
    setLoading(true)
    setError(null)
    setData(null)
    setDeployedYaml('')
    try {
      const [diff, deployed] = await Promise.all([
        api.diffStack(projectName, proposedYaml),
        api.getComposeProject(projectName).then(d => d.yaml),
      ])
      if (version !== versionRef.current) return
      setData(diff)
      setDeployedYaml(deployed)
    } catch (e) {
      if (version !== versionRef.current) return
      const msg = e instanceof Error ? e.message : t('compose.diff.loadFailed', 'Failed to load the preview')
      setError(msg)
    } finally {
      if (version === versionRef.current) setLoading(false)
    }
  }, [projectName, proposedYaml, t])

  useEffect(() => {
    if (open) loadDiff()
    return retireRequests
  }, [open, loadDiff, retireRequests])

  const isEmpty = !!data
    && data.summary.added === 0
    && data.summary.modified === 0
    && data.summary.removed === 0

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="w-full sm:max-w-[640px] flex flex-col p-0"
      >
        <SheetHeader>
          <SheetTitle className="text-body">{t('compose.diff.title', 'Preview changes')}</SheetTitle>
          <SheetDescription className="text-caption">
            {t('compose.diff.description', 'Compares the docker-compose.yml on disk with your proposed changes.')}
          </SheetDescription>
        </SheetHeader>

        <div className="flex-1 overflow-auto px-4 py-2 space-y-3">
          {envChanged > 0 && <p className="rounded-xl bg-secondary/60 px-3 py-2 text-body">{t('compose.diff.envToo', { count: envChanged })}</p>}
          {loading && (
            <>
              <Skeleton className="h-12 w-full" />
              <Skeleton className="h-32 w-full" />
              <Skeleton className="h-32 w-full" />
            </>
          )}

          {error && !loading && (
            <div className="rounded-lg border border-destructive/30 bg-destructive/10 p-3 text-body text-destructive">
              <div className="font-medium mb-1">{t('compose.diff.loadFailed', 'Failed to load the preview')}</div>
              <div className="text-caption opacity-80">{error}</div>
            </div>
          )}

          {data && isEmpty && !loading && (
            <div className="text-center py-12 text-muted-foreground text-body">
              {allowUnchanged ? t('compose.diff.fileUnchanged') : t('compose.diff.noChanges', 'No changes')}
            </div>
          )}

          {data && !isEmpty && !loading && (
            <>
              <DiffSummaryHeader summary={data.summary} />
              <Tabs defaultValue="categories">
                <TabsList>
                  <TabsTrigger value="categories">{t('compose.diff.categories', 'Categories')}</TabsTrigger>
                  <TabsTrigger value="raw">{t('compose.diff.raw', 'Raw text')}</TabsTrigger>
                </TabsList>
                <TabsContent value="categories" className="pt-2">
                  <DiffCategoryList byCategory={data.by_category} />
                </TabsContent>
                <TabsContent value="raw" className="pt-2">
                  <div className="border rounded-md overflow-hidden">
                    <DiffEditor
                      height="400px"
                      language="yaml"
                      theme="vs-dark"
                      original={deployedYaml}
                      modified={proposedYaml}
                      options={{
                        readOnly: true,
                        renderSideBySide: true,
                        minimap: { enabled: false },
                        fontSize: 12,
                      }}
                    />
                  </div>
                </TabsContent>
              </Tabs>
            </>
          )}
        </div>

        <SheetFooter className="border-t">
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t('common.close')}
          </Button>
          <Button
            onClick={onApply}
            disabled={!data || (isEmpty && !allowUnchanged) || !!error || loading}
          >
            {t('compose.diff.apply', 'Save and deploy')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
