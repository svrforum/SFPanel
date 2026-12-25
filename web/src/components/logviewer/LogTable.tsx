import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { FileText, RefreshCw } from 'lucide-react'
import { cn } from '@/lib/utils'
import { entryWords, type ColumnDef, type ParsedLogEntry } from '@/lib/logParsers'
import {
  highlightText,
  LOG_LEVEL_COLORS,
  LOG_LEVEL_TEXT_COLORS,
  ROW_HEIGHT,
  type LogLevel,
} from './logViewUtils'
import type { LogViewer } from './useLogViewer'

// A floor that gives way on a short screen, where 500px was nearly the whole
// of it, and to the keyboard a search brings up.
const FLOOR = 'min-h-[min(300px,calc(var(--app-h,100dvh)*0.4))]'

// An entry on a phone: when and who in small, the message under it, whole on
// a tap. A line of columns had its message past the right edge.
function StackedEntry({ meta, message, level, highlight }: { meta: string; message: string; level: LogLevel | null; highlight: string }) {
  const [whole, setWhole] = useState(false)
  return (
    <button type="button" aria-expanded={whole} onClick={() => setWhole(!whole)} className="block w-full border-b border-white/5 px-3 py-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring">
      {meta && <span className="block text-caption text-gray-400 wrap-anywhere">{meta}</span>}
      <span className={cn('block text-caption whitespace-pre-wrap wrap-anywhere', !whole && 'line-clamp-4', level === 'error' || level === 'warn' ? LOG_LEVEL_TEXT_COLORS[level] : 'text-gray-200')}>
        {highlight ? highlightText(message, highlight) : message}
      </span>
    </button>
  )
}

/**
 * The virtualized log of the Logs page: column-driven parsed rendering (pills,
 * level colors, the text searched for marked) plus the raw line view, and on a
 * phone an entry of two lines and more. The scroll container carries the
 * viewer's containerRef, which following the end needs.
 */
