import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import {
  ArrowDown, ArrowUp, ChevronDown, ChevronRight, CloudUpload, Copy, Download, Ellipsis, Eye, FolderInput, FolderPlus, FolderUp, HardDrive,
  HardDriveDownload, House, LayoutGrid, Link2, List, Loader2, Pencil, Search, Trash2, Upload, X,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type MouseEvent as RMouseEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'
import { EmptyState, ErrorNote, formatBytes, Modal } from '../components/form'
import { Badge, Button, Card } from '../components/ui'
import { DriveDialog } from '../files/DriveDialog'
import { FolderPicker, NameDialog, ShareDialog } from '../files/dialogs'
import { crumbs, isImage, join, kindIcon, kindOf, kindTone, parentOf, previewable } from '../files/kinds'
import { PresenceStack, protocolLabel } from '../files/PresenceStack'
import { Preview } from '../files/Preview'
import { UploadPanel } from '../files/UploadPanel'
import { QuotaMeter, RequestDialog, RequestIcon, VersionsDialog, VersionsIcon } from '../protection/components'
import { api, fileUrl, type FileEntry } from '../lib/api'
import { formatDate, relativeTime } from '../lib/format'
import { byPerson, usePresence } from '../lib/presence'
import { readDrop, readInput, uploads, type Dropped } from '../lib/upload'

type SortKey = 'name' | 'size' | 'modTime'
const DND = 'application/x-portwell-paths'

function load<T>(key: string, def: T): T {
  try {
    const v = localStorage.getItem(key)
    return v ? (JSON.parse(v) as T) : def
  } catch {
    return def
  }
}
function save(key: string, v: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(v))
  } catch {
    /* private mode */
  }
}

