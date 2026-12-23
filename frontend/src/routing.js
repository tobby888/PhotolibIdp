export function parseHash(hash = '', search = '') {
  const raw = hash.startsWith('#') ? hash.slice(1) : hash
  const queryIndex = raw.indexOf('?')
  const routePart = queryIndex === -1 ? raw : raw.slice(0, queryIndex)
  const queryPart = queryIndex === -1 ? '' : raw.slice(queryIndex + 1)
  const fallbackSearch = search.startsWith('?') ? search.slice(1) : search
  return {
    route: routePart || 'users',
    query: queryPart || fallbackSearch,
  }
}

// Several hashes resolve to the same screen, especially before sign-in.
export function authPage(route, user) {
  if (route === 'reset-password') return route
  if (!user) return route === 'register' || route === 'forgot-password' ? route : 'login'
  if (user.mustChangePassword) return 'initial-password'
  return route === 'authorize' ? route : null
}

export function hashAfterLogout(parsed, { preserveAuthorize = false } = {}) {
  if (preserveAuthorize && parsed?.route === 'authorize') {
    return null
  }
  return '#login'
}

// The reset link arrives by e-mail as #reset-password?token=<43-char base64url token>.
export function resetTokenFromQuery(query = '') {
  const token = new URLSearchParams(query).get('token') || ''
  return /^[A-Za-z0-9_-]{43}$/.test(token) ? token : ''
}
