import { useCallback, useSyncExternalStore } from 'react'

/** Whether the window answers to a media query, now and as it changes. */
export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback((changed: () => void) => {
    const media = window.matchMedia(query)
    media.addEventListener('change', changed)
    return () => media.removeEventListener('change', changed)
  }, [query])
  return useSyncExternalStore(subscribe, () => window.matchMedia(query).matches)
}

/** Narrower than where the sidebar comes in. */
export const PHONE = '(max-width: 767.98px)'
