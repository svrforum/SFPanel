import { useTranslation } from 'react-i18next'
import { Outlet } from 'react-router-dom'
import { PageHeader } from '@/components/PageHeader'
import { SubNavTabs } from '@/components/SubNavTabs'
import { navTabs } from '@/lib/navigation'

export default function Firewall() {
  const { t } = useTranslation()

  return (
    <div className="space-y-4">
      <PageHeader title={t('firewall.title')} />

      <SubNavTabs items={navTabs('/firewall')} />

      {/* Content */}
      <div className="min-h-[calc(100vh-220px)]">
        <Outlet />
      </div>
    </div>
  )
}
