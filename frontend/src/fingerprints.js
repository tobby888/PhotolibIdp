async function digest(origin, kind, values) {
  const input = new TextEncoder().encode(JSON.stringify([origin, kind, ...values]))
  const hash = await crypto.subtle.digest('SHA-256', input)
  return btoa(String.fromCharCode(...new Uint8Array(hash)))
    .replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '')
}

// Only send site-specific digests. Do not probe canvas, fonts or peripherals,
// or persist any of these attributes in browser storage.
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
