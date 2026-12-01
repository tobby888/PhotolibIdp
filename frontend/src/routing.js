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

export function hashAfterLogout(parsed, { preserveAuthorize = false } = {}) {
  if (preserveAuthorize && parsed?.route === 'authorize') {
    return null
  }
  return '#login'
}
