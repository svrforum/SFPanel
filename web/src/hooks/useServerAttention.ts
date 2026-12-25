import { useCallback, useMemo, useRef, useState } from 'react'
import { useNodeQueue } from '@/hooks/useNodeQueue'
import { useServerScope } from '@/hooks/useServerScope'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { api, type ApiError } from '@/lib/api'
import { sayings, type AttentionServer, type ItemLine, type MutedLine } from '@/lib/attention'
import { answered, asking, createTurns, failed, leaving, loadOf, seenTo, settled, type Answers } from '@/lib/attentionAnswers'
import type { AttentionReport, MutedAttention } from '@/types/api'

/** How often a page that shows what needs the operator asks again, while it is in sight. */
export const ATTENTION_REFRESH_MS = 30_000

/** And how often it looks at the clock, which tells an answer of now from one of before it was out of sight. */
const CLOCK_MS = 5_000

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** The panel's words for what a server refused with; undefined where they are the server's own. */
function wording(err: ApiError): string | undefined {
  return err.serverMessage !== undefined && err.message !== err.serverMessage ? err.message : undefined
}

/** A server to ask or to tell; node is its ?node=, none for the server the page is on. */
interface Asked {
  id: string
  node?: string
}

interface Ask extends Asked {
  /** The operator pressed for it: a failed server shows it is being asked again. */
  again?: boolean
}

/** What is done to a line is done on every server that says it; each rejects with the first refusal. */
export interface AttentionActions {
  /** Puts lines aside: off the page at once, back if their server would not take it. */
  dismiss: (lines: ItemLine[]) => Promise<void>
  /** Hides one for good, whether it is over or comes back. */
  hide: (line: ItemLine) => Promise<void>
  /** Takes back either. */
  restore: (line: ItemLine | MutedLine) => Promise<void>
  /** Does what a line asks for (act, told the ?node= of its server); the line is off the page once that is done. */
  seeTo: (line: ItemLine, act: (node?: string) => Promise<unknown>) => Promise<void>
}

/** Does one thing to every line, on every server that says it, whichever of them fail; rejects with the first failure. */
export async function forEachLine<T extends { others?: T[] }>(lines: T[], act: (line: T) => Promise<void>): Promise<void> {
  const ended = await Promise.allSettled(lines.flatMap(sayings).map(act))
  const refused = ended.find((e) => e.status === 'rejected')
  if (refused) throw refused.reason
}

/** What a line's server is told to restore: an item by its id, one hidden for good by its name. */
export const restorable = ({ item }: ItemLine | MutedLine): string | MutedAttention => ('id' in item ? item.id : item)

/**
 * Servers asked what needs the operator, and told what to put aside. What
 * they answer and what is pressed meanwhile is put in order by
 * lib/attentionAnswers; a page reads it through loadOf.
 */
export function useAttentionAnswers(concurrency: number) {
  const [answers, setAnswers] = useState<Answers>({})
  const [inTurn] = useState(createTurns)
  // Moved at once when the page is back: the answers it still draws may be
  // hours old, and the new ones wait for a network that is not up yet. Not
  // useNow, whose timer stood still with the phone and comes up to a whole
  // turn later.
  const [now, setNow] = useState(() => Date.now())
  useVisibleInterval(() => setNow(Date.now()), CLOCK_MS)
  const moments = useRef(0)
  const moment = useCallback(() => ++moments.current, [])

  const run = useCallback(async ({ id, node, again }: Ask, signal: AbortSignal) => {
    const asked = moment()
    setAnswers((prev) => asking(prev, id, again))
    try {
      const report = await api.getAttention(node, signal)
      const at = Date.now()
      if (!signal.aborted) setAnswers((prev) => answered(prev, id, asked, report, at))
    } catch (err) {
      if (!signal.aborted) setAnswers((prev) => failed(prev, id, asked, message(err), wording(err as ApiError)))
    }
  }, [moment])
  const ask = useNodeQueue(run, concurrency)

  // Tells a server something and draws the report it answers with. An item
  // that is over (409) needs no telling: the server is asked what there is now.
  const tell = useCallback(async ({ id, node }: Asked, call: () => Promise<AttentionReport>) => {
    const report = await inTurn(id, () => call().catch((err: ApiError) => {
      if (err.code !== 'ATTENTION_ITEM_GONE') throw err
      return api.getAttention(node)
    }))
    const now = moment()
    const at = Date.now()
    setAnswers((prev) => answered(prev, id, now, report, at))
  }, [inTurn, moment])

  const dismissItem = useCallback(async (to: Asked, item: string) => {
    setAnswers((prev) => leaving(prev, to.id, item))
    try {
      await tell(to, () => api.dismissAttention(item, to.node))
    } finally {
      setAnswers((prev) => settled(prev, to.id, item))
    }
  }, [tell])
  const hideItem = useCallback((to: Asked, item: string) => tell(to, () => api.dismissAttention(item, to.node, true)), [tell])
  const restoreItem = useCallback((to: Asked, item: string | MutedAttention) => tell(to, () => api.restoreAttention(item, to.node)), [tell])
  const seeToItem = useCallback(async (to: Asked, item: string, act: (node?: string) => Promise<unknown>) => {
    await inTurn(to.id, () => act(to.node))
    const at = Date.now()
    setAnswers((prev) => seenTo(prev, to.id, item, at))
  }, [inTurn])

  return { answers, now, ask, moment, dismissItem, hideItem, restoreItem, seeToItem }
}

// Asked without a ?node= of its own: the client adds the server picked, and
// the page is drawn anew when another one is.
const HERE: Asked = { id: 'here' }

/**
 * What the server on screen says needs the operator: the dashboard's, and all
 * of Home on a panel that is one server. Asked at once, every 30 s while the
 * page is in sight, and when it comes back.
 */
export function useServerAttention(): { server: AttentionServer; now: number; retry: () => void } & AttentionActions {
  const { clusterEnabled, currentId, currentName } = useServerScope()
  const { answers, now, ask, dismissItem, hideItem, restoreItem, seeToItem } = useAttentionAnswers(1)

  const refresh = useCallback(() => ask([HERE]), [ask])
  useVisibleInterval(refresh, ATTENTION_REFRESH_MS)

  const load = loadOf(answers, HERE.id)
  // The id is for its links, which name a server in a cluster only.
  const id = clusterEnabled === true ? currentId : ''
  const server = useMemo<AttentionServer>(() => ({ id, name: currentName, load }), [id, currentName, load])

  const retry = useCallback(() => ask([{ ...HERE, again: true }]), [ask])
  const dismiss = useCallback((lines: ItemLine[]) => forEachLine(lines, ({ item }) => dismissItem(HERE, item.id)), [dismissItem])
  const hide = useCallback((line: ItemLine) => forEachLine([line], ({ item }) => hideItem(HERE, item.id)), [hideItem])
  const restore = useCallback((line: ItemLine | MutedLine) => forEachLine<ItemLine | MutedLine>([line], (one) => restoreItem(HERE, restorable(one))), [restoreItem])
  const seeTo = useCallback(({ item }: ItemLine, act: (node?: string) => Promise<unknown>) => seeToItem(HERE, item.id, act), [seeToItem])
  return { server, now, retry, dismiss, hide, restore, seeTo }
}
