export const MAX_EXTRACTED_CHARS = 20_000

export function collapseWhitespace(text: string): string {
  return text
    .replace(/\r\n/g, '\n')
    .replace(/[ \t]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

export function formatContainerBlocks(
  container: Element,
  serializeElement: (el: Element) => string = (el) => collapseWhitespace(el.textContent ?? ''),
  maxChars = MAX_EXTRACTED_CHARS
): string {
  const blocks: string[] = []
  let totalChars = 0
  const nodes = container.querySelectorAll('h1, h2, h3, p, li, blockquote, pre')
  if (nodes.length === 0) {
    return collapseWhitespace(container.textContent ?? '').slice(0, maxChars)
  }

  for (const el of nodes) {
    // Skip descendants already covered by an enclosing list item, quote, or code block.
    if (
      el.parentElement &&
      el.parentElement !== container &&
      el.parentElement.closest('blockquote, pre, li')
    ) {
      continue
    }
    const tag = el.tagName.toLowerCase()
    const content = serializeElement(el)
    if (!content) continue

    let formatted: string
    if (tag === 'h1') formatted = `# ${content}`
    else if (tag === 'h2') formatted = `## ${content}`
    else if (tag === 'h3') formatted = `### ${content}`
    else if (tag === 'li') formatted = `- ${content}`
    else if (tag === 'blockquote') formatted = `> ${content.replace(/\n/g, '\n> ')}`
    else if (tag === 'pre') formatted = `\`\`\`\n${content}\n\`\`\``
    else formatted = content

    blocks.push(formatted)
    totalChars += formatted.length + 2
    if (totalChars >= maxChars) break
  }

  return collapseWhitespace(blocks.join('\n\n')).slice(0, maxChars)
}
