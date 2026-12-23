/* A sound and a buzz, so a yes and a no can be told apart without looking. */

function beep(
  to: AudioContext,
  pitch: number,
  after: number,
  length: number,
  type: OscillatorType,
) {
  const oscillator = to.createOscillator()
  const volume = to.createGain()
  const start = to.currentTime + after
  oscillator.type = type
  oscillator.frequency.value = pitch
  volume.gain.setValueAtTime(type === 'sine' ? 0.4 : 0.2, start)
  volume.gain.exponentialRampToValueAtTime(0.001, start + length)
  oscillator.connect(volume).connect(to.destination)
  oscillator.start(start)
  oscillator.stop(start + length)
}

export function createFeedback(startMuted: boolean) {
  let muted = startMuted
  let audio: AudioContext | null = null

  function context() {
    if (!audio && typeof window.AudioContext === 'function') audio = new AudioContext()
    return audio
  }

  return {
    /** Browsers only allow sound after a touch. */
    wake: () => void context()?.resume(),
    mute(value: boolean) {
      muted = value
    },
    answer(yes: boolean) {
      navigator.vibrate?.(yes ? 80 : [200, 100, 200])
      const to = muted ? null : context()
      if (!to) return
      if (yes) {
        // Two short notes going up.
        beep(to, 880, 0, 0.12, 'sine')
        beep(to, 1320, 0.11, 0.18, 'sine')
      } else {
        // Two low buzzes.
        beep(to, 220, 0, 0.18, 'square')
        beep(to, 165, 0.22, 0.28, 'square')
      }
    },
    close() {
      void audio?.close()
      audio = null
    },
  }
}
