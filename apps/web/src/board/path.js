const boardPrefix = /^\/boards\/[A-Z2-7]{26}(?=\/|$)/.exec(location.pathname)?.[0] ?? ''

export function boardPath(path) {
  return boardPrefix + path
}
