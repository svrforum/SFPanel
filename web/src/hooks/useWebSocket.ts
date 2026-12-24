import { useEffect, useRef, useCallback, useState } from 'react'
import { api } from '@/lib/api'

interface UseWebSocketOptions<T = unknown> {
  url: string
  /**
   * Endpoint query parameters. Never inline them in `url` — buildWsUrl
   * appends its own `?` and an inline query would swallow the auth ticket.
   */
  params?: Record<string, string>
  /** Pin to this node (skip the cluster ?node= scope) — datacenter-wide sockets. */
  local?: boolean
  onMessage?: (data: T) => void
  /** Hand each text frame over as it came, for a stream whose lines may be JSON themselves. */
  raw?: boolean
  autoReconnect?: boolean
  reconnectInterval?: number
}

export function useWebSocket<T = unknown>({ url, params, local, onMessage, raw = false, autoReconnect = true, reconnectInterval = 3000 }: UseWebSocketOptions<T>) {
  const wsRef = useRef<WebSocket | null>(null)
  const [connected, setConnected] = useState(false)
  const onMessageRef = useRef(onMessage)
  // Callers pass `params` as an object literal, so depending on it directly
  // would rebuild connect() — and tear down a healthy socket — on every
  // render. The serialized form is the dependency, and connect() rebuilds the
  // object from it, so identity changes only when the contents do.
  const paramsKey = params ? new URLSearchParams(params).toString() : ''
  const isCleanedUpRef = useRef(false)
  // Bumped by every connect(); see the note there.
  const generationRef = useRef(0)
  const retryCountRef = useRef(0)
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  // Holds the latest connect callback so the reconnect closure inside
  // ws.onclose can call it without referencing the function inside its own
  // initializer (which trips react-hooks/immutability).
  const connectRef = useRef<() => void>(() => {})

  // Keep onMessage ref in sync without triggering reconnects
  useEffect(() => {
    onMessageRef.current = onMessage
  }, [onMessage])

  // armReconnect clears any pending reconnect timer before scheduling a new
  // one. Without this guard the previous timer leaks (and can double-fire)
  // when onclose runs twice — e.g. browser-initiated close followed by a
  // server-side close, or the buildWsUrl catch path firing after a stale
  // close handler already scheduled a retry.
  const armReconnect = useCallback((delay: number) => {
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current)
    }
    reconnectTimerRef.current = setTimeout(() => {
      reconnectTimerRef.current = null
      connectRef.current()
    }, delay)
  }, [])

  const connect = useCallback(() => {
    if (isCleanedUpRef.current) return

    const token = api.getToken()
    if (!token) return

    // Generation token. isCleanedUpRef alone can't retire an old socket: on a
    // url/params change the cleanup sets it true and the re-run sets it false
    // again within the same effect flush, while a WebSocket's close event is
    // always dispatched in a later task. The superseded socket's onclose would
    // therefore see `false`, arm a reconnect, and open a second socket that
    // overwrites wsRef — orphaning one that nothing closes and that keeps
    // delivering (duplicate) frames. Everything async below is gated on the
    // generation still being current, which also covers StrictMode's
    // double-invoked effect leaving two ticket mints in flight.
    const gen = ++generationRef.current

    // buildWsUrl is async (mints a single-use ticket so the JWT never lands
    // in the URL). Resolve, then re-check we're still the live generation —
    // the user may have unmounted or switched endpoints during the await.
    const wsParams = paramsKey ? Object.fromEntries(new URLSearchParams(paramsKey)) : undefined

    api.buildWsUrl(url, wsParams, { local }).then((wsUrl) => {
      if (isCleanedUpRef.current || gen !== generationRef.current) return
      const ws = new WebSocket(wsUrl)

      ws.onopen = () => {
        if (gen !== generationRef.current) return
        setConnected(true)
        retryCountRef.current = 0
      }
      ws.onclose = () => {
        if (gen !== generationRef.current) return
        setConnected(false)
        if (autoReconnect && !isCleanedUpRef.current) {
          const delay = Math.min(reconnectInterval * Math.pow(2, retryCountRef.current), 30000)
          retryCountRef.current += 1
          armReconnect(delay)
        }
      }
      ws.onmessage = (event) => {
        if (isCleanedUpRef.current || gen !== generationRef.current) return
        if (raw) {
          onMessageRef.current?.(event.data as T)
          return
        }
        try {
          const data = JSON.parse(event.data) as T
          onMessageRef.current?.(data)
        } catch {
          onMessageRef.current?.(event.data as T)
        }
      }

      wsRef.current = ws
    }).catch(() => {
      // Ticket mint failed and no token fallback — silently skip; the
      // reconnect timer (if enabled) will retry.
      if (autoReconnect && !isCleanedUpRef.current && gen === generationRef.current) {
        armReconnect(reconnectInterval)
      }
    })
  }, [url, paramsKey, local, raw, autoReconnect, reconnectInterval, armReconnect])

  // Sync the latest connect into the ref so the close-handler closure
  // always reaches the freshest version (deps may have changed since
  // the original WebSocket instance was created).
  useEffect(() => {
    connectRef.current = connect
  }, [connect])

  useEffect(() => {
    isCleanedUpRef.current = false
    // A fresh mount — or a url/params change — starts backoff over: the new
    // endpoint shouldn't inherit the previous one's accumulated delay.
    retryCountRef.current = 0
    connect()
    return () => {
      // On unmount this flag retires everything; on a url/params change the
      // re-run's connect() bumps the generation instead, which is what
      // actually retires the superseded socket (the flag is back to false by
      // the time its close event arrives).
      isCleanedUpRef.current = true
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current)
        reconnectTimerRef.current = null
      }
      wsRef.current?.close()
      wsRef.current = null
    }
  }, [connect])

  const send = useCallback((data: string | Record<string, unknown>) => {
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(typeof data === 'string' ? data : JSON.stringify(data))
    }
  }, [])

  return { connected, send, ws: wsRef }
}
