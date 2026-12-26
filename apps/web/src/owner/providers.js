export function setupProviders(flush) {
  const open = document.querySelector('#manage-providers')
  const dialog = document.querySelector('#provider-dialog')
  const choice = dialog.querySelector('#provider-choice')
  const model = dialog.querySelector('#provider-model')
  const modelLabel = dialog.querySelector('#provider-model-label')
  const form = dialog.querySelector('form')
  const notice = dialog.querySelector('[role="alert"]')
  const submit = form.querySelector('[type="submit"]')
  let entries = []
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

  open.addEventListener('click', async () => {
    notice.hidden = true
    submit.disabled = true
    dialog.showModal()
    try {
      const response = await fetch('/api/ai/providers', { cache: 'no-store' })
      if (!response.ok) throw new Error('AI プロバイダーを取得できませんでした')
      const { active, model: activeModel, choices } = await response.json()
      entries = choices
      choice.replaceChildren()
      for (const entry of choices) {
        const option = new Option(entry.available ? entry.name : `${entry.name}（接続設定を確認）`, entry.id)
        option.disabled = !entry.available
        choice.append(option)
      }
      choice.value = choices.some((entry) => entry.id === active && entry.available) ? active : ''
      setModels(activeModel)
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
}
