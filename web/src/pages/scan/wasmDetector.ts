/* For browsers without their own barcode reader. Loaded only when needed. */
import { BarcodeDetector, prepareZXingModule, purgeZXingModule } from 'barcode-detector/ponyfill'
import wasmUrl from 'zxing-wasm/reader/zxing_reader.wasm?url'

export async function createWasmDetector() {
  try {
    await prepareZXingModule({
      overrides: {
        // The library's default is a public CDN. The file is served by us.
        locateFile: (path: string, prefix: string) =>
          path.endsWith('.wasm') ? wasmUrl : prefix + path,
      },
      fireImmediately: true,
    })
  } catch (error) {
    // Forget the failed download, so that "Try again" tries again.
    purgeZXingModule()
    throw error
  }
  return new BarcodeDetector({ formats: ['qr_code'] })
}
