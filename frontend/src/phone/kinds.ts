export type Kind = 'image' | 'video' | 'audio' | 'pdf' | 'text' | 'none'
export interface Item { path: string; name: string; kind: Kind; size: number; mtime: number; title?: string }

const exts: [Kind, string][] = [
  ['image', 'png jpg jpeg gif webp svg bmp ico avif heic heif dng'],
  ['video', 'mp4 m4v webm mkv mov ogv 3gp'],
  ['audio', 'mp3 flac wav ogg opus m4a aac amr'],
  ['pdf', 'pdf'],
  ['text', 'txt md csv log json xml yml yaml ini conf html css js ts java kt py sh srt vcf ics'],
]
const byExt = new Map(exts.flatMap(([k, l]) => l.split(' ').map((x) => [x, k] as const)))
export const extOf = (name: string) => name.includes('.') ? name.split('.').pop()!.toLowerCase() : ''
export const kindOf = (name: string): Kind => byExt.get(extOf(name)) ?? 'none'

/** Browsers can't show these themselves: the phone makes a picture of them. */
export const needsPhone = (name: string) => ['heic', 'heif', 'dng'].includes(extOf(name))

export const fmtSecs = (s: number) => s >= 3600 ? `${Math.floor(s / 3600)}:${String(Math.floor(s % 3600 / 60)).padStart(2, '0')}:${String(Math.floor(s % 60)).padStart(2, '0')}` : `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}`

/** What is open on a phone's page. */
export type Tab = 'safety' | 'image' | 'video' | 'audio' | 'files' | 'about'
