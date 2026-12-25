import { useEffect, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { QRCodeSVG } from 'qrcode.react'
import { ChevronDown, Copy, Smartphone } from 'lucide-react'
import { api, type ApiError } from '@/lib/api'
import { digits } from '@/lib/password'
import { useMediaQuery } from '@/hooks/useMediaQuery'
import { copyText } from '@/lib/utils'
import { FormField } from '@/components/FormField'
import { ListLoadState } from '@/components/ListLoadState'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'

/**
 * The key into an authenticator app, then a code out of it. The panel's page
 * is often open on the very phone the app is on, and that cannot scan its own
 * screen: there the key goes over by a link or a copy, and the picture is for
 * another device.
 */
export function TwoFactorSetup({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { t } = useTranslation()
  const touch = useMediaQuery('(pointer: coarse)')
  const [made, setMade] = useState<{ secret: string; url: string } | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let live = true
    api.setup2FA().then((d) => { if (live) setMade(d) }, (err: unknown) => { if (live) setFailed(err instanceof Error ? err.message : String(err)) })
    return () => { live = false }
  }, [attempt])

  const fail = (message: string) => {
    setError(message)
    document.getElementById('totp-code')?.focus()
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!made) return
    setError('')
    if (code.length !== 6) { fail(t('settings.invalidCode')); return }
    setBusy(true)
    try {
      await api.verify2FA(made.secret, code)
      onDone()
    } catch (err: unknown) {
      if ((err as ApiError | undefined)?.code === 'INVALID_TOTP') fail(t('settings.twoFACodeInvalid'))
      else fail(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }
  const copyKey = async () => {
    if (made && await copyText(made.secret)) toast.success(t('settings.account.keyCopied'))
    else toast.error(t('settings.account.keyCopyFailed'))
  }

  const picture = made && <div className="w-fit rounded-xl bg-white p-4"><QRCodeSVG value={made.url} size={200} title={t('settings.account.qr')} /></div>
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{t('settings.enable2FA')}</DialogTitle>
            <DialogDescription>{touch ? t('settings.account.setupTouch') : t('settings.scanQR')}</DialogDescription>
          </DialogHeader>
          {!made ? (
            <ListLoadState loading={!failed} error={failed} errorTitle={t('settings.twoFASetupFailed')} onRetry={() => { setFailed(null); setAttempt((n) => n + 1) }} skeletonCount={2} />
          ) : (
            <>
              {touch && <Button asChild variant="outline"><a href={made.url}><Smartphone />{t('settings.account.addHere')}</a></Button>}
              {!touch && picture}
              <div className="flex items-center gap-2">
                <code aria-label={t('settings.secretKey')} className="min-w-0 flex-1 select-all break-all rounded-lg bg-secondary/50 px-3 py-2 font-mono text-body">{made.secret}</code>
                <Button type="button" variant="outline" onClick={copyKey}><Copy />{t('settings.account.copyKey')}</Button>
              </div>
              {touch && (
                <details className="group">
                  <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md text-body font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring">
                    {t('settings.account.scanOther')}
                    <ChevronDown aria-hidden="true" className="size-4 text-muted-foreground group-open:rotate-180" />
                  </summary>
                  {picture}
                </details>
              )}
              <FormField id="totp-code" label={t('settings.verificationCode')} inputMode="numeric" autoComplete="one-time-code" required autoFocus={!touch}
                hint={t('settings.account.codeHint')} value={code} onChange={(e) => setCode(digits(e.target.value))} error={error || undefined} />
            </>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>{t('common.cancel')}</Button>
            <Button type="submit" loading={busy} disabled={!made}>{t('settings.account.turnOn')}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
