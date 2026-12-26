export function setupProviders(flush) {
  const open = document.querySelector('#manage-providers')
  const dialog = document.querySelector('#provider-dialog')
  const choice = dialog.querySelector('select')
  const form = dialog.querySelector('form')
  const notice = dialog.querySelector('[role="alert"]')
  const submit = form.querySelector('[type="submit"]')
  open.hidden = false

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
      const { active, choices } = await response.json()
      choice.replaceChildren()
      for (const entry of choices) {
        const option = new Option(entry.available ? entry.name : `${entry.name}（接続設定を確認）`, entry.id)
        option.disabled = !entry.available
        choice.append(option)
      }
      choice.value = choices.some((entry) => entry.id === active && entry.available) ? active : ''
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
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: choice.value }),
      })
      if (!response.ok) throw new Error('AI プロバイダーを切り替えられませんでした')
      location.reload()
    } catch (error) {
      show(error)
      submit.disabled = false
    }
  })
}
