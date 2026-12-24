import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronDown } from 'lucide-react'
import { LoadingBlock } from '@/components/LoadingBlock'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import { ChannelsSection } from './ChannelsSection'
import { HistorySection } from './HistorySection'
import { RulesSection } from './RulesSection'
import { useReadList } from './useReadList'

const readRules = () => api.getAlertRules()
const readChannels = () => api.getAlertChannels()

/**
 * What an operator watches beyond the panel's own alerts: rules, where they
 * send, and what they sent. One server's, each judging with its own, and
 * nothing the connection above them knows of: their history said "no alerts"
 * beside a Telegram that had just delivered one.
 */
export function OwnRules() {
  const { t } = useTranslation()
  const rules = useReadList(readRules)
  const channels = useReadList(readChannels)
  const [making, setMaking] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)

  // A list that could not be read may hold something: it is drawn, with its retry.
  const none = rules.loaded && channels.loaded && rules.items.length === 0 && channels.items.length === 0

  return (
    <section aria-label={t('settings.alerts.own.title')} className="space-y-6 rounded-2xl bg-card p-4 md:p-6">
      <div>
        <h2 className="text-heading font-semibold">{t('settings.alerts.own.title')}</h2>
        <p className="mt-1 text-body text-muted-foreground">
          {t('settings.alerts.own.scope')}{none && !making && ` ${t('settings.alerts.own.empty')}`}
        </p>
      </div>
      {!rules.asked || !channels.asked ? (
        <LoadingBlock shape="lines" count={2} />
      ) : none && !making ? (
        <Button variant="outline" onClick={() => setMaking(true)}>{t('settings.alerts.own.make')}</Button>
      ) : (
        <>
          {/* A rule needs somewhere to send, so without any rule or channel
              the channel comes first and the rule's form opens after it. */}
          {!none && <RulesSection rules={rules} channels={channels} startOpen={making} />}
          <ChannelsSection channels={channels} startOpen={making && channels.items.length === 0} />
          {!none && (
            <details className="group border-t border-border pt-1" onToggle={(e) => setHistoryOpen(e.currentTarget.open)}>
              <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md text-body font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring">
                {t('settings.alerts.own.history')}
                <ChevronDown aria-hidden="true" className="size-4 text-muted-foreground group-open:rotate-180" />
              </summary>
              {historyOpen && <HistorySection />}
            </details>
          )}
        </>
      )}
    </section>
  )
}
