import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '@/lib/api'
import { noDocker } from '@/lib/containerState'
import { heldTargets, pageTargets, serverTargets, type GoTarget, type NameOf, type ServerHas } from '@/lib/goTo'
import { useNodeQueue } from '@/hooks/useNodeQueue'
import { useServerScope } from '@/hooks/useServerScope'

/** The last answers, by server ('' the one this panel runs on when it is alone): shown while new ones are on their way. */
const kept = new Map<string, ServerHas>()
const LONG_MS = 10_000
/** Those that answer within it are drawn together. */
const TOGETHER_MS = 1000

interface Asked {
  id: string
}

/**
 * What "Go to" can open. The pages and the servers are known; the sessions and
 * the stacks are asked of every server that is on, once `asking`. No row moves
 * under a finger: answers are drawn together, and a late one joins at the next
 * key (`catchUp`).
 */
export function useGoTargets(asking: boolean) {
  const { i18n } = useTranslation()
  const { clusterEnabled, nodes, localId, href } = useServerScope()
  const cluster = clusterEnabled === true
  const [drawn, setDrawn] = useState<ReadonlyMap<string, ServerHas>>(() => new Map(kept))
  const catchUp = useCallback(() => setDrawn(new Map(kept)), [])
  const [out, setOut] = useState<ReadonlySet<string>>(new Set())
  const [failed, setFailed] = useState<ReadonlySet<string>>(new Set())

  const run = useCallback(async ({ id }: Asked, signal: AbortSignal) => {
    const node = id === localId ? '' : id
    const [sessions, stacks] = await Promise.allSettled([
      api.getAISessions({ node, signal, timeout: LONG_MS }), api.getComposeProjects(node, { signal, timeout: LONG_MS }),
    ])
    if (signal.aborted) return
    const none = stacks.status === 'rejected' && noDocker(stacks.reason)
    const before = kept.get(id)
    kept.set(id, {
      sessions: sessions.status === 'fulfilled' ? sessions.value ?? [] : before?.sessions ?? [],
      stacks: stacks.status === 'fulfilled' ? (stacks.value ?? []).map((p) => p.name) : none ? [] : before?.stacks ?? [],
    })
    if (sessions.status === 'rejected' || (stacks.status === 'rejected' && !none)) setFailed((prev) => new Set(prev).add(id))
    setOut((prev) => new Set([...prev].filter((x) => x !== id)))
  }, [localId])
  const ask = useNodeQueue(run, 6)

  const servers = useMemo(() => (cluster ? nodes.map(({ id, name, status }) => ({ id, name, status })) : [{ id: '', name: '', status: 'online' }]), [cluster, nodes])
  // Each once per opening: the list of servers is read again while it is open.
  const asked = useRef(new Set<string>())
  useEffect(() => {
    if (!asking || clusterEnabled === null) return
    const jobs = servers.filter((s) => s.status !== 'offline' && !asked.current.has(s.id))
    if (jobs.length === 0) return
    for (const job of jobs) asked.current.add(job.id)
    setOut((prev) => new Set([...prev, ...jobs.map((j) => j.id)]))
    ask(jobs.map(({ id }) => ({ id })))
  }, [asking, clusterEnabled, servers, ask])
  const waiting = out.size > 0
  const early = useRef(true)
  useEffect(() => {
    if (!asking) return
    const timer = window.setTimeout(() => { early.current = false; catchUp() }, TOGETHER_MS)
    return () => window.clearTimeout(timer)
  }, [asking, catchUp])
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    if (asking && !waiting && early.current) catchUp()
  }, [asking, waiting, catchUp])

  const targets = useMemo<GoTarget[]>(() => {
    const languages = ['ko', 'en'].map((lng) => i18n.getFixedT(lng))
    const shown = i18n.getFixedT(i18n.language)
    const nameOf: NameOf = (key) => ({ shown: shown(key), every: languages.map((say) => say(key)) })
    return [...pageTargets(cluster, nameOf, href), ...(cluster ? serverTargets(nodes) : []), ...heldTargets(servers, drawn)]
  }, [cluster, nodes, servers, drawn, href, i18n, i18n.language]) // eslint-disable-line react-hooks/exhaustive-deps
  const silent = useMemo(() => servers.filter((s) => failed.has(s.id)).map((s) => s.name), [servers, failed])
  return { targets, waiting, silent, catchUp }
}
