import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '@/lib/api'
import { Button } from '@/components/ui/button'
import { ChoiceStrip } from '@/components/ui/choice-strip'
import { getThemePref, setThemePref, type ThemePref } from '@/lib/theme'

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <span className="min-w-0 break-words text-body">{label}</span>
      {children}
    </div>
  )
}

/** What this browser keeps for itself: the language and the theme, and in the desktop app its server. */
export default function General() {
  const { t, i18n } = useTranslation()
  const [theme, setTheme] = useState<ThemePref>(() => getThemePref())
  return (
    <section aria-labelledby="this-browser" className="mt-4 space-y-4 rounded-2xl bg-card p-4 md:p-6">
      <h2 id="this-browser" className="text-heading font-semibold">{t('settings.account.thisBrowser')}</h2>
      {api.isTauri && api.serverUrl && (
        <Row label={`${t('settings.connectedServer')} · ${api.serverUrl}`}>
          <Button
            variant="outline"
            onClick={() => {
              api.setServerUrl(null)
              api.clearToken()
              window.location.href = '/connect'
            }}
          >
            {t('settings.disconnectServer')}
          </Button>
        </Row>
      )}
      <Row label={t('settings.language')}>
        <ChoiceStrip
          label={t('settings.language')}
          value={i18n.language?.startsWith('ko') ? 'ko' : 'en'}
          onChange={(value) => { void i18n.changeLanguage(value) }}
          options={[{ value: 'ko', label: '한국어' }, { value: 'en', label: 'English' }]}
        />
      </Row>
      <Row label={t('settings.theme')}>
        <ChoiceStrip
          label={t('settings.theme')}
          value={theme}
          onChange={(value) => { setThemePref(value); setTheme(value) }}
          options={[
            { value: 'light', label: t('settings.themeLight') },
            { value: 'dark', label: t('settings.themeDark') },
            { value: 'system', label: t('settings.themeSystem') },
          ]}
        />
      </Row>
    </section>
  )
}
