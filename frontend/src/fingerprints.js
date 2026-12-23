async function digest(origin, kind, values) {
  const input = new TextEncoder().encode(JSON.stringify([origin, kind, ...values]))
  const hash = await crypto.subtle.digest('SHA-256', input)
  return btoa(String.fromCharCode(...new Uint8Array(hash)))
    .replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '')
}

// A blocked or slow hardware API must not hold up login or discard the other signals.
async function optionalSignal(read) {
  let timer
  try {
    return await Promise.race([
      read(),
      new Promise(resolve => { timer = setTimeout(resolve, 300) }),
    ])
  } catch {
    return undefined
  } finally {
    clearTimeout(timer)
  }
}

async function deviceHints(navigator) {
  const data = navigator.userAgentData
  if (!data) return
  const hints = await data.getHighEntropyValues?.(['model', 'architecture', 'bitness'])
  const values = [data.platform, data.mobile, hints?.model, hints?.architecture, hints?.bitness]
  if (values.some(value => value || value === false)) return values
}

async function storageBucket(navigator) {
  const estimate = await navigator.storage?.estimate?.()
  // The browser exposes an approximate origin quota. Ignore usage and small fluctuations.
  const quota = estimate?.quota
  if (Number.isFinite(quota) && quota > 0) return Math.round(Math.log2(quota))
}

async function webGPUInfo(navigator) {
  const adapter = await navigator.gpu?.requestAdapter?.()
  const info = adapter?.info
  // Only fall back when WebGPU is absent, not on rejection, timeout or redaction.
  if (!info) return null
  const values = [info.vendor, info.architecture, info.device, info.description]
  if (values.some(Boolean)) return values
}

function webGLInfo(environment) {
  // Never draw or read pixels, and release the temporary context immediately.
  const gl = environment.document?.createElement('canvas').getContext('webgl')
  if (!gl) return
  try {
    const ext = gl.getExtension('WEBGL_debug_renderer_info')
    if (!ext) return
    const vendor = gl.getParameter(ext.UNMASKED_VENDOR_WEBGL)
    const renderer = gl.getParameter(ext.UNMASKED_RENDERER_WEBGL)
    if (vendor || renderer) return [vendor, renderer]
  } finally {
    gl.getExtension('WEBGL_lose_context')?.loseContext()
  }
}

// Only send site-specific digests. Never persist the raw attributes.
export async function collectFingerprints(environment) {
  try {
    const { location, navigator, screen } = environment
    if (!navigator.userAgent || !screen?.width || !screen.height) return {}
    const browser = [
      navigator.userAgent, navigator.languages || [navigator.language],
      Intl.DateTimeFormat().resolvedOptions().timeZone,
    ]
    const device = [
      navigator.platform, navigator.hardwareConcurrency, navigator.deviceMemory,
      navigator.maxTouchPoints, Math.min(screen.width, screen.height),
      Math.max(screen.width, screen.height), screen.colorDepth,
    ]
    const [hints, storage, gpu] = await Promise.all([
      optionalSignal(() => deviceHints(navigator)),
      optionalSignal(() => storageBucket(navigator)),
      optionalSignal(() => webGPUInfo(navigator)),
    ])
    const graphics = gpu === null ? await optionalSignal(() => webGLInfo(environment)) : gpu
    // Preserve the original digest when no additional signals are available.
    if (hints || storage !== undefined || graphics) device.push({ hints, storage, graphics })
    return {
      browser: await digest(location.origin, 'browser', browser),
      device: await digest(location.origin, 'device', device),
    }
  } catch {
    // Privacy settings can block these APIs. The server then requires a
    // high-cost proof and never grants this request a device exemption.
    return {}
  }
}

let cached
export function fingerprints() {
  // Keep the same values through issuance and submission, even if the
  // browser window moves to another screen while solving the challenge.
  cached ??= collectFingerprints(globalThis)
  return cached
}
