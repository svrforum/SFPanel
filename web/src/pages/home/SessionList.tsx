import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { MetaLine } from '@/components/MetaLine'
import { Button } from '@/components/ui/button'
import { useListMotion } from '@/hooks/useListMotion'
import { TOOL_META } from '@/lib/aiSessions'
import { guessingText, sessionPath, sessionText, type FleetSessions, type SessionLine } from '@/lib/attention'
import { agoText } from '@/lib/relativeTime'
import type { AITool, AttentionSession } from '@/types/api'

/** Beside the words, which tell them apart by themselves: what only the operator can move on, what broke, what is done. */
function reasonColour(reason: string): string {
  if (reason === 'done') return 'text-success'
  return reason === 'error' ? 'text-destructive' : 'text-warning'
}

/** The tool's name, unless the session's own begins with it, as the ones the panel gives do; '' for a tool not known. */
function toolName({ tool, title }: AttentionSession): string {
  const name = TOOL_META[tool as AITool]?.label ?? ''
  return title.startsWith(name) ? '' : name
}

function Row({ line, now, showServer }: { line: SessionLine; now: number; showServer: boolean }) {
  const { t, i18n } = useTranslation()
  const { session, server } = line
  const tool = toolName(session)
  return (
    <li data-row={line.key} className="relative flex min-h-16 items-center gap-3 px-4 py-2.5 transition-colors has-[a:hover]:bg-accent">
      <div className="min-w-0 flex-1">
        <p className="break-words text-body font-semibold">{session.title}</p>
        <p className="break-words text-caption text-muted-foreground">
          <MetaLine facts={[
            { text: sessionText(session, t), className: `font-medium ${reasonColour(session.reason)}` },
            showServer ? server.name : '',
            agoText(line.began, i18n.language, now),
          ]}
          />
          {tool && <span className="max-sm:hidden"> · {tool}</span>}
        </p>
      </div>
      {/* The whole row opens the session: a thumb need not find the button. */}
      <Button asChild variant="weak" size="sm" className="after:absolute after:inset-0">
        <Link to={sessionPath(session.id, server.id)}>
          {t('home.session.open')}
          <span className="sr-only">: {[session.title, showServer ? server.name : ''].filter(Boolean).join(' · ')}</span>
        </Link>
      </Button>
    </li>
  )
}

/**
 * The sessions that wait for the operator and nobody has seen, the ones only
 * they can move on first. With none it is one line that says so as far as it
 * is known, and the way to the terminal.
 */
export function SessionList({ sessions, now, showServer, noneText }: {
  sessions: FleetSessions
  now: number
  showServer: boolean
  /** What to say when none is waiting (noSessionsText). */
  noneText: string
}) {
  const { t } = useTranslation()
  const headingId = useId()
  const { waiting, working, guessing } = sessions
  const list = useListMotion<HTMLUListElement>(waiting.map((l) => l.key).join(' '))
  const atWork = working > 0 ? t('home.session.working', { count: working }) : ''

  return (
    <section aria-labelledby={headingId} className="overflow-hidden rounded-2xl bg-card">
      {waiting.length > 0 ? (
        <>
          <div className="flex items-baseline justify-between gap-3 px-4 pt-3.5 pb-1">
            <h2 id={headingId} className="text-heading font-semibold">{t('home.session.title', { count: waiting.length })}</h2>
            {atWork && <p className="shrink-0 text-caption text-muted-foreground">{atWork}</p>}
          </div>
          <ul ref={list} className="divide-y divide-border">
            {waiting.map((line) => <Row key={line.key} line={line} now={now} showServer={showServer} />)}
          </ul>
        </>
      ) : (
        <div className="flex min-h-16 items-center justify-between gap-3 px-4 py-2.5">
          <div className="min-w-0">
            <h2 id={headingId} className="text-body font-medium">{noneText}</h2>
            {atWork && <p className="text-caption text-muted-foreground">{atWork}</p>}
          </div>
          <Button asChild variant="outline" size="sm">
            <Link to="/terminal">{t('home.session.openTerminal')}</Link>
          </Button>
        </div>
      )}
      {guessing > 0 && <p className="border-t border-border px-4 py-2.5 text-caption text-muted-foreground">{guessingText(guessing, t)}</p>}
    </section>
  )
}
