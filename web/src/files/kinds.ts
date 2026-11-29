import type { LucideIcon } from 'lucide-react'
import { File, FileArchive, FileAudio, FileCode, FileImage, FileSpreadsheet, FileText, FileVideo, Folder, Presentation } from 'lucide-react'
import type { FileEntry } from '../lib/api'

export type Kind = 'folder' | 'image' | 'video' | 'audio' | 'pdf' | 'text' | 'code' | 'archive' | 'sheet' | 'doc' | 'slides' | 'other'

const ext = (name: string) => name.slice(name.lastIndexOf('.') + 1).toLowerCase()

const groups: Record<Exclude<Kind, 'folder' | 'other'>, string[]> = {
  image: ['png', 'jpg', 'jpeg', 'gif', 'webp', 'avif', 'bmp', 'ico', 'svg'],
  video: ['mp4', 'webm', 'mov', 'm4v', 'ogv', 'mkv', 'avi'],
  audio: ['mp3', 'wav', 'ogg', 'oga', 'm4a', 'aac', 'flac', 'opus'],
  pdf: ['pdf'],
  text: ['txt', 'md', 'markdown', 'log', 'csv', 'tsv', 'ini', 'cfg', 'conf', 'env', 'nfo', 'srt', 'vtt'],
  code: ['json', 'xml', 'yaml', 'yml', 'toml', 'js', 'ts', 'tsx', 'jsx', 'go', 'py', 'rb', 'php', 'java', 'c', 'h', 'cpp', 'cs', 'rs', 'sh', 'ps1', 'bat', 'cmd', 'sql', 'css', 'scss', 'html', 'htm', 'vue', 'kt', 'swift'],
  archive: ['zip', 'rar', '7z', 'tar', 'gz', 'tgz', 'bz2', 'xz', 'zst', 'iso'],
  sheet: ['xls', 'xlsx', 'ods', 'numbers'],
  doc: ['doc', 'docx', 'odt', 'rtf', 'pages'],
  slides: ['ppt', 'pptx', 'odp', 'key'],
}

export function kindOf(e: Pick<FileEntry, 'name' | 'isDir'>): Kind {
  if (e.isDir) return 'folder'
  const x = ext(e.name)
  for (const [k, list] of Object.entries(groups)) if (list.includes(x)) return k as Kind
  return 'other'
}

export const kindIcon: Record<Kind, LucideIcon> = {
  folder: Folder, image: FileImage, video: FileVideo, audio: FileAudio, pdf: FileText, text: FileText, code: FileCode,
  archive: FileArchive, sheet: FileSpreadsheet, doc: FileText, slides: Presentation, other: File,
}

/** Tailwind colour classes per kind (soft tile + icon). */
export const kindTone: Record<Kind, string> = {
  folder: 'bg-[var(--pw-beacon-100)] text-[var(--pw-beacon-600)] dark:bg-[rgb(247_178_59/0.14)] dark:text-[var(--pw-beacon-400)]',
  image: 'bg-[rgb(168_85_247/0.12)] text-[rgb(147_51_234)] dark:text-[rgb(196_148_255)]',
  video: 'bg-[rgb(236_72_153/0.12)] text-[rgb(219_39_119)] dark:text-[rgb(244_143_196)]',
  audio: 'bg-[rgb(14_165_233/0.12)] text-[rgb(2_132_199)] dark:text-[rgb(125_200_245)]',
  pdf: 'bg-danger-soft text-danger',
  text: 'bg-surface-2 text-muted',
  code: 'bg-primary-soft text-primary-soft-fg',
  archive: 'bg-[rgb(120_113_108/0.14)] text-[rgb(87_83_78)] dark:text-[rgb(214_211_209)]',
  sheet: 'bg-success-soft text-success',
  doc: 'bg-info-soft text-info',
  slides: 'bg-warning-soft text-warning',
  other: 'bg-surface-2 text-muted',
}

/** Can the browser show this file in the preview? */
export function previewable(e: FileEntry): boolean {
  const k = kindOf(e)
  if (k === 'video') return ['mp4', 'webm', 'mov', 'm4v', 'ogv'].includes(ext(e.name))
  return ['image', 'video', 'audio', 'pdf', 'text', 'code'].includes(k)
}

export const isImage = (e: FileEntry) => kindOf(e) === 'image' && ext(e.name) !== 'svg'

export function parentOf(p: string): string {
  const i = p.replace(/\/$/, '').lastIndexOf('/')
  return i <= 0 ? '/' : p.slice(0, i)
}

export function join(dir: string, name: string): string {
  return `${dir.replace(/\/$/, '')}/${name}`
}

export function crumbs(p: string): { name: string; path: string }[] {
  const parts = p.split('/').filter(Boolean)
  return parts.map((name, i) => ({ name, path: '/' + parts.slice(0, i + 1).join('/') }))
}