export function Files() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [params, setParams] = useSearchParams()
  const path = params.get('path') || '/'
  const go = useCallback((p: string) => setParams(p === '/' ? {} : { path: p }), [setParams])

  const list = useQuery({ queryKey: ['files', path], queryFn: () => api.files(path), refetchInterval: 30_000 })
  const session = useQuery({ queryKey: ['session'], queryFn: api.session })
  const presence = usePresence(path, session.data?.user?.id)
  const [view, setView] = useState<'list' | 'grid'>(() => load('pw.files.view', 'list'))
  const [sort, setSort] = useState<{ key: SortKey; asc: boolean }>(() => load('pw.files.sort', { key: 'name', asc: true }))
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const anchor = useRef<string | null>(null)
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [dragDepth, setDragDepth] = useState(0)
  const [dropTarget, setDropTarget] = useState<string | null>(null)
  const [menu, setMenu] = useState<{ x: number; y: number; entry: FileEntry } | null>(null)
  const [dialog, setDialog] = useState<
    | { kind: 'mkdir' }
    | { kind: 'rename'; entry: FileEntry }
    | { kind: 'move' | 'copy'; paths: string[] }
    | { kind: 'delete'; paths: string[] }
    | { kind: 'share'; entry: FileEntry }
    | { kind: 'versions'; entry: FileEntry }
    | { kind: 'request'; entry: FileEntry }
    | { kind: 'drive' }
    | null
  >(null)
  const [previewAt, setPreviewAt] = useState<number | null>(null)
  const [uploadMenu, setUploadMenu] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)
  const dirInput = useRef<HTMLInputElement>(null)

  useEffect(() => save('pw.files.view', view), [view])
  useEffect(() => save('pw.files.sort', sort), [sort])
  useEffect(() => {
    setSelected(new Set())
    setQuery('')
    setDebounced('')
  }, [path])
  useEffect(() => {
    const id = setTimeout(() => setDebounced(query.trim()), 300)
    return () => clearTimeout(id)
  }, [query])
  useEffect(() => {
    dirInput.current?.setAttribute('webkitdirectory', '')
  }, [])

  const search = useQuery({ queryKey: ['search', path, debounced], queryFn: () => api.search(path, debounced), enabled: debounced.length >= 2 })
  const searching = debounced.length >= 2
  const perms = list.data?.permissions ?? []
  const atRoot = path === '/'
  // Upload/drop needs `upload`, new folder `mkdir`, rename/move `rename`.
  const canWrite = !atRoot && perms.includes('upload')
  const canMkdir = !atRoot && perms.includes('mkdir')
  const canRename = !atRoot && perms.includes('rename')
  const canDelete = !atRoot && perms.includes('delete')
  const canDownload = atRoot || perms.includes('download')
  const readOnly = !atRoot && !canWrite && !canMkdir && !canRename && !canDelete

  const entries = useMemo(() => {
    const src = searching ? (search.data?.entries ?? []) : (list.data?.entries ?? [])
    const dir = (a: FileEntry, b: FileEntry) => Number(b.isDir) - Number(a.isDir)
    const cmp = (a: FileEntry, b: FileEntry) => {
      if (sort.key === 'size') return a.size - b.size
      if (sort.key === 'modTime') return a.modTime.localeCompare(b.modTime)
      return a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' })
    }
    return [...src].sort((a, b) => dir(a, b) || (sort.asc ? cmp(a, b) : -cmp(a, b)))
  }, [list.data, search.data, searching, sort])
  const files = useMemo(() => entries.filter((e) => !e.isDir), [entries])
  const selEntries = entries.filter((e) => selected.has(e.path))

  // Refresh listings after changes, coalescing bursts (many uploads).
  const refreshTimer = useRef<number>(0)
  const refresh = useCallback(() => {
    window.clearTimeout(refreshTimer.current)
    refreshTimer.current = window.setTimeout(() => {
      qc.invalidateQueries({ queryKey: ['files'] })
      qc.invalidateQueries({ queryKey: ['search'] })
      qc.invalidateQueries({ queryKey: ['my-quota'] })
    }, 350)
  }, [qc])

  const startUpload = useCallback(
    async (dropped: Dropped[], dirs: string[], dir: string) => {
      for (const d of dirs) await api.mkdir(join(dir, d)).catch(() => {})
      if (dirs.length) refresh()
      if (dropped.length) uploads.add(dropped, dir, (dest, mode) => fileUrl.upload(dest, mode), refresh)
    },
    [refresh],
  )

  const mutate = useMutation({
    mutationFn: async (fn: () => Promise<unknown>) => fn(),
    onSuccess: () => {
      refresh()
      setSelected(new Set())
    },
  })

  const open = (e: FileEntry) => {
    if (e.isDir) return go(e.path)
    const i = files.findIndex((f) => f.path === e.path)
    if (previewable(e) && i >= 0) setPreviewAt(i)
    else window.location.href = fileUrl.download(e.path)
  }
  const download = (paths: string[]) => {
    const one = entries.find((e) => e.path === paths[0])
    window.location.href = paths.length === 1 && one && !one.isDir ? fileUrl.download(one.path) : fileUrl.zip(paths)
  }

  const click = (e: FileEntry, ev: RMouseEvent) => {
    const next = new Set(ev.metaKey || ev.ctrlKey ? selected : [])
    if (ev.shiftKey && anchor.current) {
      const a = entries.findIndex((x) => x.path === anchor.current)
      const b = entries.findIndex((x) => x.path === e.path)
      for (const x of entries.slice(Math.min(a, b), Math.max(a, b) + 1)) next.add(x.path)
    } else if ((ev.metaKey || ev.ctrlKey) && selected.has(e.path)) {
      next.delete(e.path)
    } else {
      next.add(e.path)
      anchor.current = e.path
    }
    setSelected(next)
  }
  const toggle = (e: FileEntry) => {
    const next = new Set(selected)
    if (next.has(e.path)) next.delete(e.path)
    else next.add(e.path)
    anchor.current = e.path
    setSelected(next)
  }

  // Keyboard shortcuts.
  useEffect(() => {
    const onKey = (ev: KeyboardEvent) => {
      const el = ev.target as HTMLElement
      if (dialog || previewAt !== null || el.closest('input, textarea, select, dialog, [contenteditable]')) return
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'a') {
        ev.preventDefault()
        setSelected(new Set(entries.map((e) => e.path)))
      } else if (ev.key === 'Escape') setSelected(new Set())
      else if ((ev.key === 'Delete' || ev.key === 'Backspace') && selected.size && canDelete) setDialog({ kind: 'delete', paths: [...selected] })
      else if (ev.key === 'F2' && selEntries.length === 1 && canRename) setDialog({ kind: 'rename', entry: selEntries[0] })
      else if (ev.key === 'Enter' && selEntries.length === 1) open(selEntries[0])
      else if (ev.key === 'Backspace' && !atRoot) go(parentOf(path))
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  })

  // ------------------------------------------------------------ drag & drop
  const isInternal = (ev: DragEvent) => ev.dataTransfer.types.includes(DND)
  const isFiles = (ev: DragEvent) => ev.dataTransfer.types.includes('Files')
  const onPageDragEnter = (ev: DragEvent) => {
    if (!isFiles(ev) || isInternal(ev)) return
    ev.preventDefault()
    setDragDepth((d) => d + 1)
  }
  const onPageDragLeave = (ev: DragEvent) => {
    if (!isFiles(ev) || isInternal(ev)) return
    setDragDepth((d) => Math.max(0, d - 1))
  }
  const onPageDrop = async (ev: DragEvent) => {
    ev.preventDefault()
    setDragDepth(0)
    setDropTarget(null)
    if (isInternal(ev) || !canWrite) return
    const { files: f, dirs } = await readDrop(ev.dataTransfer)
    startUpload(f, dirs, path)
  }
  const dragStart = (e: FileEntry, ev: DragEvent) => {
    if (atRoot || searching) return ev.preventDefault()
    const paths = selected.has(e.path) ? [...selected] : [e.path]
    if (!selected.has(e.path)) setSelected(new Set([e.path]))
    ev.dataTransfer.setData(DND, JSON.stringify(paths))
    ev.dataTransfer.effectAllowed = 'copyMove'
    const ghost = document.createElement('div')
    ghost.textContent = paths.length === 1 ? e.name : t('files.items', { count: paths.length })
    ghost.className = 'pw-drag-ghost'
    document.body.appendChild(ghost)
    ev.dataTransfer.setDragImage(ghost, 12, 12)
    setTimeout(() => ghost.remove(), 0)
  }
  const folderDrop = {
    over: (target: string) => (ev: DragEvent) => {
      if (!isInternal(ev) && !isFiles(ev)) return
      ev.preventDefault()
      ev.stopPropagation()
      ev.dataTransfer.dropEffect = isInternal(ev) && !(ev.ctrlKey || ev.altKey) ? 'move' : 'copy'
      setDropTarget(target)
    },
    leave: (target: string) => () => setDropTarget((d) => (d === target ? null : d)),
    drop: (target: string) => async (ev: DragEvent) => {
      ev.preventDefault()
      ev.stopPropagation()
      setDropTarget(null)
      setDragDepth(0)
      if (target === '/' ) return
      if (isInternal(ev)) {
        const paths = (JSON.parse(ev.dataTransfer.getData(DND) || '[]') as string[]).filter((p) => p !== target && parentOf(p) !== target && !target.startsWith(p + '/'))
        if (!paths.length) return
        const copy = ev.ctrlKey || ev.altKey
        mutate.mutate(() => (copy ? api.copy(paths, target) : api.move(paths, target)))
      } else {
        const { files: f, dirs } = await readDrop(ev.dataTransfer)
        startUpload(f, dirs, target)
      }
    },
  }

  // ------------------------------------------------------------ render helpers
  const actionsFor = (e: FileEntry): { key: string; icon: typeof Eye; label: string; run: () => void; danger?: boolean; hidden?: boolean }[] => {
    const paths = selected.has(e.path) && selected.size > 1 ? [...selected] : [e.path]
    const multi = paths.length > 1
    const rootShare = parentOf(e.path) === '/'
    return [
      { key: 'open', icon: e.isDir ? FolderInput : Eye, label: e.isDir ? t('files.open') : t('files.preview'), run: () => open(e), hidden: multi },
      { key: 'download', icon: Download, label: multi || e.isDir ? t('files.downloadZip') : t('files.download'), run: () => download(paths), hidden: !canDownload },
      { key: 'share', icon: Link2, label: t('files.shareLink'), run: () => setDialog({ kind: 'share', entry: e }), hidden: multi || rootShare },
      { key: 'request', icon: RequestIcon, label: t('request.action'), run: () => setDialog({ kind: 'request', entry: e }), hidden: multi || !e.isDir },
      { key: 'versions', icon: VersionsIcon, label: t('versions.action'), run: () => setDialog({ kind: 'versions', entry: e }), hidden: multi || e.isDir },
      { key: 'rename', icon: Pencil, label: t('files.rename'), run: () => setDialog({ kind: 'rename', entry: e }), hidden: multi || rootShare || !canRename },
      { key: 'move', icon: FolderUp, label: t('files.moveTo'), run: () => setDialog({ kind: 'move', paths }), hidden: rootShare || !canRename },
      { key: 'copy', icon: Copy, label: t('files.copyTo'), run: () => setDialog({ kind: 'copy', paths }), hidden: rootShare || !canDownload },
      { key: 'delete', icon: Trash2, label: t('files.delete'), run: () => setDialog({ kind: 'delete', paths }), danger: true, hidden: rootShare || !canDelete },
    ].filter((a) => !a.hidden)
  }

  const here = byPerson(presence.here)
  const sortBtn = (key: SortKey, label: string, className?: string) => (
    <button className={clsx('inline-flex items-center gap-1 hover:text-fg', sort.key === key && 'text-fg', className)} onClick={() => setSort({ key, asc: sort.key === key ? !sort.asc : true })}>
      {label}
      {sort.key === key && (sort.asc ? <ArrowUp className="size-3" /> : <ArrowDown className="size-3" />)}
    </button>
  )

  const Thumb = ({ e, big }: { e: FileEntry; big?: boolean }) => {
    const k = atRoot ? 'folder' : kindOf(e)
    const Icon = atRoot ? HardDrive : kindIcon[k]
    if (big && isImage(e) && e.size < 30 * 1024 * 1024) {
      return <img src={fileUrl.download(e.path, true)} alt="" loading="lazy" className="h-full w-full object-cover" draggable={false} />
    }
    return (
      <span className={clsx('grid shrink-0 place-items-center', big ? 'size-14 rounded-xl' : 'size-8 rounded-lg', atRoot ? 'bg-primary-soft text-primary-soft-fg' : kindTone[k])}>
        <Icon className={big ? 'size-7' : 'size-4'} strokeWidth={1.7} />
      </span>
    )
  }

  const empty = list.data && !searching && entries.length === 0
  const loading = list.isLoading || (searching && search.isLoading)

  return (
    <div className="relative" onDragEnter={onPageDragEnter} onDragLeave={onPageDragLeave} onDragOver={(e) => isFiles(e) && e.preventDefault()} onDrop={onPageDrop}>
      {/* Header: breadcrumbs, presence and actions */}
      <div className="mb-5 flex flex-wrap items-center gap-3">
        <nav className="flex min-w-0 flex-1 flex-wrap items-center gap-0.5 text-[15px]" aria-label={t('files.breadcrumbs')}>
          <Crumb label={<><House className="size-4" /><span>{t('files.root')}</span></>} active={atRoot} onClick={() => go('/')} drop={null} />
          {crumbs(path).map((c, i, all) => (
            <span key={c.path} className="inline-flex items-center gap-0.5">
              <ChevronRight className="size-4 text-muted" />
              <Crumb
                label={c.name}
                active={i === all.length - 1}
                onClick={() => go(c.path)}
                drop={i === 0 && all.length === 1 ? null : { over: folderDrop.over(c.path), leave: folderDrop.leave(c.path), drop: folderDrop.drop(c.path), active: dropTarget === c.path }}
              />
            </span>
          ))}
        </nav>
        <div className="hidden md:block"><QuotaMeter compact /></div>
        <Button variant="ghost" size="sm" icon={<HardDriveDownload className="size-4" />} onClick={() => setDialog({ kind: 'drive' })}>
          <span className="hidden sm:inline">{t('files.mapDrive')}</span>
        </Button>
      </div>

      <Card className="overflow-visible">
        {/* Toolbar */}
        <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2.5 sm:px-4">
          {selected.size > 0 ? (
            <div className="pw-animate-in flex flex-1 flex-wrap items-center gap-1.5">
              <button className="rounded-md p-1.5 text-muted hover:bg-surface-2 hover:text-fg" onClick={() => setSelected(new Set())} aria-label={t('files.clearSelection')}><X className="size-4" /></button>
              <span className="mr-2 text-[13.5px] font-semibold">{t('files.selected', { count: selected.size })}</span>
              {selEntries[0] && actionsFor(selEntries[0]).filter((a) => a.key !== 'open').map((a) => (
                <Button key={a.key} size="sm" variant={a.danger ? 'ghost' : 'secondary'} icon={<a.icon className="size-4" />} onClick={a.run} className={a.danger ? 'hover:text-danger' : undefined}>
                  <span className="hidden md:inline">{a.label}</span>
                </Button>
              ))}
            </div>
          ) : (
            <div className="flex flex-1 flex-wrap items-center gap-2">
              <div className="relative">
                <div className="flex">
                  <Button variant="primary" size="sm" icon={<Upload className="size-4" />} disabled={!canWrite} onClick={() => fileInput.current?.click()} className="rounded-r-none">
                    {t('files.upload')}
                  </Button>
                  <Button variant="primary" size="sm" disabled={!canWrite} onClick={() => setUploadMenu(!uploadMenu)} className="rounded-l-none border-l border-white/20 px-2" aria-label={t('files.uploadOptions')}>
                    <ChevronDown className="size-4" />
                  </Button>
                </div>
                {uploadMenu && (
                  <Menu x={0} y={36} onClose={() => setUploadMenu(false)} anchored>
                    <MenuItem icon={Upload} onClick={() => { setUploadMenu(false); fileInput.current?.click() }}>{t('files.uploadFiles')}</MenuItem>
                    <MenuItem icon={FolderUp} onClick={() => { setUploadMenu(false); dirInput.current?.click() }}>{t('files.uploadFolder')}</MenuItem>
                  </Menu>
                )}
              </div>
              <Button size="sm" icon={<FolderPlus className="size-4" />} disabled={!canMkdir} onClick={() => setDialog({ kind: 'mkdir' })}>
                <span className="hidden sm:inline">{t('files.newFolder')}</span>
              </Button>
              {readOnly && list.data && <Badge>{t('files.readOnly')}</Badge>}
            </div>
          )}
          <div className="relative w-full sm:w-56">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={atRoot ? t('files.searchAll') : t('files.searchHere')}
              className="h-8 w-full rounded-md border border-border bg-surface pr-7 pl-8 text-[13px] outline-none hover:border-border-strong focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)]"
              aria-label={t('files.search')}
            />
            {query && <button className="absolute top-1/2 right-1.5 -translate-y-1/2 rounded p-0.5 text-muted hover:text-fg" onClick={() => setQuery('')} aria-label={t('common.close')}><X className="size-3.5" /></button>}
          </div>
          <div className="flex rounded-md border border-border p-0.5" role="radiogroup" aria-label={t('files.view')}>
            {(['list', 'grid'] as const).map((v) => {
              const Icon = v === 'list' ? List : LayoutGrid
              return (
                <button key={v} role="radio" aria-checked={view === v} title={t(`files.views.${v}`)} onClick={() => setView(v)} className={clsx('grid size-7 place-items-center rounded-[5px]', view === v ? 'bg-primary-soft text-primary-soft-fg' : 'text-muted hover:text-fg')}>
                  <Icon className="size-4" />
                </button>
              )
            })}
          </div>
        </div>

        {/* Presence strip */}
        {here.length > 0 && !searching && (
          <div className="pw-animate-in flex items-center gap-3 border-b border-border bg-[color-mix(in_srgb,var(--pw-primary-soft)_45%,transparent)] px-4 py-2">
            <span className="relative flex size-2"><span className="absolute inline-flex size-full animate-ping rounded-full bg-success opacity-60" /><span className="relative inline-flex size-2 rounded-full bg-success" /></span>
            <PresenceStack conns={presence.here} max={6} />
            <span className="min-w-0 truncate text-[13px]">
              {here.length === 1
                ? t('presence.oneHere', { name: here[0].name, via: here[0].protocols.map((p) => protocolLabel[p] ?? p).join(', ') })
                : t('presence.manyHere', { name: here[0].name, count: here.length - 1 })}
            </span>
          </div>
        )}

        {searching && (
          <div className="flex items-center gap-2 border-b border-border px-4 py-2 text-[13px] text-muted">
            <Search className="size-3.5" />
            {search.data ? t('files.results', { count: search.data.entries.length, q: debounced }) : t('common.loading')}
            {search.data?.truncated && <Badge tone="warning">{t('files.truncated')}</Badge>}
          </div>
        )}

        <ErrorNote error={list.error ?? search.error ?? mutate.error} />

        {loading && (
          <div className="grid place-items-center py-20"><Loader2 className="size-6 animate-spin text-muted" /></div>
        )}

        {empty && (
          <EmptyState
            icon={atRoot ? <HardDrive className="size-6" /> : <CloudUpload className="size-6" />}
            title={atRoot ? t('files.noShares') : t('files.empty')}
            description={atRoot ? t('files.noSharesDesc') : canWrite ? t('files.emptyDesc') : t('files.emptyReadOnly')}
            action={canWrite ? <Button variant="primary" icon={<Upload className="size-4" />} onClick={() => fileInput.current?.click()}>{t('files.uploadFiles')}</Button> : undefined}
          />
        )}

        {/* List view */}
        {!loading && entries.length > 0 && view === 'list' && (
          <div role="grid" aria-multiselectable className="text-[13.5px]">
            <div className="hidden grid-cols-[28px_minmax(0,1fr)_110px_170px_40px] items-center gap-3 border-b border-border px-4 py-2 text-[12px] font-semibold tracking-wide text-muted uppercase sm:grid">
              <input type="checkbox" aria-label={t('files.selectAll')} className="size-4 accent-[var(--pw-primary)]" checked={selected.size > 0 && selected.size === entries.length} onChange={(e) => setSelected(new Set(e.target.checked ? entries.map((x) => x.path) : []))} />
              {sortBtn('name', t('files.col.name'))}
              {sortBtn('size', t('files.col.size'), 'justify-end')}
              {sortBtn('modTime', t('files.col.modified'))}
              <span />
            </div>
            {entries.map((e) => {
              const sel = selected.has(e.path)
              const inside = e.isDir ? presence.inside(e.path) : []
              const isDrop = dropTarget === e.path
              return (
                <div
                  key={e.path}
                  role="row"
                  aria-selected={sel}
                  draggable={!atRoot && !searching}
                  onDragStart={(ev) => dragStart(e, ev)}
                  onDragOver={e.isDir && !atRoot ? folderDrop.over(e.path) : undefined}
                  onDragLeave={e.isDir ? folderDrop.leave(e.path) : undefined}
                  onDrop={e.isDir && !atRoot ? folderDrop.drop(e.path) : undefined}
                  onClick={(ev) => click(e, ev)}
                  onDoubleClick={() => open(e)}
                  onContextMenu={(ev) => {
                    ev.preventDefault()
                    if (!sel) setSelected(new Set([e.path]))
                    setMenu({ x: ev.clientX, y: ev.clientY, entry: e })
                  }}
                  className={clsx(
                    'group grid cursor-default grid-cols-[28px_minmax(0,1fr)_40px] items-center gap-3 border-b border-border px-4 py-2 transition-colors select-none last:border-b-0 sm:grid-cols-[28px_minmax(0,1fr)_110px_170px_40px]',
                    sel ? 'bg-primary-soft/70' : 'hover:bg-surface-2/70',
                    isDrop && 'bg-primary-soft ring-2 ring-primary ring-inset',
                  )}
                >
                  <input type="checkbox" aria-label={t('files.select', { name: e.name })} className={clsx('size-4 accent-[var(--pw-primary)] transition-opacity', !sel && 'opacity-30 group-hover:opacity-100')} checked={sel} onClick={(ev) => ev.stopPropagation()} onChange={() => toggle(e)} />
                  <div className="flex min-w-0 items-center gap-3">
                    <Thumb e={e} />
                    <div className="min-w-0">
                      <button className="block max-w-full truncate text-left font-medium hover:text-primary hover:underline" onClick={(ev) => { ev.stopPropagation(); open(e) }} title={e.name}>{e.name}</button>
                      {searching && <div className="truncate text-[12px] text-muted">{parentOf(e.path)}</div>}
                    </div>
                    {inside.length > 0 && <PresenceStack conns={inside} size="sm" max={3} className="ml-1" />}
                  </div>
                  <div className="hidden text-right text-muted tabular-nums sm:block">{e.isDir ? '—' : formatBytes(e.size)}</div>
                  <div className="hidden text-muted sm:block" title={atRoot ? undefined : formatDate(e.modTime, i18n.language)}>{atRoot ? '' : relativeTime(e.modTime, i18n.language, t)}</div>
                  <button
                    className="grid size-8 place-items-center rounded-md text-muted opacity-60 group-hover:opacity-100 hover:bg-surface hover:text-fg"
                    aria-label={t('files.actions')}
                    onClick={(ev) => {
                      ev.stopPropagation()
                      if (!sel) setSelected(new Set([e.path]))
                      const r = (ev.currentTarget as HTMLElement).getBoundingClientRect()
                      setMenu({ x: r.right - 200, y: r.bottom + 4, entry: e })
                    }}
                  >
                    <Ellipsis className="size-4" />
                  </button>
                </div>
              )
            })}
          </div>
        )}

        {/* Grid view */}
        {!loading && entries.length > 0 && view === 'grid' && (
          <div className="grid grid-cols-2 gap-3 p-3 sm:grid-cols-3 sm:p-4 md:grid-cols-4 xl:grid-cols-6">
            {entries.map((e) => {
              const sel = selected.has(e.path)
              const inside = e.isDir ? presence.inside(e.path) : []
              return (
                <div
                  key={e.path}
                  draggable={!atRoot && !searching}
                  onDragStart={(ev) => dragStart(e, ev)}
                  onDragOver={e.isDir && !atRoot ? folderDrop.over(e.path) : undefined}
                  onDragLeave={e.isDir ? folderDrop.leave(e.path) : undefined}
                  onDrop={e.isDir && !atRoot ? folderDrop.drop(e.path) : undefined}
                  onClick={(ev) => click(e, ev)}
                  onDoubleClick={() => open(e)}
                  onContextMenu={(ev) => {
                    ev.preventDefault()
                    if (!sel) setSelected(new Set([e.path]))
                    setMenu({ x: ev.clientX, y: ev.clientY, entry: e })
                  }}
                  className={clsx(
                    'group relative flex flex-col overflow-hidden rounded-lg border bg-surface transition-all select-none',
                    sel ? 'border-primary ring-2 ring-[var(--pw-ring)]' : 'border-border hover:-translate-y-px hover:shadow-md',
                    dropTarget === e.path && 'border-primary bg-primary-soft ring-2 ring-primary',
                  )}
                >
                  <div className="grid aspect-[4/3] place-items-center overflow-hidden bg-surface-2/60">
                    <Thumb e={e} big />
                  </div>
                  <input type="checkbox" aria-label={t('files.select', { name: e.name })} className={clsx('absolute top-2 left-2 size-4 accent-[var(--pw-primary)]', !sel && 'opacity-0 group-hover:opacity-100')} checked={sel} onClick={(ev) => ev.stopPropagation()} onChange={() => toggle(e)} />
                  {inside.length > 0 && <PresenceStack conns={inside} size="sm" max={3} className="absolute top-2 right-2" />}
                  <div className="min-w-0 px-3 py-2">
                    <div className="truncate text-[13px] font-medium" title={e.name}>{e.name}</div>
                    <div className="truncate text-[11.5px] text-muted">{e.isDir ? (atRoot ? t('files.share') : t('files.folder')) : formatBytes(e.size)}</div>
                  </div>
                </div>
              )
            })}
          </div>
        )}

        {!loading && entries.length > 0 && (
          <div className="flex items-center justify-between border-t border-border px-4 py-2 text-[12px] text-muted">
            <span>{t('files.summary', { folders: entries.filter((e) => e.isDir).length, files: files.length, size: formatBytes(files.reduce((n, f) => n + f.size, 0)) })}</span>
            {canWrite && <span className="hidden sm:inline">{t('files.dropHint')}</span>}
          </div>
        )}
      </Card>

      {/* Drop overlay for files from the computer */}
      {dragDepth > 0 && (
        <div className="pointer-events-none fixed inset-0 z-30 grid place-items-center bg-[color-mix(in_srgb,var(--pw-harbor-950)_55%,transparent)] backdrop-blur-[2px] lg:left-64">
          <div className={clsx('pw-animate-in flex flex-col items-center rounded-2xl border-2 border-dashed px-14 py-10 text-center', canWrite ? 'border-harbor-300 bg-surface/95' : 'border-danger bg-surface/95')}>
            <CloudUpload className={clsx('size-10', canWrite ? 'text-primary' : 'text-danger')} />
            <div className="mt-3 text-lg font-semibold">{canWrite ? t('files.dropHere', { folder: crumbs(path).at(-1)?.name ?? '' }) : t('files.dropDenied')}</div>
            <div className="mt-1 text-[13px] text-muted">{canWrite ? t('files.dropFolders') : t('files.dropDeniedDesc')}</div>
          </div>
        </div>
      )}

      {menu && (
        <Menu x={menu.x} y={menu.y} onClose={() => setMenu(null)}>
          {actionsFor(menu.entry).map((a) => (
            <MenuItem key={a.key} icon={a.icon} danger={a.danger} onClick={() => { setMenu(null); a.run() }}>{a.label}</MenuItem>
          ))}
        </Menu>
      )}

      <input ref={fileInput} type="file" multiple hidden onChange={(e) => { startUpload(readInput(e.target.files), [], path); e.target.value = '' }} />
      <input ref={dirInput} type="file" multiple hidden onChange={(e) => { startUpload(readInput(e.target.files), [], path); e.target.value = '' }} />

      <NameDialog
        open={dialog?.kind === 'mkdir'}
        title={t('files.newFolder')}
        initial={t('files.newFolderName')}
        submitLabel={t('files.create')}
        onClose={() => setDialog(null)}
        onSubmit={async (name) => {
          await api.mkdir(join(path, name))
          refresh()
        }}
      />
      <NameDialog
        open={dialog?.kind === 'rename'}
        title={t('files.rename')}
        initial={dialog?.kind === 'rename' ? dialog.entry.name : ''}
        submitLabel={t('files.rename')}
        onClose={() => setDialog(null)}
        onSubmit={async (name) => {
          if (dialog?.kind !== 'rename') return
          await api.move([dialog.entry.path], join(parentOf(dialog.entry.path), name))
          refresh()
          setSelected(new Set())
        }}
      />
      <FolderPicker
        open={dialog?.kind === 'move' || dialog?.kind === 'copy'}
        title={dialog?.kind === 'copy' ? t('files.copyTo') : t('files.moveTo')}
        pickLabel={dialog?.kind === 'copy' ? t('files.copyHere') : t('files.moveHere')}
        start={path}
        exclude={dialog?.kind === 'move' || dialog?.kind === 'copy' ? dialog.paths : []}
        onClose={() => setDialog(null)}
        onPick={async (dir) => {
          if (dialog?.kind !== 'move' && dialog?.kind !== 'copy') return
          await (dialog.kind === 'copy' ? api.copy(dialog.paths, dir) : api.move(dialog.paths, dir))
          refresh()
          setSelected(new Set())
        }}
      />
      <Modal
        open={dialog?.kind === 'delete'}
        onClose={() => setDialog(null)}
        title={t('files.deleteTitle', { count: dialog?.kind === 'delete' ? dialog.paths.length : 0 })}
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog(null)}>{t('common.cancel')}</Button>
            <Button
              variant="danger"
              icon={<Trash2 className="size-4" />}
              loading={mutate.isPending}
              onClick={() => {
                if (dialog?.kind !== 'delete') return
                const paths = dialog.paths
                mutate.mutate(() => api.remove(paths), { onSettled: () => setDialog(null) })
              }}
            >
              {t('files.delete')}
            </Button>
          </>
        }
      >
        <p className="text-[13.5px] text-muted">{t('files.deleteDesc')}</p>
        {dialog?.kind === 'delete' && (
          <ul className="mt-3 max-h-48 space-y-1 overflow-y-auto rounded-md bg-surface-2 p-3 font-mono text-[12.5px]">
            {dialog.paths.map((p) => <li key={p} className="truncate">{p}</li>)}
          </ul>
        )}
      </Modal>
      <ShareDialog entry={dialog?.kind === 'share' ? dialog.entry : null} onClose={() => setDialog(null)} />
      <RequestDialog entry={dialog?.kind === 'request' ? dialog.entry : null} onClose={() => setDialog(null)} />
      <VersionsDialog entry={dialog?.kind === 'versions' ? dialog.entry : null} onClose={() => setDialog(null)} onRestored={refresh} />
      <DriveDialog open={dialog?.kind === 'drive'} onClose={() => setDialog(null)} />
      {previewAt !== null && (
        <Preview files={files} index={previewAt} onIndex={setPreviewAt} onClose={() => setPreviewAt(null)} url={(e, inline) => fileUrl.download(e.path, inline)} />
      )}
      <UploadPanel />
    </div>
  )
}

