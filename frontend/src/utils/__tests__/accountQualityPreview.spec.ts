import { describe, expect, it } from 'vitest'
import { qualityAnswerHTML, qualityPreviewDocument } from '../accountQualityPreview'

describe('account quality output isolation', () => {
  const hostile = '<html><head><meta http-equiv="refresh" content="0;url=https://example.test"><base href="https://example.test"></head><body><svg><use href="https://example.test/a.svg#x"/><animate attributeName="x"/></svg><script src="https://example.test/x.js"></script><script>window.localAnimation=1</script><img src="https://example.test/track"><iframe src="https://example.test"></iframe><form action="https://example.test"></form></body></html>'
  it('keeps static drawings inert and removes external assets and navigation markup', () => {
    const doc = new DOMParser().parseFromString(qualityPreviewDocument(hostile), 'text/html')
    expect(doc.querySelector('svg')).not.toBeNull()
    expect(doc.querySelector('script,iframe,base,form,animate')).toBeNull()
    expect(doc.querySelector('img')?.getAttribute('src')).toBeNull()
    expect(doc.querySelector('meta[http-equiv="Content-Security-Policy"]')?.getAttribute('content')).toContain("script-src 'none'")
    expect(doc.querySelectorAll('meta')).toHaveLength(1)
  })
  it('enables only local animation scripts under the same restrictive policy', () => {
    const doc = new DOMParser().parseFromString(qualityPreviewDocument(hostile, true), 'text/html')
    expect(doc.querySelector('script[src]')).toBeNull()
    expect(doc.querySelector('script')?.textContent).toContain('localAnimation')
    expect(doc.querySelector('meta')?.getAttribute('content')).toContain("connect-src 'none'")
  })
  it('renders answers without executable or remote content', () => {
    const html = qualityAnswerHTML('**21** <img src="https://example.test/track"><script>alert(1)</script>[bad](javascript:alert(1))')
    expect(html).toContain('<strong>21</strong>')
    expect(html).not.toMatch(/<img|<script|javascript:/)
  })
})
