// repoatlas-tsindex: what each call of a TypeScript/JavaScript repo binds to,
// as the TypeScript compiler resolves it.
//
//   node index.mjs <dir>   →   JSON on stdout
//
// The repo is only read: nothing of it is executed, installed or built, its
// node_modules are not opened and no file outside <dir> is read (besides the
// compiler's own lib.*.d.ts). Types of packages are therefore unknown, and a
// call into one is reported as external, not guessed.
import fs from 'node:fs'
import path from 'node:path'
import { createRequire } from 'node:module'
import ts from 'typescript'

const MAX_FILES = 20000
const MAX_FILE_SIZE = 1 << 20
const MAX_CALLS = 400000
const SOURCE = /\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$/
const SKIP_DIRS = new Set(['node_modules', 'bower_components', 'dist', 'build', 'out', 'coverage', 'vendor', '.git', '.next', '.nuxt', '.turbo', '.cache', '.yarn', '.pnpm-store', '__generated__'])

if (process.argv.length < 3) {
  process.stderr.write('uso: node index.mjs <dir>\n')
  process.exit(2)
}
const root = fs.realpathSync(process.argv[2])
const libDir = path.dirname(createRequire(import.meta.url).resolve('typescript'))
const inRoot = (p) => p === root || p.startsWith(root + path.sep)
const rel = (p) => path.relative(root, p).split(path.sep).join('/')
const skipped = (p) => rel(p).split('/').some((s) => SKIP_DIRS.has(s))

// ---- files ----------------------------------------------------------------

const files = []
const configs = new Map() // dir → { baseUrl, paths }
const packages = new Map() // name of a package of the repo's own workspace → its directory and package.json
let truncated = false

function walk(dir) {
  let entries
  try { entries = fs.readdirSync(dir, { withFileTypes: true }) } catch { return }
  entries.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
  for (const e of entries) {
    if (e.isSymbolicLink()) continue // never followed: it may point outside the repo
    const p = path.join(dir, e.name)
    if (e.isDirectory()) {
      if (!SKIP_DIRS.has(e.name) && !e.name.startsWith('.')) walk(p)
      continue
    }
    if (!e.isFile()) continue
    if (e.name === 'package.json') {
      try {
        if (fs.statSync(p).size <= MAX_FILE_SIZE) {
          const pkg = JSON.parse(fs.readFileSync(p, 'utf8'))
          if (pkg && typeof pkg.name === 'string' && pkg.name && !packages.has(pkg.name)) packages.set(pkg.name, { dir, pkg })
        }
      } catch { /* not JSON: not a package */ }
      continue
    }
    if (e.name === 'tsconfig.json' || e.name === 'jsconfig.json') {
      const c = readConfig(p, 0)
      if (c && !configs.has(dir)) configs.set(dir, c)
      continue
    }
    if (!SOURCE.test(e.name) || e.name.endsWith('.min.js')) continue
    if (files.length >= MAX_FILES) { truncated = true; continue }
    try { if (fs.statSync(p).size > MAX_FILE_SIZE) continue } catch { continue }
    files.push(p)
  }
}

// readConfig returns the import aliases a tsconfig declares (its own, or
// those of the config it extends inside the repo). Only JSON is read.
function readConfig(file, depth) {
  if (depth > 5 || !inRoot(file)) return null
  let text
  try { text = fs.readFileSync(file, 'utf8') } catch { return null }
  const { config } = ts.parseConfigFileTextToJson(file, text)
  if (!config || typeof config !== 'object') return null
  const dir = path.dirname(file)
  const co = config.compilerOptions && typeof config.compilerOptions === 'object' ? config.compilerOptions : {}
  let out = null
  if (typeof co.baseUrl === 'string' || (co.paths && typeof co.paths === 'object')) {
    const baseUrl = path.resolve(dir, typeof co.baseUrl === 'string' ? co.baseUrl : '.')
    if (inRoot(baseUrl)) out = { baseUrl, paths: sanePaths(co.paths), explicit: typeof co.baseUrl === 'string' }
  }
  if (!out) {
    for (const ext of [].concat(config.extends ?? [])) {
      if (typeof ext !== 'string' || !ext.startsWith('.')) continue
      let target = path.resolve(dir, ext)
      if (!target.endsWith('.json')) target += '.json'
      out = readConfig(target, depth + 1)
      if (out) break
    }
  }
  return out
}

function sanePaths(paths) {
  const out = {}
  if (!paths || typeof paths !== 'object') return out
  for (const [k, v] of Object.entries(paths)) {
    if (Array.isArray(v)) out[k] = v.filter((s) => typeof s === 'string' && !path.isAbsolute(s))
  }
  return out
}

walk(root)

// ---- program --------------------------------------------------------------

const base = {
  allowJs: true, checkJs: false, noEmit: true, skipLibCheck: true, strict: false,
  target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext,
  moduleResolution: ts.ModuleResolutionKind.Bundler,
  jsx: ts.JsxEmit.Preserve, experimentalDecorators: true,
  allowImportingTsExtensions: true, resolveJsonModule: false,
  types: [], typeRoots: [], maxNodeModuleJsDepth: 0, noResolve: false,
}

