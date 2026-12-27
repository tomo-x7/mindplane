import { boardPath } from '../board/path.js'

function href(id) {
  return id ? `/boards/${encodeURIComponent(id)}/` : '/'
}

export function setupBoards(flush) {
  const open = document.querySelector('#manage-boards')
  const dialog = document.querySelector('#boards-dialog')
  const list = dialog.querySelector('ul')
  const form = dialog.querySelector('form')
  const submit = form.querySelector('button[type="submit"]')
  const error = dialog.querySelector('[role="alert"]')
  const current = boardPath('/')
  let navigating = false

  function fail(message) {
    error.textContent = message
    error.hidden = false
  }

  async function navigate(path) {
    if (navigating) return
    navigating = true
    error.hidden = true
    try {
      if (!await flush()) throw new Error('切り替える前にボードを保存できませんでした')
      location.assign(path)
    } catch (failure) {
      navigating = false
      fail(failure.message)
    }
  }

  async function refresh() {
    try {
      const response = await fetch('/api/boards', { cache: 'no-store' })
      if (!response.ok) throw new Error()
      const boards = await response.json()
      const active = boards.find(({ id }) => href(id) === current)
      if (active) {
        open.textContent = active.title
        document.title = `${active.title} · Mindplane`
      }
      list.replaceChildren(...boards.map(({ id, title }) => {
        const item = document.createElement('li')
        const link = document.createElement('a')
        link.href = href(id)
        link.textContent = title
        if (href(id) === current) link.setAttribute('aria-current', 'page')
        link.addEventListener('click', (event) => {
          if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
          event.preventDefault()
          if (href(id) === current) dialog.close()
          else navigate(href(id))
        })
        item.append(link)
        return item
      }))
    } catch {
      fail('ボード一覧を読み込めませんでした')
    }
  }

  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())
  open.addEventListener('click', () => {
    error.hidden = true
    dialog.showModal()
    refresh()
  })
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    if (submit.disabled || navigating) return
    const title = form.elements.title.value.trim()
    if (!title) return
    submit.disabled = navigating = true
    error.hidden = true
    try {
      if (!await flush()) throw new Error('現在のボードを保存できませんでした')
      const response = await fetch('/api/boards', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ title }),
      })
      if (!response.ok) throw new Error('新しいボードを作成できませんでした')
      const board = await response.json()
      location.assign(href(board.id))
    } catch (failure) {
      fail(failure.message)
      submit.disabled = navigating = false
    }
  })
  open.hidden = false
  refresh()
}
