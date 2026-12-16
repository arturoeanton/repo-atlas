// Screenshot helper for visual comparison with the mock.
//   node scripts/shot.mjs <url> <out.png> [width] [--login]
// --login opens a dev session first (POST /api/auth/dev).
import { chromium } from '@playwright/test'

const [url, out, width = '1440'] = process.argv.slice(2).filter((a) => !a.startsWith('--'))
const login = process.argv.includes('--login')
const browser = await chromium.launch()
const page = await browser.newPage({ viewport: { width: Number(width), height: 900 } })
if (login) {
  const origin = new URL(url).origin
  await page.goto(origin + '/login')
  await page.request.post(origin + '/api/auth/dev', { headers: { 'X-Requested-With': 'repoatlas' } })
}
await page.goto(url, { waitUntil: 'networkidle' })
await page.waitForTimeout(800)
await page.screenshot({ path: out, fullPage: true })
await browser.close()
console.log('saved', out)
