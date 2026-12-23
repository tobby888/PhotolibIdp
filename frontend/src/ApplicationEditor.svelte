<script>
  import { tick } from 'svelte'
  import Icon from './Icon.svelte'
  import PendingButton from './PendingButton.svelte'
  import { api } from './api.js'
  import { CLAIM_OPTIONS, DEFAULT_CLAIMS, effectiveStudentIdFill, toggleClaim } from './claims.js'

  const PHOTOLIB_MAIL_PRESET = [
    { code: 'mail.compose', name: '自定义消息发信', description: '撰写并群发自定义邮件、查看自己的发信记录' },
    { code: 'mail.templates', name: '邮件模板与版式', description: '编辑公共邮件版式与各业务邮件模板、预览与发送测试信' },
    { code: 'mail.admin', name: '邮件系统管理', description: '管理发信服务商（SMTP）、接入应用密钥与全部发信流水' },
  ]

  let { users, onExpired, onSaved } = $props()
  let dialog
  let draft = $state(null)
  let pendingCreate = $state(null)
  let busy = $state(false)
  let error = $state('')
  let restricted = $derived(draft?.accessPolicy === 'RESTRICTED')
  let assignable = $derived(draft?.permissions.filter(p => p.code.trim()) ?? [])

  export async function open(app) {
    error = ''
    if (app) {
      draft = $state.snapshot(app)
      draft.redirectUrisText = (app.redirectUris || []).join('\n')
      draft.claims ??= []
      draft.permissions ??= []
      draft.defaultPermissions ??= []
      draft.allowedUserIds ??= []
      draft.userPermissions ??= {}
    } else {
      pendingCreate ??= {
        name: '', clientId: '', description: '', redirectUrisText: '', homepageUrl: '',
        accessPolicy: 'ALL_AUTHENTICATED', allowedUserIds: [],
        claims: [...DEFAULT_CLAIMS], studentIdFill: false,
        permissions: [], defaultPermissions: [], userPermissions: {},
      }
      draft = pendingCreate
    }
    await tick()
    dialog.showModal()
  }

  function toggleSelection(list, id) {
    return list.includes(id) ? list.filter(x => x !== id) : [...list, id]
  }

  function toggleUserPerm(map, userId, code) {
    const current = map[userId] || []
    const next = toggleSelection(current, code)
    const copy = { ...map }
    if (next.length) copy[userId] = next
    else delete copy[userId]
    return copy
  }

  function applyMailPreset() {
    if (!draft.id) {
      draft.permissions = PHOTOLIB_MAIL_PRESET.map(p => ({ ...p }))
      draft.accessPolicy = 'RESTRICTED'
      return
    }
    const existing = new Set(draft.permissions.map(p => p.code))
    for (const preset of PHOTOLIB_MAIL_PRESET) {
      if (!existing.has(preset.code)) draft.permissions.push({ ...preset })
    }
  }

  function cleanUserPermsForPayload(map, validCodes, policy, allowedIds) {
    const out = {}
    const allowedSet = new Set(allowedIds || [])
    for (const [uid, codes] of Object.entries(map || {})) {
      if (policy === 'RESTRICTED' && !allowedSet.has(uid)) continue
      const kept = (codes || []).filter(c => validCodes.has(c))
      if (kept.length) out[uid] = kept
    }
    return out
  }

  async function save(event) {
    event.preventDefault()
    if (busy) return
    busy = true
    error = ''
    try {
      const permissions = draft.permissions.filter(p => p.code.trim() || p.name.trim())
      const codes = new Set(assignable.map(p => p.code.trim().toLowerCase()))
      const allowedUserIds = restricted ? draft.allowedUserIds : []
      const body = {
        name: draft.name,
        description: draft.description || '',
        redirectUris: draft.redirectUrisText.split(/\r?\n|,/).map(s => s.trim()).filter(Boolean),
        homepageUrl: draft.homepageUrl || '',
        accessPolicy: draft.accessPolicy,
        allowedUserIds,
        claims: draft.claims,
        studentIdFill: effectiveStudentIdFill(draft.claims, draft.studentIdFill),
        permissions,
        defaultPermissions: draft.defaultPermissions.filter(c => codes.has(c)),
        userPermissions: cleanUserPermsForPayload(draft.userPermissions, codes, draft.accessPolicy, allowedUserIds),
      }
      if (draft.id) {
        const app = await api(`/api/v1/apps/${draft.id}`, {
          method: 'PUT',
          body: { ...body, enabled: Boolean(draft.enabled), version: draft.version, webhookUrl: draft.webhookUrl },
        })
        dialog.close()
        await onSaved(app)
      } else {
        const result = await api('/api/v1/apps', {
          method: 'POST',
          body: { ...body, clientId: draft.clientId },
        })
        pendingCreate = null
        dialog.close()
        await onSaved(result.app, result.clientSecret)
      }
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="app-editor" bind:this={dialog} aria-labelledby="editor-title"
        oncancel={event => { if (busy) event.preventDefault() }} onclose={() => draft = null}>
  {#if draft}
    <form onsubmit={save}>
      <header>
        <h2 id="editor-title">{draft.id ? '配置应用' : '注册新应用'}</h2>
        <button type="button" class="icon-button" aria-label="关闭" disabled={busy} onclick={() => dialog.close()}>
          <Icon name="close" size={18} />
        </button>
      </header>
      <div class="form-stack fields">
        <div class="pair">
          <label>应用名称
            <input name="name" bind:value={draft.name} required maxlength="100" placeholder="例如 PhotoLib" />
          </label>
          <label>Client ID
            <input name="clientId" bind:value={draft.clientId} disabled={!!draft.id}
                   pattern={String.raw`[A-Za-z0-9_.\-]{3,64}`} placeholder="留空自动生成" />
          </label>
          <label>应用说明
            <input name="description" bind:value={draft.description} maxlength="200" placeholder="可选" />
          </label>
          <label>应用主页 URL
            <input name="homepageUrl" bind:value={draft.homepageUrl} placeholder="https://mail.example.com" />
          </label>
        </div>
        <label>回调 URL
          <textarea name="redirectUris" rows="2" bind:value={draft.redirectUrisText} required placeholder="https://mail.example.com/auth/callback"></textarea>
          <span class="form-hint">每行一个完整的 HTTPS 地址。</span>
        </label>
        {#if draft.id}
          <label class="checkbox-inline"><input type="checkbox" bind:checked={draft.enabled} />启用该应用</label>
        {/if}

        <label>访问准入策略
          <select bind:value={draft.accessPolicy}>
            <option value="ALL_AUTHENTICATED">允许全部已启用的认证中心账号登录</option>
            <option value="RESTRICTED">仅允许管理员和下方勾选的账号登录</option>
          </select>
        </label>
        <div class="perm-section">
          <div class="perm-header">
            <strong>应用权限</strong>
            <div class="login-actions">
              <button type="button" class="button compact" onclick={applyMailPreset}>填入 PhotolibMail 推荐权限</button>
              <button type="button" class="button compact" onclick={() => draft.permissions.push({ code: '', name: '', description: '' })}>
                <Icon name="plus" size={14} />添加权限
              </button>
            </div>
          </div>
          {#each draft.permissions as perm, idx}
            <div class="perm-def-row">
              <input aria-label={`权限码 ${idx + 1}`} placeholder="权限码，如 mail.compose" bind:value={perm.code} />
              <input aria-label={`权限名称 ${idx + 1}`} placeholder="权限名称" bind:value={perm.name} />
              <input aria-label={`权限说明 ${idx + 1}`} placeholder="说明（可选）" bind:value={perm.description} />
              <button type="button" class="button compact" onclick={() => draft.permissions.splice(idx, 1)}>移除</button>
            </div>
          {:else}
            <p class="form-hint">不设置权限时，应用仅检查账号能否登录。</p>
          {/each}
          {#if assignable.length}
            <span class="form-hint">所有可访问成员的默认权限</span>
            <div class="claim-grid">
              {#each assignable as perm}
                {@const code = perm.code.trim().toLowerCase()}
                <label class="checkbox-inline">
                  <input type="checkbox" checked={draft.defaultPermissions.includes(code)}
                         onchange={() => draft.defaultPermissions = toggleSelection(draft.defaultPermissions, code)} />
                  <span>{perm.name || code}</span>
                </label>
              {/each}
            </div>
          {/if}
        </div>

        {#if restricted || draft.permissions.length}
          <div class="members">
            <strong>{restricted ? '账号准入与权限分配' : '成员权限分配'}</strong>
            <p class="form-hint">管理员始终可以登录，并拥有全部应用权限。</p>
            <div class="user-checklist">
              {#each users as u (u.id)}
                {@const allowed = draft.allowedUserIds.includes(u.id)}
                <div class="user-perm-item">
                  {#snippet identity()}
                    <span>{u.displayName} <code class="muted">@{u.username}</code>{u.admin ? ' · 管理员' : ''}</span>
                  {/snippet}
                  {#if restricted}
                    <label class="checkbox-inline">
                      <input type="checkbox" disabled={u.admin} checked={u.admin || allowed}
                             onchange={() => draft.allowedUserIds = toggleSelection(draft.allowedUserIds, u.id)} />
                      {@render identity()}
                    </label>
                  {:else}
                    {@render identity()}
                  {/if}
                  {#if !u.admin && assignable.length && (!restricted || allowed)}
                    <div class="perm-chips">
                      {#each assignable as perm}
                        {@const code = perm.code.trim().toLowerCase()}
                        <label class="checkbox-inline">
                          <input type="checkbox" checked={draft.userPermissions[u.id]?.includes(code) ?? false}
                                 onchange={() => draft.userPermissions = toggleUserPerm(draft.userPermissions, u.id, code)} />
                          <span>{perm.name || code}</span>
                        </label>
                      {/each}
                    </div>
                  {/if}
                </div>
              {/each}
            </div>
          </div>
        {/if}

        <fieldset class="claim-fieldset">
          <legend>下发的用户信息</legend>
          <p class="form-hint">始终下发账号、姓名和管理员标记。可额外选择以下信息。</p>
          <div class="claim-grid">
            {#each CLAIM_OPTIONS as option (option.id)}
              <label class="checkbox-inline">
                <input type="checkbox" checked={draft.claims.includes(option.id)}
                       onchange={() => draft.claims = toggleClaim(draft.claims, option.id)} />
                {option.label}
              </label>
            {/each}
          </div>
          <label class="checkbox-inline">
            <input type="checkbox" bind:checked={draft.studentIdFill} disabled={!draft.claims.includes('studentId')} />
            允许该应用为尚未登记学号的用户补录学号，已有学号不可修改
          </label>
        </fieldset>
      </div>
      <footer>
        {#if error}<p class="notice danger" role="alert">{error}</p>{/if}
        <div class="dialog-actions">
          <button type="button" class="button" disabled={busy} onclick={() => dialog.close()}>取消</button>
          <PendingButton type="submit" class="button primary" pending={busy}>{draft.id ? '保存配置' : '注册并生成密钥'}</PendingButton>
        </div>
      </footer>
    </form>
  {/if}
</dialog>

<style>
  dialog.app-editor { --gutter: clamp(14px, 4vw, 24px); width: min(720px, calc(100% - 24px)); max-height: calc(100dvh - 24px); padding: 0; }
  form { display: flex; flex-direction: column; max-height: min(840px, 100dvh - 28px); overflow-wrap: anywhere; }
  header, footer { padding: 15px var(--gutter); }
  header { display: flex; justify-content: space-between; align-items: center; border-bottom: 1px solid var(--line); }
  .fields.form-stack { margin: 0; padding: 20px var(--gutter); overflow-y: auto; overscroll-behavior: contain; }
  .pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
  .members, .perm-section { font-size: .9rem; }
  .members { display: grid; gap: 6px; }
  footer { border-top: 1px solid var(--line); }
  footer .dialog-actions { margin: 0; }
  @media (max-width: 590px) {
    header, footer { padding-block: 10px; }
    .pair, .perm-section .perm-def-row { grid-template-columns: minmax(0, 1fr); }
    .perm-def-row + .perm-def-row { border-top: 1px solid var(--line); padding-top: 10px; }
    .perm-def-row button { justify-self: end; }
  }
</style>
