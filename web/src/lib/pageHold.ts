// What a reload of the page would lose or cut short. Whoever has some takes
// hold of the page and lets go when it is saved, sent, thrown away or done;
// while any is held the panel does not load its own new version over it
// (lib/newVersion).

/**
 * `edit`: a document half changed; the browser asks before the page is left.
 * `message`: a line being written to a session, not worth that question.
 * `work`: something the server ends when the page stops waiting for it.
 */
export type HoldKind = 'edit' | 'message' | 'work'

const held = new Set<{ kind: HoldKind }>()
const listeners = new Set<() => void>()

const has = (kind: HoldKind) => [...held].some((h) => h.kind === kind)

function askBeforeLeaving(e: BeforeUnloadEvent) {
  e.preventDefault()
  // Browsers that go by the older of the two ways to say it.
  e.returnValue = ''
}

let asking = false
function changed() {
  if (has('edit') !== asking) {
    asking = !asking
    if (asking) window.addEventListener('beforeunload', askBeforeLeaving)
    else window.removeEventListener('beforeunload', askBeforeLeaving)
  }
  for (const listener of [...listeners]) listener()
}

/** Takes hold of the page. The answer lets go, once however often it is called: an effect can return it. */
export function holdPage(kind: HoldKind): () => void {
  const mine = { kind }
  held.add(mine)
  changed()
  return () => { if (held.delete(mine)) changed() }
}

/** Holds the page while `work` is waited for. */
export function heldWhile<T>(work: Promise<T>): Promise<T> {
  return work.finally(holdPage('work'))
}

/** The same call, holding the page from its start until it is answered. */
export function holding<F extends (...args: never[]) => Promise<unknown>>(call: F): F {
  return ((...args: never[]) => heldWhile(call(...args))) as F
}

export const isHeld = () => held.size > 0

/** Somebody's words are held, not only work under way. */
export const holdsText = () => has('edit') || has('message')

export function onHoldChange(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/**
 * Edits kept while the panel stays open, by what they are of: going to another
 * page and back finds one where it was left. They live in memory only, so the
 * page is held while there are any.
 */
export function createDrafts<T>() {
  const drafts = new Map<string, T>()
  let release: (() => void) | undefined
  const kept = () => {
    if (drafts.size > 0) release ??= holdPage('edit')
    else {
      release?.()
      release = undefined
    }
  }
  return {
    read: (key: string): T | undefined => drafts.get(key),
    keep: (key: string, draft: T) => { drafts.set(key, draft); kept() },
    drop: (key: string) => { drafts.delete(key); kept() },
    clear: () => { drafts.clear(); kept() },
  }
}
