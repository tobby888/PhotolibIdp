const base = '/api/v1/login-logs'

export function logQuery({ username, status, from, to }) {
  const params = new URLSearchParams()
  if (username?.trim()) params.set('username', username.trim())
  if (status) params.set('status', status)
  if (from) params.set('from', from)
  if (to) params.set('to', to)
  return params.toString()
}

export function listURL(query, before) {
  const params = new URLSearchParams(query)
  if (before) params.set('before', before)
  return params.size ? base + '?' + params : base
}

export function exportURL(query) {
  return base + '/export.csv' + (query ? '?' + query : '')
}

export function verificationLabel(entry) {
  if (entry.verification === 'EXEMPT') return '免验'
  const outcome = entry.verification === 'VERIFIED' ? '已通过' : '未通过'
  return entry.altchaCost ? outcome + ' · ' + entry.altchaCost.toLocaleString('zh-CN') : outcome
}

export const loginTime = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai', hourCycle: 'h23',
  year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit',
})
