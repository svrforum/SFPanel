import i18next from 'i18next'
import { clsx, type ClassValue } from "clsx"
import { extendTailwindMerge } from "tailwind-merge"

// The steps index.css adds to the type scale, the shadows and the easings,
// named for the merger. One it does not know it reads as a colour: `text-micro`
// followed by `text-primary` lost its size, and `text-sm` followed by
// `text-body` kept both.
const twMerge = extendTailwindMerge({
  extend: {
    theme: {
      text: ['display', 'title', 'heading', 'body', 'caption', 'micro'],
      shadow: ['float'],
      ease: ['standard'],
    },
  },
})

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes === 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let i = 0
  let size = bytes
  while (size >= 1024 && i < units.length - 1) {
    size /= 1024
    i++
  }
  return `${size.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

export function formatDate(value: string | number): string {
  const date = typeof value === 'number'
    ? new Date(value * 1000)
    : new Date(value)
  if (isNaN(date.getTime())) return '-'
  // In the interface's language, not the browser's: the two differ on a phone
  // set to English that reads the panel in Korean.
  return date.toLocaleString(i18next.language)
}

/** The day alone, for a column too narrow for the hour. */
export function formatDay(value: string | number): string {
  const date = new Date(typeof value === 'number' ? value * 1000 : value)
  return isNaN(date.getTime()) ? '-' : date.toLocaleDateString(i18next.language)
}

/** "17일 10시간", "3시간 5분", "5분" / "17d 10h", "3h 5m", "5m": the minutes stop mattering once there are days. */
export function formatUptime(seconds: number, lang = i18next.language): string {
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  const [dd, hh, mm] = (lang ?? '').startsWith('ko') ? ['일', '시간', '분'] : ['d', 'h', 'm']
  if (d > 0) return `${d}${dd} ${h}${hh}`
  if (h > 0) return `${h}${hh} ${m}${mm}`
  return `${m}${mm}`
}

// copyText copies text to the clipboard and returns whether it succeeded.
//
// The async Clipboard API (navigator.clipboard) is only exposed in a SECURE
// context — HTTPS or localhost. The panel is routinely served plain HTTP over a
// LAN IP (TLS is the reverse proxy's job), where navigator.clipboard is
// undefined and every copy button silently fails. So we try the modern API when
// available and fall back to a hidden <textarea> + execCommand('copy'), which
// works in non-secure contexts as long as it runs inside a user gesture (our
// callers all fire from onClick).
export async function copyText(text: string): Promise<boolean> {
  try {
    if (window.isSecureContext && navigator.clipboard) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // Permission denied or unavailable — fall through to the legacy path.
  }
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.top = '-9999px'
    ta.style.left = '-9999px'
    // Inside a modal the textarea has to live in the dialog. A modal traps
    // focus and pulls it back from anything outside, so a textarea in <body>
    // ended up unfocused with nothing selected — and execCommand('copy') still
    // returned true, so the button said "copied" over the old clipboard.
    const previous = document.activeElement as HTMLElement | null
    const host = previous?.closest('[role="dialog"]') ?? document.body
    host.appendChild(ta)
    ta.focus({ preventScroll: true })
    ta.select()
    ta.setSelectionRange(0, text.length)
    // Only a textarea that kept focus has anything selected to copy.
    const ok = document.activeElement === ta && document.execCommand('copy')
    ta.remove()
    // Give focus back — to the terminal, after its Ctrl+Shift+C.
    previous?.focus?.({ preventScroll: true })
    return ok
  } catch {
    return false
  }
}

// POSIX-style path helpers shared by the file/disk browsers (Files, DiskUsage)
// — each used to carry its own copies.
export function pathBasename(p: string): string {
  if (p === '/') return '/'
  const parts = p.replace(/\/+$/, '').split('/')
  return parts[parts.length - 1] || '/'
}

export function pathParent(p: string): string {
  const cleaned = p.replace(/\/+$/, '')
  const idx = cleaned.lastIndexOf('/')
  if (idx <= 0) return '/'
  return cleaned.slice(0, idx)
}

/** The folder a path is in; '/' for what is at the top. */
export function parentPath(path: string): string {
  return path.slice(0, path.lastIndexOf('/')) || '/'
}

export function pathJoin(...parts: string[]): string {
  const [first, ...rest] = parts
  const joined = [first.replace(/\/+$/, ''), ...rest.map((p) => p.replace(/^\/+/, ''))].join('/')
  return joined.replace(/\/+/g, '/') || '/'
}

// Single source for the cluster node status → color-class mapping. The same
// switch used to be copy-pasted in five components (NodeSelector, MoreMenu,
// cluster TreePanel, ClusterNodes, ClusterOverview) and had already grown a
// CSS-variable variant — one function keeps a future status grade or color
// change from drifting across surfaces.
export function nodeStatusColor(status: string): string {
  switch (status) {
    case 'online':
      return 'bg-success'
    case 'offline':
      return 'bg-destructive'
    default:
      return 'bg-muted-foreground'
  }
}

// Trigger a browser download for an in-memory blob. Callers used to inline the
// createElement('a') + objectURL dance (Security 2FA codes, Maintenance
// backups) — the revoke in a finally keeps the object URL from leaking when
// click() throws.
export function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  try {
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  } finally {
    URL.revokeObjectURL(url)
  }
}
