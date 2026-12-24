import { useEffect } from 'react'

/** Keeps the screen on while the page is open: a phone at the door mustn't fall asleep. */
export function useWakeLock() {
  useEffect(() => {
    let lock: WakeLockSentinel | undefined
    let left = false
    async function hold() {
      if (document.hidden) return
      // A low battery makes it refuse, and older browsers can't. The screen then dims as usual.
      const taken = await navigator.wakeLock?.request('screen').catch(() => undefined)
      // The page may have been left while the browser was asking.
      if (left) void taken?.release()
      else lock = taken
    }
    void hold()
    // The browser lets go of it when the tab is hidden.
    document.addEventListener('visibilitychange', hold)
    return () => {
      left = true
      document.removeEventListener('visibilitychange', hold)
      void lock?.release()
    }
  }, [])
}
