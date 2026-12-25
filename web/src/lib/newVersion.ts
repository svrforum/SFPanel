import { holdsText, isHeld, onHoldChange } from './pageHold'

// A panel that was updated serves a newer build than the one an open tab runs.
// The tab loads it by itself, at a moment that interrupts nobody: when another
// section is opened, or while the tab is out of sight. Not while anything is
// held (lib/pageHold), and not from under a form somebody was filling in when
// they looked away.
//
// It used to reload the moment the new service worker took over, whatever was
// being written.

let waiting = false
let typed = false
const listeners = new Set<() => void>()

function loadIt() {
  if (waiting && !isHeld()) window.location.reload()
}

/** Nobody is looking, and nothing was typed into the page since it was opened. */
function loadItUnseen() {
  if (document.hidden && !typed) loadIt()
}

/** Another section is on screen: the page before it is gone, with what was typed into it. */
export function sectionOpened(): void {
  typed = false
  loadIt()
}

/** The new version waits for text that is not saved or sent yet. */
export const newVersionHeldBack = () => waiting && holdsText()

export function onNewVersionHeldBack(listener: () => void): () => void {
  listeners.add(listener)
  const stop = onHoldChange(listener)
  return () => { listeners.delete(listener); stop() }
}

// A field of a form. Not a search, which narrows a list that is read again
// anyway, and not a terminal, whose hidden field takes every key pressed in it.
function isForm(target: EventTarget | null): boolean {
  const el = target as Partial<Element> | null
  return !!el?.matches?.('input:not([type="search"]), textarea, select') && !el.closest?.('.xterm, [data-terminal-composer]')
}

const CHUNK_RELOAD = 'sfpanel:chunk-reload-at'

/**
 * A part of the page is not on the server any more, as after an update: the
 * page is loaded again to get the parts there are. Once in ten seconds, so a
 * part that is really missing cannot loop, and not over what is held: then the
 * page that needed it says so (ErrorBoundary) and the text is still there.
 * True when it reloads.
 */
export function reloadForMissingPart(): boolean {
  if (isHeld()) return false
  if (Date.now() - Number(sessionStorage.getItem(CHUNK_RELOAD) || 0) < 10_000) return false
  sessionStorage.setItem(CHUNK_RELOAD, String(Date.now()))
  window.location.reload()
  return true
}

/** Starts watching: once, before the page is drawn. */
export function watchForNewVersion(): void {
  document.addEventListener('input', (e) => { if (isForm(e.target)) typed = true }, true)
  document.addEventListener('visibilitychange', loadItUnseen)
  // Work that ends while nobody looks was the last thing in the way.
  onHoldChange(loadItUnseen)
  // Vite says so when a lazily loaded part fails to load.
  window.addEventListener('vite:preloadError', (e) => { if (reloadForMissingPart()) e.preventDefault() })

  if (!('serviceWorker' in navigator)) return
  // The worker is an 'autoUpdate' one (skipWaiting, clientsClaim): a build that
  // was deployed takes control of open tabs by itself. Not the first install,
  // which claims a page that had no worker and is that build already.
  const hadWorker = !!navigator.serviceWorker.controller
  navigator.serviceWorker.addEventListener('controllerchange', () => {
    if (!hadWorker || waiting) return
    waiting = true
    for (const listener of [...listeners]) listener()
    loadItUnseen()
  })
  // A tab that stays open for days asks every minute; without it the browser
  // looks for a new worker only when a page is loaded.
  navigator.serviceWorker.ready
    .then((reg) => { setInterval(() => { void reg.update() }, 60_000) })
    .catch(() => {})
}
