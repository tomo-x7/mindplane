let listening
let speaking

const Recognition = window.SpeechRecognition ?? window.webkitSpeechRecognition

export function stopDictation() {
  listening?.abort()
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden) stopDictation()
})

export function dictationButton(input, notice) {
  if (!Recognition) return null
  const button = document.createElement('button')
  button.type = 'button'
  button.textContent = '音声入力'
  button.title = 'マイクの音声をブラウザでテキストにします'
  let recognition

  button.addEventListener('click', () => {
    if (recognition) {
      recognition.stop()
      return
    }
    stopDictation()
    notice.hidden = true
    const started = new Recognition()
    recognition = listening = started
    started.lang = document.documentElement.lang || 'ja-JP'
    started.interimResults = false
    started.continuous = false
    started.onresult = (event) => {
      if (!input.isConnected) return
      const text = [...event.results].map((result) => result[0]?.transcript ?? '').join(' ').trim()
      if (!text) return
      const prefix = input.value.trimEnd()
      input.value = `${prefix}${prefix ? ' ' : ''}${text}`.slice(0, input.maxLength)
      input.focus()
    }
    started.onerror = (event) => {
      if (event.error === 'aborted') return
      notice.textContent = '音声入力を利用できませんでした'
      notice.hidden = false
    }
    const reset = () => {
      recognition = undefined
      if (listening === started) listening = undefined
      button.textContent = '音声入力'
    }
    started.onend = reset
    try {
      started.start()
      button.textContent = '停止'
    } catch {
      reset()
      notice.textContent = '音声入力を開始できませんでした'
      notice.hidden = false
    }
  })
  return button
}

export function playbackButton(text) {
  if (!window.speechSynthesis || !window.SpeechSynthesisUtterance) return null
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'playback-button'
  button.textContent = '読み上げ'

  button.addEventListener('click', () => {
    if (speaking?.button === button) {
      speechSynthesis.cancel()
      button.textContent = '読み上げ'
      speaking = undefined
      return
    }
    if (speaking) {
      speaking.button.textContent = '読み上げ'
      speechSynthesis.cancel()
    }
    const phrase = new SpeechSynthesisUtterance(text)
    phrase.lang = /[\p{Script=Hiragana}\p{Script=Katakana}]/u.test(text) ? 'ja-JP' : 'en'
    const play = { button, phrase }
    speaking = play
    const reset = () => {
      if (speaking !== play) return
      button.textContent = '読み上げ'
      speaking = undefined
    }
    phrase.onend = phrase.onerror = reset
    button.textContent = '停止'
    speechSynthesis.speak(phrase)
  })
  return button
}
