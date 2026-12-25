import { useEffect, type RefObject } from 'react'

/**
 * Marks a row that scrolls sideways with where more of it lies: data-more is
 * "start", "end" or "both", and absent when all of it is in sight. The
 * stylesheet fades that edge.
 */
export function useScrollHint(row: RefObject<HTMLElement | null>) {
  useEffect(() => {
    const el = row.current
    if (!el) return
    const mark = () => {
      const start = el.scrollLeft > 1
      const end = el.scrollLeft + el.clientWidth < el.scrollWidth - 1
      if (start || end) el.setAttribute('data-more', start && end ? 'both' : start ? 'start' : 'end')
      else el.removeAttribute('data-more')
    }
    mark()
    el.addEventListener('scroll', mark, { passive: true })
    const resized = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(mark)
    resized?.observe(el)
    // The typeface arriving late, or a tab's text changing, makes the row
    // longer without its own size changing.
    const changed = new MutationObserver(mark)
    changed.observe(el, { subtree: true, childList: true, characterData: true })
    document.fonts?.addEventListener('loadingdone', mark)
    // What slides inside the row (the thumb of a strip) counts for its length
    // until it has arrived.
    el.addEventListener('transitionend', mark)
    return () => {
      el.removeEventListener('scroll', mark)
      el.removeEventListener('transitionend', mark)
      resized?.disconnect()
      changed.disconnect()
      document.fonts?.removeEventListener('loadingdone', mark)
    }
  }, [row])
}
