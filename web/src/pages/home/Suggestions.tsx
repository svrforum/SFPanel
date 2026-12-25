import { useId, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ChevronDown } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useRowFocus } from '@/hooks/useRowFocus'
import type { AttentionActions } from '@/hooks/useServerAttention'
import { api } from '@/lib/api'
import { isShared, linePath, suggestionText, type ItemLine, type SuggestionGroup } from '@/lib/attention'
import { cn } from '@/lib/utils'

const DAILY = { enabled: true, interval_hours: 24, retention: 7 }

/** Turns daily backups on for every server that recommends it, there and then. */
function BackupButton({ group, label, showServer, seeTo, onPress }: {
  group: SuggestionGroup
  label: ReactNode
  showServer: boolean
  seeTo: AttentionActions['seeTo']
  onPress: (pressed: HTMLElement) => void
}) {
  const { t } = useTranslation()
  const [busy, setBusy] = useState(false)
  const turnOn = async () => {
    setBusy(true)
    const ended = await Promise.allSettled(group.lines.map((line) => seeTo(line, (node) => api.updateBackupSchedule(DAILY, node))))
    setBusy(false)
    // A server that refused keeps its name in the line: what the line says is still to be done there.
    const refused = group.lines.filter((_, i) => ended[i].status === 'rejected')
    if (refused.length === 0) {
      toast.success(t('home.suggestion.backup.done'))
      return
    }
    const why = ended.find((e) => e.status === 'rejected')!.reason
    toast.error(showServer ? t('home.suggestion.backup.failedOn', { names: refused.map((l) => l.server.name).join(', ') }) : t('home.suggestion.backup.failed'), {
      description: why instanceof Error ? why.message : String(why),
    })
  }
  return <Button variant="outline" size="sm" data-act="do" loading={busy} onClick={(e) => { onPress(e.currentTarget); void turnOn() }}>{label}</Button>
}

/** Leads to where it is done; where several servers recommend it, asks which one to open. */
function OpenButton({ lines, label, main }: { lines: ItemLine[]; label: ReactNode; main: boolean }) {
  const { t } = useTranslation()
  if (lines.length === 1 || isShared(lines[0].item.kind)) {
    return <Button asChild variant={main ? 'default' : 'outline'} size="sm" data-act="do"><Link to={linePath(lines[0])}>{label}</Link></Button>
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" data-act="do">{label}<ChevronDown aria-hidden="true" /></Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" collisionPadding={16} aria-label={t('home.suggestion.pickServer')}>
        {lines.map((line) => (
          <DropdownMenuItem key={line.key} asChild className="min-h-11 justify-between gap-6 sm:min-h-9">
            <Link to={linePath(line)}>
              {line.server.name}
              {line.item.data.count ? <span className="text-muted-foreground tabular-nums">{line.item.data.count}</span> : null}
            </Link>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/**
 * What the panel recommends to set up, one line per thing however many
 * servers it is said of. Open while no alert can reach the operator: the
 * first hour is when that is put right, and a closed line under "nothing
 * needs attention" let it pass without a word. Once the alerts are connected,
 * or that line is put aside, it is a closed line; nothing of this is stored.
 */
export function Suggestions({ groups, chosen, onChoose, showServer, first, onDismiss, seeTo }: {
  groups: SuggestionGroup[]
  /** Opened or closed by the operator; null while neither. The page keeps it: this moves up and down on it. */
  chosen: boolean | null
  onChoose: (open: boolean) => void
  /** Name the servers of each: on a page about several. */
  showServer: boolean
  /** It stands right under the page's first line: connecting the alerts is what the screen is for. */
  first: boolean
  onDismiss: (group: SuggestionGroup) => void
  seeTo: AttentionActions['seeTo']
}) {
  const { t } = useTranslation()
  const ids = useId()
  const fold = useRef<HTMLButtonElement>(null)
  const keepFocus = useRowFocus()
  // Without its last line, or once the alerts are seen to, the list folds.
  const pressed = (button: HTMLElement) => keepFocus(button, () => fold.current)
  if (groups.length === 0) return null
  const open = chosen ?? groups.some((g) => g.kind === 'no_alerts')

  return (
    <section aria-labelledby={`${ids}-title`} className="overflow-hidden rounded-2xl bg-card">
      <h2>
        <button
          ref={fold}
          type="button"
          aria-expanded={open}
          aria-controls={open ? `${ids}-list` : undefined}
          onClick={() => onChoose(!open)}
          className="flex min-h-14 w-full items-center gap-3 px-4 text-left transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
        >
          <span id={`${ids}-title`} className="shrink-0 text-heading font-semibold">{t('home.suggestion.title', { count: groups.length })}</span>
          <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground">{!open && groups.map((g) => suggestionText(g, t).title).join(' · ')}</span>
          <ChevronDown aria-hidden="true" className={cn('size-4 shrink-0 text-muted-foreground transition-transform', open && 'rotate-180')} />
        </button>
      </h2>
      {open && (
        <ul id={`${ids}-list`} className="divide-y divide-border border-t border-border">
          {groups.map((group) => {
            const { title, body, action } = suggestionText(group, t)
            const names = showServer && !isShared(group.kind) ? group.lines.map((l) => l.server.name).join(', ') : ''
            const label = <>{action}<span className="sr-only">: {title}</span></>
            return (
              <li key={group.kind} className="space-y-2.5 px-4 py-3.5 sm:flex sm:items-center sm:gap-4 sm:space-y-0">
                <div className="min-w-0 flex-1 text-caption text-muted-foreground">
                  <p className="text-body font-semibold text-foreground">{title}</p>
                  {body && <p className="mt-0.5 break-words">{body}</p>}
                  {names && <p className="mt-0.5 break-words">{names}</p>}
                </div>
                <div className="flex shrink-0 gap-2">
                  {group.kind === 'no_backup'
                    ? <BackupButton group={group} label={label} showServer={showServer} seeTo={seeTo} onPress={pressed} />
                    : <OpenButton lines={group.lines} label={label} main={first && group.kind === 'no_alerts'} />}
                  <Button
                    variant="ghost"
                    size="sm"
                    data-act="dismiss"
                    aria-label={`${t('home.list.dismiss')}: ${title}`}
                    className="text-muted-foreground"
                    onClick={(e) => {
                      pressed(e.currentTarget)
                      onDismiss(group)
                    }}
                  >
                    {t('home.list.dismiss')}
                  </Button>
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
