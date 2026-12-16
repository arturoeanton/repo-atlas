import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'

// axe (WCAG 2.1 A/AA) over every view of the demo workspace against the running API.
const VIEWS = ['summary', 'theory', 'topology', 'sequence', 'states', 'data', 'classes', 'use-cases', 'security', 'quality', 'metrics', 'people']

test.describe.configure({ timeout: 180_000 })

test('axe: sin violaciones serias en ninguna vista', async ({ page }) => {
  await page.goto('/login')
  await page.request.post('/api/auth/dev', { headers: { 'X-Requested-With': 'repoatlas' } })
  const report: string[] = []
  for (const v of ['/repos', ...VIEWS.map((x) => `/w/acme/${x}`)]) {
    await page.goto(v)
    await expect(page.locator('[role="status"]:has-text("Cargando")')).toHaveCount(0, { timeout: 30_000 })
    await page.waitForTimeout(400)
    const res = await new AxeBuilder({ page })
      .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
      // xyflow's internal viewport/minimap markup is not ours to fix.
      .exclude('.react-flow__renderer')
      .analyze()
    for (const x of res.violations.filter((x) => x.impact === 'serious' || x.impact === 'critical')) {
      report.push(`${v} · ${x.id} (${x.impact}) × ${x.nodes.length}: ${x.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(' | ')}`)
    }
  }
  console.log(report.join('\n') || 'axe: 0 serious/critical violations')
  expect(report, report.join('\n')).toEqual([])
})

// The dialogs and popovers only exist while open: check them open.
test('axe: configuración de IA y menciones con @ abiertas', async ({ page }) => {
  await page.goto('/login')
  await page.request.post('/api/auth/dev', { headers: { 'X-Requested-With': 'repoatlas' } })
  await page.goto('/w/acme/topology')
  const axe = async (what: string) => {
    const res = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).exclude('.react-flow__renderer').analyze()
    return res.violations.filter((x) => x.impact === 'serious' || x.impact === 'critical').map((x) => `${what} · ${x.id} × ${x.nodes.length}: ${x.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(' | ')}`)
  }
  const report: string[] = []
  const box = page.getByRole('combobox', { name: 'Pregunta al agente' })
  await expect(box).toBeEnabled({ timeout: 60_000 })
  await box.click()
  await box.pressSequentially('@inv')
  await expect(page.getByRole('listbox', { name: 'Referencias' }).getByRole('option').first()).toBeVisible()
  await page.waitForTimeout(300) // the 120 ms fade-in: contrast is measured on the final colors
  report.push(...(await axe('menciones')))
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: /Cuenta/ }).click()
  await page.getByRole('menuitem', { name: 'Configuración de IA' }).click()
  await expect(page.getByRole('dialog', { name: 'Inteligencia artificial' })).toBeVisible()
  await expect(page.getByText(/modelos? disponibles?/).first()).toBeVisible({ timeout: 60_000 })
  report.push(...(await axe('configuración de IA')))
  expect(report, report.join('\n')).toEqual([])
})
