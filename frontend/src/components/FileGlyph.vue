<script setup lang="ts">
import { computed } from 'vue'
import { winSkin } from '@/desk/skin'

// Parrot OS's own icons (Flat Remix, GPL-3: see public/icons/flat-remix).
const props = withDefaults(defineProps<{ name: string; dir?: boolean; special?: boolean; size?: number }>(), { size: 64 })

const folders: Record<string, string> = {
  home: 'user-home', desktop: 'user-desktop', documents: 'folder-documents', downloads: 'folder-download', music: 'folder-music',
  pictures: 'folder-pictures', videos: 'folder-videos', templates: 'folder-templates', public: 'folder-publicshare', '.git': 'folder-git',
}
const files: [string, string][] = [
  ['image-x-generic', 'png jpg jpeg gif webp svg bmp ico heic tiff avif'],
  ['audio-x-generic', 'mp3 flac wav ogg m4a aac opus'],
  ['video-x-generic', 'mp4 mkv avi mov webm m4v'],
  ['application-zip', 'zip tar gz tgz bz2 xz 7z rar zst'],
  ['application-x-deb', 'deb'],
  ['package-x-generic', 'rpm apk snap flatpak appimage'],
  ['application-x-cd-image', 'iso img qcow2 vdi vmdk'],
  ['application-pdf', 'pdf'],
  ['x-office-document', 'doc docx odt rtf'],
  ['x-office-spreadsheet', 'xls xlsx ods csv'],
  ['x-office-presentation', 'ppt pptx odp'],
  ['application-x-shellscript', 'sh bash zsh fish'],
  ['text-x-python', 'py ipynb'],
  ['text-x-go', 'go mod sum'],
  ['text-x-rust', 'rs'],
  ['text-x-java', 'java jar kt'],
  ['text-x-csrc', 'c h cpp cc hpp'],
  ['application-x-ruby', 'rb'],
  ['application-x-php', 'php'],
  ['application-javascript', 'js mjs cjs jsx'],
  ['application-x-typescript', 'ts tsx'],
  ['application-json', 'json'],
  ['application-x-yaml', 'yml yaml toml'],
  ['application-xml', 'xml'],
  ['application-sql', 'sql db sqlite'],
  ['text-html', 'html htm vue'],
  ['text-css', 'css scss'],
  ['text-markdown', 'md'],
  ['text-x-log', 'log'],
  ['font-x-generic', 'ttf otf woff woff2'],
  ['application-x-executable', 'exe bin so run'],
  ['text-plain', 'txt conf cfg ini env'],
]
const byExt = new Map(files.flatMap(([icon, exts]) => exts.split(' ').map((x) => [x, icon] as const)))

const src = computed(() => {
  const n = props.name.toLowerCase()
  if (props.dir && winSkin.value) return `/icons/win/${['desktop', 'documents', 'downloads', 'music', 'pictures', 'videos', 'home'].includes(n) ? n : n === 'this pc' ? 'pc' : /^[a-z]:$/.test(n) ? 'drive' : 'folder'}.svg`
  let icon = 'text-plain'
  if (props.dir) icon = folders[n] ?? 'folder'
  else if (props.special) icon = 'unknown'
  else if (n.lastIndexOf('.') > 0) icon = byExt.get(n.split('.').pop()!) ?? 'unknown'
  return `/icons/flat-remix/${icon}.svg`
})
</script>

<template>
  <img :src="src" :width="size" :height="size" alt="" draggable="false" style="flex: none">
</template>
