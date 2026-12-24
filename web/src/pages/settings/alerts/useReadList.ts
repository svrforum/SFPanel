import { useCallback, useEffect, useState } from 'react'

/** A list of the server's. loaded and error are apart: a list that could not be read is not an empty one. */
export interface ReadList<T> {
  items: T[]
  loaded: boolean
  error: string | null
  /** The first answer has come, whether a list or a failure. */
  asked: boolean
  /** After a change: the old list stays until the new one is there. */
  reload: () => void
  /** After a failure. */
  retry: () => void
}

/** Reads a list and keeps it. read must stay the same function between renders. */
export function useReadList<T>(read: () => Promise<T[]>): ReadList<T> {
  const [items, setItems] = useState<T[]>([])
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [asked, setAsked] = useState(false)

  const reload = useCallback(() => {
    read()
      .then((list) => {
        setItems(list)
        setLoaded(true)
        setError(null)
      })
      .catch((err: unknown) => setError(err instanceof Error ? err.message : String(err)))
      .finally(() => setAsked(true))
  }, [read])
  const retry = useCallback(() => {
    setError(null)
    reload()
  }, [reload])

  useEffect(() => { reload() }, [reload])
  return { items, loaded, error, asked, reload, retry }
}
