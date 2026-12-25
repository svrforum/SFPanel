import { useState, type FormEvent } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api, type ApiError } from '@/lib/api'
import { finishSignIn, signInFrom } from '@/lib/landing'
import { CopyBlock } from '@/components/CopyBlock'
import { digits } from '@/lib/password'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import AuthShell, { AuthErrorBanner, AUTH_INPUT_CLASS, AUTH_SUBMIT_CLASS } from '@/components/AuthShell'

export default function Login() {
  const navigate = useNavigate()
  const { state } = useLocation()
  const { t } = useTranslation()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [totpCode, setTotpCode] = useState('')
  const [showTotp, setShowTotp] = useState(false)
  const [useRecovery, setUseRecovery] = useState(false)
  const [recoveryCode, setRecoveryCode] = useState('')
  const [error, setError] = useState('')
  // Refused: the way back in is one command on the server, and there is no other page to read it on.
  const [stuck, setStuck] = useState(false)
  // Which fields the error is about (aria-invalid, and the banner as their
  // description), and whether it is a step rather than a failure.
  const [failed, setFailed] = useState<'credentials' | 'code' | null>(null)
  const [step, setStep] = useState(false)
  const [loading, setLoading] = useState(false)

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    setError('')
    setFailed(null)
    setStep(false)
    setLoading(true)

    try {
      const result = showTotp && useRecovery
        ? await api.login(username, password, undefined, recoveryCode)
        : await api.login(username, password, showTotp ? totpCode : undefined)
      api.setTokenPair(result.token, result.refresh_token ?? null)
      finishSignIn(navigate, signInFrom(state))
    } catch (err: unknown) {
      const failure = err instanceof Error ? (err as ApiError) : undefined
      const code = failure?.code
      const status = failure?.status
      const message = err instanceof Error ? err.message : t('common.error')
      // Prefer the structured err.code (repo convention: error code + frontend
      // translation). Message sniffing stays only as a fallback for servers
      // that predate the code contract.
      if (code === 'TOTP_REQUIRED' || (!code && /totp|2fa/i.test(message))) {
        setShowTotp(true)
        setStep(true)
        setError(t('login.totpRequired'))
      } else if (code === 'INVALID_TOTP') {
        setFailed('code')
        setError(t(useRecovery ? 'login.invalidRecoveryCode' : 'login.invalidTotp'))
      } else if (code === 'INVALID_CREDENTIALS') {
        setFailed('credentials')
        setStuck(true)
        setError(t('login.invalidCredentials'))
      } else if (code === 'RATE_LIMITED') {
        setStuck(true)
        setError(t('login.rateLimited'))
      } else if (!code && status) {
        // A proxy's own error page, not the panel's answer: "HTTP 502" alone
        // said nothing about where to look.
        setError(t('common.httpError', { status }))
      } else {
        setError(message)
      }
    } finally {
      setLoading(false)
    }
  }

  return (
    <AuthShell title={t('login.signIn')} subtitle={t('login.subtitle')}>
      <form onSubmit={handleSubmit} className="space-y-5">
        <AuthErrorBanner id="auth-error" error={error} tone={step ? 'info' : 'error'} />

        <div className="space-y-2">
          <Label htmlFor="username" className="text-caption font-medium text-muted-foreground">{t('login.username')}</Label>
          <Input
            id="username"
            type="text"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            autoComplete="username"
            aria-invalid={failed === 'credentials' || undefined}
            aria-describedby={failed === 'credentials' ? 'auth-error' : undefined}
            required
            autoFocus
            className={AUTH_INPUT_CLASS}
          />
        </div>

        <div className="space-y-2">
          <Label htmlFor="password" className="text-caption font-medium text-muted-foreground">{t('login.password')}</Label>
          <Input
            id="password"
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="current-password"
            aria-invalid={failed === 'credentials' || undefined}
            aria-describedby={failed === 'credentials' ? 'auth-error' : undefined}
            required
            className={AUTH_INPUT_CLASS}
          />
        </div>

        {showTotp && (
          <div className="space-y-2">
            {useRecovery ? (
              <>
                <Label htmlFor="recovery" className="text-caption font-medium text-muted-foreground">{t('login.recoveryCode')}</Label>
                <Input
                  id="recovery"
                  type="text"
                  value={recoveryCode}
                  onChange={(e) => setRecoveryCode(e.target.value)}
                  placeholder={t('login.recoveryCodePlaceholder')}
                  autoComplete="one-time-code"
                  spellCheck={false}
                  aria-invalid={failed === 'code' || undefined}
                  aria-describedby={failed === 'code' ? 'auth-error' : undefined}
                  autoFocus
                  className={`${AUTH_INPUT_CLASS} text-center font-mono tracking-[0.15em]`}
                />
              </>
            ) : (
              <>
                <Label htmlFor="totp" className="text-caption font-medium text-muted-foreground">{t('login.totpCode')}</Label>
                <Input
                  id="totp"
                  type="text"
                  value={totpCode}
                  onChange={(e) => setTotpCode(digits(e.target.value))}
                  placeholder="000000"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  aria-invalid={failed === 'code' || undefined}
                  aria-describedby={failed === 'code' ? 'auth-error' : undefined}
                  autoFocus
                  className={`${AUTH_INPUT_CLASS} text-center text-lg tracking-[0.3em]`}
                />
              </>
            )}
            <button
              type="button"
              onClick={() => setUseRecovery((v) => !v)}
              className="text-caption font-medium text-primary hover:underline outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
            >
              {useRecovery ? t('login.useAuthenticator') : t('login.useRecoveryCode')}
            </button>
          </div>
        )}

        <Button
          type="submit"
          className={AUTH_SUBMIT_CLASS}
          disabled={loading}
        >
          {loading ? t('login.signingIn') : t('login.signIn')}
        </Button>
        {stuck && (
          <div className="space-y-2">
            <p className="text-caption text-muted-foreground">{t('login.forgot')}</p>
            <CopyBlock text="sudo sfpanel reset-password" />
          </div>
        )}
      </form>
    </AuthShell>
  )
}
