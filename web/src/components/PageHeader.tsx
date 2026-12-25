import { Link } from 'react-router-dom'
import { ArrowLeft } from 'lucide-react'
import { SubNavTabs, type SubNavItem } from '@/components/SubNavTabs'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { usePageActionsSlot } from '@/hooks/usePageActionsSlot'

interface PageHeaderProps {
  /** The page's name: the one level-1 heading on the page. */
  title: string
  /** Where a page opened from another one's menu leads back to. */
  back?: { to: string; label: string }
  tabs?: SubNavItem[]
  /** The strip's name among the page's navigations. */
  tabsLabel?: string
  className?: string
}

/**
 * The head of a page, the same on every page and at the same height: the name
 * at the top step of the type scale with what the page can do at the end of
 * its row (a page puts it there with PageActions), then the tabs. Section
 * draws it, so a page has no head of its own to write and no line in it to
 * say what the page is for.
 */
export function PageHeader({ title, back, tabs = [], tabsLabel, className }: PageHeaderProps) {
  const { setSlot } = usePageActionsSlot()
  return (
    <header className={cn('space-y-4', className)}>
      <div className="flex min-h-11 items-center gap-2 md:pointer-fine:min-h-9">
        {back && (
          <Button asChild variant="ghost" size="icon-sm" className="-ml-2">
            <Link to={back.to} aria-label={back.label} title={back.label}><ArrowLeft aria-hidden="true" /></Link>
          </Button>
        )}
        <h1 className="min-w-0 flex-1 text-display font-bold tracking-tight text-balance">{title}</h1>
        <div ref={setSlot} data-page-actions className="flex shrink-0 items-center gap-2 empty:hidden" />
      </div>
      {/* Another entry's strip is another strip: its thumb is where its open tab is, not on its way from the last one's. */}
      {tabs.length > 1 && <SubNavTabs key={tabs[0].to} items={tabs} label={tabsLabel} />}
    </header>
  )
}