export function LogTable({
  viewer,
  label,
  lines,
  loading,
  loadingText,
  emptyText,
  header,
  className,
}: {
  viewer: LogViewer
  /** Names the scrollable log region for a screen reader (the source's name). */
  label: string
  lines: string[]
  loading: boolean
  loadingText: string
  emptyText: string
  /** Above the first line, and scrolled away with it. */
  header?: ReactNode
  className?: string
}) {
  const { t } = useTranslation()
  const {
    setContainerEl,
    rowVirtualizer,
    parsedEntries,
    activeParser,
    isParsedMode,
    highlight,
    stacked,
    onScroll,
    logLevels,
  } = viewer

  const virtualItems = rowVirtualizer.getVirtualItems()
  const totalSize = rowVirtualizer.getTotalSize()
  // A line that reports something is told by its colour in either view.
  const levelText = (index: number) => {
    const level = logLevels[index]
    return level === 'error' || level === 'warn' ? LOG_LEVEL_TEXT_COLORS[level] : 'text-gray-300'
  }
  const columns = (activeParser?.columns ?? []) as ColumnDef<ParsedLogEntry>[]

  return (
    // The terminal's own surface tokens: the hard-coded #1e1e1e was a second
    // dark log surface beside --terminal, and its greys failed contrast on it.
    // A focusable region, so the keyboard can scroll it too.
    <div
      ref={setContainerEl}
      onScroll={onScroll}
      tabIndex={0}
      role="region"
      aria-label={label}
      className={cn('dark overflow-auto rounded-2xl bg-terminal text-terminal-foreground font-mono text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring', FLOOR, className)}
    >
      {loading && lines.length === 0 ? (
        <div className={cn('flex items-center justify-center h-full text-gray-400', FLOOR)}>
          <div className="text-center space-y-2">
            <RefreshCw className="h-8 w-8 mx-auto text-gray-500 animate-spin" />
            <p>{loadingText}</p>
          </div>
        </div>
      ) : lines.length === 0 ? (
        <div className={cn('flex items-center justify-center h-full text-gray-400', FLOOR)}>
          <div className="text-center space-y-2">
            <FileText className="h-12 w-12 mx-auto text-gray-500" />
            <p>{emptyText}</p>
          </div>
        </div>
      ) : stacked ? (
        <>
          {header}
          <div style={{ height: totalSize, position: 'relative' }}>
            {virtualItems.map(({ index, key, start }) => {
              const words = isParsedMode ? entryWords(activeParser, parsedEntries[index]) : { meta: '', message: lines[index] }
              return (
                <div key={key} ref={rowVirtualizer.measureElement} data-index={index} data-line={index} style={{ position: 'absolute', top: 0, left: 0, right: 0, transform: `translateY(${start}px)` }}>
                  <StackedEntry {...words} level={logLevels[index]} highlight={highlight} />
                </div>
              )
            })}
          </div>
        </>
      ) : isParsedMode ? (
        <>
        {header}
        <table className="border-collapse" style={{ tableLayout: 'fixed' }}>
          <colgroup>
            <col style={{ width: '3.5rem' }} />
            {columns.map((col) => (
              <col key={col.key} style={{ width: col.width }} />
            ))}
          </colgroup>
          <thead className="sticky top-0 z-10 bg-[color-mix(in_srgb,var(--terminal)_94%,white)]">
            <tr>
              <th
                className="select-none text-right px-3 py-1.5 text-gray-400 border-r border-gray-700/50 border-b border-b-gray-700/50 whitespace-nowrap"
                style={{ fontSize: '12px' }}
              >
                #
              </th>
              {columns.map((col) => (
                <th
                  key={col.key}
                  className="text-left px-3 py-1.5 text-gray-400 border-b border-b-gray-700/50 whitespace-nowrap text-[12px] font-semibold uppercase tracking-wider"
                >
                  {t(col.i18nKey)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {/* Top spacer for virtual scroll */}
            {virtualItems.length > 0 && virtualItems[0].start > 0 && (
              <tr><td colSpan={columns.length + 1} style={{ height: virtualItems[0].start, padding: 0, border: 0 }} /></tr>
            )}
            {virtualItems.map((virtualRow) => {
              const index = virtualRow.index
              const entry = parsedEntries[index]

              if (!entry.parsed) {
                return (
                  <tr
                    key={virtualRow.key}
                    data-line={index}
                    style={{ height: ROW_HEIGHT }}
                    className={`hover:bg-white/5`}
                  >
                    <td
                      className="select-none text-right px-3 py-0 text-gray-400 border-r border-gray-700/50 align-top whitespace-nowrap"
                      style={{ minWidth: '3.5rem', fontSize: '12px', lineHeight: '20px' }}
                    >
                      {index + 1}
                    </td>
                    <td
                      colSpan={columns.length}
                      className="px-3 py-0 whitespace-nowrap text-gray-400"
                      style={{ fontSize: '12px', lineHeight: '20px' }}
                    >
                      {highlight ? highlightText(entry.rawLine, highlight) : entry.rawLine}
                    </td>
                  </tr>
                )
              }

              return (
                <tr
                  key={virtualRow.key}
                  data-line={index}
                  style={{ height: ROW_HEIGHT }}
                  className={`hover:bg-white/5`}
                >
                  <td
                    className="select-none text-right px-3 py-0 text-gray-400 border-r border-gray-700/50 align-top whitespace-nowrap"
                    style={{ minWidth: '3.5rem', fontSize: '12px', lineHeight: '20px' }}
                  >
                    {index + 1}
                  </td>
                  {columns.map((col) => {
                    const rendered = col.render(entry as ParsedLogEntry)
                    return (
                      <td
                        key={col.key}
                        className={`px-3 py-0 text-left text-gray-200 whitespace-nowrap ${col.flex ? '' : 'overflow-hidden'}`}
                        style={{ fontSize: '12px', lineHeight: '20px' }}
                      >
                        {rendered.pill && rendered.color ? (
                          <span
                            className="inline-flex items-center px-1.5 py-0 rounded-full text-[12px] font-medium"
                            // The palette's own hex read 3.0-3.9:1 on its tint
                            // over the terminal surface; seven parts in ten of
                            // it with white reads 5.3:1 or more on both themes.
                            style={{
                              backgroundColor: `${rendered.color}20`,
                              color: `color-mix(in srgb, ${rendered.color} 70%, white)`,
                            }}
                          >
                            {rendered.text}
                          </span>
                        ) : col.flex ? (
                          <span className={levelText(index)}>
                            {highlight ? highlightText(rendered.text, highlight) : rendered.text}
                          </span>
                        ) : (
                          <span>{rendered.text}</span>
                        )}
                      </td>
                    )
                  })}
                </tr>
              )
            })}
            {/* Bottom spacer for virtual scroll */}
            {virtualItems.length > 0 && (
              <tr><td colSpan={columns.length + 1} style={{ height: totalSize - (virtualItems[virtualItems.length - 1]?.end ?? 0), padding: 0, border: 0 }} /></tr>
            )}
          </tbody>
        </table>
        </>
      ) : (
        /* Raw view — virtualized. A row is as wide as its line (at least the
           view), and the region scrolls sideways to its end: an ellipsis and
           a title left the rest of the line to a mouse hover alone. */
        <>
        {header}
        <div style={{ height: totalSize, position: 'relative' }}>
          <table className="w-full border-collapse" style={{ position: 'absolute', top: 0, left: 0, right: 0 }}>
            <tbody>
              {virtualItems.map((virtualRow) => {
                const index = virtualRow.index
                const line = lines[index]
                const level = logLevels[index]
                const levelBorder = level ? LOG_LEVEL_COLORS[level] : ''
                const lineText = level ? LOG_LEVEL_TEXT_COLORS[level] : 'text-gray-200'
                return (
                  <tr
                    key={virtualRow.key}
                    data-line={index}
                    style={{
                      height: ROW_HEIGHT,
                      position: 'absolute',
                      top: virtualRow.start,
                      left: 0,
                      minWidth: '100%',
                      display: 'flex',
                    }}
                    className={`hover:bg-white/5 ${levelBorder}`}
                  >
                    <td
                      className="select-none text-right px-3 py-0 text-gray-400 border-r border-gray-700/50 whitespace-nowrap shrink-0"
                      style={{ minWidth: '3.5rem', width: '3.5rem', fontSize: '12px', lineHeight: '20px' }}
                    >
                      {index + 1}
                    </td>
                    <td
                      className={`px-3 py-0 whitespace-nowrap flex-1 ${lineText}`}
                      style={{ fontSize: '12px', lineHeight: '20px' }}
                    >
                      {highlight ? highlightText(line, highlight) : line}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
        </>
      )}
    </div>
  )
}
