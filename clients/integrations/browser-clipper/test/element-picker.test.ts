import { afterEach, describe, expect, it, vi } from 'vitest'
import { runInPageElementPicker } from '../src/lib/capture/element-picker'

describe('in-page element picker', () => {
  afterEach(() => {
    document.body.innerHTML = ''
    vi.restoreAllMocks()
  })

  it('intercepts pointerdown and click without triggering underlying handlers, clips to viewport, and removes overlay', async () => {
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
      cb(0)
      return 1
    })
    Object.defineProperty(window, 'innerWidth', { value: 1200, configurable: true })
    Object.defineProperty(window, 'innerHeight', { value: 800, configurable: true })
    Object.defineProperty(window, 'devicePixelRatio', { value: 2, configurable: true })

    const button = document.createElement('button')
    document.body.appendChild(button)
    let underlyingClicked = false
    let underlyingPointerDown = false
    button.addEventListener('click', () => {
      underlyingClicked = true
    })
    button.addEventListener('pointerdown', () => {
      underlyingPointerDown = true
    })
    vi.spyOn(button, 'getBoundingClientRect').mockReturnValue({
      left: -20,
      top: 40,
      right: 280,
      bottom: 140,
      width: 300,
      height: 100,
      x: -20,
      y: 40,
      toJSON: () => ({}),
    })
    document.elementFromPoint = vi.fn(() => button)

    const pending = runInPageElementPicker()
    expect(document.getElementById('__shots_element_picker_overlay__')).not.toBeNull()

    window.dispatchEvent(new MouseEvent('mousemove', { clientX: 50, clientY: 60 }))
    button.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, cancelable: true }))
    button.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))

    const rect = await pending
    expect(underlyingClicked).toBe(false)
    expect(underlyingPointerDown).toBe(false)
    // Clipped from left -20..280 against viewport 0..1200 -> x=0, width=280.
    expect(rect).toEqual({
      x: 0,
      y: 40,
      width: 280,
      height: 100,
      devicePixelRatio: 2,
    })
    expect(document.getElementById('__shots_element_picker_overlay__')).toBeNull()
    expect(document.getElementById('__shots_element_picker_label__')).toBeNull()
  })

  it('cancels cleanly on Escape and tears down prior instance on re-invocation without leaking listeners', async () => {
    const first = runInPageElementPicker()
    const second = runInPageElementPicker()

    // First invocation is immediately cancelled when second starts.
    expect(await first).toBeNull()
    expect(document.querySelectorAll('#__shots_element_picker_overlay__')).toHaveLength(1)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    expect(await second).toBeNull()
    expect(document.getElementById('__shots_element_picker_overlay__')).toBeNull()
  })
})
