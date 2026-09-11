const ANSI_COLORS: Record<number, string> = {
  30: '#000000', 
  31: '#ff5555', 
  32: '#55ff55', 
  33: '#ffff55', 
  34: '#5555ff', 
  35: '#ff55ff', 
  36: '#55ffff', 
  37: '#ffffff', 
  90: '#555555', 
  91: '#ff5555', 
  92: '#55ff55', 
  93: '#ffff55', 
  94: '#5555ff', 
  95: '#ff55ff', 
  96: '#55ffff', 
  97: '#ffffff', 
  39: '#ffffff', 
  49: 'transparent', 
}
export function ansiToHtml(text: string): string {
  if (!text) return ''
  text = text.replace(/\x1b\][^\x07\x1b\n]*(\x07|\x1b\\)?/g, '')
  text = text.replace(/\[\]0;[^\n]*(\x07|\[\])?/g, '')
  text = text.replace(/\r(?!\n)/g, '')
  let currentFg = '#55ff55' 
  let currentBg = 'transparent'
  let result = ''
  let buffer = ''
  const ansiRegex = /\u001b\[(\d+)(?:;(\d+))?m/g
  let lastIndex = 0
  let match
  while ((match = ansiRegex.exec(text)) !== null) {
    if (match.index > lastIndex) {
      buffer += text.slice(lastIndex, match.index)
    }
    const code1 = parseInt(match[1], 10)
    const code2 = match[2] ? parseInt(match[2], 10) : null
    if (code1 === 0) {
      if (buffer) {
        result += `<span style="color: ${currentFg}; background-color: ${currentBg};">${escapeHtml(buffer)}</span>`
        buffer = ''
      }
      currentFg = '#55ff55'
      currentBg = 'transparent'
    } else if (code1 >= 30 && code1 <= 37) {
      if (buffer) {
        result += `<span style="color: ${currentFg}; background-color: ${currentBg};">${escapeHtml(buffer)}</span>`
        buffer = ''
      }
      currentFg = ANSI_COLORS[code1] || currentFg
    } else if (code1 >= 40 && code1 <= 47) {
      if (buffer) {
        result += `<span style="color: ${currentFg}; background-color: ${currentBg};">${escapeHtml(buffer)}</span>`
        buffer = ''
      }
      const bgCode = code1 - 10 
      currentBg = ANSI_COLORS[bgCode] || currentBg
    } else if (code1 >= 90 && code1 <= 97) {
      if (buffer) {
        result += `<span style="color: ${currentFg}; background-color: ${currentBg};">${escapeHtml(buffer)}</span>`
        buffer = ''
      }
      currentFg = ANSI_COLORS[code1] || currentFg
    } else if (code1 === 39) {
      if (buffer) {
        result += `<span style="color: ${currentFg}; background-color: ${currentBg};">${escapeHtml(buffer)}</span>`
        buffer = ''
      }
      currentFg = '#55ff55'
    } else if (code1 === 49) {
      if (buffer) {
        result += `<span style="color: ${currentFg}; background-color: ${currentBg};">${escapeHtml(buffer)}</span>`
        buffer = ''
      }
      currentBg = 'transparent'
    }
    if (code2 !== null) {
      if (code2 === 39) {
        currentFg = '#55ff55'
      } else if (code2 === 49) {
        currentBg = 'transparent'
      }
    }
    lastIndex = ansiRegex.lastIndex
  }
  if (lastIndex < text.length) {
    buffer += text.slice(lastIndex)
  }
  if (buffer) {
    result += `<span style="color: ${currentFg}; background-color: ${currentBg};">${escapeHtml(buffer)}</span>`
  }
  return result || escapeHtml(text)
}
export function appendTerminalOutput(current: string, incoming: string, lineComplete: boolean = false): string {
  if (!incoming) return current

  const normalized = incoming.replace(/\r\n/g, '\n').replace(/\r/g, '\n')
  const needsBoundary = current !== '' && !current.endsWith('\n') && !normalized.startsWith('\n')
  const nextChunk = lineComplete && !normalized.endsWith('\n') ? `${normalized}\n` : normalized

  return `${current}${needsBoundary ? '\n' : ''}${nextChunk}`
}

function escapeHtml(text: string): string {
  const div = document.createElement('div')
  div.textContent = text
  return div.innerHTML
}