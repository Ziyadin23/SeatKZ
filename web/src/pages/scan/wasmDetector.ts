/* For browsers without their own barcode reader. Loaded only when needed. */
import { BarcodeDetector, prepareZXingModule, purgeZXingModule } from 'barcode-detector/ponyfill'
import wasmUrl from 'zxing-wasm/reader/zxing_reader.wasm?url'

let detector: Promise<BarcodeDetector> | undefined

/** Downloaded and compiled once, and then kept for every opening of the door. */
export function createWasmDetector() {
  detector ??= load().catch((error: unknown) => {
    // Forget the failed download, so that the next try tries again.
    purgeZXingModule()
    detector = undefined
    throw error
  })
  return detector
}

async function load() {
  await prepareZXingModule({
    overrides: {
      // The library's default is a public CDN. The file is served by us.
      locateFile: (path: string, prefix: string) =>
        path.endsWith('.wasm') ? wasmUrl : prefix + path,
    },
    fireImmediately: true,
  })
  return new BarcodeDetector({ formats: ['qr_code'] })
}
