import { useCallback, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { ArrowUpRight, Loader2 } from 'lucide-react'
import { SecretInput } from '@/components/SecretInput'
import { Button } from '@/components/ui/button'
import { ChoiceStrip } from '@/components/ui/choice-strip'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { api } from '@/lib/api'
import type { AlertChannelKind, AlertConnection, AlertConnectionInput, TelegramChats } from '@/types/api'
import { doneAfter, onlyHere, panelAddress, refusal, serviceName, type Connected, type Refusal } from './connectionText'
import { MessageExample } from './MessageExample'
import { Steps } from './Steps'
import { useChatSearch } from './useChatSearch'

interface SetupProps {
  /** The connection this one takes the place of; null for the first. */
  current: Connected | null
  /** The server that will send, for what goes wrong on its side. */
  sender: string
  onConnected: (connection: AlertConnection) => void
}

const KINDS: AlertChannelKind[] = ['telegram', 'discord', 'webhook']

/** Connecting: the service, then its few steps. Nothing is saved before the last one, in which a message has gone out. */
export function ConnectionSetup({ onCancel, ...props }: SetupProps & { onCancel?: () => void }) {
  const { t } = useTranslation()
  const [kind, setKind] = useState<AlertChannelKind>(props.current?.kind ?? 'telegram')
  return (
    <div className="space-y-5">
      <ChoiceStrip
        label={t('settings.alerts.connection.service')}
        value={kind}
        options={KINDS.map((value) => ({ value, label: serviceName(value, t) }))}
        onChange={setKind}
      />
      {kind === 'telegram' ? <TelegramSetup {...props} /> : <WebhookSetup key={kind} kind={kind} {...props} />}
      {onCancel && <Button variant="outline" onClick={onCancel}>{t('common.cancel')}</Button>}
    </div>
  )
}

/** Sends the message a connection is made with. A refusal says where in the form it is put right. */
function useConnect(kind: AlertChannelKind, { current, sender, onConnected }: SetupProps) {
  const { t, i18n } = useTranslation()
  const [sending, setSending] = useState(false)
  const [refused, setRefused] = useState<Refusal | null>(null)

  const connect = async (to: Partial<AlertConnectionInput>) => {
    setSending(true)
    setRefused(null)
    try {
      onConnected(await api.putAlertConnection({
        kind, bot_token: '', chat_id: '', chat_title: '', url: '', base_url: '',
        // What was chosen for the connection before goes on for this one.
        lang: current?.lang ?? (i18n.language.startsWith('ko') ? 'ko' : 'en'),
        off: current?.off ?? [],
        done_after_min: doneAfter(current?.done_after_min),
        ...to,
      }))
    } catch (err) {
      setRefused(refusal(err, { kind, sender }, t))
    } finally {
      setSending(false)
    }
  }
  return { sending, refused, setRefused, connect }
}

// -------------------------------------------------------------- Telegram --

type Chat = TelegramChats['chats'][number]

function TelegramSetup(props: SetupProps) {
  const { current, sender } = props
  const { t } = useTranslation()
  const { sending, refused, setRefused, connect } = useConnect('telegram', props)
  const id = useId()
  const [typed, setTyped] = useState('')
  // The checked token ('' for the saved one) and its bot, null before that.
  const [bot, setBot] = useState<{ token: string; name: string } | null>(null)
  const [checking, setChecking] = useState(false)
  const [missing, setMissing] = useState(false)
  const [found, setFound] = useState<Chat[]>([])
  const [byId, setById] = useState(false)
  const [chat, setChat] = useState<Pick<Chat, 'id' | 'title'> | null>(null)
  const saved = current?.kind === 'telegram' ? current.secret_tail : ''

  const refuse = useCallback((err: unknown) => {
    const why = refusal(err, { kind: 'telegram', sender }, t)
    // The bot is there, and only its chats cannot be listed.
    if (why.reason === 'busy') setById(true)
    setRefused(why)
    return why
  }, [sender, setRefused, t])

  // The only one there is needs no choosing.
  const find = useCallback((chats: Chat[]) => {
    setFound(chats)
    if (chats.length === 1) setChat(chats[0])
  }, [])

  const { tired, again } = useChatSearch({
    token: bot?.token ?? '',
    looking: bot !== null && chat === null && found.length === 0 && !byId && refused === null,
    onFound: find,
    onRefused: refuse,
  })

  const check = async (token: string) => {
    setChecking(true)
    setRefused(null)
    try {
      const answer = await api.findTelegramChats(token)
      setBot({ token, name: answer.bot })
      find(answer.chats)
    } catch (err) {
      const why = refuse(err)
      if (why.reason === 'busy') setBot({ token, name: why.bot })
    } finally {
      setChecking(false)
    }
  }

  const submitToken = (e: FormEvent) => {
    e.preventDefault()
    const token = typed.trim()
    setMissing(token === '')
    if (token) void check(token)
    else document.getElementById(`${id}-token`)?.focus()
  }

  const changeToken = () => {
    setBot(null)
    changeChat()
  }
  const changeChat = () => {
    setChat(null)
    setFound([])
    setRefused(null)
    again()
  }

  const send = async (address: string) => {
    if (!bot || !chat) return
    await connect({ bot_token: bot.token, chat_id: chat.id, chat_title: chat.title, base_url: address })
  }

  // A refusal opens the step it is about again, with what was entered there.
  const step = bot === null || refused?.at === 'secret' ? 1 : chat === null || refused?.at === 'chat' ? 2 : 3
  const tokenProblem = missing ? t('settings.alerts.connection.token.missing') : refused && step === 1 ? refused.text : ''

  return (
    <Steps
      steps={[
        {
          title: t('settings.alerts.connection.token.step'),
          state: step === 1 ? 'open' : 'done',
          outcome: bot?.name ? t('settings.alerts.connection.token.bot', { name: bot.name }) : t('settings.alerts.connection.token.label'),
          onChange: changeToken,
          body: (
            <form onSubmit={submitToken} className="space-y-3">
              <p className="text-body text-muted-foreground">
                <Trans
                  i18nKey="settings.alerts.connection.token.help"
                  components={{ bot: <a href="https://t.me/BotFather" target="_blank" rel="noopener noreferrer" className="font-medium text-primary underline underline-offset-2" /> }}
                />
              </p>
              <Field id={`${id}-token`} label={t('settings.alerts.connection.token.label')} problem={tokenProblem}>
                <div className="flex gap-2">
                  <div className="min-w-0 flex-1">
                    <SecretInput
                      id={`${id}-token`}
                      value={typed}
                      onChange={(e) => { setTyped(e.target.value); setMissing(false) }}
                      placeholder="123456789:ABC-DEF…"
                      showLabel={t('settings.alerts.connection.showSecret')}
                      hideLabel={t('settings.alerts.connection.hideSecret')}
                      aria-invalid={!!tokenProblem || undefined}
                      aria-describedby={tokenProblem ? `${id}-token-problem` : undefined}
                    />
                  </div>
                  <Button type="submit" loading={checking}>{t('settings.alerts.connection.check')}</Button>
                </div>
              </Field>
              {saved && (
                <Button type="button" variant="outline" disabled={checking} onClick={() => { setMissing(false); void check('') }}>
                  {t('settings.alerts.connection.token.keep', { tail: saved })}
                </Button>
              )}
            </form>
          ),
        },
        {
          title: t('settings.alerts.connection.chat.step'),
          state: step === 2 ? 'open' : step > 2 ? 'done' : 'later',
          outcome: t('settings.alerts.connection.chat.chosen', { name: chat?.title || chat?.id || '' }),
          onChange: changeChat,
          body: (
            <ChatStep
              bot={bot?.name ?? ''}
              found={found}
              byId={byId}
              tired={tired}
              problem={refused && step === 2 ? refused.text : ''}
              onChoose={(chosen) => { setRefused(null); setChat(chosen) }}
              onById={(value) => { setRefused(null); setChat(null); setById(value) }}
              onLook={changeChat}
            />
          ),
        },
        {
          title: t('settings.alerts.connection.send.step'),
          state: step === 3 ? 'open' : 'later',
          body: <SendStep current={current} refused={refused} sending={sending} onSend={send} />,
        },
      ]}
    />
  )
}

function ChatStep({ bot, found, byId, tired, problem, onChoose, onById, onLook }: {
  bot: string
  found: Chat[]
  byId: boolean
  tired: boolean
  problem: string
  onChoose: (chat: Pick<Chat, 'id' | 'title'>) => void
  onById: (byId: boolean) => void
  onLook: () => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const [typed, setTyped] = useState('')
  const [missing, setMissing] = useState(false)

  if (byId) {
    const wrong = missing ? t('settings.alerts.connection.chat.idMissing') : problem
    const submit = (e: FormEvent) => {
      e.preventDefault()
      const value = typed.trim()
      setMissing(value === '')
      if (value) onChoose({ id: value, title: '' })
      else document.getElementById(`${id}-id`)?.focus()
    }
    return (
      <form onSubmit={submit} className="space-y-3">
        <Field id={`${id}-id`} label={t('settings.alerts.connection.chat.id')} problem={wrong}>
          <Input
            id={`${id}-id`}
            value={typed}
            onChange={(e) => { setTyped(e.target.value); setMissing(false) }}
            placeholder="-1001234567890"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            aria-invalid={!!wrong || undefined}
            aria-describedby={wrong ? `${id}-id-problem` : undefined}
          />
        </Field>
        <div className="flex flex-wrap gap-2">
          <Button type="submit">{t('settings.alerts.connection.chat.use')}</Button>
          <Button type="button" variant="outline" onClick={() => onById(false)}>{t('settings.alerts.connection.chat.search')}</Button>
        </div>
      </form>
    )
  }

  const type = (chat: Chat) => {
    switch (chat.type) {
      case 'private': return t('settings.alerts.connection.chat.private')
      case 'channel': return t('settings.alerts.connection.chat.channel')
      default: return t('settings.alerts.connection.chat.group')
    }
  }
  return (
    <div className="space-y-3">
      <p className="text-body text-muted-foreground">{t('settings.alerts.connection.chat.help')}</p>
      {bot && (
        <Button asChild variant="weak">
          <a href={`https://t.me/${encodeURIComponent(bot)}`} target="_blank" rel="noopener noreferrer">
            {t('settings.alerts.connection.chat.open')}
            <ArrowUpRight aria-hidden="true" />
          </a>
        </Button>
      )}
      {problem && <p role="alert" className="text-body text-destructive">{problem}</p>}
      {found.length > 0 ? (
        <div className="space-y-2">
          <p id={`${id}-chats`} className="text-caption font-medium text-muted-foreground">{t('settings.alerts.connection.chat.choose')}</p>
          <ul aria-labelledby={`${id}-chats`} className="space-y-2">
            {found.map((chat) => (
              <li key={chat.id}>
                <button
                  type="button"
                  onClick={() => onChoose(chat)}
                  className="flex min-h-11 w-full items-center justify-between gap-3 rounded-xl bg-secondary/50 px-4 py-2 text-left outline-none transition-colors hover:bg-secondary focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <span className="min-w-0 text-body font-medium break-words">{chat.title || chat.id}</span>
                  <span className="shrink-0 text-caption text-muted-foreground">{type(chat)}</span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      ) : problem || tired ? (
        <>
          {tired && !problem && <p role="status" className="text-body">{t('settings.alerts.connection.chat.notFound')}</p>}
          <Button variant="outline" onClick={onLook}>{t('settings.alerts.connection.chat.look')}</Button>
        </>
      ) : (
        <p role="status" className="flex items-center gap-2 text-body">
          <Loader2 aria-hidden="true" className="size-4 shrink-0 text-muted-foreground motion-safe:animate-spin" />
          {t('settings.alerts.connection.chat.waiting')}
        </p>
      )}
      <Button variant="link" className="h-auto min-h-9 px-0" onClick={() => onById(true)}>{t('settings.alerts.connection.chat.byId')}</Button>
    </div>
  )
}

// ----------------------------------------------- Discord, and any webhook --

function WebhookSetup({ kind, ...props }: SetupProps & { kind: 'discord' | 'webhook' }) {
  const { current } = props
  const { t } = useTranslation()
  const { sending, refused, setRefused, connect } = useConnect(kind, props)
  const id = useId()
  const [url, setUrl] = useState('')
  const [missing, setMissing] = useState(false)
  const saved = current?.kind === kind ? current.secret_tail : ''
  const discord = kind === 'discord'
  const problem = missing ? t('settings.alerts.connection.url.missing') : refused?.at === 'secret' ? refused.text : ''

  const send = async (address: string) => {
    if (!url.trim() && !saved) {
      setMissing(true)
      document.getElementById(`${id}-url`)?.focus()
      return
    }
    await connect({ url: url.trim(), base_url: address })
  }

  return (
    <Steps
      steps={[
        {
          title: discord ? t('settings.alerts.connection.url.discordStep') : t('settings.alerts.connection.url.webhookStep'),
          state: 'open',
          body: (
            <>
              <p className="text-body text-muted-foreground">
                {discord ? t('settings.alerts.connection.url.discordHelp') : t('settings.alerts.connection.url.webhookHelp')}
              </p>
              <Field
                id={`${id}-url`}
                label={t('settings.alerts.connection.url.label')}
                problem={problem}
                hint={saved ? t('settings.alerts.connection.url.keep', { tail: saved }) : ''}
              >
                {/* Whoever has the address can write there: it is a secret, and hidden like one. */}
                <SecretInput
                  id={`${id}-url`}
                  inputMode="url"
                  value={url}
                  onChange={(e) => { setUrl(e.target.value); setMissing(false); if (refused?.at === 'secret') setRefused(null) }}
                  placeholder={discord ? 'https://discord.com/api/webhooks/…' : 'https://example.com/hook'}
                  showLabel={t('settings.alerts.connection.showSecret')}
                  hideLabel={t('settings.alerts.connection.hideSecret')}
                  aria-invalid={!!problem || undefined}
                  aria-describedby={problem || saved ? `${id}-url-${problem ? 'problem' : 'hint'}` : undefined}
                />
              </Field>
            </>
          ),
        },
        {
          title: t('settings.alerts.connection.send.step'),
          state: 'open',
          body: <SendStep current={current} refused={refused} sending={sending} onSend={send} />,
        },
      ]}
    />
  )
}

// ------------------------------------------------------- the last step, and parts --

function SendStep({ current, refused, sending, onSend }: {
  current: Connected | null
  refused: Refusal | null
  sending: boolean
  onSend: (address: string) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const [address, setAddress] = useState(() => current?.base_url ?? panelAddress(api.serverUrl, window.location.origin))
  const problem = refused?.at === 'address' ? refused.text : ''
  const hint = !address.trim() ? t('settings.alerts.connection.send.addressEmpty') : onlyHere(address) ? t('settings.alerts.connection.send.addressOnlyHere') : ''
  return (
    <form onSubmit={(e) => { e.preventDefault(); onSend(address.trim()) }} className="space-y-4">
      <MessageExample lang={current?.lang} />
      <Field id={`${id}-address`} label={t('settings.alerts.connection.send.address')} problem={problem} hint={hint}>
        <Input
          id={`${id}-address`}
          inputMode="url"
          value={address}
          onChange={(e) => setAddress(e.target.value)}
          placeholder="https://192.0.2.10:3628"
          autoCapitalize="none"
          spellCheck={false}
          aria-invalid={!!problem || undefined}
          aria-describedby={problem || hint ? `${id}-address-${problem ? 'problem' : 'hint'}` : undefined}
        />
      </Field>
      <div className="space-y-2">
        <Button type="submit" loading={sending}>{t('settings.alerts.connection.send.button')}</Button>
        {refused?.at === 'send'
          ? <p role="alert" className="text-body text-destructive">{refused.text}</p>
          : <p className="text-caption text-muted-foreground">{t('settings.alerts.connection.send.hint')}</p>}
      </div>
    </form>
  )
}

/** A field under its label, and under it what is wrong with what is in it, or else a word on it. */
function Field({ id, label, problem, hint, children }: { id: string; label: string; problem: string; hint?: string; children: ReactNode }) {
  return (
    <div className="max-w-md space-y-1.5">
      <Label htmlFor={id} className="text-body">{label}</Label>
      {children}
      {problem
        ? <p id={`${id}-problem`} role="alert" className="text-caption text-destructive">{problem}</p>
        : hint && <p id={`${id}-hint`} className="text-caption text-muted-foreground">{hint}</p>}
    </div>
  )
}
