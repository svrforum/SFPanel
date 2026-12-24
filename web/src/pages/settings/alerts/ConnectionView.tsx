import { useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronDown, Send } from 'lucide-react'
import { toast } from 'sonner'
import { useConfirm } from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { ChoiceStrip } from '@/components/ui/choice-strip'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { SwitchRow } from '@/components/ui/switch-row'
import { useServerScope } from '@/hooks/useServerScope'
import { api, type ApiError } from '@/lib/api'
import { formatWhen, relativeSince } from '@/lib/relativeTime'
import type { AlertConnection, AlertConnectionPatch } from '@/types/api'
import { connectedOf, DONE_AFTER, doneAfter, isSent, kindGroups, offWith, onlyHere, reasonText, refusal, serviceName, silence, type Connected } from './connectionText'
import { OpenHelp } from './OpenHelp'

interface ViewProps {
  connection: Connected
  /** It was made on this page just now: whether the message's link opens is to be seen first. */
  fresh: boolean
  onSeen: () => void
  /** The connection as an answer gave it. */
  onAnswer: (connection: AlertConnection) => void
  /** Read it again: what the page shows may no longer be so. */
  onReload: () => void
  onReplace: () => void
}

/** The connection there is: where it leads, whether it works, and what goes over it. */
export function ConnectionView({ connection, fresh, onSeen, onAnswer, onReload, onReplace }: ViewProps) {
  const { t, i18n } = useTranslation()
  const { clusterEnabled } = useServerScope()
  const cluster = clusterEnabled === true
  const confirm = useConfirm()
  const [testing, setTesting] = useState(false)
  const [cutting, setCutting] = useState(false)
  const { failure } = connection

  // Somebody else cut it, or this page is old: what is there is read again.
  const failed = (err: unknown) => {
    toast.error(refusal(err, connection, t).text)
    if ((err as ApiError).code === 'ALERT_NOT_CONNECTED') onReload()
  }

  const test = async () => {
    setTesting(true)
    try {
      onAnswer(await api.testAlertConnection())
      toast.success(t('settings.alerts.connection.view.tested'))
    } catch (err) {
      failed(err)
    } finally {
      setTesting(false)
    }
  }

  const cut = async () => {
    if (!(await confirm({
      title: t('settings.alerts.connection.view.cutTitle'),
      description: t('settings.alerts.connection.view.cutBody'),
      confirmLabel: t('settings.alerts.connection.view.cut'),
      danger: true,
    }))) return
    setCutting(true)
    try {
      onAnswer(await api.deleteAlertConnection())
      toast.success(t('settings.alerts.connection.view.cutDone'))
    } catch (err) {
      failed(err)
      setCutting(false)
    }
  }

  const telegram = connection.kind === 'telegram'
  return (
    <div className="space-y-6">
      <div className="space-y-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="text-body font-semibold break-words">
              {serviceName(connection.kind, t)}{connection.chat && ` · ${connection.chat}`}
            </p>
            {telegram && <p className="mt-0.5 text-caption text-muted-foreground break-words">{t('settings.alerts.connection.token.bot', { name: connection.name })}</p>}
          </div>
          <Button variant="weak" loading={testing} onClick={test}>
            <Send aria-hidden="true" />
            {t('settings.alerts.connection.view.test')}
          </Button>
        </div>
        <dl className="grid grid-cols-2 gap-x-6 gap-y-2 text-caption sm:grid-cols-3">
          {cluster && <Fact label={t('settings.alerts.connection.view.sender')}>{connection.sender || '–'}</Fact>}
          <Fact label={t('settings.alerts.connection.view.lastSent')}>
            {connection.last_sent_at
              ? <time dateTime={connection.last_sent_at} title={new Date(connection.last_sent_at).toLocaleString(i18n.language)}>{relativeSince(connection.last_sent_at, i18n.language)}</time>
              : t('settings.alerts.connection.view.neverSent')}
          </Fact>
          <Fact label={telegram ? t('settings.alerts.connection.view.secret') : t('settings.alerts.connection.view.secretUrl')}>
            <code className="font-mono">{connection.secret_tail || '–'}</code>
          </Fact>
        </dl>
        {cluster && !connection.sender && (
          <p role="alert" className="rounded-xl bg-warning/10 p-3 text-body text-warning">
            {connection.leader ? t('settings.alerts.connection.view.idleLeader', { server: connection.leader }) : t('settings.alerts.connection.view.noLeader')}
          </p>
        )}
        {failure && (
          <div role="alert" className="space-y-1 rounded-xl bg-destructive/10 p-3 text-body text-destructive">
            <p className="font-semibold">{t('settings.alerts.connection.view.failing', { since: formatWhen(failure.since, i18n.language) })}</p>
            <p>{reasonText(failure.reason, connection, t)}</p>
          </div>
        )}
      </div>

      {fresh && <Fresh address={connection.base_url} onSeen={onSeen} />}

      <Settings connection={connection} cluster={cluster} onAnswer={onAnswer} onFailed={(err) => { failed(err); onReload() }} />

      <section className="space-y-2">
        <h3 className="text-body font-semibold">{t('settings.alerts.connection.limits.title')}</h3>
        <ul className="list-disc space-y-1 pl-4 text-caption text-muted-foreground">
          <li>{silence(connection.managers, cluster, t)}</li>
          {connection.base_url && <li>{t('settings.alerts.connection.limits.links')}</li>}
        </ul>
        {!fresh && connection.base_url && (
          <details className="group">
            <summary className="inline-flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md text-caption font-semibold text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
              {t('settings.alerts.connection.open.trouble')}
              <ChevronDown aria-hidden="true" className="size-3.5 group-open:rotate-180" />
            </summary>
            <div className="pt-1"><OpenHelp address={connection.base_url} /></div>
          </details>
        )}
      </section>

      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={onReplace}>{t('settings.alerts.connection.view.change')}</Button>
        <Button variant="outline" className="text-destructive hover:text-destructive" loading={cutting} onClick={cut}>{t('settings.alerts.connection.view.cut')}</Button>
      </div>
    </div>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 font-medium break-words">{children}</dd>
    </div>
  )
}

