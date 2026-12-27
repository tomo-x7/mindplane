// Close floating disclosure panels when focus leaves by mouse or Escape.
export function setupDisclosure(details, { closeOnAction = true } = {}) {
  const summary = details.querySelector('summary')
  document.addEventListener('pointerdown', (event) => {
    if (!details.contains(event.target)) details.open = false
  }, { capture: true })
  details.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape' || !details.open) return
    event.preventDefault()
    event.stopPropagation()
    details.open = false
    summary.focus()
  })
  details.addEventListener('click', (event) => {
    if (!closeOnAction || !event.target.closest('button, a')) return
    details.open = false
    // Dialogs restore focus to the visible disclosure after they close.
    summary.focus()
  }, { capture: true })
}
