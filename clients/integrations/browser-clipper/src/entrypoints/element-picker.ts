import { runInPageElementPicker } from '../lib/capture/element-picker'

export default defineUnlistedScript(() => {
  void runInPageElementPicker().then((rect) => {
    void browser.runtime.sendMessage({
      type: 'shots:element-picked',
      rect,
      sourceUrl: window.location.href,
    })
  })
})
