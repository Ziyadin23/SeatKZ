import { createContext } from 'react'

export type CameraProblem = 'insecure' | 'denied' | 'missing' | 'failed' | 'stopped' | 'decoder'

export class CameraError extends Error {
  readonly problem: CameraProblem
  constructor(problem: CameraProblem) {
    super(problem)
    this.name = 'CameraError'
    this.problem = problem
  }
}

export type Scanner = {
  /**
   * Shows the camera in `video` and reports the QR codes it reads, all those of one
   * picture in one call, until `signal` aborts. Resolves once it is looking. If the
   * camera is lost after that, `onStopped` is called.
   */
  look: (
    video: HTMLVideoElement,
    onCodes: (...codes: string[]) => void,
    signal: AbortSignal,
    onStopped: () => void,
  ) => Promise<void>
  /** Fetches ahead what looking will need. */
  prepare: () => void
}

type Detector = { detect: (source: HTMLVideoElement) => Promise<{ rawValue: string }[]> }

type NativeDetector = {
  new (options: { formats: string[] }): Detector
  getSupportedFormats: () => Promise<readonly string[]>
}

async function createDetector(): Promise<Detector> {
  const Native = (globalThis as { BarcodeDetector?: NativeDetector }).BarcodeDetector
  const formats = await Native?.getSupportedFormats().catch((): string[] => [])
  if (Native && formats?.includes('qr_code')) return new Native({ formats: ['qr_code'] })
  const { createWasmDetector } = await import('./wasmDetector')
  return createWasmDetector()
}

function problemFrom(error: unknown): CameraProblem {
  const name = error instanceof Error ? error.name : ''
  if (name === 'NotAllowedError' || name === 'SecurityError') return 'denied'
  if (name === 'NotFoundError' || name === 'OverconstrainedError') return 'missing'
  return 'failed'
}

const LOOK_EVERY_MS = 150

const look: Scanner['look'] = async (video, onCodes, signal, onStopped) => {
  if (!window.isSecureContext || !navigator.mediaDevices?.getUserMedia) {
    throw new CameraError('insecure')
  }

  // Fetched alongside the camera prompt, so neither waits for the other.
  const loading = createDetector()
  loading.catch(() => {})

  let stream: MediaStream
  try {
    stream = await navigator.mediaDevices.getUserMedia({
      audio: false,
      video: { facingMode: { ideal: 'environment' } },
    })
  } catch (error) {
    throw new CameraError(problemFrom(error))
  }
  const stop = () => {
    stream.getTracks().forEach((track) => track.stop())
    if (video.srcObject === stream) video.srcObject = null
  }
  // The page may have been left while the browser was asking.
  if (signal.aborted) return stop()
  signal.addEventListener('abort', stop)

  let detector: Detector
  try {
    detector = await loading
  } catch {
    if (signal.aborted) return
    stop()
    throw new CameraError('decoder')
  }
  if (signal.aborted) return
  try {
    video.srcObject = stream
    await video.play()
  } catch {
    if (signal.aborted) return
    stop()
    throw new CameraError('failed')
  }
  if (signal.aborted) return

  // Another app can take the camera at any time, also while it is starting. Our own
  // stop() doesn't fire "ended".
  const [track] = stream.getVideoTracks()
  if (track!.readyState === 'ended') {
    stop()
    throw new CameraError('stopped')
  }
  track!.addEventListener('ended', () => {
    stop()
    onStopped()
  })

  const readPicture = async () => {
    if (signal.aborted || track!.readyState === 'ended') return
    if (video.readyState >= video.HAVE_CURRENT_DATA && !document.hidden) {
      try {
        const found = await detector.detect(video)
        if (!signal.aborted) onCodes(...found.map((code) => code.rawValue))
      } catch {
        // A single frame that can't be read; the next one will do.
      }
    }
    setTimeout(readPicture, LOOK_EVERY_MS)
  }
  void readPicture()
}

let preparing: Promise<unknown> | undefined

// The reader, for a browser that has none of its own. The door's page comes with the organizers'
// other pages. Nothing is said about a try that fails: opening the door tries again.
const prepare = () => {
  // All the links of a page ask at once, and Safari would download the files for each of them.
  preparing ??= createDetector()
    .catch(() => {})
    .finally(() => (preparing = undefined))
}

export const cameraScanner: Scanner = { look, prepare }

export const ScannerContext = createContext<Scanner>(cameraScanner)
