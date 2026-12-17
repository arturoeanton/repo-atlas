// Small formatting helpers shared by the views.

export const LANG_COLORS: Record<string, string> = {
  Go: 'var(--lang-go)', TypeScript: 'var(--lang-ts)', JavaScript: 'var(--lang-ts)', TS: 'var(--lang-ts)', JS: 'var(--lang-ts)',
  'C#': 'var(--lang-dotnet)', '.NET': 'var(--lang-dotnet)', Java: 'var(--lang-java)', Kotlin: 'var(--lang-java)',
  Python: 'var(--lang-python)', Protobuf: 'var(--lang-proto)', Dart: '#0F8FCF',
}

export function langColor(lang?: string): string {
  if (!lang) return 'var(--text-3)'
  return LANG_COLORS[lang] ?? LANG_COLORS[lang.split(' ')[0]] ?? 'var(--text-3)'
}

/** "hace 2 h", "hace 1 día" */
export function ago(iso?: string | null): string {
  if (!iso) return '—'
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000)
  if (s < 60) return 'hace un momento'
  if (s < 3600) return `hace ${Math.round(s / 60)} min`
  if (s < 86400) return `hace ${Math.round(s / 3600)} h`
  const d = Math.round(s / 86400)
  return `hace ${d} ${d === 1 ? 'día' : 'días'}`
}

/** 18400 → "18,4k" (Spanish decimal comma). */
export function kfmt(n: number): string {
  if (n < 1000) return String(n)
  return `${(n / 1000).toFixed(1).replace('.', ',')}k`
}

export const es1 = (v: number) => v.toFixed(1).replace('.', ',')

/** Missing data is shown as "—", never invented. */
export const dash = (v: number | null | undefined, f: (n: number) => string = String) => (v === null || v === undefined ? '—' : f(v))

export function shortPath(path: string, max = 3): string {
  const parts = path.split('/')
  if (parts.length <= max) return path
  return `${parts[0]}/…/${parts.slice(-1)[0]}`
}

export const baseName = (p: string) => p.split('/').pop() ?? p

export function initials(name: string): string {
  return name.split(/[\s\-_.]+/).filter(Boolean).slice(0, 2).map((s) => s[0]!.toUpperCase()).join('') || '?'
}

/** Links and images from repo data: only absolute http(s) URLs (no javascript:, data:, protocol-relative…). */
export function safeHttpUrl(u?: string | null): string | undefined {
  if (!u) return undefined
  try {
    const url = new URL(u)
    return url.protocol === 'https:' || url.protocol === 'http:' ? url.href : undefined
  } catch {
    return undefined
  }
}
/** Alias for links derived from data (see safeHttpUrl). */
export const safeHref = safeHttpUrl
