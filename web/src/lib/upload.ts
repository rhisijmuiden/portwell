// Upload queue for the file manager and public file-drop links: XHR PUTs
// with progress, three at a time, with conflict handling (replace / keep both).
import { useSyncExternalStore } from 'react'

export type UploadStatus = 'queued' | 'uploading' | 'done' | 'error' | 'conflict' | 'cancelled'
export type ConflictMode = 'fail' | 'overwrite' | 'rename'

export interface UploadItem {
  id: string
  name: string
  dest: string // full target path
  size: number
  loaded: number
  status: UploadStatus
  error?: string
  code?: string // API error code, e.g. quota_exceeded or infected
  savedAs?: string
}

interface Job extends UploadItem {
  file: File
  mode: ConflictMode
  url: (dest: string, mode: ConflictMode) => string
  onDone?: (dest: string) => void
  xhr?: XMLHttpRequest
}

const PARALLEL = 3
let jobs: Job[] = []
let snapshot: UploadItem[] = []
const listeners = new Set<() => void>()
let seq = 0

function emit() {
  snapshot = jobs.map(({ file: _f, url: _u, onDone: _d, xhr: _x, mode: _m, ...rest }) => ({ ...rest }))
  listeners.forEach((l) => l())
}

function pump() {
  const running = jobs.filter((j) => j.status === 'uploading').length
  for (const j of jobs.filter((x) => x.status === 'queued').slice(0, Math.max(0, PARALLEL - running))) start(j)
}

function start(j: Job) {
  j.status = 'uploading'
  j.loaded = 0
  const xhr = new XMLHttpRequest()
  j.xhr = xhr
  xhr.open('PUT', j.url(j.dest, j.mode))
  xhr.withCredentials = true
  xhr.upload.onprogress = (e) => {
    j.loaded = e.loaded
    emit()
  }
  xhr.onload = () => {
    j.xhr = undefined
    if (xhr.status >= 200 && xhr.status < 300) {
      j.status = 'done'
      j.loaded = j.size
      try {
        j.savedAs = JSON.parse(xhr.responseText).name
      } catch {
        /* ignore */
      }
      j.onDone?.(j.dest)
    } else if (xhr.status === 409) {
      j.status = 'conflict'
    } else {
      j.status = 'error'
      try {
        const body = JSON.parse(xhr.responseText)
        j.error = body.message
        j.code = body.error
      } catch {
        j.error = xhr.statusText || `HTTP ${xhr.status}`
      }
    }
    emit()
    pump()
  }
  xhr.onerror = () => {
    j.xhr = undefined
    j.status = 'error'
    j.error = 'Network error'
    emit()
    pump()
  }
  xhr.onabort = () => {
    j.xhr = undefined
    j.status = 'cancelled'
    emit()
    pump()
  }
  xhr.send(j.file)
  emit()
}

export interface Dropped {
  file: File
  rel: string // relative path including folders, e.g. "photos/2026/a.jpg"
}

export const uploads = {
  add(files: Dropped[], dir: string, url: Job['url'], onDone?: (dest: string) => void, mode: ConflictMode = 'fail') {
    for (const { file, rel } of files) {
      const dest = `${dir.replace(/\/$/, '')}/${rel}`.replace(/\/+/g, '/')
      jobs.push({ id: `u${++seq}`, name: rel, dest, size: file.size, loaded: 0, status: 'queued', file, url, onDone, mode })
    }
    emit()
    pump()
  },
  resolve(id: string, mode: ConflictMode | 'skip', all = false) {
    for (const j of jobs) {
      if (j.status !== 'conflict' || (!all && j.id !== id)) continue
      if (mode === 'skip') j.status = 'cancelled'
      else {
        j.mode = mode
        j.status = 'queued'
      }
    }
    emit()
    pump()
  },
  retry(id: string) {
    const j = jobs.find((x) => x.id === id)
    if (j && (j.status === 'error' || j.status === 'cancelled')) {
      j.status = 'queued'
      emit()
      pump()
    }
  },
  cancel(id?: string) {
    for (const j of jobs) {
      if (id && j.id !== id) continue
      if (j.status === 'uploading') j.xhr?.abort()
      else if (j.status === 'queued' || j.status === 'conflict') j.status = 'cancelled'
    }
    emit()
    pump()
  },
  clearFinished() {
    jobs = jobs.filter((j) => j.status === 'queued' || j.status === 'uploading' || j.status === 'conflict')
    emit()
  },
  subscribe(l: () => void) {
    listeners.add(l)
    return () => listeners.delete(l)
  },
  get: () => snapshot,
}

export function useUploads() {
  return useSyncExternalStore(uploads.subscribe, uploads.get)
}

// Warn before closing the tab while uploads run.
window.addEventListener('beforeunload', (e) => {
  if (jobs.some((j) => j.status === 'uploading' || j.status === 'queued')) e.preventDefault()
})

/** Reads files and folders from a drop, keeping the folder structure. */
export async function readDrop(dt: DataTransfer): Promise<{ files: Dropped[]; dirs: string[] }> {
  const files: Dropped[] = []
  const dirs: string[] = []
  // Entries must be taken synchronously, before the first await.
  const entries = Array.from(dt.items ?? [])
    .filter((i) => i.kind === 'file')
    .map((i) => (typeof i.webkitGetAsEntry === 'function' ? i.webkitGetAsEntry() : null))
  if (entries.length === 0 || entries.some((e) => !e)) {
    return { files: Array.from(dt.files).map((f) => ({ file: f, rel: f.name })), dirs }
  }
  const walk = async (entry: FileSystemEntry, prefix: string): Promise<void> => {
    if (entry.isFile) {
      const file = await new Promise<File>((res, rej) => (entry as FileSystemFileEntry).file(res, rej))
      files.push({ file, rel: prefix + file.name })
    } else if (entry.isDirectory) {
      const dir = prefix + entry.name
      dirs.push(dir)
      const reader = (entry as FileSystemDirectoryEntry).createReader()
      for (;;) {
        const batch = await new Promise<FileSystemEntry[]>((res, rej) => reader.readEntries(res, rej))
        if (batch.length === 0) break
        for (const c of batch) await walk(c, dir + '/')
      }
    }
  }
  for (const e of entries) if (e) await walk(e, '')
  return { files, dirs }
}

/** Files from an <input type=file> (with webkitdirectory for folders). */
export function readInput(list: FileList | null): Dropped[] {
  return Array.from(list ?? []).map((f) => ({ file: f, rel: f.webkitRelativePath || f.name }))
}
