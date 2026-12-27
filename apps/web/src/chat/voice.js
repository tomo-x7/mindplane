import { chatIcon } from './icons.js'

let listening
let speaking
let paintNarration = () => {}

const Recognition = window.SpeechRecognition ?? window.webkitSpeechRecognition

export function stopDictation() {
  listening?.abort()
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden) stopDictation()
})

window.addEventListener('pagehide', () => stopPlayback())

export function dictationButton(input, notice) {
  if (!Recognition) return null
  const button = document.createElement('button')
  button.type = 'button'
  chatIcon(button, 'microphone', '音声入力')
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
      input.dispatchEvent(new Event('input', { bubbles: true }))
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
      chatIcon(button, 'microphone', '音声入力')
    }
    started.onend = reset
    try {
      started.start()
      chatIcon(button, 'stop', '音声入力を停止')
    } catch {
      reset()
      notice.textContent = '音声入力を開始できませんでした'
      notice.hidden = false
    }
  })
  return button
}

export function setNarrationRenderer(render) {
  paintNarration = render
}

export function stopPlayback() {
  const playback = speaking
  if (!playback) return
  speaking = undefined
  clearInterval(playback.refresh)
  playback.button.textContent = '読み上げ'
  paintNarration([])
  speechSynthesis.cancel()
}

function narrationParts(text, cues) {
  const sentenceStarts = [0]
  for (const part of text.matchAll(/[。！？\n]+[ \t]*|[.!?](?:\s+|$)/gu)) {
    const start = part.index + part[0].length
    if (start < text.length) sentenceStarts.push(start)
  }
  const strokes = new Map([[0, []]])
  for (const cue of cues) {
    const start = sentenceStarts.findLast((position) => position <= cue.offset) ?? 0
    const group = strokes.get(start) ?? []
    group.push({ points: cue.points, opacity: 1 })
    strokes.set(start, group)
  }
  const indexes = [...strokes.keys()].sort((left, right) => left - right)
  return indexes.map((index, i) => ({
    text: text.slice(index, indexes[i + 1]),
    strokes: strokes.get(index),
  })).filter((part) => part.text.trim())
}

export function playbackButton(text, drawingCues = () => []) {
  if (!window.speechSynthesis || !window.SpeechSynthesisUtterance) return null
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'playback-button'
  button.textContent = '読み上げ'

  button.addEventListener('click', () => {
    if (speaking?.button === button) {
      stopPlayback()
      return
    }
    stopPlayback()
    const parts = narrationParts(text, drawingCues())
    if (!parts.length) return
    const lang = /[\p{Script=Hiragana}\p{Script=Katakana}]/u.test(text) ? 'ja-JP' : 'en'
    const play = { button, phrase: undefined, refresh: undefined }
    speaking = play
    function speakPart(index) {
      if (speaking !== play) return
      clearInterval(play.refresh)
      paintNarration([])
      const part = parts[index]
      if (!part) {
        stopPlayback()
        return
      }
      const phrase = new SpeechSynthesisUtterance(part.text)
      play.phrase = phrase
      phrase.lang = lang
      phrase.onstart = () => {
        if (speaking !== play || play.phrase !== phrase || !part.strokes.length) return
        paintNarration(part.strokes)
        play.refresh = setInterval(() => paintNarration(part.strokes), 1400)
      }
      phrase.onend = () => {
        if (play.phrase === phrase) speakPart(index + 1)
      }
      phrase.onerror = () => {
        if (speaking === play && play.phrase === phrase) stopPlayback()
      }
      speechSynthesis.speak(phrase)
    }
    button.textContent = '停止'
    speakPart(0)
  })
  return button
}
