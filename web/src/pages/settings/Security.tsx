import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Copy, Download, KeyRound, Loader2, MoreHorizontal, Smartphone, Trash2 } from 'lucide-react'
import { api, type ApiError } from '@/lib/api'
import { digits, passwordProblem } from '@/lib/password'
import { copyText, downloadBlob } from '@/lib/utils'
import { useConfirm } from '@/components/ConfirmDialog'
import { FormField } from '@/components/FormField'
import { ListLoadState } from '@/components/ListLoadState'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { TwoFactorSetup } from './TwoFactorSetup'

const said = (err: unknown) => (err instanceof Error ? err.message : String(err))
const codeOf = (err: unknown) => (err as ApiError | undefined)?.code

function Row({ title, state, children }: { title: string; state: ReactNode; children: ReactNode }) {
  return (
    <div className="flex items-center gap-3 px-4 py-4 md:px-6">
      <div className="min-w-0 flex-1">
        <h2 className="text-heading font-semibold">{title}</h2>
        <div className="mt-0.5 text-body text-muted-foreground">{state}</div>
      </div>
      <div className="flex shrink-0 items-center gap-1">{children}</div>
    </div>
  )
}

/** How the account is protected, a row each with its state: what is changed stands behind a press. */
export default function Security() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  // null until the server answers: a failed read used to show it as off, with
  // a button to turn it on, for an account that has it on.
  const [enabled, setEnabled] = useState<boolean | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)
  // The recovery codes left; null while unknown, which is not "none".
  const [left, setLeft] = useState<number | null>(null)
  const [open, setOpen] = useState<'setup' | 'disable' | 'password' | null>(null)
  const [codes, setCodes] = useState<string[] | null>(null)
  const [making, setMaking] = useState(false)

  const loadLeft = useCallback(() => {
    api.get2FARecoveryStatus().then((d) => setLeft(d.generated ? d.remaining : 0), () => setLeft(null))
  }, [])
  const load = useCallback(() => {
    api.get2FAStatus().then((d) => {
      setLoadError(null)
      setEnabled(d.enabled)
      if (d.enabled) loadLeft()
    }, (err: unknown) => setLoadError(said(err)))
  }, [loadLeft])
  useEffect(() => { load() }, [load])

  const makeCodes = async () => {
    setMaking(true)
    try {
      const made = await api.regenerate2FARecoveryCodes()
      setCodes(made.codes)
      setLeft(made.codes.length)
    } catch (err: unknown) {
      toast.error(t('settings.recoveryCodes.generateFailed'), { description: said(err) })
      loadLeft()
    } finally {
      setMaking(false)
    }
  }
  // A new set ends the one before: asked, and when it is not known whether there is one.
  const renewCodes = async () => {
    if (left !== 0 && !(await confirm({
      title: t('settings.recoveryCodes.regenerateConfirm'),
      description: t('settings.recoveryCodes.regenerateConfirmDesc'),
      confirmLabel: t('settings.recoveryCodes.regenerate'),
      danger: true,
    }))) return
    await makeCodes()
  }

  const state = enabled ? (
    left === 0 ? <span className="text-warning">{t('settings.account.noCodes')}</span>
      : left === null ? t('settings.account.on') : t('settings.account.onLeft', { count: left })
  ) : t('settings.account.off')

  return (
    <div className="mt-2 divide-y divide-border rounded-2xl bg-card">
      {enabled === null ? (
        <div className="p-4 md:p-6">
          <h2 className="mb-3 text-heading font-semibold">{t('settings.twoFA')}</h2>
          <ListLoadState loading={!loadError} error={loadError} errorTitle={t('settings.twoFALoadFailed')} onRetry={() => { setLoadError(null); load() }} skeletonCount={1} />
        </div>
      ) : (
        <Row title={t('settings.twoFA')} state={state}>
          {!enabled ? (
            <Button onClick={() => setOpen('setup')}>{t('settings.account.turnOn')}</Button>
          ) : (
            <>
              {left === 0 && <Button variant="outline" onClick={renewCodes} loading={making}>{t('settings.recoveryCodes.generate')}</Button>}
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon" aria-label={t('settings.account.more')}>{making ? <Loader2 className="animate-spin" /> : <MoreHorizontal />}</Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem onSelect={() => setOpen('setup')}><Smartphone />{t('settings.account.changeApp')}</DropdownMenuItem>
                  <DropdownMenuItem onSelect={renewCodes}><KeyRound />{t('settings.recoveryCodes.regenerate')}</DropdownMenuItem>
                  <DropdownMenuItem variant="destructive" onSelect={() => setOpen('disable')}><Trash2 />{t('settings.disable2FA')}</DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </>
          )}
        </Row>
      )}
      <Row title={t('settings.account.password')} state={t('settings.account.signsOut')}>
        <Button variant="outline" onClick={() => setOpen('password')}>{t('settings.account.change')}</Button>
      </Row>

      {/* Each is made afresh when opened: nothing typed or shown in one is there the next time. */}
      {open === 'setup' && (
        <TwoFactorSetup
          onClose={() => setOpen(null)}
          onDone={() => {
            const first = !enabled
            setOpen(null)
            setEnabled(true)
            toast.success(t('settings.twoFASuccess'))
            // Without them a lost phone is a lost account, so they come with it.
            if (first) void makeCodes()
            else loadLeft()
          }}
        />
      )}
      {open === 'disable' && <Disable onClose={() => setOpen(null)} onDone={() => { setOpen(null); setEnabled(false); setLeft(null) }} />}
      {open === 'password' && <ChangePassword onClose={() => setOpen(null)} />}
      {codes && <Codes codes={codes} onClose={() => setCodes(null)} />}
    </div>
  )
}

