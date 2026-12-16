// Repo-derived strings (commit subjects, notes, names, AI text, file content, degraded notes)
// are rendered as React text: markup never becomes DOM, and data links are http(s) only.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import PeoplePage from '../pages/People'
import { AgentAnswer } from '../components/agent/AgentAnswer'
import { CodeRef, FileViewerProvider } from '../components/FileViewer'
import { mockFetch, renderAt } from './utils'
import type { PeopleRepo } from '../api/types'
import { safeHttpUrl } from '../lib'

const IMG = '<img src="x" onerror="window.__xss=1">'
const SCRIPT = '<script>window.__xss=1</script>'
const SVG = '<svg onload="window.__xss=1"></svg>'
const P = `${IMG}${SCRIPT}${SVG}`

/** No element from the payloads made it into the DOM. */
function assertInert(root: ParentNode = document) {
  expect(root.querySelector('img[src="x"], script, svg[onload], [onerror], [onload]')).toBeNull()
  expect((window as unknown as { __xss?: number }).__xss).toBeUndefined()
}

afterEach(() => vi.unstubAllGlobals())

describe('XSS: repo-derived strings stay text', () => {
  it('agent answer (AI text with markup, code spans and bold)', () => {
    const { container } = render(
      <FileViewerProvider>
        <AgentAnswer text={`Hola ${P}\n\n- **${IMG}** y \`${SCRIPT}\`\n\n[node:repo:${'x'}]`} citations={[]} onNode={() => undefined} />
      </FileViewerProvider>,
    )
    expect(container.textContent).toContain('<img src="x" onerror="window.__xss=1">')
    assertInert(container)
  })

  it('file viewer (file content with markup)', async () => {
    mockFetch({ '/api/files': { repo: 'r', path: 'a.html', commit_sha: 'abc', start: 1, total: 2, lines: [P, `<a href="javascript:alert(1)">x</a>`] } })
    Element.prototype.scrollIntoView = vi.fn()
    renderAt(<CodeRef repo="r" path="a.html" line={1} />, '/', '/')
    await userEvent.click(screen.getByRole('button', { name: /a\.html/ }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(dialog.textContent).toContain('<script>'))
    assertInert(dialog)
    expect(dialog.querySelector('a[href^="javascript"]')).toBeNull()
  })

  it('people view (names, commit subjects, notes, PR links) and the partial-analysis banner', async () => {
    const weeks = [{ week: '2026-11-30', commits: 1, authors: 1 }]
    const repo: PeopleRepo = {
      repo: 'billing', available: true, window: { commits: 1, limit: 500, since: '2026-11-01', until: '2026-12-01', shallow: false },
      activity_weekly: weeks, calendar: [],
      contributors: [{ id: 'p1', name: `Ana ${IMG}`, login: 'ana', avatar_url: 'javascript:alert(1)', commits: 3, first_active: '2026-11-01', last_active: '2026-11-30', areas: [{ path: 'src', share: 1 }], languages: ['Go'], recent: [{ sha: 'a1b2c3d4', subject: `fix ${SCRIPT}`, author: 'p1', date: '2026-11-30' }], weekly: [1] }],
      areas: [{ path: 'src', files: 1, commits: 3, last_touch: '2026-11-30', experts: [{ id: 'p1', share: 1 }], declared_owners: [SVG], recent: [{ sha: 'a1b2c3d4', subject: `fix ${SCRIPT}`, author: 'p1', date: '2026-11-30' }], pre_window: 0 }],
      files: [], blamed_files: 0,
      notes: [{ repo: 'billing', path: 'src/a.go', line: 1, area: 'src', kind: 'todo', text: `revisar ${IMG}`, author: 'p1', age_days: 1 }],
      prs: [{ number: 1, title: `PR ${IMG}`, author: 'ana', merged_at: '2026-11-30T10:00:00Z', url: 'javascript:alert(1)', paths: ['src'] }],
    }
    mockFetch({
      '/api/me': { id: 1, login: 'demo', name: 'Demo', avatar_url: '', demo: false, has_token: true, scopes: '' },
      '/api/workspaces/acme': {
        slug: 'acme', name: 'acme', demo: false, result_id: 1,
        repos: [{ id: 1, name: 'billing', full_name: 'acme/billing', commit_sha: 'x', kind: 'service', monorepo: false, owners: [] }],
        degraded: { people: [`billing: ${IMG}`] },
      },
      '/api/workspaces/acme/people': { analyzed: true, fictional: false, window: repo.window, repos: [repo], max_files: 150, github_prs: true },
      '/api/ai/status': { enabled: false, message: 'off', checked: [] },
    })
    renderAt(<PeoplePage />, '/w/acme/people', '/w/:workspace/people')
    await screen.findByRole('region', { name: '¿A quién preguntar?' })
    expect(document.body.textContent).toContain('<script>window.__xss=1</script>')
    expect(screen.getByText(/Análisis parcial/)).toBeInTheDocument()
    assertInert()
    expect(document.querySelector('a[href^="javascript"], img[src^="javascript"]')).toBeNull()
  })

  it('data links are limited to http(s)', () => {
    expect(safeHttpUrl('javascript:alert(1)')).toBeUndefined()
    expect(safeHttpUrl('data:text/html,<script>')).toBeUndefined()
    expect(safeHttpUrl('//evil.example/x')).toBeUndefined()
    expect(safeHttpUrl(' JAVASCRIPT:alert(1)')).toBeUndefined()
    expect(safeHttpUrl('https://github.com/acme/billing/pull/1')).toBe('https://github.com/acme/billing/pull/1')
  })
})
