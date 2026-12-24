import { useState, useEffect, useCallback, useRef, useMemo, Fragment, lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'
import { PageHeader } from '@/components/PageHeader'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import {
  Folder,
  File,
  FileText,
  Upload,
  FolderPlus,
  FilePlus2,
  RefreshCw,
  Download,
  Pencil,
  Trash2,
  ChevronRight,
  Home,
  Loader2,
  Copy,
  X,
  ArrowUp,
  ArrowDown,
  LayoutGrid,
  List as ListIcon,
  FolderInput,
  Server,
  MoreHorizontal,
  Lock,
  FileArchive,
  PackageOpen,
  Eye,
  EyeOff,
  ChevronDown,
  SquareTerminal,
} from 'lucide-react'
import { toast } from 'sonner'
import { api, type ApiError } from '@/lib/api'
import { terminalDirHref } from '@/lib/serverLinks'
import { useServerScope } from '@/hooks/useServerScope'
import { useConfirm } from '@/components/ConfirmDialog'
import { usePrompt } from '@/components/PromptDialog'
import { TypeToConfirmDialog } from '@/components/TypeToConfirmDialog'
import { ListLoadState } from '@/components/ListLoadState'
import { formatBytes, formatDate, parentPath, pathJoin, downloadBlob, cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { SearchInput } from '@/components/SearchInput'
import { Checkbox } from '@/components/ui/checkbox'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  ContextMenu,
  ContextMenuTrigger,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
} from '@/components/ui/context-menu'
import type { EditorTarget } from './files/components/FileEditorDialog'

/**
 * The editor arrives when a file is opened, not when a directory is listed.
 *
 * Monaco and its language workers are 3.5 MB, and a static import put them in
 * this page's chunk — so browsing to /files pulled the whole editor down
 * before knowing whether anything would be edited. Measured on the running
 * panel: the file manager transferred 5.49 MB against 1.79 MB for the
 * dashboard, and most visits here are navigation, not editing.
 */
const FileEditorDialog = lazy(() =>
  import('./files/components/FileEditorDialog').then((m) => ({ default: m.FileEditorDialog })),
)
import { FilePreviewDialog, type PreviewTarget } from './files/components/FilePreviewDialog'
import { isTextFile } from './files/components/fileLanguages'
import { useFileView, useVisibleEntries, sortEntries, isDirLike, type SortKey } from './files/useFileView'
import { FileGrid } from './files/components/FileGrid'
import { useInnerTrigger } from './files/innerTrigger'
import { useVirtualRows, VIRTUALIZE_THRESHOLD } from './files/useVirtualRows'
import { FileCardList } from './files/components/FileCardList'
import { FolderPickerDialog } from './files/components/FolderPickerDialog'
import { PermissionsDialog } from './files/components/PermissionsDialog'
import { TrashDialog } from './files/components/TrashDialog'
import { UploadLimitDialog } from './files/components/UploadLimitDialog'
import { limitCanRise, limitFrom, overLimit } from './files/uploadLimit'
import type { EntryAction } from './files/entryActions'
import { listKey } from './files/listKeys'

import type { FileEntry } from '@/types/api'


// The actions that stay visible in a desktop row. Everything else moves into
// the overflow menu — eight icons in a line is a target-picking problem, not a
// toolbar.
const PRIMARY_ACTIONS = new Set(['edit', 'download', 'delete'])

// The orders the sort menu offers, as `key:direction`. Size and time come
// biggest and newest first, as a click on their column starts.
const SORT_CHOICES = ['name:asc', 'name:desc', 'modTime:desc', 'modTime:asc', 'size:desc', 'size:asc'] as const

// A row of the listing as it is drawn. The phone's cards and the desktop's
// table are both rendered, one of them hidden by the breakpoint, and both carry
// the row's index.
function shownRow(root: HTMLElement | null, index: number): HTMLElement | undefined {
  return Array.from(root?.querySelectorAll<HTMLElement>(`[data-row-index="${index}"]`) ?? [])
    .find((el) => el.getClientRects().length > 0)
}

// A row acts on the path the server gave it. Built from the folder now open and
// the row's name, it meant another file whenever the two had come apart: a slow
// folder still showing the last one's rows, Back pressed under a dialog.
const entryPath = (entry: FileEntry) => entry.path

export default function Files() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const prompt = usePrompt()
  const navigate = useNavigate()
  const { href } = useServerScope()
  const fileInputRef = useRef<HTMLInputElement>(null)

  // The directory lives in the URL, not only in component state.
  //
  // It used to be state alone, so the browser's Back button had nothing to go
  // back to: three folders deep, Back left the file manager entirely rather
  // than stepping up one level. The URL was also unshareable — "look at
  // /opt/stacks/immich" meant describing the clicks — and a refresh dropped
  // you at /.
  const [searchParams, setSearchParams] = useSearchParams()
  const pathParam = searchParams.get('path') || '/'

  // Core state
  const [currentPath, setCurrentPath] = useState(pathParam)
  const [files, setFiles] = useState<FileEntry[]>([])
  const [loading, setLoading] = useState(true)
  // Why the folder could not be listed. Shown where the listing goes: a toast
  // was gone in four seconds and left "This folder is empty" behind it.
  const [loadError, setLoadError] = useState<string | null>(null)
  const currentPathRef = useRef(currentPath)
  useEffect(() => { currentPathRef.current = currentPath }, [currentPath])

  // Follow the URL when it changes underneath us — a Back/Forward press, or a
  // link someone pasted. Writing the URL happens in navigateTo; this is the
  // read side, and it must not write back or the two would ping-pong.
  useEffect(() => {
    setCurrentPath((prev) => (prev === pathParam ? prev : pathParam))
  }, [pathParam])

  // Editor dialog state
  const [editorTarget, setEditorTarget] = useState<EditorTarget | null>(null)
  const [previewTarget, setPreviewTarget] = useState<PreviewTarget | null>(null)
  // Entries queued for a move, and the picker that chooses where. Move is the
  // one operation the server has always supported and the UI never offered:
  // rename joined the new name onto the current directory, so it could not
  // leave it.
  const [moveTargets, setMoveTargets] = useState<FileEntry[] | null>(null)
  const [permissionsTarget, setPermissionsTarget] = useState<FileEntry | null>(null)
  const [trashOpen, setTrashOpen] = useState(false)
  // Shared by every table row: one instance is enough because only one press
  // is ever in flight, and a hook cannot be called inside the row map.
  const rowTrigger = useInnerTrigger()

  // Upload state
  const [uploading, setUploading] = useState(false)
  const [uploadProgress, setUploadProgress] = useState<
    { fileName: string; percent: number; index: number; total: number } | null
  >(null)
  const uploadAbortRef = useRef<AbortController | null>(null)
  // The server's upload limit, behind the Upload button's menu.
  const [limitOpen, setLimitOpen] = useState(false)
  const limitTriggerRef = useRef<HTMLButtonElement>(null)
  const limitAsked = useRef(false)
  // Drop-target depth. dragenter/dragleave fire for every child element the
  // pointer crosses, so a boolean flickers the overlay off the moment the
  // cursor moves over a row; counting keeps it stable.
  const dragDepth = useRef(0)
  const [dragActive, setDragActive] = useState(false)
  // Which machine's filesystem this is. In a cluster the same page targets a
  // different host depending on the node picker, and a path like /etc looks
  // identical on every one of them — deleting the right file on the wrong
  // machine is a mistake the UI was doing nothing to prevent.
  const [nodeName, setNodeName] = useState<string | null>(null)

  // Search state
  const [searchQuery, setSearchQuery] = useState('')
  const [searchActive, setSearchActive] = useState(false)
  const [searchResults, setSearchResults] = useState<FileEntry[]>([])
  const [searchTruncated, setSearchTruncated] = useState(false)
  const [searchCount, setSearchCount] = useState(0)
  const [searchLoading, setSearchLoading] = useState(false)

  // Multi-select state
  const [picked, setSelectedPaths] = useState<Set<string>>(new Set())
  const [bulkDeleting, setBulkDeleting] = useState(false)
  const [bulkProgress, setBulkProgress] = useState<{ current: string; index: number; total: number } | null>(null)
  const [bulkDeleteRequest, setBulkDeleteRequest] = useState<{ paths: string[]; dirCount: number } | null>(null)
  // A flag rather than an AbortController: the requests already in flight
  // should finish rather than leave a half-deleted directory, so cancelling
  // means "stop starting new ones".
  const bulkCancelRef = useRef(false)

  // The first listing after mount says whether this server has the folder the
  // address names. Switching servers remounts the page, so a folder the new
  // server lacks opens the root; any other refusal stays on screen as it is.
  // The query setter is read through a ref: React Router makes a new one with
  // every change of the query, and the listing must not reload for that.
  const pathChecked = useRef(false)
  const setSearchParamsRef = useRef(setSearchParams)
  useEffect(() => { setSearchParamsRef.current = setSearchParams }, [setSearchParams])

  const fetchFiles = useCallback(async () => {
    const first = !pathChecked.current
    pathChecked.current = true
    // An answer that lands after the folder changed is the folder left behind:
    // leaving a folder still loading showed its entries under the new path.
    const current = () => currentPathRef.current === currentPath
    try {
      setLoading(true)
      setLoadError(null)
      const data = await api.listFiles(currentPath)
      if (!current()) return
      setFiles(data || [])
    } catch (err: unknown) {
      if (!current()) return
      if (first && currentPath !== '/' && (err as ApiError).code === 'NOT_FOUND') {
        setSearchParamsRef.current((prev) => { prev.delete('path'); return prev }, { replace: true })
        setCurrentPath('/')
        return
      }
      setLoadError(err instanceof Error ? err.message : t('files.fetchFailed'))
      setFiles([])
    } finally {
      if (current()) setLoading(false)
    }
  }, [currentPath, t])

  useEffect(() => {
    fetchFiles()
  }, [fetchFiles])

  // Clear selection and exit search mode whenever the directory changes
  useEffect(() => {
    setSelectedPaths(new Set())
    setSearchActive(false)
    setSearchResults([])
  }, [currentPath])

  // Search
  const exitSearch = () => {
    setSearchActive(false)
    setSearchQuery('')
    setSearchResults([])
    setSearchTruncated(false)
    setSearchCount(0)
    setSelectedPaths(new Set())
  }

  const searchAsked = useRef(0)
  const handleSearch = async () => {
    const q = searchQuery.trim()
    if (!q) {
      exitSearch()
      return
    }
    setSearchLoading(true)
    setSelectedPaths(new Set())
    const pathAtStart = currentPathRef.current
    const asked = ++searchAsked.current
    try {
      const data = await api.searchFiles(pathAtStart, q)
      // The folder was left, or another search asked since.
      if (currentPathRef.current !== pathAtStart || asked !== searchAsked.current) return
      setSearchResults(data.results || [])
      setSearchCount(data.count || 0)
      setSearchTruncated(!!data.truncated)
      setSearchActive(true)
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('files.searchFailed')
      toast.error(message)
    } finally {
      setSearchLoading(false)
    }
  }

  // Copy
  // Move one or more entries into a chosen directory. Uses the rename route,
  // which takes two absolute paths and creates the missing parent — a
  // different directory in the destination is a move, not a rename.
  const performMove = async (entries: FileEntry[], destDir: string) => {
    const pathAtStart = currentPathRef.current
    let moved = 0
    const failed: string[] = []
    for (const entry of entries) {
      const from = entryPath(entry)
      const to = pathJoin(destDir, entry.name)
      if (from === to) continue
      try {
        await api.renamePath(from, to)
        moved += 1
      } catch (err: unknown) {
        const status = (err as { status?: number })?.status
        failed.push(
          status === 409
            ? t('files.moveExists', { name: entry.name, defaultValue: '{{name}} already exists there' })
            : `${entry.name}: ${err instanceof Error ? err.message : ''}`,
        )
      }
    }
    if (moved > 0) toast.success(t('files.moveSuccess', { count: moved, defaultValue: 'Moved {{count}}' }))
    // Name what failed. "Moved 37, 3 failed" without saying which three leaves
    // the operator to find them by hand.
    for (const message of failed.slice(0, 5)) toast.error(message)
    if (failed.length > 5) {
      toast.error(t('files.andMoreFailed', { count: failed.length - 5, defaultValue: 'and {{count}} more failed' }))
    }
    setSelectedPaths(new Set())
    if (searchActive) await handleSearch()
    else if (currentPathRef.current === pathAtStart) await fetchFiles()
  }

  // Pack a selection. The name is suggested rather than demanded — a single
  // folder becomes folder.tar.gz, a mixed selection takes the directory's name.
  const handleArchive = async (entries: FileEntry[]) => {
    if (entries.length === 0) return
    const base = entries.length === 1
      ? entries[0].name
      : (currentPath.split('/').filter(Boolean).pop() || 'archive')
    const name = await prompt({
      title: t('files.archiveTitle', { defaultValue: 'Create archive' }),
      description: t('files.archiveDescription', { count: entries.length, defaultValue: 'Packing {{count}} entries' }),
      defaultValue: `${base}.tar.gz`,
      confirmLabel: t('files.createArchive', { defaultValue: 'Create' }),
    })
    const trimmed = name?.trim()
    if (!trimmed) return
    const format = trimmed.toLowerCase().endsWith('.zip') ? 'zip' : 'tar.gz'
    const pathAtStart = currentPathRef.current
    const busy = toast.loading(t('files.archiving'))
    try {
      await api.createArchive(entries.map((e) => entryPath(e)), pathJoin(pathAtStart, trimmed), format)
      toast.success(t('files.archiveCreated', { name: trimmed, defaultValue: '{{name}} created' }))
      setSelectedPaths(new Set())
      if (currentPathRef.current === pathAtStart) await fetchFiles()
    } catch (err: unknown) {
      const status = (err as { status?: number })?.status
      toast.error(status === 409
        ? t('files.archiveExists', { name: trimmed, defaultValue: '{{name}} already exists' })
        : (err instanceof Error ? err.message : t('files.archiveFailed', { defaultValue: 'Could not create the archive' })))
    } finally {
      toast.dismiss(busy)
    }
  }

  // Unpack into a folder of the archive's own name, so extracting into a busy
  // directory does not scatter a hundred files through it.
  const handleExtract = async (entry: FileEntry) => {
    const stem = entry.name.replace(/\.(tar\.gz|tgz|tar|zip)$/i, '')
    const dest = await prompt({
      title: t('files.extractTitle', { defaultValue: 'Extract archive' }),
      description: entry.path,
      defaultValue: pathJoin(currentPath, stem),
      confirmLabel: t('files.extract', { defaultValue: 'Extract' }),
    })
    const trimmed = dest?.trim()
    if (!trimmed) return
    const pathAtStart = currentPathRef.current
    const extract = async (overwrite: boolean) => {
      const busy = toast.loading(t('files.extracting'))
      try {
        return await api.extractArchive(entryPath(entry), trimmed, { overwrite })
      } finally {
        toast.dismiss(busy)
      }
    }
    // The server has written nothing yet: it names what extracting would replace.
    const mayReplace = (details: Record<string, string> = {}) => {
      const named = (details.names ?? '').split('\n')
      const count = Number(details.count) || named.length
      const names = named.join(', ')
      return confirm({
        title: t('files.extractExistsTitle', { count }),
        description: t('files.extractExists', { names: count > named.length ? t('files.extractExistsMore', { names, count: count - named.length }) : names }),
        confirmLabel: t('files.replace', { defaultValue: 'Replace' }),
        danger: true,
      })
    }
    try {
      const result = await extract(false).catch(async (err: ApiError) => {
        if (err.code !== 'DESTINATION_EXISTS') throw err
        return (await mayReplace(err.details)) ? extract(true) : null
      })
      if (!result) return
      toast.success(t('files.extracted', { count: result.entries, defaultValue: 'Extracted {{count}} entries' }))
      if (result.skipped) toast.warning(t('files.extractedSkipped', { count: result.skipped }))
      if (currentPathRef.current === pathAtStart) await fetchFiles()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('files.extractFailed', { defaultValue: 'Could not extract the archive' }))
    }
  }

  const isArchiveName = (name: string) => /\.(tar\.gz|tgz|tar|zip)$/i.test(name)

  const handleCopy = async (entry: FileEntry) => {
    const dir = entry.path.replace(/\/[^/]*$/, '') || '/'
    const dotIndex = entry.isDir ? -1 : entry.name.lastIndexOf('.')
    const suggested =
      dotIndex > 0
        ? `${entry.name.slice(0, dotIndex)}-copy${entry.name.slice(dotIndex)}`
        : `${entry.name}-copy`
    const dest = await prompt({
      title: t('files.copyTitle'),
      description: entry.path,
      defaultValue: pathJoin(dir, suggested),
      confirmLabel: t('files.copy'),
    })
    const trimmed = dest?.trim()
    if (!trimmed || trimmed === entry.path) return
    const pathAtStart = currentPathRef.current
    const busy = toast.loading(t('files.copying'))
    try {
      await api.copyPath(entry.path, trimmed)
      toast.success(t('files.copySuccess'))
      if (searchActive) {
        await handleSearch()
      } else if (currentPathRef.current === pathAtStart) {
        await fetchFiles()
      }
    } catch (err: unknown) {
      const status = (err as { status?: number })?.status
      if (status === 409) {
        toast.error(t('files.copyExists'))
      } else {
        const message = err instanceof Error ? err.message : t('files.copyFailed')
        toast.error(message)
      }
    } finally {
      toast.dismiss(busy)
    }
  }

  // Multi-select helpers
  const toggleSelected = (path: string) => {
    setSelectedPaths((prev) => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })
  }

  // Delete a selection, reporting as it goes.
  //
  // This used to be a bare loop behind one spinner: forty serial DELETEs with
  // no indication of where it had got to, no way to stop it, and a closing
  // toast reading "Deleted 37, 3 failed" that named none of the three — the
  // operator was left to find them by eye. Worse, the Cancel button beside it
  // only cleared the selection, so pressing it looked like a stop while files
  // kept disappearing.
  const runBulkDelete = async (paths: string[]) => {
    setBulkDeleting(true)
    bulkCancelRef.current = false
    const failures: string[] = []
    let done = 0
    // The server says per entry whether it went to the trash or, being on
    // another filesystem than the trash, was removed outright.
    let permanent = 0
    for (const [index, p] of paths.entries()) {
      if (bulkCancelRef.current) break
      setBulkProgress({ current: p.split('/').pop() || p, index: index + 1, total: paths.length })
      try {
        const { trashed } = await api.deletePath(p)
        done += 1
        if (!trashed) permanent += 1
      } catch (err: unknown) {
        failures.push(`${p}: ${err instanceof Error ? err.message : ''}`)
      }
    }
    const cancelled = bulkCancelRef.current
    setBulkProgress(null)
    setBulkDeleting(false)
    setSelectedPaths(new Set())

    if (done > permanent) {
      toast.success(t('files.bulkDeleted', { count: done - permanent }), {
        action: { label: t('files.openTrash'), onClick: () => setTrashOpen(true) },
      })
    }
    if (permanent > 0) toast.warning(t('files.bulkDeletedPermanently', { count: permanent }))
    if (cancelled) {
      // Say what actually happened. A cancel part-way through is not "nothing
      // happened", and pretending otherwise leaves the operator with a wrong
      // model of their own filesystem.
      toast.info(t('files.bulkCancelled', {
        done,
        remaining: paths.length - done - failures.length,
        defaultValue: 'Stopped after {{done}} — {{remaining}} left untouched',
      }))
    }
    for (const message of failures.slice(0, 5)) toast.error(message)
    if (failures.length > 5) {
      toast.error(t('files.andMoreFailed', { count: failures.length - 5 }))
    }

    if (searchActive) await handleSearch()
    else await fetchFiles()
  }

  // Above this many entries the confirmation asks for the count to be typed.
  // Small selections stay one click; a bulk delete of a whole directory should
  // cost a deliberate keystroke.
  const typeToConfirmThreshold = 5

  const handleBulkDelete = async () => {
    const paths = Array.from(selectedPaths)
    if (paths.length === 0) return

    const entries = displayedFiles.filter((e) => selectedPaths.has(entryPath(e)))
    const dirCount = entries.filter((e) => e.isDir).length

    if (paths.length > typeToConfirmThreshold) {
      setBulkDeleteRequest({ paths, dirCount })
      return
    }

    // Name what is going, rather than only counting it. "Delete 4 items?" tells
    // the operator nothing about whether they picked the right four.
    const names = entries.map((e) => e.name)
    const ok = await confirm({
      title: t('files.deleteSelected'),
      description: (
        <span>
          {t('files.deleteSelectedConfirm', { count: paths.length })}
          <span className="mt-2 block font-mono text-caption text-muted-foreground">
            {names.join(', ')}
          </span>
          {dirCount > 0 && (
            <span className="mt-2 block text-warning">
              {t('files.deleteDirWarning', {
                count: dirCount,
                defaultValue: '{{count}} of these are folders — everything inside goes too.',
              })}
            </span>
          )}
        </span>
      ),
      confirmLabel: t('files.deleteSelected'),
      danger: true,
    })
    if (!ok) return
    await runBulkDelete(paths)
  }

  // Breadcrumb segments
  const pathSegments = currentPath
    .split('/')
    .filter((segment) => segment.length > 0)

  // Every navigation goes through here, so the URL and the state move
  // together. Pushing a history entry is the point: it is what makes Back step
  // up a directory instead of leaving the page. Only `path` changes: the
  // address's other parameters (the server it names) stay.
  const navigateTo = (path: string) => {
    setCurrentPath(path)
    const next = new URLSearchParams(searchParams)
    if (path === '/') next.delete('path')
    else next.set('path', path)
    setSearchParams(next)
  }

  const navigateToSegment = (index: number) => {
    if (index < 0) {
      navigateTo('/')
    } else {
      const path = '/' + pathSegments.slice(0, index + 1).join('/')
      navigateTo(path)
    }
  }

  const handleDirectoryClick = (entry: FileEntry) => {
    navigateTo(entryPath(entry))
  }

  // Edit file
  const editMaxBytes = 5 * 1024 * 1024 // 5 MB; server also enforces similar cap
  const handleEditFile = async (entry: FileEntry) => {
    // Route by what the file IS, before anything else.
    //
    // Every non-directory used to land in Monaco. A PNG or a database came
    // back as a string of replacement characters, rendered as mojibake with
    // Save enabled — and saving wrote those characters over the original. The
    // listing's kind is derived from the name, so it is a hint; the read
    // endpoint sniffs the bytes and refuses a non-text file outright, which
    // catches an extensionless binary this branch would have missed.
    if (entry.kind === 'image' || entry.kind === 'binary') {
      setPreviewTarget({
        path: entryPath(entry),
        name: entry.name,
        size: entry.size,
        kind: entry.kind,
      })
      return
    }
    // Server caps /files/read at 5 MB. If the user opens a larger file the
    // editor open path produces a confusing 400 even after the size warning;
    // route them to download instead — that's almost always what they meant.
    // Single guard: every editor-open path funnels through this handler.
    if (entry.size > editMaxBytes) {
      // A download, so not drawn as a danger, and the button says what it does.
      const ok = await confirm({
        title: t('files.editorTooLargeTitle'),
        description: t('files.editorTooLarge', { size: formatBytes(entry.size) }),
        confirmLabel: t('files.download'),
      })
      if (ok) void handleDownload(entry)
      return
    }
    setEditorTarget({ path: entryPath(entry), name: entry.name })
  }

  // Fetch a file and hand it to the browser as a download. Split out from
  // handleDownload so callers that already hold an absolute path — the preview
  // dialog, search results — do not have to fabricate a FileEntry.
  const downloadByPath = async (filePath: string, name: string) => {
    try {
      const blob = await api.downloadFile(filePath)
      downloadBlob(blob, name)
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('files.downloadFailed'))
    }
  }

  // Download file
  const handleDownload = async (entry: FileEntry) => {
    // Prefer the entry's own absolute path. Re-joining onto currentPath is
    // wrong for anything that did not come from the current directory —
    // search results carry a path from wherever they were found.
    await downloadByPath(entryPath(entry), entry.name)
  }

  // New file
  const handleCreateFile = async () => {
    const name = await prompt({
      title: t('files.newFileTitle'),
      description: t('files.newFileDescription', { path: currentPath }),
      placeholder: t('files.fileNamePlaceholder'),
      // A default rather than an empty box. Typing "memo" produced a file with
      // no extension, which then opened as plain text anyway but told the
      // operator nothing about what it was.
      defaultValue: 'untitled.txt',
      confirmLabel: t('files.createFile'),
    })
    if (!name?.trim()) return
    let fileName = name.trim()
    // A name with no dot gets .txt. Dotfiles are left alone — ".env" is a
    // complete name, not an extensionless one.
    if (!fileName.startsWith('.') && !fileName.includes('.')) fileName += '.txt'
    const pathAtStart = currentPathRef.current
    try {
      // createOnly, or typing the name of an existing file EMPTIES it — the
      // dialog says create and the effect was erase, with no warning and no
      // way back.
      const filePath = pathJoin(pathAtStart, fileName)
      await api.writeFile(filePath, '', { createOnly: true })
      toast.success(t('files.fileCreated'))
      if (currentPathRef.current === pathAtStart) await fetchFiles()
      // Open it. Creating an empty file and stopping meant finding it again in
      // the listing before a single character could be typed into it.
      setEditorTarget({ path: filePath, name: fileName })
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('files.fileCreateFailed')
      toast.error(message)
    }
  }

  // New folder
  const handleCreateFolder = async () => {
    const name = await prompt({
      title: t('files.newFolderTitle'),
      description: t('files.newFolderDescription', { path: currentPath }),
      placeholder: t('files.folderNamePlaceholder'),
      confirmLabel: t('files.createFolder'),
    })
    if (!name?.trim()) return
    const pathAtStart = currentPathRef.current
    try {
      await api.createDir(pathJoin(pathAtStart, name.trim()))
      toast.success(t('files.folderCreated'))
      if (currentPathRef.current === pathAtStart) await fetchFiles()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('files.folderCreateFailed')
      toast.error(message)
    }
  }

  // Upload file
  const handleUploadClick = () => {
    fileInputRef.current?.click()
  }

  // Files refused for size, said in one toast. Its button opens the limit
  // dialog only when a higher limit could let one of them in: at the most a
  // server takes, the dialog could only lower it. The dialog gives the focus
  // back to what had it when it opened, and the toast's button is gone by
  // then: hand it to Upload options, where the menu's way in leaves it too.
  const tellRefused = (files: File[], limit: number | null) => {
    const name = files.map((f) => f.name).join(', ')
    if (!limitCanRise(limit, files.map((f) => f.size))) {
      toast.error(t('files.uploadLimit.tooLargeCeiling', { name }))
      return
    }
    toast.error(limit === null ? t('files.uploadLimit.tooLarge', { name }) : t('files.uploadLimit.tooLargeLimit', { name, limit }), {
      action: {
        label: t('files.uploadLimit.change'),
        onClick: () => {
          limitTriggerRef.current?.focus()
          setLimitOpen(true)
        },
      },
    })
  }

  // Upload a batch, whether it arrived through the picker or a drop.
  //
  // The abort controller is what makes the Cancel button real: before it, the
  // X on the progress dialog did nothing and the only way to stop an upload
  // was to reload the page.
  const uploadFiles = async (list: File[]) => {
    if (list.length === 0) return
    const controller = new AbortController()
    uploadAbortRef.current = controller
    setUploading(true)
    const pathAtStart = currentPathRef.current
    // The limit of the server shown, read for each batch so a change in the
    // dialog counts: a file over it is not sent. Unknown when the read fails,
    // and the server stays the judge either way.
    const knownLimit = await api.getSettings().then((s) => limitFrom(s.max_upload_size), () => null)
    // Told when the batch is done: the progress dialog is modal until then,
    // and a toast's button under it cannot be pressed.
    const refused: File[] = []
    let refusedLimit: number | null = null
    try {
      for (const [index, file] of list.entries()) {
        if (overLimit(file.size, knownLimit)) {
          refused.push(file)
          refusedLimit = knownLimit
          continue
        }
        setUploadProgress({ fileName: file.name, percent: 0, index: index + 1, total: list.length })
        try {
          await api.uploadFile(pathAtStart, file, (percent) => {
            setUploadProgress({ fileName: file.name, percent, index: index + 1, total: list.length })
          }, { signal: controller.signal })
          toast.success(t('files.uploadSuccess', { name: file.name }))
        } catch (err: unknown) {
          if (controller.signal.aborted) break
          const status = (err as { status?: number })?.status
          if (status === 409) {
            // The server refuses to clobber unless asked. Ask.
            const replace = await confirm({
              title: t('files.uploadExistsTitle', { defaultValue: 'Replace existing file?' }),
              description: t('files.uploadExists', { name: file.name, defaultValue: '{{name}} already exists in this folder.' }),
              confirmLabel: t('files.replace', { defaultValue: 'Replace' }),
              danger: true,
            })
            if (replace) {
              // Its own try: a failure here used to leave the loop as an
              // unhandled rejection, untold, with the rest of the batch never
              // sent.
              try {
                await api.uploadFile(pathAtStart, file, (percent) => {
                  setUploadProgress({ fileName: file.name, percent, index: index + 1, total: list.length })
                }, { overwrite: true, signal: controller.signal })
                toast.success(t('files.uploadSuccess', { name: file.name }))
              } catch (again: unknown) {
                if (controller.signal.aborted) break
                toast.error(`${file.name}: ${again instanceof Error ? again.message : t('files.uploadFailed')}`)
              }
            }
            continue
          }
          if ((err as { code?: string })?.code === 'FILE_TOO_LARGE') {
            // The limit is this server's, and the dialog changes it here. The
            // refusal names the limit that refused it; an older server's does not.
            refused.push(file)
            refusedLimit = limitFrom((err as { details?: Record<string, string> }).details?.limit_mb) ?? knownLimit
            continue
          }
          toast.error(`${file.name}: ${err instanceof Error ? err.message : t('files.uploadFailed')}`)
        }
      }
    } finally {
      uploadAbortRef.current = null
      setUploadProgress(null)
      setUploading(false)
      if (fileInputRef.current) fileInputRef.current.value = ''
      if (refused.length > 0) tellRefused(refused, refusedLimit)
      if (currentPathRef.current === pathAtStart) await fetchFiles()
    }
  }

  const handleFileSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const selectedFiles = e.target.files
    if (!selectedFiles || selectedFiles.length === 0) return
    await uploadFiles(Array.from(selectedFiles))
  }

  // Delete
  const handleDelete = async (entry: FileEntry) => {
    // The row's own path, and shown: the folder can change under the dialog
    // (the browser's Back), and the name alone then meant another file.
    const target = entryPath(entry)
    const ok = await confirm({
      title: t('files.deleteTitle', { name: entry.name }),
      description: (
        <>
          <span className="block">{t('files.deleteConfirm')}</span>
          <span className="mt-2 block break-all font-mono text-caption text-muted-foreground">{target}</span>
        </>
      ),
      confirmLabel: t('files.contextMenu.delete'),
      danger: true,
    })
    if (!ok) return
    try {
      const { trashed } = await api.deletePath(target)
      // A delete on another filesystem than the trash cannot be moved there
      // and is removed outright; that is the one the operator must be told.
      if (trashed) {
        toast.success(t('files.deleteSuccess', { name: entry.name }), {
          action: { label: t('files.openTrash'), onClick: () => setTrashOpen(true) },
        })
      } else {
        toast.warning(t('files.deletedPermanently', { name: entry.name }))
      }
      if (currentPathRef.current === parentPath(target)) await fetchFiles()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('files.deleteFailed')
      toast.error(message)
    }
  }

  // Rename
  const handleRename = async (entry: FileEntry) => {
    const newName = await prompt({
      title: t('files.renameTitle'),
      description: t('files.renameDescription', { name: entry.name }),
      defaultValue: entry.name,
      confirmLabel: t('files.renameAction'),
    })
    const trimmed = newName?.trim()
    if (!trimmed || trimmed === entry.name) return
    const target = entryPath(entry)
    const parent = parentPath(target)
    try {
      await api.renamePath(target, pathJoin(parent, trimmed))
      toast.success(t('files.renameSuccess'))
      if (currentPathRef.current === parent) await fetchFiles()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('files.renameFailed')
      toast.error(message)
    }
  }

  // Path input editing state
  const [editingPath, setEditingPath] = useState(false)
  const [pathInput, setPathInput] = useState(currentPath)
  const pathInputRef = useRef<HTMLInputElement>(null)

  const handlePathEditStart = () => {
    setPathInput(currentPath)
    setEditingPath(true)
    setTimeout(() => pathInputRef.current?.select(), 0)
  }

  const handlePathSubmit = () => {
    const normalized = pathInput.trim() || '/'
    setEditingPath(false)
    if (normalized !== currentPath) {
      navigateTo(normalized.startsWith('/') ? normalized : '/' + normalized)
    }
  }

  const handlePathKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter') {
      handlePathSubmit()
    } else if (e.key === 'Escape') {
      setEditingPath(false)
    }
  }

  useEffect(() => {
    let cancelled = false
    // Only meaningful in a cluster; a standalone panel has one filesystem and
    // naming it would be noise.
    if (!api.currentNode) {
      setNodeName(null)
      return
    }
    api.getClusterNodes()
      .then((data) => {
        if (cancelled) return
        const node = data?.nodes?.find((n) => n.id === api.currentNode)
        // Fall back to the id: a name we could not resolve is still better
        // than no indication of which machine this is.
        setNodeName(node?.name || api.currentNode)
      })
      .catch(() => { if (!cancelled) setNodeName(api.currentNode) })
    return () => { cancelled = true }
  }, [])

  // Ordering and the dotfile filter, both remembered per browser.
  const { sort, toggleSort, chooseSort, showHidden, toggleHidden, mode, setMode } = useFileView()
  const sortedFiles = useVisibleEntries(files, sort, showHidden)

  // Search results get the same ordering but keep every hit: a search for
  // ".env" that then hid its own results would be indefensible.
  const sortedSearchResults = useMemo(() => sortEntries(searchResults, sort), [searchResults, sort])

  // Rows currently shown: search results when searching, otherwise the directory listing.
  const displayedFiles = searchActive ? sortedSearchResults : sortedFiles

  // How many rows the dotfile filter is holding back, so the count is honest
  // about what it is not showing.
  const hiddenCount = useMemo(
    () => (showHidden ? 0 : files.filter((e) => e.name.startsWith('.')).length),
    [files, showHidden],
  )

  // What is selected is what is selected and on screen: dotfiles picked and
  // then hidden went with a bulk delete whose dialog did not name them.
  const selectedPaths = useMemo(() => {
    const shown = new Set(displayedFiles.map(entryPath))
    return new Set([...picked].filter((p) => shown.has(p)))
  }, [picked, displayedFiles])

  // Open a search-result row: navigate into dirs, files jump to the parent dir.
  const handleSearchResultClick = (entry: FileEntry) => {
    if (isDirLike(entry)) {
      const path = entry.path
      exitSearch()
      navigateTo(path)
      return
    }
    const dir = entry.path.replace(/\/[^/]*$/, '') || '/'
    exitSearch()
    navigateTo(dir)
  }

  // Open a row: navigate into dirs, open files in the editor.
  const openEntry = (entry: FileEntry) => {
    if (searchActive) {
      handleSearchResultClick(entry)
    } else if (isDirLike(entry)) {
      handleDirectoryClick(entry)
    } else {
      void handleEditFile(entry)
    }
  }

  // Arrow-key navigation over the listing.
  //
  // Every row's name was already a real button, so Tab reached them — but Tab
  // walks every control in every row, which on a directory of two hundred
  // files means a hundred presses to reach the next name. Arrow keys move the
  // focus from row name to row name; Enter then opens as the button does, and
  // Space selects. Bound on the page rather than per-row so it works before
  // anything inside the list has focus; which keys it may take is listKey's.
  const listRef = useRef<HTMLDivElement>(null)
  const [activeIndex, setActiveIndex] = useState(-1)

  // A row that no longer exists must not stay "active" — deleting the last
  // entry would otherwise leave the cursor pointing past the end.
  useEffect(() => {
    setActiveIndex((prev) => (prev >= displayedFiles.length ? displayedFiles.length - 1 : prev))
  }, [displayedFiles.length])

  // The row an arrow moved to, until its name has the focus.
  const pendingFocus = useRef(-1)
  const [focusRequests, setFocusRequests] = useState(0)

  const handleListKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (displayedFiles.length === 0) return
    const key = listKey({
      key: e.key, ctrlKey: e.ctrlKey, altKey: e.altKey, metaKey: e.metaKey,
      target: e.target as HTMLElement, currentTarget: e.currentTarget,
    })
    if (!key) return
    if (key.action === 'parent') {
      // Up a directory, the way a file manager is expected to behave.
      if (searchActive || currentPath === '/') return
      e.preventDefault()
      navigateToSegment(pathSegments.length - 2)
      return
    }
    e.preventDefault()
    if (key.action === 'toggle') {
      const entry = displayedFiles[key.row]
      if (!entry) return
      setActiveIndex(key.row)
      toggleSelected(entryPath(entry))
      return
    }
    const from = key.row >= 0 ? key.row : activeIndex
    const last = displayedFiles.length - 1
    const next = key.to === 'first' ? 0
      : key.to === 'last' ? last
      : key.to === 'next' ? Math.min(from + 1, last)
      : Math.max(from - 1, 0)
    setActiveIndex(next)
    pendingFocus.current = next
    setFocusRequests((n) => n + 1)
  }

  // Keep the active row on screen when the arrows walk past the fold.
  useEffect(() => {
    if (activeIndex < 0) return
    shownRow(listRef.current, activeIndex)?.scrollIntoView({ block: 'nearest' })
  }, [activeIndex])

  // Only window the list when it is big enough to be worth it. Windowing costs
  // a scroll container and breaks find-in-page for rows that are not rendered,
  // which is a bad trade on the tens-of-entries directory people actually open.
  const virtualized = displayedFiles.length > VIRTUALIZE_THRESHOLD
  const rows = useVirtualRows({
    count: displayedFiles.length,
    rowHeight: 45,
    enabled: virtualized,
  })
  const windowedFiles = virtualized ? displayedFiles.slice(rows.start, rows.end) : displayedFiles

  // Give the row an arrow moved to the focus. A long jump (Home, End) in a
  // windowed list lands on a row that is not drawn yet: the list is scrolled to
  // it first, and the focus follows once the window has moved.
  const { scrollEl: rowsScrollRef, start: rowsStart } = rows
  useEffect(() => {
    const index = pendingFocus.current
    if (index < 0) return
    const name = shownRow(listRef.current, index)?.querySelector<HTMLElement>('[data-row-open]')
    if (name) {
      pendingFocus.current = -1
      name.focus()
    } else if (virtualized && rowsScrollRef.current) {
      rowsScrollRef.current.scrollTop = index * 45
    } else {
      pendingFocus.current = -1
    }
  }, [focusRequests, rowsStart, virtualized, rowsScrollRef])

  // The column header's sort state. It belongs on the header cell: on the
  // button inside it aria-sort is not allowed and was ignored.
  const ariaSort = (column: SortKey) =>
    sort.key === column ? (sort.direction === 'asc' ? 'ascending' : 'descending') : 'none'

  // A real button, so the column is reachable by keyboard and announced as
  // sortable rather than being a bare clickable heading.
  const SortHeader = ({ column, label }: { column: SortKey; label: string }) => {
    const active = sort.key === column
    return (
      <button
        type="button"
        onClick={() => toggleSort(column)}
        className="inline-flex items-center gap-1 rounded-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
      >
        {label}
        {active && (sort.direction === 'asc'
          ? <ArrowUp className="h-3 w-3" aria-hidden="true" />
          : <ArrowDown className="h-3 w-3" aria-hidden="true" />)}
      </button>
    )
  }

  const allSelected = displayedFiles.length > 0 && displayedFiles.every((e) => selectedPaths.has(entryPath(e)))
  const selectAll = (on: boolean) => setSelectedPaths(on ? new Set(displayedFiles.map((e) => entryPath(e))) : new Set())

  const entryActions = (entry: FileEntry): EntryAction[] => [
    {
      key: 'edit',
      Icon: Pencil,
      show: !searchActive && !isDirLike(entry),
      rowOnly: true,
      label: t('files.edit'),
      menuLabel: t('files.contextMenu.edit'),
      onClick: () => void handleEditFile(entry),
    },
    {
      key: 'download',
      Icon: Download,
      show: !searchActive && !isDirLike(entry),
      label: t('files.download'),
      menuLabel: t('files.contextMenu.download'),
      onClick: () => void handleDownload(entry),
    },
    {
      key: 'terminal',
      Icon: SquareTerminal,
      show: isDirLike(entry),
      label: t('terminal.openHere'),
      menuLabel: t('terminal.openHere'),
      onClick: () => navigate(href(terminalDirHref(entryPath(entry)))),
    },
    {
      key: 'copy',
      Icon: Copy,
      show: true,
      label: t('files.copy'),
      menuLabel: t('files.copy'),
      onClick: () => void handleCopy(entry),
    },
    {
      key: 'move',
      Icon: FolderInput,
      show: true,
      label: t('files.move', { defaultValue: 'Move' }),
      menuLabel: t('files.moveTo', { defaultValue: 'Move to…' }),
      onClick: () => setMoveTargets([entry]),
    },
    {
      key: 'extract',
      Icon: PackageOpen,
      show: !isDirLike(entry) && isArchiveName(entry.name),
      label: t('files.extract', { defaultValue: 'Extract' }),
      menuLabel: t('files.extractTitle', { defaultValue: 'Extract archive' }),
      onClick: () => void handleExtract(entry),
    },
    {
      key: 'archive',
      Icon: FileArchive,
      show: true,
      label: t('files.archive', { defaultValue: 'Archive' }),
      menuLabel: t('files.archiveTitle', { defaultValue: 'Create archive' }),
      onClick: () => void handleArchive([entry]),
    },
    {
      key: 'permissions',
      Icon: Lock,
      show: !searchActive,
      label: t('files.permissions'),
      menuLabel: t('files.permissions'),
      onClick: () => setPermissionsTarget(entry),
    },
    {
      key: 'rename',
      Icon: Pencil,
      iconClassName: 'h-3 w-3',
      show: !searchActive,
      label: t('files.rename'),
      menuLabel: t('files.contextMenu.rename'),
      onClick: () => void handleRename(entry),
    },
    {
      key: 'delete',
      Icon: Trash2,
      show: !searchActive,
      destructive: true,
      label: t('common.delete'),
      menuLabel: t('files.contextMenu.delete'),
      onClick: () => void handleDelete(entry),
    },
  ]

  return (
    <div
      ref={listRef}
      className="relative space-y-4 outline-none"
      tabIndex={-1}
      onKeyDown={handleListKeyDown}
      onDragEnter={(e) => {
        // Only react to an actual file drag. Dragging text or a link inside
        // the page would otherwise arm an upload overlay for nothing.
        if (!e.dataTransfer?.types?.includes('Files')) return
        e.preventDefault()
        dragDepth.current += 1
        setDragActive(true)
      }}
      onDragOver={(e) => {
        if (!e.dataTransfer?.types?.includes('Files')) return
        // Without preventDefault the browser navigates away to the dropped
        // file — the default action for a drop is "open this".
        e.preventDefault()
        e.dataTransfer.dropEffect = 'copy'
      }}
      onDragLeave={() => {
        dragDepth.current = Math.max(0, dragDepth.current - 1)
        if (dragDepth.current === 0) setDragActive(false)
      }}
      onDrop={(e) => {
        if (!e.dataTransfer?.types?.includes('Files')) return
        e.preventDefault()
        dragDepth.current = 0
        setDragActive(false)
        if (searchActive) {
          // There is no single directory to drop into while showing results
          // gathered from all over the tree.
          toast.error(t('files.dropDuringSearch', { defaultValue: 'Leave search to upload here' }))
          return
        }
        void uploadFiles(Array.from(e.dataTransfer.files))
      }}
    >
      {dragActive && (
        <div className="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-2xl border-2 border-dashed border-primary bg-primary/5">
          <div className="flex items-center gap-2 rounded-xl bg-card px-4 py-2">
            <Upload className="h-4 w-4 text-primary" aria-hidden="true" />
            <span className="text-body font-medium">
              {t('files.dropHere', { path: currentPath, defaultValue: 'Drop to upload into {{path}}' })}
            </span>
          </div>
        </div>
      )}
      <PageHeader title={t('files.title')} />

      {/* Breadcrumb navigation / path input */}
      {editingPath ? (
        <div className="flex items-center gap-2">
          <Home className="h-4 w-4 text-muted-foreground shrink-0" />
          <Input
            ref={pathInputRef}
            value={pathInput}
            onChange={(e) => setPathInput(e.target.value)}
            onKeyDown={handlePathKeyDown}
            onBlur={handlePathSubmit}
            className="h-8 font-mono"
            placeholder="/"
            aria-label={t('files.editPath')}
            autoFocus
          />
        </div>
      ) : (
        <nav
          aria-label={t('files.breadcrumb')}
          className="-mx-2 flex items-center gap-1 overflow-x-auto rounded-md border border-transparent px-2 py-1.5 text-sm text-muted-foreground transition-colors cursor-text hover:border-border"
          onClick={handlePathEditStart}
        >
          {/* Name the machine before the path. In a cluster /etc looks the
              same on every host, and the sidebar that would otherwise say
              which one is not there on a phone. */}
          {nodeName && (
            <span
              className="mr-1 inline-flex shrink-0 items-center gap-1 rounded-md bg-warning/10 px-1.5 py-0.5 font-mono text-caption text-warning"
              title={t('files.browsingNode', { node: nodeName, defaultValue: 'Browsing {{node}}' })}
            >
              <Server className="h-3 w-3" aria-hidden="true" />
              {nodeName}
            </span>
          )}
          <button
            onClick={(e) => { e.stopPropagation(); navigateToSegment(-1) }}
            className="flex items-center gap-1 hover:text-foreground transition-colors shrink-0 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
          >
            <Home className="h-4 w-4" />
            <span>/</span>
          </button>
          {pathSegments.map((segment, index) => (
            <span key={index} className="flex items-center gap-1 shrink-0">
              <ChevronRight className="h-3 w-3" />
              <button
                onClick={(e) => { e.stopPropagation(); navigateToSegment(index) }}
                aria-current={index === pathSegments.length - 1 ? 'page' : undefined}
                className={
                  'rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ' +
                  (index === pathSegments.length - 1
                    ? 'font-medium text-foreground'
                    : 'hover:text-foreground transition-colors')
                }
              >
                {segment}
              </button>
            </span>
          ))}
          {/* Keyboard-accessible entry into path editing (the nav itself is click-only) */}
          <button
            onClick={(e) => { e.stopPropagation(); handlePathEditStart() }}
            title={t('files.editPath')}
            aria-label={t('files.editPath')}
            className="ml-1 shrink-0 p-0.5 hover:text-foreground transition-colors rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
          >
            <Pencil className="h-3 w-3" />
          </button>
        </nav>
      )}

      {/* Toolbar.
          Wraps, and the search box is fluid below sm. It used to be a single
          non-wrapping row holding a fixed 224px input and four buttons, which
          pushed Upload off the right edge of a 390px screen entirely — the
          control was not small, it was unreachable. The left half grows from
          its own width, not from zero: from zero it never wrapped, and at a
          laptop's width the buttons were drawn over the search box. */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-auto items-center gap-2 min-w-0">
          <span className="inline-flex items-center px-3 py-1 rounded-full text-body font-semibold bg-primary/10 text-primary shrink-0">
            {searchActive
              ? t('files.searchResultCount', { count: searchCount })
              : t('files.count', { count: displayedFiles.length })}
          </span>
          {hiddenCount > 0 && (
            <span className="hidden text-caption text-muted-foreground sm:inline">
              {t('files.hiddenCount', { count: hiddenCount, defaultValue: '{{count}} hidden' })}
            </span>
          )}
          <SearchInput
            className="min-w-0 flex-1 sm:w-56 sm:flex-none"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') handleSearch()
              else if (e.key === 'Escape' && searchActive) exitSearch()
            }}
            placeholder={t('files.searchPlaceholder')}
            aria-label={t('files.search')}
          >
            {(searchActive || searchQuery) && (
              <button
                type="button"
                onClick={exitSearch}
                title={t('files.searchClear')}
                aria-label={t('files.searchClear')}
                className="absolute right-3 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
              >
                {searchLoading ? <Loader2 className="h-4 w-4 animate-spin" /> : <X className="h-4 w-4" />}
              </button>
            )}
          </SearchInput>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {/* List stays the default: it shows size, date, owner and permissions
              at a glance and fits more rows. The grid is for looking at images,
              which is the one thing the list cannot do. */}
          <div className="flex items-center rounded-xl border p-0.5">
            <Button
              variant={mode === 'list' ? 'secondary' : 'ghost'}
              size="icon-xs"
              className="rounded-lg"
              onClick={() => setMode('list')}
              aria-pressed={mode === 'list'}
              title={t('files.viewList', { defaultValue: 'List' })}
              aria-label={t('files.viewList', { defaultValue: 'List' })}
            >
              <ListIcon />
            </Button>
            <Button
              variant={mode === 'grid' ? 'secondary' : 'ghost'}
              size="icon-xs"
              className="rounded-lg"
              onClick={() => setMode('grid')}
              aria-pressed={mode === 'grid'}
              title={t('files.viewGrid', { defaultValue: 'Grid' })}
              aria-label={t('files.viewGrid', { defaultValue: 'Grid' })}
            >
              <LayoutGrid />
            </Button>
          </div>
          <Button asChild variant="outline" size="sm">
            <Link to={href(terminalDirHref(currentPath))} title={t('terminal.openHere')} aria-label={t('terminal.openHere')}>
              <SquareTerminal />
              <span className="hidden sm:inline">{t('terminal.openHere')}</span>
            </Link>
          </Button>
          <Button
            variant="outline"
            size="sm"
           
            onClick={() => setTrashOpen(true)}
            title={t('files.trash', { defaultValue: 'Trash' })}
          >
            <Trash2 />
            <span className="hidden sm:inline">{t('files.trash', { defaultValue: 'Trash' })}</span>
          </Button>
          <Button
            variant="outline"
            size="sm"
           
            onClick={toggleHidden}
            // One name and the pressed state, not a name that flips with it:
            // "Hide dotfiles, pressed" read as the opposite of what was on.
            title={t('files.showHidden', { defaultValue: 'Show dotfiles' })}
            aria-label={t('files.showHidden', { defaultValue: 'Show dotfiles' })}
            aria-pressed={showHidden}
          >
            {showHidden ? <Eye /> : <EyeOff />}
            <span className="hidden sm:inline">
              {t('files.showHidden', { defaultValue: 'Show dotfiles' })}
            </span>
          </Button>
          <Button
            variant="outline"
            size="sm"
            onClick={fetchFiles}
            disabled={loading}
          >
            <RefreshCw className={loading ? 'animate-spin' : ''} />
            {t('common.refresh')}
          </Button>
          <Button
            variant="outline"
            size="sm"
            onClick={handleCreateFile}
          >
            <FilePlus2 />
            {t('files.newFile')}
          </Button>
          <Button
            variant="outline"
            size="sm"
            onClick={handleCreateFolder}
          >
            <FolderPlus />
            {t('files.newFolder')}
          </Button>
          <div className="flex">
            <Button
              size="sm"
              className="rounded-r-none"
              onClick={handleUploadClick}
              disabled={uploading}
            >
              {uploading ? (
                <Loader2 className="animate-spin" />
              ) : (
                <Upload />
              )}
              {t('files.upload')}
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  ref={limitTriggerRef}
                  size="icon-sm"
                  className="rounded-l-none border-l border-primary-foreground/25"
                  aria-label={t('files.uploadOptions')}
                  title={t('files.uploadOptions')}
                >
                  <ChevronDown />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent
                align="end"
                onCloseAutoFocus={(e) => {
                  // The dialog opens once the menu has let go, from its button:
                  // opened from the item, it handed the focus back to an item
                  // already gone, and closing it left the keyboard on the page.
                  if (!limitAsked.current) return
                  limitAsked.current = false
                  e.preventDefault()
                  limitTriggerRef.current?.focus()
                  setLimitOpen(true)
                }}
              >
                <DropdownMenuItem onSelect={() => { limitAsked.current = true }}>
                  {t('files.uploadLimit.menu')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={handleFileSelected}
          />
        </div>
      </div>

      {searchActive && searchTruncated && (
        <p className="text-body text-muted-foreground">
          {t('files.searchTruncated', { count: searchResults.length })}
        </p>
      )}

      {/* Bulk action bar */}
      {selectedPaths.size > 0 && (
        <div className="flex items-center justify-between rounded-lg border bg-secondary/40 px-3 py-2">
          <span className="text-body font-medium">
            {t('files.selectedCount', { count: selectedPaths.size })}
          </span>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="ghost" size="sm" onClick={() => setSelectedPaths(new Set())}>
              {t('common.cancel')}
            </Button>
            {/* Selecting rows used to lead to exactly one action. Deleting is
                rarely the only thing you want done to forty files. */}
            <Button
              variant="outline"
              size="sm"
             
              onClick={() => setMoveTargets(displayedFiles.filter((e) => selectedPaths.has(entryPath(e))))}
              disabled={bulkDeleting}
            >
              <FolderInput />
              {t('files.moveTo', { defaultValue: 'Move to…' })}
            </Button>
            <Button
              variant="outline"
              size="sm"
             
              onClick={() => void handleArchive(displayedFiles.filter((e) => selectedPaths.has(entryPath(e))))}
              disabled={bulkDeleting}
            >
              <FileArchive />
              {t('files.archive', { defaultValue: 'Archive' })}
            </Button>
            <Button variant="destructive" size="sm" onClick={handleBulkDelete} disabled={bulkDeleting}>
              {bulkDeleting ? <Loader2 className="animate-spin" /> : <Trash2 />}
              {t('files.deleteSelected')}
            </Button>
          </div>
        </div>
      )}

      {/* The table's header holds select-all and the sort columns. The phone's
          cards and the grid have no header, so they had neither: no way to
          select a folder's worth at once, and no "recently modified first". */}
      {displayedFiles.length > 0 && !(loadError && !searchActive) && (
        <div className={cn('flex items-center justify-between gap-2', mode === 'list' && 'md:hidden')}>
          <label className="flex min-h-11 items-center gap-2 px-1 text-body">
            <Checkbox checked={allSelected} onCheckedChange={(checked) => selectAll(checked === true)} />
            {t('files.selectAll')}
          </label>
          <Select
            value={`${sort.key}:${sort.direction}`}
            onValueChange={(value) => {
              const [key, direction] = value.split(':') as [SortKey, 'asc' | 'desc']
              chooseSort({ key, direction })
            }}
          >
            <SelectTrigger className="w-auto rounded-xl" aria-label={t('files.sortBy')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {SORT_CHOICES.map((choice) => (
                <SelectItem key={choice} value={choice}>{t(`files.sort_${choice.replace(':', '_')}`)}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}

      {/* The whole listing area is the background context target.
          It used to be a 40-pixel strip below the table, so right-clicking
          "empty space" meant finding a thin band by eye — the menu was there
          all along and effectively undiscoverable. A row or tile still wins:
          nested triggers resolve to the innermost one.

          The bottom padding is the part that matters at length. A minimum
          height alone only helps a short directory: five entries already fill
          240px exactly, the table's bottom becomes the trigger's bottom, and
          "empty space" is gone again — measured at zero slack. Padding sits
          inside the border box, so it is right-clickable and it survives a
          listing of any size. */}
      <ContextMenu>
        <ContextMenuTrigger asChild>
          <div
            className="min-h-[240px] pb-24"
          >
      {loadError && !searchActive ? (
        <ListLoadState loading={false} error={loadError} errorTitle={t('files.fetchFailed')} onRetry={() => void fetchFiles()} />
      ) : mode === 'grid' ? (
        <FileGrid
          entries={displayedFiles}
          loading={loading || searchLoading}
          emptyMessage={searchActive ? t('files.searchEmpty') : t('files.empty')}
          selectedPaths={selectedPaths}
          entryPath={entryPath}
          onToggleSelect={toggleSelected}
          onOpen={openEntry}
          actionsFor={entryActions}
          activeIndex={activeIndex}
        />
      ) : (
        <>
      {/* Phone view. The table below is six columns wide and simply does not
          fit a 390px screen — size, modified and permissions were off-screen
          entirely rather than merely cramped. */}
      <FileCardList
        entries={displayedFiles}
        loading={loading || searchLoading}
        emptyMessage={searchActive ? t('files.searchEmpty') : t('files.empty')}
        selectedPaths={selectedPaths}
        entryPath={entryPath}
        onToggleSelect={toggleSelected}
        onOpen={openEntry}
        actionsFor={entryActions}
        searchActive={searchActive}
      />

      {/* File listing table */}
      <div
        ref={rows.scrollRef}
        className={cn(
          'hidden rounded-2xl bg-card md:block',
          virtualized ? 'max-h-[calc(100vh-20rem)] overflow-auto' : 'overflow-hidden',
        )}
      >
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-10">
              <Checkbox
                checked={allSelected}
                onCheckedChange={(checked) => selectAll(checked === true)}
                aria-label={t('files.selectAll')}
              />
            </TableHead>
            <TableHead aria-sort={ariaSort('name')}><SortHeader column="name" label={t('files.name')} /></TableHead>
            <TableHead className="w-28" aria-sort={ariaSort('size')}><SortHeader column="size" label={t('files.size')} /></TableHead>
            <TableHead className="w-44" aria-sort={ariaSort('modTime')}><SortHeader column="modTime" label={t('files.modified')} /></TableHead>
            <TableHead className="w-32">{t('files.owner', { defaultValue: 'Owner' })}</TableHead>
            <TableHead className="w-28">{t('files.permissions')}</TableHead>
            <TableHead className="text-right w-36">{t('common.actions')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {displayedFiles.length === 0 && !loading && !searchLoading && (
            <TableRow>
              <TableCell colSpan={7} className="text-center text-muted-foreground py-8">
                {searchActive ? t('files.searchEmpty') : t('files.empty')}
              </TableCell>
            </TableRow>
          )}
          {loading && files.length === 0 && (
            <TableRow>
              <TableCell colSpan={7} className="text-center py-8">
                <div className="flex items-center justify-center gap-2 text-muted-foreground">
                  <Loader2 className="h-4 w-4 animate-spin" />
                  {t('files.loading')}
                </div>
              </TableCell>
            </TableRow>
          )}
          {virtualized && rows.padTop > 0 && (
            <TableRow aria-hidden="true"><TableCell colSpan={7} style={{ height: rows.padTop, padding: 0 }} /></TableRow>
          )}
          {windowedFiles.map((entry) => {
            const rowPath = entryPath(entry)
            const actions = entryActions(entry)
            return (
            <ContextMenu key={rowPath}>
              <ContextMenuTrigger asChild>
                <TableRow
                  {...rowTrigger}
                  data-row-index={displayedFiles.indexOf(entry)}
                  aria-selected={selectedPaths.has(rowPath)}
                  className={cn(
                    'cursor-pointer hover:bg-secondary/50',
                    displayedFiles.indexOf(entry) === activeIndex && 'bg-secondary/70 ring-1 ring-inset ring-ring/40',
                  )}
                  onClick={() => { setActiveIndex(displayedFiles.indexOf(entry)); openEntry(entry) }}
                >
                  <TableCell onClick={(e) => e.stopPropagation()}>
                    <Checkbox
                      checked={selectedPaths.has(rowPath)}
                      onCheckedChange={() => toggleSelected(rowPath)}
                      aria-label={entry.name}
                    />
                  </TableCell>
                  <TableCell>
                    {/* Real <button> so directories are keyboard-reachable (same
                        pattern as the DiskUsage rows); mouse users can still
                        click anywhere on the row. */}
                    <button
                      type="button"
                      data-row-open
                      onClick={(e) => { e.stopPropagation(); openEntry(entry) }}
                      className="flex items-center gap-2 w-full text-left rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                    >
                      {isDirLike(entry) ? (
                        <Folder className="h-4 w-4 text-blue-500 shrink-0" />
                      ) : isTextFile(entry.name) ? (
                        <FileText className="h-4 w-4 text-amber-500 shrink-0" />
                      ) : (
                        <File className="h-4 w-4 text-muted-foreground shrink-0" />
                      )}
                      {/* A long name, path or link target wraps rather than being
                          cut: the path and the target are shown nowhere else.
                          A windowed list keeps its rows one height, which its
                          arithmetic depends on, and the title carries the rest. */}
                      <div className="min-w-0" title={virtualized ? `${searchActive ? entry.path : entry.name}${entry.linkTarget ? ` → ${entry.linkTarget}` : ''}` : undefined}>
                        <span className={cn('block', virtualized ? 'truncate' : 'line-clamp-2 break-all')}>{entry.name}</span>
                        {searchActive && (
                          <span className={cn('block text-caption text-muted-foreground font-mono', virtualized ? 'truncate' : 'break-all')}>{entry.path}</span>
                        )}
                        {entry.linkTarget && (
                          <span className={cn('block font-mono text-caption text-muted-foreground', virtualized ? 'truncate' : 'break-all')}>
                            → {entry.linkTarget}
                          </span>
                        )}
                      </div>
                    </button>
                  </TableCell>
                  <TableCell className="text-muted-foreground text-sm">
                    {isDirLike(entry) ? '-' : formatBytes(entry.size)}
                  </TableCell>
                  <TableCell className="text-muted-foreground text-sm">
                    {formatDate(entry.modTime)}
                  </TableCell>
                  <TableCell className="truncate font-mono text-caption text-muted-foreground">
                    {entry.owner
                      ? `${entry.owner.user || entry.owner.uid}:${entry.owner.group || entry.owner.gid}`
                      : '-'}
                  </TableCell>
                  <TableCell className="text-muted-foreground text-caption font-mono">
                    {entry.mode || '-'}
                  </TableCell>
                  <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                    {/* The three actions people reach for stay as buttons; the
                        rest live behind one menu. Adding archive, extract and
                        permissions took the row to eight 24-pixel targets in a
                        line — the same mistake the phone layout had just
                        fixed, with Delete sitting next to Rename. */}
                    <div className="flex items-center justify-end gap-1">
                      {actions.filter((a) => a.show && PRIMARY_ACTIONS.has(a.key)).map((a) => (
                        <Button
                          key={a.key}
                          variant="ghost"
                          size="icon-xs"
                          title={a.label}
                          aria-label={a.label}
                          onClick={a.onClick}
                        >
                          <a.Icon className={a.iconClassName} />
                        </Button>
                      ))}
                      {actions.some((a) => a.show && !PRIMARY_ACTIONS.has(a.key)) && (
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button variant="ghost" size="icon-xs" aria-label={t('common.actions')}>
                              <MoreHorizontal />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            {actions.filter((a) => a.show && !PRIMARY_ACTIONS.has(a.key)).map((a) => (
                              <DropdownMenuItem
                                key={a.key}
                                variant={a.destructive ? 'destructive' : undefined}
                                onClick={a.onClick}
                              >
                                <a.Icon className="h-4 w-4" />
                                {a.menuLabel}
                              </DropdownMenuItem>
                            ))}
                          </DropdownMenuContent>
                        </DropdownMenu>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              </ContextMenuTrigger>
              <ContextMenuContent>
                <ContextMenuItem onClick={() => openEntry(entry)}>
                  {isDirLike(entry) ? (
                    <Folder className="h-4 w-4" />
                  ) : (
                    <FileText className="h-4 w-4" />
                  )}
                  {isDirLike(entry)
                    ? t('files.contextMenu.open')
                    : t('files.contextMenu.edit')}
                </ContextMenuItem>
                {actions.filter((a) => !a.rowOnly && a.show).map((a) => (
                  <Fragment key={a.key}>
                    {a.key === 'copy' && <ContextMenuSeparator />}
                    <ContextMenuItem
                      variant={a.destructive ? 'destructive' : undefined}
                      onClick={a.onClick}
                    >
                      <a.Icon className="h-4 w-4" />
                      {a.menuLabel}
                    </ContextMenuItem>
                  </Fragment>
                ))}
              </ContextMenuContent>
            </ContextMenu>
            )
          })}
          {virtualized && rows.padBottom > 0 && (
            <TableRow aria-hidden="true"><TableCell colSpan={7} style={{ height: rows.padBottom, padding: 0 }} /></TableRow>
          )}
        </TableBody>
      </Table>
      </div>

        </>
      )}
          </div>
        </ContextMenuTrigger>
        <ContextMenuContent>
          <ContextMenuItem onClick={handleUploadClick}>
            <Upload className="h-4 w-4" />
            {t('files.upload')}
          </ContextMenuItem>
          <ContextMenuSeparator />
          <ContextMenuItem onClick={handleCreateFile}>
            <FilePlus2 className="h-4 w-4" />
            {t('files.newFile')}
          </ContextMenuItem>
          <ContextMenuItem onClick={handleCreateFolder}>
            <FolderPlus className="h-4 w-4" />
            {t('files.newFolder')}
          </ContextMenuItem>
          <ContextMenuSeparator />
          <ContextMenuItem onClick={fetchFiles}>
            <RefreshCw className="h-4 w-4" />
            {t('common.refresh')}
          </ContextMenuItem>
        </ContextMenuContent>
      </ContextMenu>

      {/* Edit file dialog. Mounted only once there is something to edit, so
          the import above is not triggered by merely landing on the page. */}
      {editorTarget && (
        <Suspense fallback={null}>
          <FileEditorDialog
            target={editorTarget}
            onOpenChange={(open) => { if (!open) setEditorTarget(null) }}
            onSaved={fetchFiles}
          />
        </Suspense>
      )}

      {/* Bulk delete progress. The Cancel here actually stops the run — the
          button that sat beside the Delete action only cleared the selection,
          so pressing it looked like a stop while files kept disappearing. */}
      {/* Its X and Escape stop the run, as the Cancel below does; they did nothing. */}
      <Dialog open={!!bulkProgress} onOpenChange={(open) => { if (!open) bulkCancelRef.current = true }}>
        <DialogContent className="sm:max-w-md" onPointerDownOutside={(e) => e.preventDefault()}>
          <DialogHeader>
            <DialogTitle>{t('files.deleting', { defaultValue: 'Deleting' })}</DialogTitle>
            <DialogDescription className="break-all font-mono">
              {bulkProgress?.current}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 py-2">
            <div className="h-1.5 overflow-hidden rounded-full bg-secondary">
              <div
                className="h-full rounded-full transition-[width] duration-200"
                style={{
                  width: `${bulkProgress ? Math.round((bulkProgress.index / bulkProgress.total) * 100) : 0}%`,
                  backgroundColor: 'var(--destructive)',
                }}
              />
            </div>
            <p className="text-center text-body text-muted-foreground">
              {t('files.deletingNth', {
                index: bulkProgress?.index ?? 0,
                total: bulkProgress?.total ?? 0,
                defaultValue: '{{index}} of {{total}}',
              })}
            </p>
          </div>
          <DialogFooter>
            <Button
              variant="outline"
             
              onClick={() => { bulkCancelRef.current = true }}
            >
              {t('common.cancel')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Past a handful of entries, deleting costs a typed confirmation. */}
      <TypeToConfirmDialog
        open={!!bulkDeleteRequest}
        onOpenChange={(open) => { if (!open) setBulkDeleteRequest(null) }}
        title={t('files.deleteSelected')}
        description={t('files.deleteManyWarning', {
          count: bulkDeleteRequest?.paths.length ?? 0,
          dirs: bulkDeleteRequest?.dirCount ?? 0,
          defaultValue:
            'About to move {{count}} entries, {{dirs}} of them folders, to the trash with everything inside them. Any on another disk than the trash are deleted permanently instead.',
        })}
        confirmPhrase={String(bulkDeleteRequest?.paths.length ?? '')}
        confirmLabel={t('files.deleteSelected')}
        loading={bulkDeleting}
        onConfirm={() => {
          const request = bulkDeleteRequest
          setBulkDeleteRequest(null)
          if (request) void runBulkDelete(request.paths)
        }}
      />

      <TrashDialog
        open={trashOpen}
        onOpenChange={setTrashOpen}
        onRestored={fetchFiles}
      />

      <UploadLimitDialog open={limitOpen} onOpenChange={setLimitOpen} />

      <PermissionsDialog
        entry={permissionsTarget}
        onOpenChange={(open) => { if (!open) setPermissionsTarget(null) }}
        onApplied={fetchFiles}
      />

      <FolderPickerDialog
        open={!!moveTargets}
        title={t('files.moveTitle', { defaultValue: 'Move to folder' })}
        description={
          moveTargets && moveTargets.length === 1
            ? entryPath(moveTargets[0])
            : t('files.moveCount', { count: moveTargets?.length ?? 0, defaultValue: '{{count}} items' })
        }
        initialPath={currentPath}
        confirmLabel={t('files.move', { defaultValue: 'Move' })}
        onOpenChange={(open) => { if (!open) setMoveTargets(null) }}
        onConfirm={(dest) => {
          const targets = moveTargets ?? []
          setMoveTargets(null)
          void performMove(targets, dest)
        }}
      />

      <FilePreviewDialog
        target={previewTarget}
        onOpenChange={(open) => { if (!open) setPreviewTarget(null) }}
        onDownload={(target) => {
          void downloadByPath(target.path, target.name)
          setPreviewTarget(null)
        }}
      />

      {/* Upload progress dialog */}
      <Dialog open={!!uploadProgress} onOpenChange={(open) => { if (!open) uploadAbortRef.current?.abort() }}>
        <DialogContent className="sm:max-w-md" onPointerDownOutside={(e) => e.preventDefault()}>
          <DialogHeader>
            <DialogTitle>{t('files.uploading')}</DialogTitle>
            <DialogDescription className="break-all">
              {uploadProgress?.fileName}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 py-2">
            <div className="h-1.5 rounded-full bg-secondary overflow-hidden">
              <div
                className="h-full rounded-full transition-[width] duration-300"
                style={{
                  width: `${uploadProgress?.percent ?? 0}%`,
                  backgroundColor: 'var(--primary)',
                }}
              />
            </div>
            <p className="text-center text-body text-muted-foreground">
              {uploadProgress && uploadProgress.total > 1
                ? t('files.uploadingNth', {
                    index: uploadProgress.index,
                    total: uploadProgress.total,
                    percent: uploadProgress.percent,
                    defaultValue: '{{index}} of {{total}} · {{percent}}%',
                  })
                : `${uploadProgress?.percent ?? 0}%`}
            </p>
          </div>
          <DialogFooter>
            {/* A real cancel. The dialog previously had no way out at all —
                an upload could only be stopped by reloading the page. */}
            <Button
              variant="outline"
             
              onClick={() => uploadAbortRef.current?.abort()}
            >
              {t('common.cancel')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
