import { useCallback } from 'react'
import { useOutletContext } from 'react-router-dom'
import type { LayoutOutletContext } from '@/components/Layout'
import { usePolledResource } from '@/hooks/usePolledResource'
import { api } from '@/lib/api'

const REUSE_MS = 10_000

/**
 * The overview of the server on screen: its host, its version and its numbers
 * until the live ones come. Read again every minute. The shell has just read
 * it for the version in the menu, and a page that opens with it takes that
 * answer instead of asking a second time.
 */
export function useOverview() {
  const shell = useOutletContext<LayoutOutletContext | undefined>()
  const shared = shell?.overview
  const load = useCallback(() => {
    const kept = shared?.data && shared.node === api.currentNode && Date.now() - shared.at < REUSE_MS ? shared.data : null
    return kept ? Promise.resolve(kept) : api.getDashboardOverview()
  }, [shared])
  return usePolledResource(load, 60_000, !shell || !!shared)
}
