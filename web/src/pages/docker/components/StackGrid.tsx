import { useTranslation } from 'react-i18next'
import { filterContents, type NodeContents } from '@/lib/running'
import { EmptyState } from '@/components/EmptyState'
import { StackTile } from '@/pages/running/Tiles'
import { gridOrder, newImages } from '@/pages/docker/stackList'
import type { ImageUpdateStatus } from '@/types/api'

/**
 * The server's stacks as the running board draws them, what is wrong first:
 * what is down and which port a service is on are read without opening one. A
 * stack started outside the panel's folder is among them, and leads to its
 * containers, since the panel has no page for it.
 */
export function StackGrid({ contents, query, updates }: { contents: NodeContents; query: string; updates: ImageUpdateStatus[] | null }) {
  const { t } = useTranslation()
  const found = filterContents(contents, query).stacks
  if (contents.stacks.length === 0) return <EmptyState>{t('docker.stacks.empty')}</EmptyState>
  if (found.length === 0) return <EmptyState>{t('docker.improvements.noResults')}</EmptyState>
  return (
    <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
      {gridOrder(found, updates).map((stack) => (
        <StackTile
          key={`${stack.managed}-${stack.name}`}
          stack={stack}
          scope="node"
          nodeId=""
          newImages={newImages(stack, updates)}
          note={stack.managed ? undefined : t('docker.stacks.outside')}
        />
      ))}
    </ul>
  )
}
