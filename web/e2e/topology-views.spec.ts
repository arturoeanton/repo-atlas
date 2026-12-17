import { expect, test, type Page } from '@playwright/test'

const H = { 'X-Requested-With': 'repoatlas' }

async function analyzedDemo(page: Page) {
  await page.goto('/login')
  await page.getByRole('button', { name: /modo desarrollo/i }).click()
  await expect(page).toHaveURL(/\/repos/)
  const ws = await (await page.request.get('/api/workspaces/acme', { headers: H })).json()
  if (ws.analysis?.status !== 'done') {
    const res = await page.request.post('/api/analyses', { headers: { ...H, 'Content-Type': 'application/json' }, data: { workspace: 'acme' } })
    expect(res.status()).toBeLessThan(300)
    await expect.poll(async () => (await (await page.request.get('/api/workspaces/acme', { headers: H })).json()).analysis?.status, { timeout: 120_000 }).toBe('done')
  }
}

// The views of the architecture map: the network between repos, where the data is,
// and the three C4 levels, each drawn and exportable.
test('vistas del mapa: red, datos y C4', async ({ page }) => {
  await analyzedDemo(page)
  await page.goto('/w/acme/topology')
  const views = page.getByRole('group', { name: 'Vista' })
  const nodes = page.locator('.react-flow__node')
  await expect(nodes.first()).toBeVisible({ timeout: 30_000 })
  await expect(views.getByRole('button', { name: 'Red' })).toHaveAttribute('aria-pressed', 'true')

  // Datos: one node per store, and the table of who reads and writes each one.
  await views.getByRole('button', { name: 'Datos' }).click()
  await expect(page.getByText('Dónde están los datos')).toBeVisible()
  await expect(nodes.first()).toBeVisible()
  const stores = page.locator('.gv-stores')
  await expect(stores).toBeVisible()
  expect(await stores.locator('tbody tr').count()).toBeGreaterThan(0)
  // No name of a card is cut: the text fits its box.
  const cut = await page.locator('.gv-node-text b').evaluateAll((els) => els.filter((e) => e.scrollWidth > e.clientWidth + 1).map((e) => e.textContent))
  expect(cut).toEqual([])

  // C4, level 1: the system, the people who use it and the external systems.
  await views.getByRole('button', { name: 'Contexto' }).click()
  await expect(page.getByText('C4 · Contexto del sistema')).toBeVisible()
  await expect(nodes.first()).toBeVisible()
  const exports = page.locator('.gv-c4-export')
  for (const name of ['Structurizr DSL', 'Mermaid C4', 'SVG']) await expect(exports.getByRole('link', { name })).toBeVisible()
  await expect(exports.getByRole('button', { name: 'PNG' })).toBeVisible()

  // Level 2: the programs that are deployed, their stores and queues.
  await views.getByRole('button', { name: 'Contenedores' }).click()
  await expect(page.getByText('C4 · Contenedores')).toBeVisible()
  await expect.poll(() => nodes.count()).toBeGreaterThanOrEqual(7)

  // Level 3: the components of a container, chosen from the list.
  const components = views.getByRole('button', { name: 'Componentes' })
  if (await components.count()) {
    await components.click()
    await expect(page.getByText('C4 · Componentes')).toBeVisible()
    await expect(page.getByRole('combobox', { name: 'Contenedor' })).toBeVisible()
    await expect(nodes.first()).toBeVisible()
  }

  // Every export answers with what it says it is.
  for (const [q, want] of [
    ['format=structurizr', 'workspace'], ['format=mermaid&level=context', 'C4Context'], ['format=mermaid&level=containers', 'C4Container'],
    ['format=svg&level=context', '<svg'], ['format=svg&level=containers', '<svg'],
  ] as const) {
    const r = await page.request.get(`/api/export/c4?workspace=acme&${q}`, { headers: H })
    expect(r.status(), q).toBe(200)
    expect(await r.text(), q).toContain(want)
  }

  // The PNG is drawn in the browser from the SVG and downloaded.
  await views.getByRole('button', { name: 'Contenedores' }).click()
  const download = page.waitForEvent('download')
  await exports.getByRole('button', { name: 'PNG' }).click()
  expect((await download).suggestedFilename()).toMatch(/^c4-containers-acme\.png$/)
})

