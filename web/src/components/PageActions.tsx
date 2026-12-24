import type { ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { MoreHorizontal } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { usePageActionsSlot } from '@/hooks/usePageActionsSlot'

/**
 * What a page can do, handed up into the first row of its head: `main`, the
 * one thing the page is for, and `menu`, the rest behind the page's one ⋯
 * (DropdownMenuItem and DropdownMenuSeparator elements). A page renders it
 * once, anywhere in what it returns; a page with nothing to do leaves it out,
 * and one whose menu is empty for now passes nothing for it.
 */
export function PageActions({ main, menu }: { main?: ReactNode; menu?: ReactNode }) {
  const { t } = useTranslation()
  const { slot } = usePageActionsSlot()
  if (!slot || (!main && !menu)) return null
  return createPortal(
    <>
      {main}
      {menu && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            {/* Pulled out by the room round the dots, so they stand at the page's edge as the cards do. */}
            <Button variant="ghost" size="icon-sm" className="-mr-2" aria-label={t('common.moreActions')} title={t('common.moreActions')}>
              <MoreHorizontal aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">{menu}</DropdownMenuContent>
        </DropdownMenu>
      )}
    </>,
    slot,
  )
}
