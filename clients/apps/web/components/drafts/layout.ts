/**
 * The post column the composer writes in: the editor's text and the post
 * header above it share these gutters, so the avatar sits beside the text.
 * It starts at the composer's left gutter, under its controls, and keeps a
 * comfortable readable measure up to 48rem (768px) on wide screens.
 */
export const POST_COLUMN_MEASURE_PX = 768

// Narrow screens keep 16px edges and a 32px avatar beside the text (ps-14).
export const POST_COLUMN = 'ps-14 pe-4 sm:ps-16 sm:pe-[max(1.5rem,calc(100%-52rem))]'
