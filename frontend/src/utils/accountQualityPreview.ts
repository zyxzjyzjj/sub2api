import DOMPurify from 'dompurify'
import { marked } from 'marked'

export function qualityAnswerHTML(answer: string): string {
  return DOMPurify.sanitize(marked.parse(answer, { async: false }), {
    FORBID_TAGS: ['img', 'iframe', 'object', 'embed', 'form', 'svg', 'math', 'style'],
    FORBID_ATTR: ['style', 'srcset']
  })
}

// Serialize only for the isolated drawing frame. The admin document renders
// ordinary answers through the separate Markdown sanitizer above.
export function qualityPreviewDocument(html: string): string {
  const clean = DOMPurify.sanitize(html, {
    WHOLE_DOCUMENT: true,
    ADD_TAGS: ['script', 'use', 'animate', 'set'],
    ADD_ATTR: ['keyPoints', 'pathLength'],
    FORBID_TAGS: ['iframe', 'object', 'embed', 'form', 'base', 'meta', 'link', 'foreignObject'],
    FORBID_ATTR: ['srcset', 'action', 'formaction', 'target', 'ping', 'autofocus']
  })
  const doc = new DOMParser().parseFromString(clean, 'text/html')
  doc.querySelectorAll('script[src], script[href], script[xlink\\:href]').forEach(element => element.remove())
  for (const element of doc.querySelectorAll('[src], [href], [xlink\\:href]')) {
    for (const attr of ['src', 'href', 'xlink:href']) {
      const value = element.getAttribute(attr)
      if (!value) continue
      const inlineImage = ['img', 'image'].includes(element.localName) && /^data:image\/(?:png|jpeg|gif|webp);/i.test(value)
      if (!value.startsWith('#') && !inlineImage) element.removeAttribute(attr)
    }
  }
  // Animated references must meet the same restrictions as static references.
  for (const node of doc.querySelectorAll('animate, set, animateTransform, animateMotion')) {
    const attr = (node.getAttribute('attributeName') ?? '').toLowerCase()
    if ((!attr && node.localName !== 'animateMotion') || attr.includes('href') || attr.startsWith('on') || ['src', 'style'].includes(attr)) node.remove()
  }
  return '<!doctype html>' + doc.documentElement.outerHTML
}
