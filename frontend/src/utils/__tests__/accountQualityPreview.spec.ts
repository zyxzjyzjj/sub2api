import { describe, expect, it } from 'vitest'
import { qualityAnswerHTML, qualityPreviewDocument } from '../accountQualityPreview'

describe('account quality output isolation', () => {
  const hostile = '<html><head><meta http-equiv="refresh" content="0;url=https://example.test"><base href="https://example.test"></head><body><svg><use href="https://example.test/a.svg#x"/><animate attributeName="x"/></svg><script src="https://example.test/x.js"></script><script>window.localAnimation=1</script><img src="https://example.test/track"><iframe src="https://example.test"></iframe><form action="https://example.test"></form></body></html>'
  it('keeps inline drawing scripts isolated while removing external resources and navigation markup', () => {
    const doc = new DOMParser().parseFromString(qualityPreviewDocument(hostile), 'text/html')
    expect(doc.querySelector('script[src], iframe, base, form, meta')).toBeNull()
    expect(doc.querySelector('img')?.getAttribute('src')).toBeNull()
    expect(doc.querySelector('use')?.getAttribute('href')).toBeNull()
    expect(doc.querySelector('script')?.textContent).toContain('localAnimation')
  })
  it('retains referenced geometry, gradients, CSS and safe SVG motion', () => {
    const html = '<style>.wing{animation:flap 2s infinite}</style><svg xmlns:xlink="http://www.w3.org/1999/xlink"><defs><g id="wheel"><circle r="6"/></g><linearGradient id="sky"/></defs><use href="#wheel"/><use xlink:href="#wheel"/><path fill="url(#sky)"><animate attributeName="opacity" values="0;1"/><animateTransform attributeName="transform" type="rotate"/></path><set attributeName="href" to="#wheel"/></svg>'
    const doc = new DOMParser().parseFromString(qualityPreviewDocument(html), 'text/html')
    expect(doc.querySelectorAll('use')).toHaveLength(2)
    expect(doc.querySelector('use[href]')?.getAttribute('href')).toBe('#wheel')
    expect(doc.querySelectorAll('use')[1].getAttribute('xlink:href')).toBe('#wheel')
    expect(doc.querySelector('animate')?.getAttribute('values')).toBe('0;1')
    expect(doc.querySelector('animateTransform')).not.toBeNull()
    expect(doc.querySelector('linearGradient#sky')).not.toBeNull()
    expect(doc.querySelector('style')?.textContent).toContain('animation')
    expect(doc.querySelector('set')).toBeNull()
  })
  it('renders answers without executable or remote content', () => {
    const html = qualityAnswerHTML('**21** <img src="https://example.test/track"><script>alert(1)</script>[bad](javascript:alert(1))')
    expect(html).toContain('<strong>21</strong>')
    expect(html).not.toMatch(/<img|<script|javascript:/)
  })
})
