// How the shell moves, in one place: one easing and a short list of
// durations, so a movement added later is one of these and not a new number.
// The stylesheet's `ease-standard` is the same curve.

export const EASE_STANDARD = 'cubic-bezier(0.2, 0, 0, 1)'

/** True when the reader asked the system for less motion. */
export function reducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches === true
}

/**
 * A page comes into the view: it fades in and rises 8px. Run on an element
 * that is already drawn, and left with no style of its own when it ends, so
 * the element is a containing block for what is fixed inside it only while
 * it moves. With less motion asked for the page is simply there, as every
 * transition in the stylesheet is (index.css: nothing slides, zooms or fades
 * in) — that rule does not reach an animation started from a script.
 */
export function enterView(view: HTMLElement | null) {
  if (!view || typeof view.animate !== 'function' || reducedMotion()) return
  view.animate(
    [{ opacity: 0, translate: '0 8px' }, { opacity: 1, translate: '0 0' }],
    { duration: 220, easing: EASE_STANDARD },
  )
}
