import { extractDocument } from '../lib/extractors/generic'

export default defineUnlistedScript(() => {
  const selection = window.getSelection ? String(window.getSelection()).trim() : ''
  return extractDocument(document, window.location.href, selection)
})