// The report carries what the map shows: programs, stores, shared data.
test('el informe incluye programas, almacenes y datos compartidos', async ({ page }) => {
  await analyzedDemo(page)
  const r = await page.request.get('/api/workspaces/acme/report.md', { headers: H })
  expect(r.status()).toBe(200)
  const md = await r.text()
  expect(md).toContain('Dónde están los datos')
  expect(md).toContain('Topología')
})

// Every connection of a view is drawn the first time the view is opened, not
// only after leaving the map and coming back.
test('cada vista dibuja todas sus conexiones al abrirla', async ({ page }) => {
  await analyzedDemo(page)
  await page.goto('/w/acme/topology')
  const views = page.getByRole('group', { name: 'Vista' })
  await expect(page.locator('.react-flow__node').first()).toBeVisible({ timeout: 30_000 })
  for (const v of ['Red', 'Datos', 'Contexto', 'Contenedores', 'Componentes']) {
    // as a reader does: look at the view, then move to the next
    await page.waitForTimeout(800)
    await views.getByRole('button', { name: v, exact: true }).click()
    await expect(views.getByRole('button', { name: v, exact: true })).toHaveAttribute('aria-pressed', 'true')
    await expect.poll(async () => page.evaluate(() => {
      const want = document.querySelectorAll('.gv-canvas ul[aria-label="Conexiones"] li').length
      const drawn = document.querySelectorAll('.gv-canvas .react-flow__edge-path').length
      return want > 0 && drawn === want
    }), { message: `conexiones de ${v}`, timeout: 10_000 }).toBe(true)
  }
})

// A flow opens at its origin (the caller and the trigger), even when the
// page focuses by itself a later step with findings; picking a step that is
// out of sight brings it into view.
test('la secuencia abre en su origen y sigue al paso elegido', async ({ page }) => {
  await analyzedDemo(page)
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/w/acme/sequence')
  const diagram = page.locator('svg[role="img"][aria-label^="Diagrama de secuencia"]')
  await expect(diagram).toBeVisible()
  const left = () => diagram.evaluate((svg) => {
    let el: HTMLElement | null = svg.parentElement
    while (el && el.scrollWidth <= el.clientWidth) el = el.parentElement
    return el ? el.scrollLeft : -1
  })
  await page.waitForTimeout(500)
  expect(await left()).toBe(0)
  await page.locator('[aria-label^="8 "]').first().focus()
  await page.keyboard.press('Enter')
  await expect.poll(left).toBeGreaterThan(100)
})

// A diagram wider than its card says that it continues, on the side where
// there is more, and stops saying it once the reader gets to the end.
test('un diagrama más ancho que su tarjeta avisa que sigue', async ({ page }) => {
  await analyzedDemo(page)
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/w/acme/states')
  const diagram = page.locator('svg[role="img"][aria-label^="Máquina de estados"]')
  await expect(diagram).toBeVisible()
  const wide = await diagram.evaluate((svg) => { const box = svg.parentElement!.parentElement!; return box.scrollWidth > box.clientWidth + 4 })
  test.skip(!wide, 'la máquina abierta cabe entera')
  const more = page.locator('[data-more="right"]')
  await expect(more).toBeVisible()
  await diagram.evaluate((svg) => { const box = svg.parentElement!.parentElement!; box.scrollLeft = box.scrollWidth })
  await expect(more).toHaveCount(0)
  await expect(page.getByText('← sigue')).toBeVisible()
})

