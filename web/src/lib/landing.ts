import type { NavigateFunction } from 'react-router-dom'

/** The panel's first screen: where an address without a page, the logo and a sign-in lead. */
export const HOME = '/home'

/**
 * Where a finished sign-in or first setup leads: the address that asked for
 * it, else the first screen.
 *
 * The first of the two moves looks like a mistake and is not one. The Android
 * apps already installed (0.1 to 0.3.0) learn that a sign-in has ended only
 * by seeing the address /dashboard; then they open the start page their owner
 * chose. Without it they wait on, and the next dashboard opened in the app, a
 * server pressed on Home, is thrown to that start page. Nothing on the web
 * shows it. Both moves are made in one turn: one entry in the history, and
 * the dashboard is never drawn.
 */
export function finishSignIn(navigate: NavigateFunction, from?: string | null): void {
  navigate('/dashboard')
  navigate(from ?? HOME, { replace: true })
}

/**
 * The address the sign-in form was opened from, out of the router state the
 * route guard put it in; null for none. Never read from the address itself,
 * which a link from elsewhere can write, and never one of another origin:
 * the router hands that to the browser, and the new session goes with it.
 */
export function signInFrom(state: unknown): string | null {
  const from = (state as { from?: unknown } | null | undefined)?.from
  return typeof from === 'string' && /^\/(?![/\\])/.test(from) ? from : null
}
