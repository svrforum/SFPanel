import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Outlet, useLocation, useMatch, useOutletContext } from 'react-router-dom'
import { PageHeader } from '@/components/PageHeader'
import { PageActionsSlotContext } from '@/hooks/usePageActionsSlot'
import { useServerScope } from '@/hooks/useServerScope'
import { pageHead } from '@/lib/navigation'

/**
 * The frame around every page but Home, the terminal and the not-found page: a
 * route without a path (App.tsx) that draws the head the registry gives the
 * address, and the page under it. A page put inside it needs its entry in the
 * registry and nothing else. The frame stays while its pages change, so the
 * thumb slides to the tab pressed and the tab keeps the focus. The shell's
 * outlet context is handed on, as if this layer were not there.
 */
export default function Section() {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const { clusterEnabled, href } = useServerScope()
  const context = useOutletContext()
  const [slot, setSlot] = useState<HTMLElement | null>(null)
  const actions = useMemo(() => ({ slot, setSlot }), [slot])
  const head = pageHead(pathname, clusterEnabled)
  // On a phone an open stack is the page: its name and the way back are the head.
  const stackOpen = useMatch('/docker/stacks/:name') !== null

  return (
    <PageActionsSlotContext.Provider value={actions}>
      <div className="space-y-4">
        {head && (
          <PageHeader
            title={t(head.titleKey)}
            back={head.back && { to: href(head.back.to), label: t(head.back.labelKey) }}
            tabs={head.tabs}
            tabsLabel={t(head.titleKey)}
            className={stackOpen ? 'max-md:hidden' : undefined}
          />
        )}
        <Outlet context={context} />
      </div>
    </PageActionsSlotContext.Provider>
  )
}