const optionsCache = new Map()
function optionsFor(file) {
  for (let dir = path.dirname(file); inRoot(dir); dir = path.dirname(dir)) {
    const hit = optionsCache.get(dir)
    if (hit) return hit
    const c = configs.get(dir)
    if (c) {
      const o = { ...base, paths: c.paths, pathsBasePath: c.baseUrl }
      if (c.explicit) o.baseUrl = c.baseUrl
      optionsCache.set(dir, o)
      return o
    }
    if (dir === root) break
  }
  return base
}

const allowed = (p) => {
  const abs = path.resolve(p)
  if (abs.startsWith(libDir + path.sep)) return true
  return inRoot(abs) && !skipped(abs)
}
// workspaceModule resolves an import of a package of the repo's own
// workspace («@acme/auth», «@acme/auth/tokens») to its source: the packages
// are not installed, so no node_modules links them.
const EXTS = ['', '.ts', '.tsx', '.mts', '.js', '.jsx', '.mjs', '/index.ts', '/index.tsx', '/index.js']
function workspaceModule(spec) {
  let name = spec, sub = ''
  for (;;) {
    if (packages.has(name)) break
    const i = name.lastIndexOf('/')
    if (i <= 0) return undefined
    sub = name.slice(i + 1) + (sub ? '/' + sub : '')
    name = name.slice(0, i)
  }
  const { dir, pkg } = packages.get(name)
  const str = (v) => (typeof v === 'string' ? [v] : [])
  const cands = sub
    ? [sub, 'src/' + sub]
    : [...str(pkg.source), ...str(pkg.types), ...str(pkg.typings), ...str(pkg.module), ...str(pkg.main), 'src/index', 'index', 'src/main']
  for (const c of cands) {
    // What is published is the build; its source is next to it.
    const stems = [c, c.replace(/^(\.\/)?(dist|build|lib|out)\//, 'src/')].map((x) => x.replace(/\.d\.ts$|\.(c|m)?js$/, ''))
    for (const stem of new Set([c, ...stems])) {
      for (const ext of EXTS) {
        const f = path.resolve(dir, stem + ext)
        if (own.has(f)) return f
      }
    }
  }
  return undefined
}

function resolveModule(spec, containing) {
  const r = ts.resolveModuleName(spec, containing, optionsFor(containing), host)
  if (r.resolvedModule || spec.startsWith('.') || spec.startsWith('/')) return r
  const f = workspaceModule(spec)
  if (!f) return r
  return { resolvedModule: { resolvedFileName: f, extension: path.extname(f), isExternalLibraryImport: false } }
}

const own = new Set(files.map((f) => path.resolve(f)))
const host = ts.createCompilerHost(base, true)
const orig = { fileExists: host.fileExists, readFile: host.readFile, directoryExists: host.directoryExists, getDirectories: host.getDirectories, getSourceFile: host.getSourceFile }
const isLink = (p) => { try { return fs.lstatSync(p).isSymbolicLink() } catch { return true } }
host.fileExists = (f) => allowed(f) && !isLink(f) && orig.fileExists(f)
host.readFile = (f) => (allowed(f) && !isLink(f) ? orig.readFile(f) : undefined)
host.directoryExists = (d) => allowed(d) && orig.directoryExists(d)
host.getDirectories = (d) => (allowed(d) ? orig.getDirectories(d) : [])
host.realpath = (p) => p
host.getCurrentDirectory = () => root
host.getSourceFile = (f, ...rest) => (allowed(f) && !isLink(f) ? orig.getSourceFile(f, ...rest) : undefined)
host.resolveModuleNameLiterals = (literals, containing) =>
  literals.map((l) => resolveModule(l.text, containing))
host.resolveTypeReferenceDirectiveReferences = (refs) => refs.map(() => ({ resolvedTypeReferenceDirective: undefined }))

const program = ts.createProgram({ rootNames: files, options: base, host })
const checker = program.getTypeChecker()

// ---- calls ----------------------------------------------------------------

const calls = []
const lineOf = (sf, node) => sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1

function hasBody(d) {
  if (ts.isFunctionDeclaration(d) || ts.isMethodDeclaration(d) || ts.isFunctionExpression(d) || ts.isArrowFunction(d) ||
    ts.isGetAccessorDeclaration(d) || ts.isSetAccessorDeclaration(d) || ts.isConstructorDeclaration(d)) return !!d.body
  const init = (ts.isVariableDeclaration(d) || ts.isPropertyAssignment(d) || ts.isPropertyDeclaration(d)) ? d.initializer : undefined
  return !!init && (ts.isArrowFunction(unwrap(init)) || ts.isFunctionExpression(unwrap(init)))
}

// unwrap skips what wraps a function value: «useCallback(() => …)»,
// «asyncHandler(async (req, res) => …)», «(fn as T)».
function unwrap(e) {
  for (let i = 0; i < 4 && e; i++) {
    if (ts.isParenthesizedExpression(e) || ts.isAsExpression(e) || ts.isNonNullExpression(e) || ts.isSatisfiesExpression?.(e)) e = e.expression
    else if (ts.isCallExpression(e) && e.arguments.length > 0 && (ts.isArrowFunction(e.arguments[0]) || ts.isFunctionExpression(e.arguments[0]))) e = e.arguments[0]
    else break
  }
  return e
}

function ownerOf(d) {
  const p = d.parent
  if (p && (ts.isClassDeclaration(p) || ts.isClassExpression(p) || ts.isInterfaceDeclaration(p)) && p.name) return { name: p.name.text, kind: ts.isInterfaceDeclaration(p) ? 'interface' : 'class' }
  if (p && ts.isTypeLiteralNode(p) && p.parent && ts.isTypeAliasDeclaration(p.parent)) return { name: p.parent.name.text, kind: 'interface' }
  return null
}

function rootIdent(e) {
  while (e) {
    if (ts.isIdentifier(e)) return e
    if (ts.isPropertyAccessExpression(e) || ts.isElementAccessExpression(e) || ts.isCallExpression(e) || ts.isNonNullExpression(e) || ts.isParenthesizedExpression(e) || ts.isAwaitExpression(e)) e = e.expression
    else return null
  }
  return null
}

// fromPackage: the callee hangs from a name imported from a module that is
// not a file of the repo (a package): «axios.get()», «z.object()».
function fromPackage(sf, callee) {
  const id = rootIdent(callee)
  if (!id) return false
  const sym = checker.getSymbolAtLocation(id)
  const d = sym?.declarations?.[0]
  if (!d) return false
  let spec
  for (let n = d; n; n = n.parent) {
    if (ts.isImportDeclaration(n)) { spec = n.moduleSpecifier; break }
    if (ts.isImportEqualsDeclaration(n) && ts.isExternalModuleReference(n.moduleReference)) { spec = n.moduleReference.expression; break }
    if (ts.isVariableDeclaration(n) && n.initializer) {
      const init = ts.isAwaitExpression(n.initializer) ? n.initializer.expression : n.initializer
      if (ts.isCallExpression(init) && ts.isIdentifier(init.expression) && init.expression.text === 'require' && init.arguments.length === 1) { spec = init.arguments[0]; break }
    }
  }
  if (!spec || !ts.isStringLiteralLike(spec) || spec.text.startsWith('.') || spec.text.startsWith('/')) return false
  return !resolveModule(spec.text, sf.fileName).resolvedModule
}

function visit(sf, node) {
  if (ts.isCallExpression(node) && calls.length < MAX_CALLS) record(sf, node)
  ts.forEachChild(node, (c) => visit(sf, c))
}

function record(sf, node) {
  const callee = node.expression
  const nameNode = ts.isIdentifier(callee) ? callee : ts.isPropertyAccessExpression(callee) && ts.isIdentifier(callee.name) ? callee.name : null
  if (!nameNode) return
  const out = { path: rel(sf.fileName), line: lineOf(sf, nameNode), name: nameNode.text }
  let sym
  try { sym = checker.getSymbolAtLocation(nameNode) } catch { return }
  if (sym && sym.flags & ts.SymbolFlags.Alias) {
    try { sym = checker.getAliasedSymbol(sym) } catch { sym = undefined }
  }
  const decls = (sym?.declarations ?? []).filter((d) => !ts.isImportSpecifier(d) && !ts.isImportClause(d) && !ts.isNamespaceImport(d))
  if (decls.length === 0) {
    if (fromPackage(sf, callee)) { out.ext = true; calls.push(out) }
    return
  }
  const mine = decls.filter((d) => own.has(path.resolve(d.getSourceFile().fileName)) && !d.getSourceFile().isDeclarationFile)
  if (mine.length === 0) {
    // Declared by the language's own library (Array.map, Promise.then) or
    // by a declaration file: not the code of this repo.
    if (decls.every((d) => path.resolve(d.getSourceFile().fileName).startsWith(libDir + path.sep))) { out.ext = true; calls.push(out) }
    return
  }
  const d = mine.find(hasBody) ?? mine[0]
  const dsf = d.getSourceFile()
  const to = { path: rel(dsf.fileName), line: lineOf(dsf, d.name ?? d), name: sym.name }
  if (hasBody(d)) to.body = true
  const owner = ownerOf(d)
  if (owner) { to.owner = owner.name; to.owner_kind = owner.kind }
  out.to = to
  calls.push(out)
}

for (const sf of program.getSourceFiles()) {
  if (sf.isDeclarationFile || !own.has(path.resolve(sf.fileName))) continue
  visit(sf, sf)
}

process.stdout.write(JSON.stringify({ version: 1, files: files.length, truncated: truncated || calls.length >= MAX_CALLS, typescript: ts.version, calls }))
