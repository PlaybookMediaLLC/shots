import type { ElementRect } from '../types'

declare global {
  interface Window {
    __shotsElementPickerCancel?: () => void
  }
}

/**
 * Self-contained in-page element picker injected strictly on user action.
 * - Cancels any prior picker instance cleanly (preventing listener leaks).
 * - Blocks pointerdown/mousedown/mouseup/click in capture phase so dropdowns
 *   and popovers do not dismiss before the element is captured.
 * - Coalesces mousemove layout queries with requestAnimationFrame.
 * - Intersects the picked rect against viewport bounds.
 */
export function runInPageElementPicker(): Promise<ElementRect | null> {
  const OVERLAY_ID = '__shots_element_picker_overlay__'
  const LABEL_ID = '__shots_element_picker_label__'

  // Cancel any prior active picker before registering new capture-phase listeners.
  if (typeof window.__shotsElementPickerCancel === 'function') {
    window.__shotsElementPickerCancel()
  }

  return new Promise((resolve) => {
    document.getElementById(OVERLAY_ID)?.remove()
    document.getElementById(LABEL_ID)?.remove()

    const overlay = document.createElement('div')
    overlay.id = OVERLAY_ID
    Object.assign(overlay.style, {
      position: 'fixed',
      pointerEvents: 'none',
      zIndex: '2147483647',
      border: '2px solid #2563eb',
      background: 'rgba(37, 99, 235, 0.14)',
      borderRadius: '4px',
      boxSizing: 'border-box',
      display: 'none',
    })

    const label = document.createElement('div')
    label.id = LABEL_ID
    label.textContent = 'Shots Capture: click an element to capture (Esc to cancel)'
    Object.assign(label.style, {
      position: 'fixed',
      top: '12px',
      left: '50%',
      transform: 'translateX(-50%)',
      zIndex: '2147483647',
      pointerEvents: 'none',
      background: '#09090b',
      color: '#f4f4f5',
      border: '1px solid #3f3f46',
      borderRadius: '999px',
      padding: '6px 14px',
      fontSize: '12px',
      fontFamily: '-apple-system, BlinkMacSystemFont, sans-serif',
      boxShadow: '0 8px 24px rgba(0, 0, 0, 0.35)',
    })

    document.documentElement.append(overlay, label)

    let currentTarget: Element | null = null
    let pendingRaf: number | null = null
    let pendingPoint: { x: number; y: number } | null = null
    let settled = false

    const blockEvent = (event: Event): void => {
      event.preventDefault()
      event.stopPropagation()
      event.stopImmediatePropagation()
    }

    const cleanup = (): void => {
      if (pendingRaf !== null) {
        cancelAnimationFrame(pendingRaf)
        pendingRaf = null
      }
      window.removeEventListener('mousemove', onMove, true)
      window.removeEventListener('pointerdown', blockEvent, true)
      window.removeEventListener('mousedown', blockEvent, true)
      window.removeEventListener('pointerup', blockEvent, true)
      window.removeEventListener('mouseup', blockEvent, true)
      window.removeEventListener('click', onClick, true)
      window.removeEventListener('keydown', onKeyDown, true)
      overlay.remove()
      label.remove()
      if (window.__shotsElementPickerCancel === cancel) {
        delete window.__shotsElementPickerCancel
      }
    }

    const finish = (result: ElementRect | null): void => {
      if (settled) return
      settled = true
      cleanup()
      resolve(result)
    }

    const cancel = (): void => {
      finish(null)
    }

    window.__shotsElementPickerCancel = cancel

    const paintHover = (): void => {
      pendingRaf = null
      if (!pendingPoint) return
      const target = document.elementFromPoint(pendingPoint.x, pendingPoint.y)
      if (!target || target === overlay || target === label || target === currentTarget) return
      currentTarget = target
      const rect = target.getBoundingClientRect()
      if (rect.width < 4 || rect.height < 4) return
      overlay.style.display = 'block'
      overlay.style.left = `${rect.left}px`
      overlay.style.top = `${rect.top}px`
      overlay.style.width = `${rect.width}px`
      overlay.style.height = `${rect.height}px`
      label.textContent = `Capture ${target.tagName.toLowerCase()} (${Math.round(rect.width)}×${Math.round(rect.height)}) — click to capture, Esc to cancel`
    }

    const onMove = (event: MouseEvent): void => {
      pendingPoint = { x: event.clientX, y: event.clientY }
      if (pendingRaf === null) {
        pendingRaf = requestAnimationFrame(paintHover)
      }
    }

    const onClick = (event: MouseEvent): void => {
      blockEvent(event)
      const target = currentTarget ?? document.elementFromPoint(event.clientX, event.clientY)
      const rect = target?.getBoundingClientRect()
      cleanup()

      if (!rect) {
        if (!settled) {
          settled = true
          resolve(null)
        }
        return
      }

      // Intersect element bounds against the visible viewport.
      const left = Math.max(0, rect.left)
      const top = Math.max(0, rect.top)
      const right = Math.min(window.innerWidth || rect.right, rect.right)
      const bottom = Math.min(window.innerHeight || rect.bottom, rect.bottom)
      const width = right - left
      const height = bottom - top

      if (width < 4 || height < 4) {
        if (!settled) {
          settled = true
          resolve(null)
        }
        return
      }

      // Wait two animation frames so overlay repaint clears before screenshot.
      requestAnimationFrame(() => {
        requestAnimationFrame(() => {
          if (!settled) {
            settled = true
            resolve({
              x: left,
              y: top,
              width,
              height,
              devicePixelRatio: window.devicePixelRatio || 1,
            })
          }
        })
      })
    }

    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === 'Escape') {
        blockEvent(event)
        cancel()
      }
    }

    window.addEventListener('mousemove', onMove, true)
    window.addEventListener('pointerdown', blockEvent, true)
    window.addEventListener('mousedown', blockEvent, true)
    window.addEventListener('pointerup', blockEvent, true)
    window.addEventListener('mouseup', blockEvent, true)
    window.addEventListener('click', onClick, true)
    window.addEventListener('keydown', onKeyDown, true)
  })
}
