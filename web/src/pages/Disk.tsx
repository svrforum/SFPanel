import { useTranslation } from 'react-i18next'
import { Outlet } from 'react-router-dom'
import { PageHeader } from '@/components/PageHeader'
import { SubNavTabs } from '@/components/SubNavTabs'
import { navTabs } from '@/lib/navigation'

export default function Disk() {
  const { t } = useTranslation()

  return (
    <div className="space-y-4">
      <PageHeader title={t('disk.title')} />

      <SubNavTabs items={navTabs('/disk')} label={t('disk.title')} />

      {/* Content */}
      <div className="min-h-[calc(100vh-220px)]">
        <Outlet />
      </div>
    </div>
  )
}
