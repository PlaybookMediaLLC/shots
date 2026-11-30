import path from 'node:path'
import sharp from 'sharp'

const fontDirectory = path.join(process.cwd(), 'public', 'fonts')

/** Escape text for Pango markup inside sharp's text renderer. */
export function escapeMarkup(value: string): string {
  return value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

/**
 * Render word-wrapped text into a transparent RGBA PNG buffer using a bundled
 * font from `public/fonts`. Shared by product shots and AI video cover overlays.
 */
export async function renderText(
  text: string,
  options: {
    align?: 'left' | 'centre' | 'right'
    color: string
    file: string
    font: string
    width: number
    wrap?: 'word' | 'char' | 'word-char'
  }
) {
  return sharp({
    text: {
      align: options.align ?? 'centre',
      font: options.font,
      fontfile: path.join(fontDirectory, options.file),
      rgba: true,
      text: `<span foreground="${options.color}">${escapeMarkup(text)}</span>`,
      width: options.width,
      wrap: options.wrap ?? 'word',
    },
  })
    .png()
    .toBuffer({ resolveWithObject: true })
}