/** Shown once. It closes by its own button alone: an Escape would have lost them. */
function Codes({ codes, onClose }: { codes: string[]; onClose: () => void }) {
  const { t } = useTranslation()
  const text = codes.join('\n')
  const copy = async () => {
    if (await copyText(text)) toast.success(t('settings.recoveryCodes.copied'))
    else toast.error(t('settings.recoveryCodes.copyFailed'))
  }
  return (
    <Dialog open>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t('settings.recoveryCodes.save')}</DialogTitle>
          <DialogDescription>{t('settings.recoveryCodes.oneTimeWarning')}</DialogDescription>
        </DialogHeader>
        <ul aria-label={t('settings.recoveryCodes.title')} className="grid grid-cols-2 gap-2">
          {codes.map((code) => <li key={code} className="select-all rounded-lg bg-secondary/50 px-2 py-2 text-center font-mono text-body">{code}</li>)}
        </ul>
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" onClick={copy}><Copy />{t('settings.recoveryCodes.copyAll')}</Button>
          <Button type="button" variant="outline" onClick={() => downloadBlob(new Blob([text], { type: 'text/plain' }), 'sfpanel-recovery-codes.txt')}><Download />{t('settings.recoveryCodes.download')}</Button>
        </div>
        <DialogFooter><Button type="button" onClick={onClose}>{t('settings.recoveryCodes.saved')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// The server asks for the password and a current code: a session taken over
// must not be able to lower the account's guard.
function Disable({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { t } = useTranslation()
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState<{ field: 'password' | 'code'; message: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const fail = (field: 'password' | 'code', message: string) => {
    setError({ field, message })
    document.getElementById(`disable-2fa-${field}`)?.focus()
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setError(null)
    if (code.length !== 6) { fail('code', t('settings.invalidCode')); return }
    setBusy(true)
    try {
      await api.disable2FA(password, code)
      toast.success(t('settings.twoFADisabled'))
      onDone()
    } catch (err: unknown) {
      const which = codeOf(err)
      if (which === 'INVALID_PASSWORD') fail('password', t('settings.account.wrongPassword'))
      else if (which === 'INVALID_TOTP') fail('code', t('settings.twoFACodeInvalid'))
      else toast.error(t('settings.twoFADisableFailed'), { description: said(err) })
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{t('settings.disable2FA')}</DialogTitle>
            <DialogDescription>{t('settings.confirmDisable2FA')}</DialogDescription>
          </DialogHeader>
          <FormField id="disable-2fa-password" label={t('settings.currentPassword')} type="password" autoComplete="current-password" required autoFocus
            value={password} onChange={(e) => setPassword(e.target.value)} error={error?.field === 'password' ? error.message : undefined} />
          <FormField id="disable-2fa-code" label={t('settings.verificationCode')} inputMode="numeric" autoComplete="one-time-code" required
            value={code} onChange={(e) => setCode(digits(e.target.value))} error={error?.field === 'code' ? error.message : undefined} />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>{t('common.cancel')}</Button>
            <Button type="submit" variant="destructive" loading={busy}>{t('settings.disable2FA')}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function ChangePassword({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [error, setError] = useState<{ field: 'current' | 'new' | 'confirm'; message: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const fail = (field: 'current' | 'new' | 'confirm', message: string) => {
    setError({ field, message })
    document.getElementById(`${field}-password`)?.focus()
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setError(null)
    // In field order, so the first one wrong is the one that gets the focus.
    const problem = passwordProblem(next)
    if (problem) { fail('new', problem === 'short' ? t('settings.passwordMinLength') : t('settings.passwordTooLong')); return }
    if (next !== again) { fail('confirm', t('settings.passwordMismatch')); return }
    setBusy(true)
    try {
      await api.changePassword(current, next)
      toast.success(t('settings.passwordChanged'))
      onClose()
    } catch (err: unknown) {
      const which = codeOf(err)
      if (which === 'INVALID_PASSWORD') fail('current', t('settings.account.wrongPassword'))
      else if (which === 'WEAK_PASSWORD') fail('new', said(err))
      else toast.error(t('settings.passwordChangeFailed'), { description: said(err) })
    } finally {
      setBusy(false)
    }
  }
  const message = (field: string) => (error?.field === field ? error.message : undefined)
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{t('settings.changePassword')}</DialogTitle>
            <DialogDescription>{t('settings.account.signsOut')}</DialogDescription>
          </DialogHeader>
          <FormField id="current-password" label={t('settings.currentPassword')} type="password" autoComplete="current-password" required autoFocus
            value={current} onChange={(e) => setCurrent(e.target.value)} error={message('current')} />
          <FormField id="new-password" label={t('settings.newPassword')} type="password" autoComplete="new-password" required hint={t('settings.newPasswordHint')}
            value={next} onChange={(e) => setNext(e.target.value)} error={message('new')} />
          <FormField id="confirm-password" label={t('settings.confirmNewPassword')} type="password" autoComplete="new-password" required
            value={again} onChange={(e) => setAgain(e.target.value)} error={message('confirm')} />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>{t('common.cancel')}</Button>
            <Button type="submit" loading={busy}>{t('settings.changePassword')}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
