<script>
  import { onMount } from 'svelte'
  import { api, date } from './api.js'
  import { CLAIM_OPTIONS, DEFAULT_CLAIMS, describeClaims, effectiveStudentIdFill, toggleClaim } from './claims.js'

  const PHOTOLIB_MAIL_PRESET = [
    { code: 'mail.compose', name: '自定义消息发信', description: '撰写并群发自定义邮件、查看自己的发信记录' },
    { code: 'mail.templates', name: '邮件模板与版式', description: '编辑公共邮件版式与各业务邮件模板、预览与发送测试信' },
    { code: 'mail.admin', name: '邮件系统管理', description: '管理发信服务商（SMTP）、接入应用密钥与全部发信流水' },
  ]

  let { onExpired } = $props()
  let apps = $state([])
  let users = $state([])
  let loading = $state(true)
  let error = $state('')
  let feedback = $state('')
  let issuedSecret = $state(null)
  let busy = $state(false)

  let createDialog
  let editDialog
  let createPolicy = $state('ALL_AUTHENTICATED')
  let createAllowedUsers = $state([])
  let createClaims = $state([...DEFAULT_CLAIMS])
  let createStudentIdFill = $state(false)
  let createPermissions = $state([])
  let createDefaultPermissions = $state([])
  let createUserPermissions = $state({})
  let editing = $state(null)

  async function reload() {
    loading = true
    error = ''
    try {
      const [appList, userList] = await Promise.all([api('/api/v1/apps'), api('/api/v1/users')])
      apps = appList
      users = userList
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      loading = false
    }
  }

  onMount(() => { void reload() })

  function toggleSelection(list, id) {
    return list.includes(id) ? list.filter(x => x !== id) : [...list, id]
  }

  function cloneUserPermissions(map) {
    const out = {}
    for (const [uid, codes] of Object.entries(map || {})) {
      if (Array.isArray(codes) && codes.length) out[uid] = [...codes]
    }
    return out
  }

  function toggleUserPerm(map, userId, code) {
    const current = map[userId] || []
    const next = toggleSelection(current, code)
    const copy = { ...map }
    if (next.length) copy[userId] = next
    else delete copy[userId]
    return copy
  }

  function applyMailPresetToCreate() {
    createPermissions = PHOTOLIB_MAIL_PRESET.map(p => ({ ...p }))
    createPolicy = 'RESTRICTED'
  }

  function applyMailPresetToEdit() {
    if (!editing) return
    const existingCodes = new Set(editing.permissions.map(p => p.code))
    const merged = [...editing.permissions]
    for (const preset of PHOTOLIB_MAIL_PRESET) {
      if (!existingCodes.has(preset.code)) merged.push({ ...preset })
    }
    editing = { ...editing, permissions: merged }
  }

  function validPermDefs(list) {
    return (list || []).filter(p => String(p.code || '').trim() || String(p.name || '').trim())
  }

  function validCodesSet(list) {
    return new Set(validPermDefs(list).map(p => String(p.code || '').trim().toLowerCase()).filter(Boolean))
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

  async function createApp(event) {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const data = Object.fromEntries(new FormData(form))
    busy = true
    error = ''
    try {
      const redirectUris = String(data.redirectUris || '').split(/\r?\n|,/).map(s => s.trim()).filter(Boolean)
      const permissions = validPermDefs(createPermissions)
      const codes = validCodesSet(permissions)
      const allowedUserIds = createPolicy === 'RESTRICTED' ? createAllowedUsers : []
      const res = await api('/api/v1/apps', {
        method: 'POST',
        body: {
          name: data.name,
          clientId: data.clientId || '',
          description: data.description || '',
          redirectUris,
          homepageUrl: data.homepageUrl || '',
          accessPolicy: createPolicy,
          allowedUserIds,
          claims: createClaims,
          studentIdFill: effectiveStudentIdFill(createClaims, createStudentIdFill),
          permissions,
          defaultPermissions: createDefaultPermissions.filter(c => codes.has(c)),
          userPermissions: cleanUserPermsForPayload(createUserPermissions, codes, createPolicy, allowedUserIds),
        },
      })
      form.reset()
      createPolicy = 'ALL_AUTHENTICATED'
      createAllowedUsers = []
      createClaims = [...DEFAULT_CLAIMS]
      createStudentIdFill = false
      createPermissions = []
      createDefaultPermissions = []
      createUserPermissions = {}
      createDialog.close()
      issuedSecret = { name: res.app.name, clientId: res.app.clientId, clientSecret: res.clientSecret }
      await reload()
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      busy = false
    }
  }

  function openEdit(app) {
    editing = {
      ...app,
      redirectUrisText: (app.redirectUris || []).join('\n'),
      allowedUserIds: [...(app.allowedUserIds || [])],
      claims: [...(app.claims || [])],
      studentIdFill: Boolean(app.studentIdFill),
      permissions: (app.permissions || []).map(p => ({ code: p.code, name: p.name, description: p.description || '' })),
      defaultPermissions: [...(app.defaultPermissions || [])],
      userPermissions: cloneUserPermissions(app.userPermissions),
    }
    editDialog.showModal()
  }

  async function saveEdit(event) {
    event.preventDefault()
    if (busy || !editing) return
    busy = true
    error = ''
    try {
      const redirectUris = String(editing.redirectUrisText || '').split(/\r?\n|,/).map(s => s.trim()).filter(Boolean)
      const permissions = validPermDefs(editing.permissions)
      const codes = validCodesSet(permissions)
      const allowedUserIds = editing.accessPolicy === 'RESTRICTED' ? editing.allowedUserIds : []
      await api(`/api/v1/apps/${editing.id}`, {
        method: 'PUT',
        body: {
          name: editing.name,
          description: editing.description || '',
          redirectUris,
          homepageUrl: editing.homepageUrl || '',
          accessPolicy: editing.accessPolicy,
          allowedUserIds,
          permissions,
          defaultPermissions: (editing.defaultPermissions || []).filter(c => codes.has(c)),
          userPermissions: cleanUserPermsForPayload(editing.userPermissions, codes, editing.accessPolicy, allowedUserIds),
          enabled: Boolean(editing.enabled),
          claims: editing.claims,
          studentIdFill: effectiveStudentIdFill(editing.claims, editing.studentIdFill),
          version: editing.version,
        },
      })
      editDialog.close()
      feedback = `已保存应用「${editing.name}」的注册配置、准入名单与权限分配`
      editing = null
      await reload()
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      busy = false
    }
  }

  async function rotateSecret(app) {
    if (busy || !confirm(`确定重新生成应用「${app.name}」的 Client Secret 吗？旧密钥将立即失效。`)) return
    busy = true
    error = ''
    try {
      const res = await api(`/api/v1/apps/${app.id}/secret`, { method: 'POST' })
      issuedSecret = { name: res.app.name, clientId: res.app.clientId, clientSecret: res.clientSecret }
      await reload()
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      busy = false
    }
  }

  async function removeApp(app) {
    if (busy || !confirm(`确定删除应用「${app.name}」(${app.clientId}) 吗？`)) return
    busy = true
    error = ''
    try {
      await api(`/api/v1/apps/${app.id}`, { method: 'DELETE' })
      feedback = `已删除应用「${app.name}」`
      await reload()
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      busy = false
    }
  }
</script>

{#if error}<p class="notice danger" role="alert">{error}</p>{/if}
{#if feedback}<p class="notice success" role="status">{feedback}</p>{/if}
{#if issuedSecret}
  <div class="secret-box" role="status">
    <strong>应用「{issuedSecret.name}」已生成凭证（Client Secret 仅显示一次，请立即复制到对应服务的配置文件）：</strong>
    <p>Client ID: <code>{issuedSecret.clientId}</code></p>
    <p>Client Secret: <code>{issuedSecret.clientSecret}</code></p>
    <button class="button compact" onclick={() => issuedSecret = null}>我已保存</button>
  </div>
{/if}

<section class="panel">
  <div class="panel-heading">
    <div>
      <h2>应用注册与权限管理</h2>
      <p class="muted">注册业务服务（如 PhotoLib、Deplyt、PhotolibMail），集中管理访问准入名单与应用内权限分配。</p>
    </div>
    <button class="button primary" onclick={() => createDialog.showModal()}>注册新应用</button>
  </div>
  {#if loading && !apps.length}
    <p class="empty">正在读取应用列表…</p>
  {:else if !apps.length}
    <p class="empty">尚未注册任何应用。点击右上角「注册新应用」添加 PhotoLib、Deplyt 或 PhotolibMail。</p>
  {/if}
  {#each apps as app (app.id)}
    <div class="row">
      <div class="row-content">
        <div class="row-title">
          <strong>{app.name}</strong>
          <code>Client ID: {app.clientId}</code>
          <span class={'status ' + (app.enabled ? 'succeeded' : 'failed')}>{app.enabled ? '启用' : '已停用'}</span>
          <span class="status running">{app.accessPolicy === 'ALL_AUTHENTICATED' ? '全部启用账号可访问' : `仅限指定名单与管理员（${app.allowedUserIds?.length || 0} 人）`}</span>
          {#if app.permissions?.length}
            <span class="status">{app.permissions.length} 项应用权限</span>
          {/if}
        </div>
        {#if app.description}<p class="muted" style="margin-top:4px">{app.description}</p>{/if}
        <div class="metadata">
          <span>回调 URL: {#each app.redirectUris as uri, idx}{idx ? '、' : ''}<code>{uri}</code>{/each}</span>
          {#if app.homepageUrl}<span>主页: <code>{app.homepageUrl}</code></span>{/if}
          <span>下发信息: {describeClaims(app.claims)}{app.studentIdFill ? '（可代用户补录学号）' : ''}</span>
          {#if app.permissions?.length}
            <span>权限项: {#each app.permissions as perm, idx}{idx ? '、' : ''}{perm.name}(<code>{perm.code}</code>){/each}</span>
          {/if}
          <span>更新于 {date(app.updatedAt)}</span>
        </div>
      </div>
      <div class="login-actions">
        <button class="button compact" disabled={busy} onclick={() => openEdit(app)}>配置与权限</button>
        <button class="button compact" disabled={busy} onclick={() => rotateSecret(app)}>重置密钥</button>
        <button class="button compact destructive" disabled={busy} onclick={() => removeApp(app)}>删除</button>
      </div>
    </div>
  {/each}
</section>

<dialog bind:this={createDialog}>
  <form onsubmit={createApp}>
    <h2>注册新应用</h2>
    <div class="form-stack">
      <label>应用名称 <input name="name" required maxlength="100" placeholder="例如 PhotoLib、Deplyt 或 PhotolibMail" /></label>
      <label>
        Client ID（可选，留空自动生成）
        <input name="clientId" pattern="[A-Za-z0-9_.-]{3,64}" placeholder="例如 photolib-mail" />
      </label>
      <label>应用说明（可选） <input name="description" maxlength="200" placeholder="例如 统一邮件发信与模板中心" /></label>
      <label>
        回调 URL（每行一个，须为完整 HTTPS 地址）
        <textarea name="redirectUris" rows="3" required placeholder="https://mail.example.com/auth/callback"></textarea>
      </label>
      <label>应用主页 URL（可选） <input name="homepageUrl" placeholder="https://mail.example.com" /></label>
      <label>
        访问准入策略
        <select bind:value={createPolicy}>
          <option value="ALL_AUTHENTICATED">允许全部已启用的认证中心账号登录</option>
          <option value="RESTRICTED">仅允许管理员和下方勾选的账号登录</option>
        </select>
      </label>

      <div class="perm-section">
        <div class="perm-header">
          <strong style="font-size:.92rem">应用权限项（可选，供各小服务直接复用）</strong>
          <div class="login-actions">
            <button type="button" class="button compact" onclick={applyMailPresetToCreate}>填入 PhotolibMail 推荐权限</button>
            <button type="button" class="button compact" onclick={() => createPermissions = [...createPermissions, { code: '', name: '', description: '' }]}>+ 添加权限</button>
          </div>
        </div>
        {#if createPermissions.length}
          {#each createPermissions as perm, idx}
            <div class="perm-def-row">
              <input placeholder="权限码 如 mail.compose" bind:value={perm.code} />
              <input placeholder="名称 如 自定义发信" bind:value={perm.name} />
              <input placeholder="说明（可选）" bind:value={perm.description} />
              <button type="button" class="button compact" onclick={() => createPermissions = createPermissions.filter((_, i) => i !== idx)}>移除</button>
            </div>
          {/each}
          <div class="perm-chips" style="padding-left:0">
            <span class="form-hint" style="width:100%">全部可访问成员默认拥有的权限：</span>
            {#each validPermDefs(createPermissions).filter(p => p.code.trim()) as perm}
              <label class="checkbox-inline">
                <input type="checkbox" checked={createDefaultPermissions.includes(perm.code.trim().toLowerCase())} onchange={() => createDefaultPermissions = toggleSelection(createDefaultPermissions, perm.code.trim().toLowerCase())} />
                <span>{perm.name || perm.code}</span>
              </label>
            {/each}
          </div>
        {:else}
          <p class="form-hint">留空表示仅做登录准入控制，不细分应用内权限；系统管理员默认拥有所有已声明权限。</p>
        {/if}
      </div>

      {#if createPolicy === 'RESTRICTED' || createPermissions.length > 0}
        <div>
          <span style="font-size:.9rem;font-weight:600">
            {createPolicy === 'RESTRICTED' ? '账号准入与权限分配（管理员默认拥有全部权限）' : '成员权限分配（管理员默认拥有全部权限）'}
          </span>
          <div class="user-checklist">
            {#each users as u (u.id)}
              <div class="user-perm-item">
                {#if createPolicy === 'RESTRICTED'}
                  <label class="checkbox-inline">
                    <input type="checkbox" disabled={u.admin} checked={u.admin || createAllowedUsers.includes(u.id)} onchange={() => createAllowedUsers = toggleSelection(createAllowedUsers, u.id)} />
                    <span>{u.displayName} (<code>@{u.username}</code>){u.admin ? ' · 系统管理员（自动拥有全部权限）' : ''}</span>
                  </label>
                {:else}
                  <div style="font-size:.9rem;font-weight:500">{u.displayName} (<code>@{u.username}</code>){u.admin ? ' · 系统管理员（自动拥有全部权限）' : ''}</div>
                {/if}
                {#if !u.admin && createPermissions.length > 0 && (createPolicy === 'ALL_AUTHENTICATED' || createAllowedUsers.includes(u.id))}
                  <div class="perm-chips">
                    {#each validPermDefs(createPermissions).filter(p => p.code.trim()) as perm}
                      {@const code = perm.code.trim().toLowerCase()}
                      <label class="checkbox-inline">
                        <input type="checkbox" checked={(createUserPermissions[u.id] || []).includes(code)} onchange={() => createUserPermissions = toggleUserPerm(createUserPermissions, u.id, code)} />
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
        <legend>向该应用下发的用户信息（账号、姓名、管理员标记始终下发）</legend>
        <div class="claim-grid">
          {#each CLAIM_OPTIONS as option (option.id)}
            <label class="checkbox-inline">
              <input type="checkbox" checked={createClaims.includes(option.id)} onchange={() => createClaims = toggleClaim(createClaims, option.id)} />
              {option.label}
            </label>
          {/each}
        </div>
        <label class="checkbox-inline">
          <input type="checkbox" bind:checked={createStudentIdFill} disabled={!createClaims.includes('studentId')} />
          允许该应用为尚未登记学号的用户补录学号（只能写入空学号，不能修改已有学号）
        </label>
      </fieldset>
    </div>
    <div class="dialog-actions">
      <button type="button" class="button" onclick={() => createDialog.close()}>取消</button>
      <button type="submit" class="button primary" disabled={busy}>注册并生成密钥</button>
    </div>
  </form>
</dialog>

<dialog bind:this={editDialog}>
  {#if editing}
    <form onsubmit={saveEdit}>
      <h2>配置应用 · {editing.name}</h2>
      <div class="form-stack">
        <label>Client ID <input value={editing.clientId} disabled /></label>
        <label>应用名称 <input bind:value={editing.name} required maxlength="100" /></label>
        <label>应用说明 <input bind:value={editing.description} maxlength="200" /></label>
        <label>
          回调 URL（每行一个）
          <textarea bind:value={editing.redirectUrisText} rows="3" required></textarea>
        </label>
        <label>应用主页 URL <input bind:value={editing.homepageUrl} /></label>
        <label>
          访问准入策略
          <select bind:value={editing.accessPolicy}>
            <option value="ALL_AUTHENTICATED">允许全部已启用的认证中心账号登录</option>
            <option value="RESTRICTED">仅允许管理员和下方勾选的账号登录</option>
          </select>
        </label>

        <div class="perm-section">
          <div class="perm-header">
            <strong style="font-size:.92rem">应用权限项</strong>
            <div class="login-actions">
              <button type="button" class="button compact" onclick={applyMailPresetToEdit}>填入 PhotolibMail 推荐权限</button>
              <button type="button" class="button compact" onclick={() => editing = { ...editing, permissions: [...editing.permissions, { code: '', name: '', description: '' }] }}>+ 添加权限</button>
            </div>
          </div>
          {#if editing.permissions.length}
            {#each editing.permissions as perm, idx}
              <div class="perm-def-row">
                <input placeholder="权限码" bind:value={perm.code} />
                <input placeholder="名称" bind:value={perm.name} />
                <input placeholder="说明（可选）" bind:value={perm.description} />
                <button type="button" class="button compact" onclick={() => editing = { ...editing, permissions: editing.permissions.filter((_, i) => i !== idx) }}>移除</button>
              </div>
            {/each}
            <div class="perm-chips" style="padding-left:0">
              <span class="form-hint" style="width:100%">全部可访问成员默认拥有的权限：</span>
              {#each validPermDefs(editing.permissions).filter(p => p.code.trim()) as perm}
                {@const code = perm.code.trim().toLowerCase()}
                <label class="checkbox-inline">
                  <input type="checkbox" checked={editing.defaultPermissions.includes(code)} onchange={() => editing = { ...editing, defaultPermissions: toggleSelection(editing.defaultPermissions, code) }} />
                  <span>{perm.name || code}</span>
                </label>
              {/each}
            </div>
          {:else}
            <p class="form-hint">未定义权限项；可点击上方按钮添加应用内权限。</p>
          {/if}
        </div>

        {#if editing.accessPolicy === 'RESTRICTED' || editing.permissions.length > 0}
          <div>
            <span style="font-size:.9rem;font-weight:600">
              {editing.accessPolicy === 'RESTRICTED' ? '账号准入与权限分配（管理员默认拥有全部权限）' : '成员权限分配（管理员默认拥有全部权限）'}
            </span>
            <div class="user-checklist">
              {#each users as u (u.id)}
                <div class="user-perm-item">
                  {#if editing.accessPolicy === 'RESTRICTED'}
                    <label class="checkbox-inline">
                      <input type="checkbox" disabled={u.admin} checked={u.admin || editing.allowedUserIds.includes(u.id)} onchange={() => editing = { ...editing, allowedUserIds: toggleSelection(editing.allowedUserIds, u.id) }} />
                      <span>{u.displayName} (<code>@{u.username}</code>){u.admin ? ' · 系统管理员（自动拥有全部权限）' : ''}</span>
                    </label>
                  {:else}
                    <div style="font-size:.9rem;font-weight:500">{u.displayName} (<code>@{u.username}</code>){u.admin ? ' · 系统管理员（自动拥有全部权限）' : ''}</div>
                  {/if}
                  {#if !u.admin && editing.permissions.length > 0 && (editing.accessPolicy === 'ALL_AUTHENTICATED' || editing.allowedUserIds.includes(u.id))}
                    <div class="perm-chips">
                      {#each validPermDefs(editing.permissions).filter(p => p.code.trim()) as perm}
                        {@const code = perm.code.trim().toLowerCase()}
                        <label class="checkbox-inline">
                          <input type="checkbox" checked={(editing.userPermissions[u.id] || []).includes(code)} onchange={() => editing = { ...editing, userPermissions: toggleUserPerm(editing.userPermissions, u.id, code) }} />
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
          <legend>向该应用下发的用户信息（账号、姓名、管理员标记始终下发）</legend>
          <div class="claim-grid">
            {#each CLAIM_OPTIONS as option (option.id)}
              <label class="checkbox-inline">
                <input type="checkbox" checked={editing.claims.includes(option.id)} onchange={() => editing.claims = toggleClaim(editing.claims, option.id)} />
                {option.label}
              </label>
            {/each}
          </div>
          <label class="checkbox-inline">
            <input type="checkbox" bind:checked={editing.studentIdFill} disabled={!editing.claims.includes('studentId')} />
            允许该应用为尚未登记学号的用户补录学号（只能写入空学号，不能修改已有学号）
          </label>
        </fieldset>
        <label class="checkbox-inline"><input type="checkbox" bind:checked={editing.enabled} /> 启用该应用</label>
      </div>
      <div class="dialog-actions">
        <button type="button" class="button" onclick={() => editDialog.close()}>取消</button>
        <button type="submit" class="button primary" disabled={busy}>保存配置</button>
      </div>
    </form>
  {/if}
</dialog>
