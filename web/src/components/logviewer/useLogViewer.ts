import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import {
  getParser,
  hasParsedView,
  parseLogLines,
  type LogEntry,
  type LogParser,
  type ParsedLogEntry,
} from '@/lib/logParsers'
import { getLogLevel, ROW_HEIGHT, showsParsedView, type LogLevel } from './logViewUtils'

/** How near its end a log counts as read to the end. */
const END_SLACK_PX = 40
/** An entry of two lines before it is measured. */
const CARD_HEIGHT = 58

export interface UseLogViewerOptions {
  sourceId: string | null
  lines: string[]
  viewMode: 'raw' | 'parsed'
  /** Entries of two lines and more in place of columns: a phone. */
  stacked: boolean
  /** The text to mark in the lines. */
  highlight: string
}

/**
 * State machinery of the log viewer: parsed-entry memoization, virtual
 * scrolling, and following a log's end for as long as the reader stands at it.
 * Pair with <LogTable viewer={…} />.
 */
export function useLogViewer({ sourceId, lines, viewMode, stacked, highlight }: UseLogViewerOptions) {
  // The ref stays internal; consumers get a callback-ref setter so no ref
  // object is read during render.
  const containerRef = useRef<HTMLDivElement | null>(null)
  const setContainerEl = useCallback((el: HTMLDivElement | null) => {
    containerRef.current = el
  }, [])

  const parsedEntries = useMemo<LogEntry[]>(() => {
    if (!sourceId || viewMode !== 'parsed' || !hasParsedView(sourceId)) return []
    return parseLogLines(sourceId, lines)
  }, [sourceId, viewMode, lines])

  const activeParser: LogParser<ParsedLogEntry> | null = sourceId ? getParser(sourceId) : null

  // Determine which data the virtualizer operates on
  const isParsedMode = showsParsedView(viewMode, !!activeParser, parsedEntries)
  const rowCount = !sourceId || lines.length === 0 ? 0 : isParsedMode ? parsedEntries.length : lines.length

  const rowVirtualizer = useVirtualizer({
    count: rowCount,
    getScrollElement: () => containerRef.current,
    estimateSize: () => (stacked ? CARD_HEIGHT : ROW_HEIGHT),
    overscan: stacked ? 12 : 30,
  })
  useEffect(() => { rowVirtualizer.measure() }, [stacked, sourceId, rowVirtualizer])

  // The view follows new lines while the reader stands at the end, and leaves
  // them where they are when they do not.
  const [atEnd, setAtEnd] = useState(true)
  const following = useRef(true)
  const onScroll = useCallback(() => {
    const el = containerRef.current
    if (!el) return
    const end = el.scrollHeight - el.scrollTop - el.clientHeight <= END_SLACK_PX
    following.current = end
    setAtEnd(end)
  }, [])
  const toEnd = useCallback(() => {
    following.current = true
    setAtEnd(true)
    if (rowCount > 0) rowVirtualizer.scrollToIndex(rowCount - 1, { align: 'end' })
  }, [rowCount, rowVirtualizer])

  // Another log, or another question of it, opens at its end.
  useLayoutEffect(() => { following.current = true; setAtEnd(true) }, [sourceId, highlight])

  const before = useRef<string[]>([])
  useEffect(() => {
    const was = before.current
    before.current = lines
    if (rowCount === 0) return
    if (following.current) {
      rowVirtualizer.scrollToIndex(rowCount - 1, { align: 'end' })
      return
    }
    // Earlier lines came in above: the line that stood first stays where it is.
    const added = lines.length - was.length
    if (added > 0 && was.length > 0 && lines[lines.length - 1] === was[was.length - 1]) {
      rowVirtualizer.scrollToIndex(added, { align: 'start' })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lines, rowCount, stacked])

  // Memoized log levels (avoid per-row regex on each render)
  const logLevels = useMemo<Array<LogLevel | null>>(() => lines.map(getLogLevel), [lines])

  return {
    setContainerEl,
    onScroll,
    atEnd,
    toEnd,
    highlight,
    stacked,
    logLevels,
    parsedEntries,
    activeParser,
    isParsedMode,
    rowVirtualizer,
  }
}

export type LogViewer = ReturnType<typeof useLogViewer>
