const paths = {
  reference: 'M8 13l6-6a2 2 0 0 1 3 3l-7 7a4 4 0 0 1-6-6l8-8a5 5 0 0 1 7 7l-8 8',
  enclose: 'M7 15a7 5 0 1 1 9 0c-3 1.5-6 2-8 1s-1-4 1-3 2 6-2 8',
  microphone: 'M9 5a3 3 0 0 1 6 0v7a3 3 0 0 1-6 0V5Zm-3 6v1a6 6 0 0 0 12 0v-1m-6 7v4m-3 0h6',
  stop: 'M7 7h10v10H7z',
  send: 'M12 19V5m-6 6 6-6 6 6',
  queue: 'M12 8V3m-4 4 4-4 4 4m2 8a6 6 0 1 0-12 0 6 6 0 0 0 12 0Zm-6-2v2l2 1',
  remove: 'M4 6h16m-14 0 1 14h10l1-14M9 6V3h6v3m-5 4v6m4-6v6',
}

export function chatIcon(button, symbol, label, tooltip = label) {
  if (button.dataset.icon !== symbol) {
    button.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${paths[symbol]}"/></svg>`
    button.dataset.icon = symbol
  }
  button.classList.add('chat-icon')
  button.setAttribute('aria-label', label)
  button.dataset.tooltip = tooltip
}