/** Right after connecting: the message is out, and its link has not been tried. */
function Fresh({ address, onSeen }: { address: string; onSeen: () => void }) {
  const { t } = useTranslation()
  const [stuck, setStuck] = useState(false)
  return (
    <section role="status" className="space-y-3 rounded-xl bg-primary/10 p-4">
      <div>
        <h3 className="text-body font-semibold">{t('settings.alerts.connection.open.title')}</h3>
        <p className="mt-1 text-body">{address ? t('settings.alerts.connection.open.body') : t('settings.alerts.connection.open.bodyNoLink')}</p>
      </div>
      {stuck && <OpenHelp address={address} />}
      <div className="flex flex-wrap gap-2">
        <Button onClick={onSeen}>{address ? t('settings.alerts.connection.open.works') : t('settings.alerts.connection.open.arrived')}</Button>
        {address && !stuck && <Button variant="outline" onClick={() => setStuck(true)}>{t('settings.alerts.connection.open.fails')}</Button>}
      </div>
    </section>
  )
}

type Changed = Pick<Connected, 'off' | 'lang' | 'done_after_min' | 'base_url'>

/** What is told and in what words. A switch shows its new place at once; the answers are awaited behind it. */
function Settings({ connection, cluster, onAnswer, onFailed }: {
  connection: Connected
  cluster: boolean
  onAnswer: (connection: AlertConnection) => void
  onFailed: (err: unknown) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const [ahead, setAhead] = useState<Partial<Changed>>({})
  const { off, lang, done_after_min: after } = { ...connection, ...ahead }

  // One change after the other, in the order they were made: each has the
  // whole list of what is off in it, and the last one must be the last to
  // arrive.
  const queue = useRef(Promise.resolve())
  const waiting = useRef(0)
  const change = (patch: AlertConnectionPatch) => {
    setAhead((now) => ({ ...now, ...patch }))
    waiting.current += 1
    queue.current = queue.current.then(async () => {
      try {
        const answer = await api.patchAlertConnection(patch)
        waiting.current -= 1
        if (waiting.current > 0) return
        onAnswer(answer)
        setAhead({})
      } catch (err) {
        waiting.current -= 1
        setAhead({})
        onFailed(err)
      }
    })
  }

  return (
    <>
      <section className="space-y-2">
        <div>
          <h3 className="text-body font-semibold">{t('settings.alerts.connection.kinds.title')}</h3>
          <p className="mt-0.5 text-caption text-muted-foreground">{t('settings.alerts.connection.kinds.note')}</p>
        </div>
        <ul>
          {kindGroups(cluster, t).map((group) => {
            const sent = isSent(off, group)
            return (
              <li key={group.id}>
                <SwitchRow label={group.label} note={group.note} checked={sent} onChange={(on) => change({ off: offWith(off, group, on) })} />
                {group.id === 'sessionDone' && sent && (
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-2 pb-2">
                    <span className="text-caption text-muted-foreground">{t('settings.alerts.connection.kinds.doneAfter')}</span>
                    <ChoiceStrip
                      label={t('settings.alerts.connection.kinds.doneAfter')}
                      value={doneAfter(after)}
                      options={DONE_AFTER.map((minutes) => ({ value: minutes, label: t('settings.alerts.connection.kinds.minutes', { count: minutes }) }))}
                      onChange={(minutes) => change({ done_after_min: minutes })}
                    />
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      </section>

      <section className="space-y-4">
        <h3 className="text-body font-semibold">{t('settings.alerts.connection.message.title')}</h3>
        <div className="space-y-1.5">
          <p id={`${id}-lang`} className="text-body font-medium">{t('settings.alerts.connection.message.language')}</p>
          <ChoiceStrip
            label={t('settings.alerts.connection.message.language')}
            value={lang}
            options={[{ value: 'ko', label: '한국어' }, { value: 'en', label: 'English' }]}
            onChange={(value) => change({ lang: value })}
          />
        </div>
        <Address connection={connection} onAnswer={onAnswer} />
      </section>
    </>
  )
}

function Address({ connection, onAnswer }: { connection: Connected; onAnswer: (connection: AlertConnection) => void }) {
  const { t } = useTranslation()
  const id = useId()
  const [address, setAddress] = useState(connection.base_url)
  const [saving, setSaving] = useState(false)
  const [problem, setProblem] = useState('')
  const changed = address.trim() !== connection.base_url
  const hint = !address.trim() ? t('settings.alerts.connection.send.addressEmpty') : onlyHere(address) ? t('settings.alerts.connection.send.addressOnlyHere') : ''

  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (!changed) return
    setSaving(true)
    setProblem('')
    try {
      const answer = await api.patchAlertConnection({ base_url: address.trim() })
      // As it was taken: without the slash at its end, which can make it the
      // address there was before.
      setAddress(connectedOf(answer)?.base_url ?? '')
      onAnswer(answer)
    } catch (err) {
      setProblem(refusal(err, connection, t).text)
    } finally {
      setSaving(false)
    }
  }

  return (
    <form onSubmit={save} className="max-w-md space-y-1.5">
      <Label htmlFor={`${id}-address`} className="text-body">{t('settings.alerts.connection.send.address')}</Label>
      <div className="flex gap-2">
        <Input
          id={`${id}-address`}
          inputMode="url"
          value={address}
          onChange={(e) => { setAddress(e.target.value); setProblem('') }}
          placeholder="https://192.0.2.10:3628"
          autoCapitalize="none"
          spellCheck={false}
          aria-invalid={!!problem || undefined}
          aria-describedby={problem || hint ? `${id}-address-note` : undefined}
        />
        {changed && <Button type="submit" loading={saving}>{t('common.save')}</Button>}
      </div>
      {problem
        ? <p id={`${id}-address-note`} role="alert" className="text-caption text-destructive">{problem}</p>
        : hint && <p id={`${id}-address-note`} className="text-caption text-muted-foreground">{hint}</p>}
    </form>
  )
}
