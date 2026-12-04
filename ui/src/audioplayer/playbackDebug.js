const LOG_KEY = 'nd.playbackLog'
const FLAG_KEY = 'nd.debug'
const MAX = 80

const scrub = (value) => {
  if (typeof value !== 'string') {
    return value
  }
  const q = value.indexOf('?')
  return q >= 0 ? `${value.slice(0, q)}?…` : value
}

const scrubEntry = (extra) => {
  const out = {}
  Object.keys(extra || {}).forEach((key) => {
    const value = extra[key]
    if (
      key === 'src' ||
      key === 'url' ||
      key === 'held' ||
      key === 'endedSrc'
    ) {
      out[key] = scrub(value)
    } else if (value != null && typeof value !== 'object') {
      out[key] = value
    } else if (value != null) {
      out[key] = String(value.message || value)
    }
  })
  return out
}

export const clearPlaybackLog = () => {
  try {
    localStorage.removeItem(LOG_KEY)
  } catch {
    // ignore
  }
}

export const readPlaybackLog = () => {
  try {
    const raw = localStorage.getItem(LOG_KEY)
    const parsed = raw ? JSON.parse(raw) : []
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

export const logPlayback = (event, extra = {}) => {
  const entry = {
    t: Date.now(),
    e: event,
    ...scrubEntry(extra),
  }
  const next = readPlaybackLog()
  next.push(entry)
  const sliced = next.length > MAX ? next.slice(next.length - MAX) : next
  try {
    localStorage.setItem(LOG_KEY, JSON.stringify(sliced))
  } catch {
    // ignore quota
  }
  paintPlaybackDebug()
  return entry
}

export const isDebugView = () => {
  try {
    if (typeof window === 'undefined') {
      return false
    }
    if (/(?:^|[?&])nddebug=0(?:&|$)/.test(window.location.search)) {
      try {
        localStorage.removeItem(FLAG_KEY)
      } catch {
        // ignore
      }
      return false
    }
    if (/(?:^|[?&])nddebug=1(?:&|$)/.test(window.location.search)) {
      try {
        localStorage.setItem(FLAG_KEY, '1')
      } catch {
        // ignore
      }
      return true
    }
    return localStorage.getItem(FLAG_KEY) === '1'
  } catch {
    return false
  }
}

const formatLog = (log) =>
  log
    .map((row) => {
      const when = new Date(row.t).toISOString().slice(11, 23)
      const { t, e, ...rest } = row
      return `${when} ${e} ${JSON.stringify(rest)}`
    })
    .join('\n')

export const paintPlaybackDebug = (doc = document) => {
  if (typeof doc === 'undefined' || !doc.body) {
    return
  }
  const on = isDebugView()
  let wrap = doc.getElementById('nd-playback-debug-wrap')
  if (!on) {
    if (wrap) {
      wrap.hidden = true
    }
    return
  }
  if (!wrap) {
    wrap = doc.createElement('div')
    wrap.id = 'nd-playback-debug-wrap'
    const copy = doc.createElement('button')
    copy.type = 'button'
    copy.id = 'nd-playback-debug-copy'
    copy.textContent = 'Copy log'
    copy.addEventListener('click', () => {
      const text = formatLog(readPlaybackLog())
      try {
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text)
        }
      } catch {
        // ignore
      }
      const preEl = doc.getElementById('nd-playback-debug')
      if (preEl && window.getSelection && doc.createRange) {
        const range = doc.createRange()
        range.selectNodeContents(preEl)
        const sel = window.getSelection()
        sel.removeAllRanges()
        sel.addRange(range)
      }
    })
    const pre = doc.createElement('pre')
    pre.id = 'nd-playback-debug'
    wrap.appendChild(copy)
    wrap.appendChild(pre)
    doc.body.appendChild(wrap)
  }
  wrap.hidden = false
  const pre = doc.getElementById('nd-playback-debug')
  if (pre) {
    pre.textContent = formatLog(readPlaybackLog()) || '(empty)'
  }
}
