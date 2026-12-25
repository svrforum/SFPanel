import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { AttentionActions } from '@/hooks/useServerAttention'
import { problemText, whereText, type ItemLine } from '@/lib/attention'

const reason = (err: unknown) => (err instanceof Error ? err.message : String(err))

/**
 * Puts lines aside and says so, with the way back: the thumb may have meant
 * the line beside it, and the list of what was put aside is a screen further
 * down, or on another page.
 */
export function useDismissLines({ dismiss, restore }: AttentionActions, showServer: boolean) {
  const { t } = useTranslation()
  const undo = async (lines: ItemLine[]) => {
    try {
      await Promise.all(lines.map(restore))
    } catch (err) {
      toast.error(reason(err))
    }
  }
  return async (lines: ItemLine[]) => {
    const { title } = problemText(lines[0].item, lines[0].now, t)
    try {
      await dismiss(lines)
    } catch (err) {
      toast.error(reason(err))
      return
    }
    toast(t('home.list.dismissed'), {
      id: 'home-dismissed',
      description: lines.length > 1 ? title : [title, ...whereText(lines[0], showServer)].join(' · '),
      action: { label: t('home.list.undo'), onClick: () => void undo(lines) },
    })
  }
}
