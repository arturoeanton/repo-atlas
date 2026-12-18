// Parses a pasted or uploaded repo list (.txt or .csv) and matches it against
// the user's synced repos. Accepted per entry, with or without any prefix:
//   owner/repo · https://github.com/owner/repo · http://www.github.com/owner/repo/tree/main
//   github.com/owner/repo.git · git@github.com:owner/repo.git · ssh://git@github.com/owner/repo
//   git+https://user:token@github.example.com/owner/repo · bare repo name
// Text after the reference on the same line ("owner/repo: Líder: …", "owner/repo  # nota")
// is ignored, and so are CSV columns that are not a repo.

export interface ImportableRepo { id: number; full_name: string; name: string }

export interface ImportResult {
  /** Repo ids to select, one per matched repo. */
  ids: number[]
  /** Entries that matched no repo, as written in the file (cleaned, deduplicated). */
  missing: string[]
}

// Header cells of a CSV: never reported as missing.
const HEADERS = new Set(['repo', 'repos', 'repository', 'repositories', 'repositorio', 'repositorios', 'url', 'urls', 'name', 'nombre', 'full_name', 'fullname', 'servicio', 'service'])

/** The reference as written: without list bullets, quotes or the text after it. */
export function refToken(raw: string): string {
  const s = raw.trim()
    .replace(/^\uFEFF/, '')
    .replace(/^(?:[-*•+]|\d+[.)])\s+/, '') // list bullets: "- x", "1. x"
    .replace(/^["'`<([]+/, '')
  return (s.split(/\s/)[0] ?? '').replace(/["'`>)\]]+$/, '').replace(/[,;:]+$/, '')
}

/**
 * Reduces one reference to "owner/repo" or a bare "repo", lowercase, or ''
 * when the text holds no repo. GitHub names are case-insensitive.
 */
export function normalizeRef(raw: string): string {
  let s = refToken(raw)
  if (!s) return ''
  s = s.replace(/[?#].*$/, '') // query string / fragment
  s = s.replace(/^[a-z][a-z0-9+.-]*:\/\//i, '') // https://, ssh://, git+https://, git://
  s = s.replace(/^[^/@]*@/, '') // user[:token]@  (also git@ in scp form)
  // Host: the first segment has a dot (owners never do), followed by "/" or the scp ":".
  s = s.replace(/^[^/:]*\.[^/:]*(?::\d+)?[/:](?=[^/]+\/)/, '')
  const parts = s.split('/').filter(Boolean)
  if (!parts.length) return ''
  const clean = (p: string) => p.replace(/\.git$/i, '').toLowerCase()
  if (parts.length === 1) return /^[\w.-]+$/.test(parts[0]!) ? clean(parts[0]!) : ''
  const [owner, repo] = [parts[0]!, parts[1]!] // drops /tree/main, /blob/…, /pulls
  if (!/^[\w-]+$/.test(owner) || !/^[\w.-]+$/.test(repo)) return ''
  return `${owner.toLowerCase()}/${clean(repo)}`
}

/** Splits a file into lines and each line into CSV cells (comma, semicolon or tab). */
function cells(text: string): string[][] {
  return text.split(/\r?\n/).map((line) => line.split(/[,;\t]/).map((c) => c.trim()).filter(Boolean)).filter((l) => l.length > 0)
}

export function matchRepoList(text: string, repos: ImportableRepo[]): ImportResult {
  const byFull = new Map<string, number>()
  const byName = new Map<string, number[]>()
  for (const r of repos) {
    byFull.set(r.full_name.toLowerCase(), r.id)
    const n = r.name.toLowerCase()
    byName.set(n, [...(byName.get(n) ?? []), r.id])
  }
  const find = (ref: string): number[] => {
    if (ref.includes('/')) {
      const id = byFull.get(ref)
      return id === undefined ? [] : [id]
    }
    return byName.get(ref) ?? []
  }

  const ids = new Set<number>()
  const missing: string[] = []
  const seenMissing = new Set<string>()
  for (const line of cells(text)) {
    if (line[0]!.startsWith('#') || line[0]!.startsWith('//')) continue // comments
    let hit = false
    let first = ''
    let firstLabel = ''
    for (const cell of line) {
      const ref = normalizeRef(cell)
      if (!ref) continue
      // Report the cell that looks most like a repo: "owner/repo" beats a bare word.
      if (!first || (ref.includes('/') && !first.includes('/'))) { first = ref; firstLabel = refToken(cell) }
      const found = find(ref)
      if (found.length) { found.forEach((id) => ids.add(id)); hit = true; break }
    }
    if (hit || !first || HEADERS.has(first)) continue
    if (!seenMissing.has(first)) { seenMissing.add(first); missing.push(firstLabel) }
  }
  return { ids: [...ids], missing }
}
