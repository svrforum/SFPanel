import { useCallback, useEffect, useRef, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { AlertCircle, CheckCircle2, Loader2, Minimize2 } from 'lucide-react'
import { api } from '@/lib/api'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'

export interface SSEOutputState {
  open: boolean
  title: string
  output: string
  done: boolean
  error?: boolean
  /** Set aside: the command runs on and the shell shows a chip for it. */
  minimized?: boolean
}

const CLOSED: SSEOutputState = { open: false, title: '', output: '', done: false }

// One command's output at a time, held outside any page: the page that
// started it can be left and the command still has somewhere to write, and the
// shell can show it from anywhere (OutputTray).
//
// `owner` names the run the state belongs to. A page's functions write only
// while their run is the owner, so a second command started while one is still
// running cannot put its lines in the first one's log — it is refused instead.
let current: SSEOutputState = CLOSED
let owner = 0
let runs = 0
let hosts = 0
const listeners = new Set<() => void>()

function setCurrent(next: SSEOutputState) {
  current = next
  for (const listener of listeners) listener()
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

const running = () => current.open && !current.done

/** The command's output as the shell sees it, and how many pages are showing its dialog. */
// eslint-disable-next-line react-refresh/only-export-components
export function useOutputTask() {
  const state = useSyncExternalStore(subscribe, () => current)
  const hosted = useSyncExternalStore(subscribe, () => hosts)
  return { state, hosted }
}

/**
 * Starts a task and returns its number, or 0 when one is already running —
 * that one is brought back into view instead, and the caller sends nothing.
 */
// eslint-disable-next-line react-refresh/only-export-components
export function startOutputTask(title: string, opts: { minimized?: boolean; output?: string } = {}): number {
  if (running()) {
    setCurrent({ ...current, minimized: false })
    return 0
  }
  owner = ++runs
  setCurrent({ open: true, title, output: opts.output ?? '', done: false, minimized: opts.minimized })
  return owner
}

/** Whether a long command is running: one that shows its progress elsewhere asks before it starts. */
// eslint-disable-next-line react-refresh/only-export-components
export function outputTaskRunning(): boolean {
  return running()
}

/** Writes to the task's log; a task that is no longer the current one writes nowhere. */
// eslint-disable-next-line react-refresh/only-export-components
export function appendOutputTask(task: number, text: string) {
  if (task === 0 || task !== owner || !current.open) return
  setCurrent({ ...current, output: current.output + text })
}

/** Ends the task. Without `error` the log itself is read for a failure. */
// eslint-disable-next-line react-refresh/only-export-components
export function finishOutputTask(task: number, error?: boolean) {
  if (task === 0 || task !== owner || !current.open || current.done) return
  setCurrent({ ...current, done: true, error: error ?? outputHasError(current.output) })
}

/** Forgets the task with nothing left to read: one that ended before it had anything to show. */
// eslint-disable-next-line react-refresh/only-export-components
export function discardOutputTask(task: number) {
  if (task === 0 || task !== owner || !current.open) return
  setCurrent(CLOSED)
}

// eslint-disable-next-line react-refresh/only-export-components
export function setOutputMinimized(minimized: boolean) {
  if (current.open) setCurrent({ ...current, minimized })
}

// eslint-disable-next-line react-refresh/only-export-components
export function closeOutputTask() {
  if (current.open && current.done) setCurrent(CLOSED)
}


// A line an installer fails with: the panel's own "ERROR: …", and what the
// tools it runs print (apt's "E: ", git's "fatal:").
const ERROR_MARKER = /^\s*(ERROR:|error:|E:\s|fatal:)/m

// SSE installers emit "ERROR: …" lines then [DONE] even on failure, so the
// "done" flag alone can't tell success from failure. Scan the streamed output
// for an error marker to render the right state.
function outputHasError(output: string): boolean {
  return ERROR_MARKER.test(output)
}

/**
 * What runStream rejects with when the stream reported its own failure: the
 * endpoint answered 200 and then wrote "ERROR: …", a line the dialog already
 * shows, so a caller need not echo it.
 */
// eslint-disable-next-line react-refresh/only-export-components
export class StreamReportedError extends Error {}

// api.postTextStream throws technical, untranslated errors ("Stream failed
// (500)", "No stream"). Map those to a translated fallback; anything else
// (backend-provided messages) passes through.
// eslint-disable-next-line react-refresh/only-export-components
export function streamErrorMessage(err: unknown, fallback: string): string {
  if (
    err instanceof Error &&
    err.message &&
    !err.message.startsWith('Stream failed') &&
    err.message !== 'No stream'
  ) {
    return err.message
  }
  return fallback
}

export interface SSEOutput {
  state: SSEOutputState
  openOutput: (title: string) => void
  appendOutput: (text: string) => void
  finishOutput: () => void
  closeOutput: () => void
  runStream: (path: string, opts?: { body?: unknown; finishOnDone?: boolean }) => Promise<void>
}

/**
 * Streaming-output dialog state machine for long-running command surfaces
 * (Packages install/upgrade streams; adoptable by NetworkTailscale). Pair
 * with <OutputDialog state={output.state} onClose={output.closeOutput} />.
 *
 * Co-located with its dialog on purpose (one module owns the output-dialog
 * machinery), same trade-off as ConfirmDialog — the disables above/below
 * acknowledge the HMR fast-refresh cost.
 */
// eslint-disable-next-line react-refresh/only-export-components
export function useSSEOutput(): SSEOutput {
  const { t } = useTranslation()
  const state = useSyncExternalStore(subscribe, () => current)
  // The run this page started, or 0 when its start was refused.
  const mine = useRef(0)

  const openOutput = useCallback((title: string) => {
    mine.current = startOutputTask(title)
  }, [])

  const appendOutput = useCallback((text: string) => {
    appendOutputTask(mine.current, text)
  }, [])

  const finishOutput = useCallback(() => {
    finishOutputTask(mine.current)
  }, [])

  const closeOutput = useCallback(() => {
    closeOutputTask()
  }, [])

  // POST an SSE text-stream endpoint via api.postTextStream (which applies the
  // cluster ?node= scope) and pipe its `data:` lines into the dialog. `[DONE]`
  // finishes the dialog unless finishOnDone=false — callers that append their
  // own closing lines finish explicitly.
  //
  // A stream that reported a failure rejects with StreamReportedError once it
  // ends. postTextStream resolves on any 200, and every caller used to
  // announce success over a dialog that had just turned red.
  const runStream = useCallback(
    async (path: string, opts: { body?: unknown; finishOnDone?: boolean } = {}) => {
      // Refused at openOutput: nothing is sent, and the caller's own error
      // handling says why.
      if (mine.current === 0 || mine.current !== owner) throw new Error(t('common.output.busy'))
      let buffer = ''
      // Assigned in the chunk callback, which narrowing cannot see.
      let failure = null as string | null
      let sawDone = false
      await api.postTextStream(
        path,
        (chunk) => {
          buffer += chunk
          const lines = buffer.split('\n')
          buffer = lines.pop() || ''
          for (const line of lines) {
            if (!line.startsWith('data: ')) continue
            const data = line.slice(6)
            if (data === '[DONE]') {
              sawDone = true
              if (opts.finishOnDone !== false) finishOutput()
            } else {
              if (failure === null && ERROR_MARKER.test(data)) failure = data
              appendOutput(data + '\n')
            }
          }
        },
        opts.body !== undefined
          ? { body: JSON.stringify(opts.body), headers: { 'Content-Type': 'application/json' } }
          : {}
      )
      if (failure !== null) throw new StreamReportedError(failure.trim().replace(/^ERROR:\s*/, ''))
      // Every one of these streams ends with [DONE]. One that stops without it
      // was cut — a proxy timeout, a panel restart — and the server ends the
      // command with the request, so it did not finish. Callers announced
      // success for it.
      if (!sawDone) throw new Error(t('common.output.cutOff'))
    },
    [appendOutput, finishOutput, t]
  )

  return { state, openOutput, appendOutput, finishOutput, closeOutput, runStream }
}

// A stack's deploy marks its lines: what was pulled, what was recreated, and
// how each step ended. Other commands' lines carry none of these marks.
function lineTone(line: string): string | undefined {
  if (line.startsWith('✅')) return 'text-success'
  if (line.startsWith('❌')) return 'text-destructive'
  if (line.startsWith('[pull]')) return 'text-primary'
  if (line.startsWith('[recreate]')) return 'text-warning'
  return undefined
}

export function OutputDialog({ state, onClose, returnFocus, shell = false }: {
  state: SSEOutputState
  onClose: () => void
  /** The shell's own copy (OutputTray), shown when no page shows one: it does not count as a page's. */
  shell?: boolean
  /** Where the focus goes on closing when what opened the dialog is gone: an install card that went with the install. */
  returnFocus?: () => HTMLElement | null | undefined
}) {
  const { t } = useTranslation()
  const outputRef = useRef<HTMLDivElement>(null)
  // The dialog opens from a page's own button, and Radix hands the focus back
  // only to a DialogTrigger: closing it left the keyboard on the page's body.
  // It goes back to what had it when the dialog opened, or, when that went
  // with the command, to the page's returnFocus.
  const openedFrom = useRef<HTMLElement | null>(null)

  // Auto-scroll output to bottom as lines stream in
  useEffect(() => {
    if (outputRef.current) {
      outputRef.current.scrollTop = outputRef.current.scrollHeight
    }
  }, [state.output, state.minimized])

  // The shell shows the dialog itself only when no page is showing it.
  useEffect(() => {
    if (shell) return
    hosts += 1
    setCurrent(current)
    return () => {
      hosts -= 1
      setCurrent(current)
    }
  }, [shell])

  return (
    <Dialog
      open={state.open && !state.minimized}
      onOpenChange={(open) => {
        if (open) return
        // Dismissing a command that is still running sets it aside; it is
        // closed only once it has ended.
        if (state.done) onClose()
        else setOutputMinimized(true)
      }}
    >
      {/* No corner X while the command runs: the dialog cannot be closed
          then, only set aside with the button below. */}
      <DialogContent
        className="sm:max-w-2xl"
        showCloseButton={state.done}
        onOpenAutoFocus={() => {
          const active = document.activeElement
          openedFrom.current = active instanceof HTMLElement && active !== document.body ? active : null
        }}
        onCloseAutoFocus={(e) => {
          const from = openedFrom.current
          openedFrom.current = null
          const target = from?.isConnected ? from : returnFocus?.()
          if (!target) return
          e.preventDefault()
          target.focus()
        }}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            {!state.done && <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />}
            {state.done && state.error && (
              <AlertCircle className="h-4 w-4 text-destructive" aria-hidden="true" />
            )}
            {state.done && !state.error && (
              <CheckCircle2 className="h-4 w-4 text-success" aria-hidden="true" />
            )}
            {state.title}
          </DialogTitle>
          <DialogDescription>
            {!state.done
              ? t('common.output.operationRunning')
              : state.error
                ? t('common.output.operationFailed')
                : t('common.output.operationComplete')}
          </DialogDescription>
        </DialogHeader>
        <div ref={outputRef} className="dark bg-zinc-950 text-zinc-100 rounded-xl p-4 max-h-96 overflow-y-auto">
          <pre className="text-caption font-mono whitespace-pre-wrap break-words">
            {state.output
              ? state.output.split(/(?<=\n)/).map((line, i) => {
                  const tone = lineTone(line)
                  return tone ? <span key={i} className={tone}>{line}</span> : line
                })
              : t('common.output.waitingForOutput')}
          </pre>
        </div>
        <DialogFooter>
          {state.done ? (
            <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
          ) : (
            <Button variant="outline" onClick={() => setOutputMinimized(true)}>
              <Minimize2 aria-hidden="true" />
              {t('common.output.minimize')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
