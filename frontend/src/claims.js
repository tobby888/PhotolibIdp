// Optional user claims an application can be granted (mirrors optionalClaims in claims.go).
// id, username, displayName, admin and enabled are always released.
export const CLAIM_OPTIONS = [
  { id: 'email', label: '邮箱' },
  { id: 'phone', label: '手机号' },
  { id: 'wecomUserid', label: '企业微信 UserID' },
  { id: 'studentId', label: '学号' },
]

// What an application gets when nobody chose otherwise: the claims every app received
// before claims became configurable. The student ID is opt-in.
export const DEFAULT_CLAIMS = ['email', 'phone', 'wecomUserid']

/** Toggle a claim, keeping the canonical order of CLAIM_OPTIONS. */
export function toggleClaim(claims, id) {
  const set = new Set(claims ?? [])
  if (set.has(id)) set.delete(id)
  else set.add(id)
  return CLAIM_OPTIONS.map(option => option.id).filter(claim => set.has(claim))
}

/** Write-back of student IDs is only meaningful when the app can see student IDs. */
export function effectiveStudentIdFill(claims, fill) {
  return Boolean(fill) && (claims ?? []).includes('studentId')
}

export function describeClaims(claims) {
  const labels = CLAIM_OPTIONS.filter(option => (claims ?? []).includes(option.id)).map(option => option.label)
  return labels.length ? labels.join('、') : '仅基础身份（账号、姓名、管理员标记）'
}
