import { expect, test } from '@playwright/test'

// Demo journey: dev login → repos → analyze acme → topology → agent → metrics.
test('recorrido del demo', async ({ page }) => {
  await page.goto('/login')
  await page.getByRole('button', { name: /modo desarrollo/i }).click()
  await expect(page).toHaveURL(/\/repos/)

  // Repos list with the demo repos.
  await expect(page.getByText('invoices-core').first()).toBeVisible()
  await expect(page.getByText('platform-monorepo').first()).toBeVisible()

  // Analyze a demo repo → lands on the topology of workspace acme.
  const res = await page.request.post('/api/analyses', {
    headers: { 'X-Requested-With': 'repoatlas', 'Content-Type': 'application/json' },
    data: { workspace: 'acme' },
  })
  expect(res.status()).toBeLessThan(300)
  // Wait for the analysis to finish (views read the new result).
  await expect.poll(async () => (await (await page.request.get('/api/workspaces/acme', { headers: { 'X-Requested-With': 'repoatlas' } })).json()).analysis?.status, { timeout: 120_000 }).toBe('done')
  await page.goto('/w/acme/topology')
  await expect(page.getByRole('heading', { name: /Mapa de arquitectura · acme/ })).toBeVisible()
  await expect(page.getByText('Topología entre repos')).toBeVisible()
  await expect(page.locator('.react-flow__node').first()).toBeVisible({ timeout: 30_000 })
  expect(await page.locator('.react-flow__node').count()).toBeGreaterThanOrEqual(7)

  // Agent panel is there (enabled or showing why it's disabled).
  await expect(page.getByRole('complementary', { name: /Agente de arquitectura/ })).toBeVisible()

  // Sequence of the critical flow and states.
  const tabs = page.getByRole('navigation', { name: 'Vistas' })
  await tabs.getByRole('link', { name: 'Secuencia' }).click()
  await expect(page).toHaveURL(/\/sequence\//)
  await expect(page.locator('svg[role="img"]').first()).toBeVisible()
  await tabs.getByRole('link', { name: 'Estados' }).click()
  await expect(page).toHaveURL(/\/states/)

  // Metrics: never invented data.
  // Resumen: one card per repo, deterministic even without AI.
  await tabs.getByRole('link', { name: 'Resumen' }).click()
  await expect(page).toHaveURL(/\/summary/)
  await expect(page.getByRole('heading', { name: /Resumen · acme/ })).toBeVisible()
  await expect(page.getByRole('article', { name: 'invoices-core' })).toBeVisible()

  await tabs.getByRole('link', { name: 'Métricas' }).click()
  await expect(page.getByRole('heading', { name: /Métricas de ingeniería/ })).toBeVisible()
  // Demo repos: no GitHub API, no git history. The code metrics are there and each source says its state.
  await expect(page.getByRole('heading', { name: 'De dónde sale cada métrica' })).toBeVisible()
  await expect(page.getByRole('listitem', { name: 'Código' }).getByText('Disponible')).toBeVisible()
  await expect(page.getByRole('listitem', { name: 'API de GitHub' }).getByText('Sin conexión')).toBeVisible()
  await expect(page.getByText(/sin conexión a GitHub/i).first()).toBeVisible()
  await expect(page.getByRole('rowheader', { name: 'invoices-core' })).toBeVisible()
  await page.getByRole('button', { name: '12 meses' }).click()
  await expect(page.getByRole('rowheader', { name: 'invoices-core' })).toBeVisible()
  await page.screenshot({ path: process.env.METRICS_SHOT || 'test-results/metrics.png', fullPage: true })

  // Personas: who to ask (demo history with fictional people).
  await tabs.getByRole('link', { name: 'Personas' }).click()
  await expect(page).toHaveURL(/\/people/)
  await expect(page.getByText(/Basado en (los últimos|todo el historial)/)).toBeVisible()
  await expect(page.getByRole('region', { name: '¿A quién preguntar?' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Personas' }).getByRole('listitem').first()).toBeVisible()
})

// Every view of the demo workspace renders (no error box, no 404) and the export menus are there.
const TABS: [string, RegExp][] = [
  ['Resumen', /\/summary/], ['Teoría', /\/theory/], ['Topología', /\/topology/], ['Secuencia', /\/sequence/], ['Estados', /\/states/],
  ['Datos', /\/data/], ['Clases', /\/classes/], ['Casos de uso', /\/use-cases/], ['Seguridad', /\/security/], ['Calidad', /\/quality/], ['Métricas', /\/metrics/], ['Personas', /\/people/],
]

async function devLogin(page: import('@playwright/test').Page) {
  await page.goto('/login')
  await page.request.post('/api/auth/dev', { headers: { 'X-Requested-With': 'repoatlas' } })
}

test('todas las pestañas del workspace demo', async ({ page }) => {
  await devLogin(page)
  // /w/:ws lands on Resumen.
  await page.goto('/w/acme')
  await expect(page).toHaveURL(/\/w\/acme\/summary$/)
  const tabs = page.getByRole('navigation', { name: 'Vistas' })
  await expect(page.getByRole('button', { name: 'Exportar informe' })).toBeVisible()
  for (const [name, url] of TABS) {
    await tabs.getByRole('link', { name, exact: true }).click()
    await expect(page).toHaveURL(url)
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await expect(page.locator('[role="status"]:has-text("Cargando")')).toHaveCount(0, { timeout: 30_000 })
    await expect(page.locator('.ra-error, .ra-notfound')).toHaveCount(0)
  }
  // Diagram views offer «Exportar» (SVG, PNG, Mermaid) from the keyboard.
  await tabs.getByRole('link', { name: 'Topología', exact: true }).click()
  const exp = page.getByRole('button', { name: 'Exportar', exact: true })
  await exp.focus()
  await page.keyboard.press('Enter')
  const menu = page.getByRole('menu', { name: 'Exportar diagrama' })
  await expect(menu.getByRole('menuitem')).toHaveCount(3)
  await expect(menu.getByRole('menuitem', { name: 'SVG' })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(menu).toHaveCount(0)
  await expect(exp).toBeFocused()

  // Monorepo tab when the workspace has one.
  const mono = tabs.getByRole('link', { name: 'Monorepo' })
  if (await mono.count()) {
    await mono.click()
    await expect(page).toHaveURL(/\/r\/.+\/packages/)
    await expect(page.locator('.ra-error')).toHaveCount(0)
  }

  // Back button returns to the previous view; unknown routes show the 404 page.
  await page.goBack()
  await expect(page).toHaveURL(/\/topology/)
  await page.goto('/no/existe')
  await expect(page.getByRole('heading', { name: 'Página no encontrada' })).toBeVisible()
  await page.goto('/w/no-existe-ws/summary')
  await expect(page.getByText(/No encontramos el workspace/)).toBeVisible()
})
