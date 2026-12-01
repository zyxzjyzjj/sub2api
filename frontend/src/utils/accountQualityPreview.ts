import DOMPurify from 'dompurify'
import { marked } from 'marked'

export function qualityAnswerHTML(answer: string): string {
  return DOMPurify.sanitize(marked.parse(answer, { async: false }), {
    FORBID_TAGS: ['img', 'iframe', 'object', 'embed', 'form', 'svg', 'math', 'style'],
    FORBID_ATTR: ['style', 'srcset']
  })
}

// The caller MUST also apply an opaque iframe sandbox. Animation scripts are
// opt-in, have no access to the parent, and cannot fetch external assets.
export function qualityPreviewDocument(html: string, animate = false): string {
  const clean = DOMPurify.sanitize(html, {
    WHOLE_DOCUMENT: true,
    ADD_TAGS: animate ? ['script'] : [],
    FORBID_TAGS: ['iframe', 'object', 'embed', 'form', 'base', 'meta', 'link'],
    FORBID_ATTR: ['srcset', 'action', 'formaction', 'target']
  })
  const doc = new DOMParser().parseFromString(clean, 'text/html')
  doc.querySelectorAll('script[src]').forEach(element => element.remove())
  doc.querySelectorAll('[src], [href], [xlink\\:href]').forEach((element) => {
    for (const name of ['src', 'href', 'xlink:href']) {
      const value = element.getAttribute(name)
      if (value && !value.startsWith('#') && !(/^data:image\/(?:png|jpeg|gif|webp);/i.test(value) && element.tagName.toLowerCase() !== 'script')) element.removeAttribute(name)
    }
  })
  const csp = "default-src 'none'; script-src " + (animate ? "'unsafe-inline'" : "'none'") + "; style-src 'unsafe-inline'; img-src data:; font-src 'none'; connect-src 'none'; frame-src 'none'; object-src 'none'; worker-src 'none'; base-uri 'none'; form-action 'none'; navigate-to 'none'"
  const policy = doc.createElement('meta')
  policy.httpEquiv = 'Content-Security-Policy'
  policy.content = csp
  doc.head.prepend(policy)
  if (!animate) {
    doc.querySelectorAll('animate, animateMotion, animateTransform, set').forEach((element) => element.remove())
    const style = doc.createElement('style')
    style.textContent = '*,*::before,*::after{animation-play-state:paused!important;transition:none!important}'
    doc.head.append(style)
  }
  return '<!doctype html>' + doc.documentElement.outerHTML
}