function Crumb({ label, active, onClick, drop }: { label: ReactNode; active: boolean; onClick: () => void; drop: { over: (e: DragEvent) => void; leave: () => void; drop: (e: DragEvent) => void; active: boolean } | null }) {
  return (
    <button
      onClick={onClick}
      onDragOver={drop?.over}
      onDragLeave={drop?.leave}
      onDrop={drop?.drop}
      className={clsx(
        'inline-flex max-w-56 items-center gap-1.5 truncate rounded-md px-2 py-1 transition-colors',
        active ? 'font-semibold text-fg' : 'text-muted hover:bg-surface-2 hover:text-fg',
        drop?.active && 'bg-primary-soft text-primary-soft-fg ring-2 ring-primary',
      )}
    >
      {label}
    </button>
  )
}

export function Menu({ x, y, onClose, children, anchored }: { x: number; y: number; onClose: () => void; children: ReactNode; anchored?: boolean }) {
  const ref = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState({ x, y })
  useEffect(() => {
    const el = ref.current
    if (el && !anchored) {
      const r = el.getBoundingClientRect()
      setPos({ x: Math.max(8, Math.min(x, window.innerWidth - r.width - 8)), y: Math.max(8, Math.min(y, window.innerHeight - r.height - 8)) })
    }
    const close = (e: Event) => {
      if (e instanceof KeyboardEvent && e.key !== 'Escape') return
      if (e instanceof MouseEvent && ref.current?.contains(e.target as Node)) return
      onClose()
    }
    window.addEventListener('mousedown', close)
    window.addEventListener('keydown', close)
    window.addEventListener('resize', onClose)
    window.addEventListener('scroll', onClose, true)
    return () => {
      window.removeEventListener('mousedown', close)
      window.removeEventListener('keydown', close)
      window.removeEventListener('resize', onClose)
      window.removeEventListener('scroll', onClose, true)
    }
  }, [x, y, onClose, anchored])
  return (
    <div
      ref={ref}
      role="menu"
      className={clsx('pw-animate-in z-50 min-w-48 rounded-lg border border-border bg-surface p-1 shadow-lg', anchored ? 'absolute' : 'fixed')}
      style={{ left: pos.x, top: pos.y }}
    >
      {children}
    </div>
  )
}

export function MenuItem({ icon: Icon, children, onClick, danger }: { icon: typeof Eye; children: ReactNode; onClick: () => void; danger?: boolean }) {
  return (
    <button role="menuitem" onClick={onClick} className={clsx('flex w-full items-center gap-2.5 rounded-md px-2.5 py-1.5 text-left text-[13px] font-medium', danger ? 'text-danger hover:bg-danger-soft' : 'hover:bg-surface-2')}>
      <Icon className="size-4 opacity-80" />
      {children}
    </button>
  )
}
