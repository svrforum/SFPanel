import { useState, useRef, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api } from '@/lib/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Bug } from 'lucide-react'
import AuthShell, { AuthErrorBanner, AUTH_INPUT_CLASS, AUTH_SUBMIT_CLASS } from '@/components/AuthShell'

const EXAMPLES = [
  'https://192.168.1.100:3628',
  'https://myserver.example.com:3628',
  'http://10.0.0.5:3628',
]

const isTauri = '__TAURI_INTERNALS__' in window

export default function Connect() {
  const navigate = useNavigate()
  const { t, i18n } = useTranslation()
  const [url, setUrl] = useState(localStorage.getItem('sfpanel_server_url') || '')
  const [error, setError] = useState('')
  const [badUrl, setBadUrl] = useState(false)
  const [loading, setLoading] = useState(false)
  const [showDiag, setShowDiag] = useState(false)
  const [diagLog, setDiagLog] = useState<string[]>([])
  const logRef = useRef<HTMLDivElement>(null)

  const addLog = (msg: string) => {
    setDiagLog((prev) => {
      const next = [...prev, `[${new Date().toLocaleTimeString(i18n.language)}] ${msg}`]
      setTimeout(() => { if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight }, 0)
      return next
    })
  }

  const getServerUrl = (): string | null => {
    const serverUrl = url.trim().replace(/\/+$/, '')
    try {
      const parsed = new URL(serverUrl)
      if (!['http:', 'https:'].includes(parsed.protocol)) {
        setError(t('connect.invalidUrl'))
        setBadUrl(true)
        return null
      }
      return parsed.origin
    } catch {
      setError(t('connect.invalidUrl'))
      setBadUrl(true)
      return null
    }
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    setError('')
    setBadUrl(false)
    const serverUrl = getServerUrl()
    if (!serverUrl) return

    setLoading(true)
    try {
      const res = await fetch(`${serverUrl}/api/v1/health`, {
        signal: AbortSignal.timeout(5000),
      })
      const json = await res.json()
      if (!json.success) throw new Error('not an SFPanel health answer')

      api.setServerUrl(serverUrl)
      navigate('/login', { replace: true })
    } catch (err) {
      // What to do, not the browser's "Failed to fetch": the diagnostic
      // below the form runs the same request and logs the raw cause.
      setError(err instanceof DOMException && err.name === 'TimeoutError'
        ? t('common.requestTimeout')
        : t('connect.connectionFailed'))
    } finally {
      setLoading(false)
    }
  }

  const runDiagnostic = async () => {
    setShowDiag(true)
    setDiagLog([])
    const serverUrl = getServerUrl()
    if (!serverUrl) {
      addLog(t('connect.diagInvalidUrl'))
      return
    }

    addLog(t('connect.diagEnv', { env: isTauri ? 'Tauri' : 'Web' }))
    addLog(t('connect.diagTarget', { url: serverUrl }))

    addLog(t('connect.diagHealthCheck'))
    try {
      addLog(t('connect.diagRequesting', { url: `${serverUrl}/api/v1/health` }))
      const res = await fetch(`${serverUrl}/api/v1/health`, {
        signal: AbortSignal.timeout(5000),
      })
      addLog(t('connect.diagResponse', { status: res.status, statusText: res.statusText }))
      const text = await res.text()
      addLog(t('connect.diagBody', { body: text.substring(0, 200) }))
      try {
        const json = JSON.parse(text)
        if (json.success) {
          addLog(t('connect.diagSuccess'))
        } else {
          addLog(t('connect.diagServerError', { error: JSON.stringify(json) }))
        }
      } catch {
        addLog(t('connect.diagJsonError'))
      }
    } catch (err) {
      const msg = err instanceof Error ? `${err.name}: ${err.message}` : String(err)
      addLog(t('connect.diagFetchError', { error: msg }))

      if (msg.includes('Failed to fetch') || msg.includes('NetworkError')) {
        addLog(t('connect.diagHintCors'))
        addLog(t('connect.diagHintVersion'))
      } else if (msg.includes('TimeoutError') || msg.includes('timed out')) {
        addLog(t('connect.diagHintTimeout'))
        addLog(t('connect.diagHintAddress'))
      } else if (msg.includes('not allowed')) {
        addLog(t('connect.diagHintScope'))
        addLog(t('connect.diagHintUpdate'))
      }
    }

    addLog(t('connect.diagDone'))
  }

  return (
    <AuthShell
      title={t('connect.title')}
      subtitle={t('connect.subtitle')}
      below={showDiag ? (
        <div className="mt-4 bg-card rounded-2xl card-shadow p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-body font-semibold">{t('connect.diagTitle')}</span>
            <button
              type="button"
              onClick={() => { setShowDiag(false); setDiagLog([]) }}
              className="text-caption text-muted-foreground hover:text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
            >
              {t('common.close')}
            </button>
          </div>
          {/* A log that scrolls: it takes focus so a keyboard can scroll it. */}
          <div
            ref={logRef}
            tabIndex={0}
            role="log"
            aria-label={t('connect.diagTitle')}
            className="bg-secondary/50 rounded-xl p-3 max-h-60 overflow-y-auto font-mono text-caption leading-5 space-y-0.5 outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            {diagLog.length === 0 ? (
              <p className="text-muted-foreground">{t('connect.diagEmpty')}</p>
            ) : (
              diagLog.map((line, i) => (
                <p key={i} className={line.includes('❌') ? 'text-destructive' : line.includes('✅') ? 'text-success' : ''}>
                  {line}
                </p>
              ))
            )}
          </div>
        </div>
      ) : undefined}
    >
      <form onSubmit={handleSubmit} className="space-y-5">
        <AuthErrorBanner id="auth-error" error={error} />

        <div className="space-y-2">
          <Label htmlFor="server-url" className="text-xs font-medium text-muted-foreground">
            {t('connect.serverUrl')}
          </Label>
          <Input
            id="server-url"
            type="url"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder="https://192.168.1.100:3628"
            autoComplete="url"
            aria-invalid={badUrl || undefined}
            aria-describedby={badUrl ? 'auth-error' : undefined}
            required
            autoFocus
            className={AUTH_INPUT_CLASS}
          />
          <div className="space-y-1 pt-1">
            <p className="text-caption text-muted-foreground">{t('connect.examples')}</p>
            <div className="flex flex-wrap gap-1.5">
              {EXAMPLES.map((example) => (
                <button
                  key={example}
                  type="button"
                  onClick={() => setUrl(example)}
                  className="text-caption px-2 py-0.5 rounded-full bg-secondary/80 text-muted-foreground hover:text-foreground hover:bg-secondary transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                >
                  {example}
                </button>
              ))}
            </div>
          </div>
        </div>

        <Button
          type="submit"
          className={AUTH_SUBMIT_CLASS}
          disabled={loading}
        >
          {loading ? t('connect.connecting') : t('connect.connect')}
        </Button>
      </form>

      <div className="mt-3 text-center">
        <button
          type="button"
          onClick={runDiagnostic}
          className="inline-flex items-center gap-1 text-caption text-muted-foreground hover:text-foreground transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
        >
          <Bug className="w-3 h-3" />
          {t('connect.diagnose')}
        </button>
      </div>
    </AuthShell>
  )
}
