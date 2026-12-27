import { setupProviderAuth } from './provider-auth.js'

export function setupProviders(flush) {
  const open = document.querySelector('#manage-providers')
  const dialog = document.querySelector('#provider-dialog')
  const choice = dialog.querySelector('#provider-choice')
  const model = dialog.querySelector('#provider-model')
  const modelLabel = dialog.querySelector('#provider-model-label')
  const form = dialog.querySelector('form')
  const notice = dialog.querySelector('[role="alert"]')
  const submit = form.querySelector('[type="submit"]')
  const managedForm = dialog.querySelector('#managed-provider-form')
  const managedModels = managedForm.querySelector('fieldset')
  const managedSave = managedForm.querySelector('[type="submit"]')
  const managedRemove = managedForm.querySelector('#managed-provider-remove')
  const managedStatus = managedForm.querySelector('[role="status"]')
  const kind = managedForm.elements.kind
  const refreshAuth = setupProviderAuth(dialog, kind)
  let entries = []
  let active = ''
  let managed = {}
  let changingManaged = false
  open.hidden = false

  function setModels(selected = '') {
    const entry = entries.find(({ id }) => choice.value === id)
    const models = [...new Set(entry?.models ?? [])]
    model.hidden = modelLabel.hidden = models.length === 0
    const defaultName = entry?.defaultModel ? `既定（${entry.defaultModel}）` : 'プロバイダーの既定'
    model.replaceChildren(new Option(defaultName, ''), ...models.map((id) => new Option(id, id)))
    model.value = models.includes(selected) ? selected : ''
  }

  choice.addEventListener('change', () => setModels())

  function show(error) {
    notice.textContent = error.message
    notice.hidden = false
  }

  function showManaged() {
    const selected = managed[kind.value]
    managedForm.elements.model.value = selected?.model ?? ''
    managedForm.elements.models.value = (selected?.models ?? []).join('\n')
    managedModels.hidden = managedModels.disabled = kind.value === 'antigravity'
    managedSave.textContent = selected ? '設定を保存' : '登録'
    managedRemove.hidden = !selected
    const available = entries.find(({ id }) => id === `managed:${kind.value}`)?.available
    managedStatus.textContent = selected && !available ? 'ホストの公式 CLI を確認してください' : ''
  }

  async function refresh() {
    const response = await fetch('/api/ai/providers', { cache: 'no-store' })
    if (!response.ok) throw new Error('AI プロバイダーを取得できませんでした')
    const data = await response.json()
    active = data.active
    entries = data.choices
    managed = data.managed ?? {}
    choice.replaceChildren()
    for (const entry of entries) {
      const option = new Option(entry.available ? entry.name : `${entry.name}（接続設定を確認）`, entry.id)
      option.disabled = !entry.available
      choice.append(option)
    }
    choice.value = entries.some((entry) => entry.id === active && entry.available) ? active : ''
    setModels(data.model)
    showManaged()
  }

  open.addEventListener('click', async () => {
    notice.hidden = true
    submit.disabled = true
    dialog.showModal()
    refreshAuth()
    try {
      await refresh()
      submit.disabled = false
    } catch (error) {
      show(error)
    }
  })
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    submit.disabled = true
    notice.hidden = true
    try {
      if (!await flush()) throw new Error('切り替え前にボードを保存できませんでした')
      const response = await fetch('/api/ai/selection', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: choice.value, model: model.value }),
      })
      if (!response.ok) throw new Error('AI プロバイダーを切り替えられませんでした')
      location.reload()
    } catch (error) {
      show(error)
      submit.disabled = false
    }
  })

  async function updateManaged(remove = false) {
    if (changingManaged) return
    const selected = kind.value
    const activeProviderChanged = active === `managed:${selected}`
    if (remove && !window.confirm('この Web 設定を削除しますか？')) return
    changingManaged = kind.disabled = managedSave.disabled = managedRemove.disabled = submit.disabled = true
    notice.hidden = true
    try {
      if (activeProviderChanged && !await flush()) throw new Error('設定を変更する前にボードを保存できませんでした')
      const options = remove ? { method: 'DELETE' } : {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(selected === 'antigravity' ? {} : {
          model: managedForm.elements.model.value.trim(),
          models: [...new Set(managedForm.elements.models.value.split(/\r?\n/).map((id) => id.trim()).filter(Boolean))],
        }),
      }
      const response = await fetch(`/api/ai/providers/managed/${selected}`, options)
      if (!response.ok) throw new Error('プロバイダー設定を保存できませんでした。モデル ID を確認してください')
      if (activeProviderChanged) location.reload()
      else {
        await refresh()
        if (!managedStatus.textContent) managedStatus.textContent = remove ? '設定を削除しました' : '設定を保存しました'
      }
    } catch (error) {
      show(error)
    } finally {
      changingManaged = kind.disabled = managedSave.disabled = managedRemove.disabled = submit.disabled = false
    }
  }

  kind.addEventListener('change', showManaged)
  managedForm.addEventListener('submit', (event) => {
    event.preventDefault()
    updateManaged()
  })
  managedRemove.addEventListener('click', () => updateManaged(true))
}
