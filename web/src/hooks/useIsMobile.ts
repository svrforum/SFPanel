import { useState, useEffect } from 'react'

const MOBILE_BREAKPOINT = 768

/** Whether the window is narrower than `below` px: a phone's, unless told another width. */
export function useIsMobile(below = MOBILE_BREAKPOINT): boolean {
  const [isMobile, setIsMobile] = useState(() => window.innerWidth < below)

  useEffect(() => {
    const mql = window.matchMedia(`(max-width: ${below - 1}px)`)
    const onChange = (e: MediaQueryListEvent) => setIsMobile(e.matches)
    mql.addEventListener('change', onChange)
    return () => mql.removeEventListener('change', onChange)
  }, [below])

  return isMobile
}
