import { describe, expect, it } from 'vitest'
import { render } from '@testing-library/react'
import { FileViewerProvider } from '../FileViewer'
import { AgentAnswer } from './AgentAnswer'

// Hardening session 4: the answer is model output fed with repo content, so
// it may carry HTML/JS planted in the analyzed code.
const HOSTILE = [
  '# <img src=x onerror="window.__xss=1">',
  '<script>window.__xss=1</script> **<svg onload="window.__xss=1">**',
  '- [clic](javascript:window.__xss=1) ![img](https://evil.example/pixel.png)',
  '- `<iframe src="javascript:window.__xss=1">` <a href="javascript:window.__xss=1">x</a>',
  '1. [node:repo:<img src=x onerror=alert(1)>] [repo/<b>x</b>.go:1] [ghost/x.go:3]',
  'A'.repeat(20000),
].join('\n')

describe('AgentAnswer', () => {
  it('renders hostile markdown as plain text: no HTML, scripts, links or images', () => {
    const { container } = render(
      <FileViewerProvider>
        <AgentAnswer text={HOSTILE} citations={[]} onNode={() => {}} />
      </FileViewerProvider>,
    )
    for (const tag of ['script', 'img', 'svg', 'iframe', 'a', 'object', 'embed', 'style']) {
      expect(container.querySelector(tag), tag).toBeNull()
    }
    const all = Array.from(container.querySelectorAll('*'))
    for (const el of all) {
      for (const attr of Array.from(el.attributes)) {
        expect(attr.name.startsWith('on'), `${el.tagName} ${attr.name}`).toBe(false)
        expect(attr.value.toLowerCase()).not.toContain('javascript:')
      }
    }
    expect((window as unknown as { __xss?: number }).__xss).toBeUndefined()
    // the text is still shown, escaped
    expect(container.textContent).toContain('<script>window.__xss=1</script>')
    // unverified citations are marked, never rendered as links
    expect(container.querySelectorAll('.agent-cite-bad').length).toBeGreaterThan(0)
  })
})
