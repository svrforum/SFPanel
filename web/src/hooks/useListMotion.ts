import { useLayoutEffect, useRef } from 'react'
import { EASE_STANDARD, reducedMotion } from '@/lib/motion'

/**
 * A list whose rows are seen to move. Put the ref on the element whose
 * children are the rows and give each row `data-row={its key}`: when the list
 * is drawn again a row that changed place slides from where it was, and a row
 * that was not there before fades in. A row that left is simply gone — it has
 * no element left to move.
 *
 * It measures after every draw of the list and before the browser paints
 * (first-last-invert-play), so nothing is seen at its old place first. It does
 * nothing on the first draw, with less motion asked for, or for a list longer
 * than MAX_ROWS, where measuring every row would cost more than the movement
 * says.
 *
 * `order` is what the movement follows: pass the keys joined in the order
 * drawn, so a refresh that changes a row's numbers but not the order measures
 * nothing.
 */
const MAX_ROWS = 200

interface Box { left: number; top: number; width: number; height: number }

export function useListMotion<T extends HTMLElement>(order: string) {
  const ref = useRef<T>(null)
  const seen = useRef<Map<string, Box> | null>(null)

  useLayoutEffect(() => {
    const list = ref.current
    if (!list) return
    const rows = Array.from(list.querySelectorAll<HTMLElement>(':scope > [data-row]'))
    // Places are kept from the list's own corner, so scrolling the page
    // between two draws is not read as every row having moved.
    const origin = list.getBoundingClientRect()
    const now = new Map<string, Box>()
    if (rows.length <= MAX_ROWS) {
      for (const row of rows) {
        const r = row.getBoundingClientRect()
        now.set(row.dataset.row!, { left: r.left - origin.left, top: r.top - origin.top, width: r.width, height: r.height })
      }
    }
    const before = seen.current
    seen.current = now
    // Nothing to move from on the first draw, or when the list was not on
    // screen then (a hidden list measures as empty boxes).
    if (!before || before.size === 0 || now.size === 0 || reducedMotion()) return
    for (const row of rows) {
      if (typeof row.animate !== 'function') return
      const to = now.get(row.dataset.row!)
      const from = before.get(row.dataset.row!)
      if (!to || (to.width === 0 && to.height === 0)) continue
      if (from && from.width === 0 && from.height === 0) continue
      if (!from) {
        row.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 200, easing: 'ease-out' })
        continue
      }
      const dx = from.left - to.left
      const dy = from.top - to.top
      if (Math.abs(dx) < 1 && Math.abs(dy) < 1) continue
      row.animate([{ translate: `${dx}px ${dy}px` }, { translate: '0 0' }], { duration: 260, easing: EASE_STANDARD })
    }
  }, [order])

  return ref
}