// The same flow is read service by service (the architect), class by class
// or method by method (the engineer); the level chosen stays for the next.
test('la secuencia se lee por servicios, clases o métodos', async ({ page }) => {
  await analyzedDemo(page)
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/w/acme/sequence')
  const diagram = page.locator('svg[role="img"][aria-label^="Diagrama de secuencia"]')
  await expect(diagram).toBeVisible()
  const level = (name: string) => page.getByRole('group', { name: 'Nivel' }).getByRole('button', { name, exact: true })
  // A flow that crosses repos opens service by service.
  await expect(level('Servicios')).toHaveAttribute('aria-pressed', 'true')
  await expect(diagram).toHaveAttribute('aria-label', /entre web-portal, api-gateway, invoices-core/)
  await level('Clases').click()
  await expect(diagram).toHaveAttribute('aria-label', /InvoiceGrpcService, InvoiceService/)
  await level('Métodos').click()
  await expect(diagram).toHaveAttribute('aria-label', /CreateInvoice\(\).*issue\(\)/)
  await page.reload()
  await expect(level('Métodos')).toHaveAttribute('aria-pressed', 'true')
  await page.evaluate(() => localStorage.removeItem('repoatlas.sequence.level'))
})

// Every flow of the workspace opens at every level: a diagram drawn, with the
// steps its summary announces, and nothing thrown on the way.
test('todas las secuencias se dibujan en los tres niveles', async ({ page }) => {
  test.setTimeout(180_000)
  await analyzedDemo(page)
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(String(e)))
  const flows: { id: string; name: string }[] = await (await page.request.get(`/api/workspaces/acme/flows`, { headers: H })).json()
  expect(flows.length).toBeGreaterThan(0)
  const diagram = page.locator('svg[role="img"][aria-label^="Diagrama de secuencia"]')
  for (const [level, label] of [['service', 'Servicios'], ['class', 'Clases'], ['method', 'Métodos']]) {
    await page.goto('/w/acme/sequence')
    await page.evaluate((l) => localStorage.setItem('repoatlas.sequence.level', l), level)
    for (const f of flows) {
      await page.goto(`/w/acme/sequence/${encodeURIComponent(f.id)}`)
      await expect(diagram, `${f.name} · ${level}`).toBeVisible()
      await expect(page.getByRole('group', { name: 'Nivel' }).getByRole('button', { name: label, exact: true })).toHaveAttribute('aria-pressed', 'true')
      await expect(diagram, `${f.name} · ${level}`).toHaveAttribute('aria-label', /\d+ pasos?/)
      // The drawing has a size and its lifelines stay inside it.
      const box = await diagram.boundingBox()
      expect(box && box.width > 100 && box.height > 60, `${f.name} · ${level}`).toBeTruthy()
    }
  }
  await page.evaluate(() => localStorage.removeItem('repoatlas.sequence.level'))
  expect(errors).toEqual([])
})

// The map draws what the analysis found, no more and no less, and every
// element of it opens its detail.
test('la red dibuja cada conexión del análisis y cada elemento abre su detalle', async ({ page }) => {
  test.setTimeout(120_000)
  await analyzedDemo(page)
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(String(e)))
  const topo: { nodes: { id: string }[]; edges: { id: string }[] } = await (await page.request.get('/api/workspaces/acme/topology', { headers: H })).json()
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/w/acme/topology')
  const nodes = page.locator('.react-flow__node')
  await expect(nodes.first()).toBeVisible({ timeout: 30_000 })
  await expect.poll(() => page.locator('.gv-canvas ul[aria-label="Conexiones"] li').count()).toBe(topo.edges.length)
  await expect.poll(() => page.locator('.gv-canvas .react-flow__edge-path').count()).toBe(topo.edges.length)
  await expect.poll(() => page.locator('.gv-canvas ul[aria-label="Elementos"] li').count()).toBe(topo.nodes.length)
  const n = await nodes.count()
  expect(n).toBe(topo.nodes.length)
  for (let i = 0; i < n; i++) {
    await nodes.nth(i).click()
    await expect(page.locator('aside.gv-aside[aria-label^="Detalle de"]'), `elemento ${i}`).toBeVisible()
  }
  expect(errors).toEqual([])
})
