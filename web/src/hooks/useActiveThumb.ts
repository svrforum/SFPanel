import { useLayoutEffect, useRef } from 'react'

/**
 * Keeps one element (a strip's thumb, a menu's tint) behind whichever item of
 * a list is the open one, so it slides there when another is opened instead
 * of each item drawing its own.
 *
 * The open item is found by `selector` inside the list (the list must be the
 * items' offset parent: `relative`). It is found again whenever the list says
 * something changed — an item's state attribute, its text, the list's size —
 * and not on render: a list whose state lives in a library (Radix tabs) opens
 * another item without this component rendering again.
 *
 * `axis` 'y' places top and height only, for a list whose thumb takes its
 * width from the stylesheet (the sidebar, whose width is itself in motion
 * while it collapses). The default places all four, which also holds for a
 * strip wrapped onto several rows.
 *
 * The thumb gets `data-ready` a frame after it is first placed: a transition
 * keyed to that attribute starts with the first move, not with the first
 * placement.
 */
export function useActiveThumb<List extends HTMLElement = HTMLElement>(selector: string, axis: 'both' | 'y' = 'both') {
  const list = useRef<List>(null)
  const thumb = useRef<HTMLSpanElement>(null)

  useLayoutEffect(() => {
    const items = list.current
    const mark = thumb.current
    if (!items || !mark) return
    const place = () => {
      const open = items.querySelector<HTMLElement>(selector)
      mark.style.opacity = open ? '1' : '0'
      if (!open) return
      mark.style.translate = axis === 'y' ? `0 ${open.offsetTop}px` : `${open.offsetLeft}px ${open.offsetTop}px`
      mark.style.height = `${open.offsetHeight}px`
      if (axis === 'both') mark.style.width = `${open.offsetWidth}px`
    }
    place()
    const frame = requestAnimationFrame(() => { mark.dataset.ready = '' })
    const changed = new MutationObserver(place)
    changed.observe(items, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ['aria-current', 'aria-selected', 'aria-pressed', 'data-state'],
    })
    const resized = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(place)
    resized?.observe(items)
    // A slice of the typeface that arrives late changes a label's width and
    // nothing above: the list is the same size, and no attribute changed.
    document.fonts?.addEventListener('loadingdone', place)
    return () => {
      cancelAnimationFrame(frame)
      changed.disconnect()
      resized?.disconnect()
      document.fonts?.removeEventListener('loadingdone', place)
    }
  }, [selector, axis])

  return { list, thumb }
}
