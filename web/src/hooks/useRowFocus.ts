import { useCallback, useEffect, useRef } from 'react'

/** A button's place in a list that is about to lose its row. */
interface Place {
  pressed: HTMLElement
  list: Element | null | undefined
  index: number
  rest?: () => HTMLElement | null
}

/**
 * A button that takes its row off the page takes the keyboard with it: the
 * focus falls back to the top of the document. For a component that draws
 * such rows: tell it which button was pressed, and once the row is gone, now
 * or when a server has answered, the focus is on the same button (data-act)
 * of the row in its place, the last one's for the last. With no row left it
 * is where `rest` says, else on the page itself. Somebody who has moved on
 * meanwhile is left where they are.
 */
export function useRowFocus() {
  const place = useRef<Place | null>(null)

  useEffect(() => {
    const was = place.current
    if (!was || was.pressed.isConnected) return
    place.current = null
    const now = document.activeElement
    // A dialog takes the focus itself when what had it is gone.
    if (now && now !== document.body && now.getAttribute('role') !== 'dialog') return
    const left = was.list?.isConnected ? [...was.list.children] : []
    const next = left[Math.min(was.index, left.length - 1)]?.querySelector<HTMLElement>(`[data-act="${was.pressed.dataset.act}"]`)
    const to = next ?? was.rest?.() ?? document.getElementById('main-content')
    to?.focus({ preventScroll: true })
  })

  return useCallback((pressed: HTMLElement, rest?: () => HTMLElement | null) => {
    const row = pressed.closest('li')
    const list = row?.parentElement
    place.current = { pressed, list, index: row && list ? [...list.children].indexOf(row) : 0, rest }
  }, [])
}
