import { decisionService } from '../transcode'
import subsonic from '../subsonic'
import { logPlayback } from './playbackDebug'
import {
  paintNowPlayingFromItem,
  setNowPlayingOverride,
  getNowPlayingOverride,
} from '../layout/simpleMobileShell'

const sameSrc = (a, b) => {
  if (!a || !b) {
    return false
  }
  if (a === b) {
    return true
  }
  try {
    const left = new URL(a, 'http://local.invalid').href
    const right = new URL(b, 'http://local.invalid').href
    return left === right
  } catch {
    return false
  }
}

const readSrc = (audio) => audio?.src || audio?.currentSrc || ''

const mediaPlay = (audio) => {
  if (!audio) {
    return
  }
  if (
    typeof HTMLMediaElement !== 'undefined' &&
    audio instanceof HTMLMediaElement
  ) {
    return HTMLMediaElement.prototype.play.call(audio)
  }
  if (typeof audio.play === 'function') {
    return audio.play()
  }
}

const mediaPause = (audio) => {
  if (!audio) {
    return
  }
  if (
    typeof HTMLMediaElement !== 'undefined' &&
    audio instanceof HTMLMediaElement
  ) {
    HTMLMediaElement.prototype.pause.call(audio)
    return
  }
  if (typeof audio.pause === 'function') {
    audio.pause()
  }
}

const defaultDeps = () => ({
  getCachedDecision: (id) => decisionService.getCachedDecision(id),
  buildStreamUrl: (id, tok, offset) =>
    decisionService.buildStreamUrl(id, tok, offset),
  streamUrl: (id) => subsonic.streamUrl(id),
})

export const syncStreamUrl = (item, deps = defaultDeps()) => {
  if (!item) {
    return ''
  }
  if (typeof item.musicSrc === 'string' && item.musicSrc) {
    return item.musicSrc
  }
  const trackId = item.trackId
  if (!trackId) {
    return ''
  }
  const decision = deps.getCachedDecision?.(trackId)
  if (decision?.transcodeParams && deps.buildStreamUrl) {
    return deps.buildStreamUrl(trackId, decision.transcodeParams)
  }
  return deps.streamUrl?.(trackId) || ''
}

const queueIndex = (playerState) => {
  const queue = playerState?.queue || []
  const current = playerState?.current || {}
  if (current?.uuid) {
    const found = queue.findIndex((item) => item.uuid === current.uuid)
    if (found >= 0) {
      return found
    }
  }
  const saved = playerState?.savedPlayIndex
  if (Number.isInteger(saved) && saved >= 0) {
    return saved
  }
  return 0
}

export const pickNextTrack = (playerState, deps = defaultDeps()) => {
  const queue = playerState?.queue || []
  const idx = queueIndex(playerState)
  const mode = playerState?.mode || 'order'
  const current = queue[idx] || null

  if (mode === 'singleLoop' && current) {
    return { item: current, url: syncStreamUrl(current, deps), replay: true }
  }

  let nextIdx = idx + 1
  if (mode === 'orderLoop' && nextIdx >= queue.length) {
    nextIdx = 0
  }
  if (mode === 'shufflePlay' && queue.length > 1) {
    let randomIdx = Math.floor(Math.random() * queue.length)
    if (randomIdx === idx) {
      randomIdx = (randomIdx + 1) % queue.length
    }
    nextIdx = randomIdx
  }

  const item = queue[nextIdx] || null
  if (!item || nextIdx === idx) {
    return { item: null, url: '', replay: false }
  }
  return { item, url: syncStreamUrl(item, deps), replay: false }
}

export const pickPrevTrack = (playerState, deps = defaultDeps()) => {
  const queue = playerState?.queue || []
  const idx = queueIndex(playerState)
  const mode = playerState?.mode || 'order'
  let prevIdx = idx - 1
  if (mode === 'orderLoop' && prevIdx < 0 && queue.length) {
    prevIdx = queue.length - 1
  }
  const item = queue[prevIdx] || null
  if (!item) {
    return { item: null, url: '', replay: false }
  }
  return { item, url: syncStreamUrl(item, deps), replay: false }
}

const NEAR_END_SEC = 0.45

export const applyEndedAdvance = (audio, nextUrl) => {
  if (!audio || !nextUrl) {
    return false
  }
  audio.src = nextUrl
  const played = mediaPlay(audio)
  if (played && typeof played.catch === 'function') {
    played.catch((err) => {
      logPlayback('play-reject', {
        src: nextUrl,
        err: err && (err.message || String(err)),
      })
    })
  }
  return true
}

const PAUSE_BLOCK_MS = 2500

const shouldBlockPause = (advancing, pauseBlockUntil, heldUrl, audio) => {
  if (advancing) {
    return true
  }
  return (
    Date.now() < pauseBlockUntil && heldUrl && sameSrc(readSrc(audio), heldUrl)
  )
}

const installSrcGuard = (audio) => {
  let endedSrc = ''
  let heldUrl = ''
  let advancing = false
  let pauseBlockUntil = 0
  let onExternal = null
  const proto = Object.getOwnPropertyDescriptor(
    HTMLMediaElement.prototype,
    'src',
  )
  const canGuard =
    proto &&
    typeof HTMLMediaElement !== 'undefined' &&
    audio instanceof HTMLMediaElement

  const allowWrite = (value) => {
    if (endedSrc && sameSrc(value, endedSrc)) {
      logPlayback('block-src', { src: value, held: heldUrl })
      return false
    }
    if (
      advancing &&
      heldUrl &&
      !sameSrc(value, heldUrl) &&
      !sameSrc(value, endedSrc)
    ) {
      advancing = false
      heldUrl = ''
      endedSrc = ''
      onExternal?.(value)
    }
    return true
  }

  if (canGuard) {
    Object.defineProperty(audio, 'src', {
      configurable: true,
      enumerable: true,
      get() {
        return proto.get.call(audio)
      },
      set(value) {
        if (!allowWrite(value)) {
          return
        }
        logPlayback('src', { src: value })
        proto.set.call(audio, value)
      },
    })
  }

  const nativeSetAttribute =
    typeof audio.setAttribute === 'function'
      ? audio.setAttribute.bind(audio)
      : null
  if (nativeSetAttribute) {
    audio.setAttribute = function guardedSetAttribute(name, value) {
      if (String(name).toLowerCase() === 'src' && !allowWrite(value)) {
        return
      }
      if (String(name).toLowerCase() === 'src') {
        logPlayback('src', { src: value, via: 'setAttribute' })
      }
      return nativeSetAttribute(name, value)
    }
  }

  const nativeLoad =
    typeof audio.load === 'function' ? audio.load.bind(audio) : null
  if (nativeLoad) {
    audio.load = function guardedLoad() {
      if (advancing || (heldUrl && sameSrc(readSrc(audio), heldUrl))) {
        logPlayback('block-load', { src: readSrc(audio) })
        return
      }
      return nativeLoad()
    }
  }

  const nativePause =
    typeof audio.pause === 'function' ? audio.pause.bind(audio) : null
  if (nativePause) {
    audio.pause = function guardedPause() {
      if (shouldBlockPause(advancing, pauseBlockUntil, heldUrl, audio)) {
        logPlayback('block-pause', { src: readSrc(audio) })
        return
      }
      return nativePause()
    }
  }

  return {
    blockEnded(url) {
      endedSrc = url || ''
    },
    hold(url) {
      heldUrl = url || ''
      advancing = Boolean(url)
      if (url) {
        pauseBlockUntil = Date.now() + PAUSE_BLOCK_MS
      }
    },
    onExternalSrc(fn) {
      onExternal = fn
    },
    release() {
      advancing = false
    },
    isAdvancing: () => advancing,
    held: () => heldUrl,
    teardown() {
      if (canGuard) {
        delete audio.src
      }
      if (nativeSetAttribute) {
        delete audio.setAttribute
      }
      if (nativeLoad) {
        delete audio.load
      }
      if (nativePause) {
        delete audio.pause
      }
    },
  }
}

export const bindBackgroundAdvance = (audio, getPlayerState, deps) => {
  if (!audio || typeof audio.addEventListener !== 'function') {
    return () => {}
  }
  const resolve = { ...defaultDeps(), ...(deps || {}) }
  const guard = installSrcGuard(audio)
  let logicalUuid = ''
  let armed = { item: null, url: '', replay: false }
  let lastAdvanceSrc = ''
  let lastAdvanceAt = 0
  let lastPresented = null
  const ADVANCE_LOCK_MS = 1000
  try {
    audio.playsInline = true
    audio.setAttribute?.('playsinline', '')
    audio.setAttribute?.('webkit-playsinline', '')
  } catch {
    // ignore
  }

  const stateForPick = () => {
    const state = getPlayerState?.() || {}
    if (!logicalUuid) {
      return state
    }
    return {
      ...state,
      current: { ...(state.current || {}), uuid: logicalUuid },
    }
  }

  const arm = (reason, verbose = true) => {
    const state = stateForPick()
    const cur = state.current || {}
    const saved = state.savedPlayIndex
    const trusted =
      Boolean(logicalUuid) ||
      Boolean(cur.uuid) ||
      (Number.isInteger(saved) && saved >= 0)
    if (!trusted && armed.url) {
      return armed
    }
    armed = pickNextTrack(state, resolve)
    if (verbose) {
      logPlayback('arm', {
        reason,
        url: armed.url || '',
        uuid: armed.item?.uuid || '',
        replay: Boolean(armed.replay),
      })
    }
    return armed
  }

  const present = (item, reason) => {
    if (!item) {
      return
    }
    lastPresented = item
    logPlayback('shell', {
      reason,
      title: (item.song && item.song.title) || item.name || '',
      artist: (item.song && item.song.artist) || item.singer || '',
      cover: item.cover || '',
    })
    setMediaSessionFromItem(item, reason)
    paintNowPlayingFromItem(item, audio, getPlayerState?.() || {})
  }

  const syncCurrent = (item) => {
    if (!item || typeof resolve.onCurrentChange !== 'function') {
      return
    }
    logPlayback('sync-current', {
      uuid: item.uuid || '',
      title: (item.song && item.song.title) || item.name || '',
    })
    resolve.onCurrentChange(item)
  }

  const playHeld = (nextUrl) => {
    const played = mediaPlay(audio)
    if (played && typeof played.catch === 'function') {
      played.catch((err) => {
        logPlayback('play-reject', {
          src: nextUrl,
          err: err && (err.message || String(err)),
        })
      })
    }
  }

  const advance = (reason, event) => {
    if (event) {
      if (typeof event.stopImmediatePropagation === 'function') {
        event.stopImmediatePropagation()
      }
      if (typeof event.stopPropagation === 'function') {
        event.stopPropagation()
      }
    }
    if (lastAdvanceAt && Date.now() - lastAdvanceAt < ADVANCE_LOCK_MS) {
      logPlayback('advance-debounce', { reason, src: readSrc(audio) })
      return false
    }
    const next = armed.url || armed.replay ? armed : arm(reason)
    if (next.replay) {
      lastAdvanceAt = Date.now()
      logPlayback(reason, { replay: true, src: readSrc(audio) })
      audio.currentTime = 0
      playHeld(readSrc(audio))
      return true
    }
    if (!next.url) {
      logPlayback('no-next', { reason, src: readSrc(audio) })
      return false
    }
    if (sameSrc(readSrc(audio), next.url) || lastAdvanceSrc === next.url) {
      return false
    }
    const from = readSrc(audio)
    guard.blockEnded(from)
    guard.hold(next.url)
    lastAdvanceSrc = next.url
    lastAdvanceAt = Date.now()
    logicalUuid = next.item?.uuid || logicalUuid
    logPlayback(reason, { from, url: next.url, uuid: logicalUuid })
    applyEndedAdvance(audio, next.url)
    present(next.item, reason)
    try {
      const q = (getPlayerState?.() || {}).queue || []
      const i = q.findIndex((item) => item.uuid === logicalUuid)
      const ids = q
        .slice(Math.max(i, 0) + 1, Math.max(i, 0) + 4)
        .map((item) => item.trackId)
        .filter(Boolean)
      if (ids.length) {
        decisionService.prefetchDecisions(ids)
      }
    } catch {
      // ignore
    }
    arm('post-advance')
    return true
  }

  const onEnded = (event) => {
    logPlayback('ended', { src: readSrc(audio), paused: audio.paused })
    advance('ended', event)
  }

  const onTimeUpdate = () => {
    const duration = Number(audio.duration)
    const currentTime = Number(audio.currentTime)
    arm('timeupdate', false)
    if (!Number.isFinite(duration) || duration <= 0) {
      return
    }
    const left = duration - currentTime
    if (left > 0 && left <= NEAR_END_SEC) {
      advance('near-end')
    }
  }

  const onError = () => {
    const err = audio.error
    logPlayback('error', {
      src: readSrc(audio),
      code: err && err.code,
      msg: err && err.message,
    })
  }

  const onPlaying = () => {
    logPlayback('playing', { src: readSrc(audio) })
    if (lastPresented) {
      present(lastPresented, 'playing')
      syncCurrent(lastPresented)
    }
    if (guard.held() && sameSrc(readSrc(audio), guard.held())) {
      lastAdvanceSrc = ''
      guard.release()
    }
  }

  const onVisibility = () => {
    if (!lastPresented) {
      return
    }
    present(lastPresented, 'visibility')
    syncCurrent(lastPresented)
  }

  const onPlay = () => {
    logPlayback('play', { src: readSrc(audio), paused: audio.paused })
  }

  const onPause = () => {
    logPlayback('pause', {
      src: readSrc(audio),
      paused: audio.paused,
      advancing: guard.isAdvancing(),
    })
  }

  const onWindowEnded = (event) => {
    if (event && event.target !== audio) {
      return
    }
    onEnded(event)
  }

  const onCanPlay = () => {
    if (guard.isAdvancing() && audio.paused) {
      logPlayback('canplay-replay', { src: readSrc(audio) })
      playHeld(readSrc(audio))
    }
  }

  guard.onExternalSrc(() => {
    lastPresented = null
    setNowPlayingOverride(null)
  })
  arm('bind')
  audio.addEventListener('ended', onEnded, { capture: true })
  audio.addEventListener('timeupdate', onTimeUpdate)
  audio.addEventListener('error', onError)
  audio.addEventListener('playing', onPlaying)
  audio.addEventListener('canplay', onCanPlay)
  audio.addEventListener('play', onPlay)
  audio.addEventListener('pause', onPause)
  if (typeof window !== 'undefined' && window.addEventListener) {
    window.addEventListener('ended', onWindowEnded, true)
  }
  if (typeof document !== 'undefined' && document.addEventListener) {
    document.addEventListener('visibilitychange', onVisibility)
  }
  return () => {
    audio.removeEventListener('ended', onEnded, { capture: true })
    audio.removeEventListener('timeupdate', onTimeUpdate)
    audio.removeEventListener('error', onError)
    audio.removeEventListener('playing', onPlaying)
    audio.removeEventListener('canplay', onCanPlay)
    audio.removeEventListener('play', onPlay)
    audio.removeEventListener('pause', onPause)
    if (typeof window !== 'undefined' && window.removeEventListener) {
      window.removeEventListener('ended', onWindowEnded, true)
    }
    if (typeof document !== 'undefined' && document.removeEventListener) {
      document.removeEventListener('visibilitychange', onVisibility)
    }
    guard.teardown()
  }
}

const absoluteUrl = (value) => {
  if (!value || typeof value !== 'string') {
    return ''
  }
  try {
    if (typeof window !== 'undefined' && window.location) {
      return new URL(value, window.location.href).href
    }
  } catch {
    // ignore
  }
  return value
}

export const setMediaSessionFromItem = (item, reason = 'meta') => {
  const MediaMeta =
    typeof window !== 'undefined' ? window.MediaMetadata : undefined
  if (
    typeof navigator === 'undefined' ||
    !('mediaSession' in navigator) ||
    typeof MediaMeta !== 'function' ||
    !item
  ) {
    return
  }
  const song = item.song || {}
  const title = song.title || item.name || ''
  const artist = song.artist || item.singer || ''
  const cover = absoluteUrl(item.cover || '')
  logPlayback('meta', { reason, title, artist, cover })
  try {
    navigator.mediaSession.metadata = new MediaMeta({
      title,
      artist,
      album: song.album || title,
      artwork: artworkList(cover),
    })
  } catch {
    // ignore
  }
}

const artworkList = (cover) => {
  if (!cover) {
    return []
  }
  return ['96x96', '128x128', '192x192', '256x256', '384x384', '512x512'].map(
    (sizes) => ({ src: cover, sizes, type: 'image/png' }),
  )
}

export const bindMediaSession = (audio, getPlayerState) => {
  const MediaMeta =
    typeof window !== 'undefined' ? window.MediaMetadata : undefined
  if (
    typeof navigator === 'undefined' ||
    !('mediaSession' in navigator) ||
    typeof MediaMeta !== 'function'
  ) {
    return () => {}
  }

  const state = getPlayerState?.() || {}
  const queue = state.queue || []
  const idx = queueIndex(state)
  const item = getNowPlayingOverride() || queue[idx] || state.current || {}
  setMediaSessionFromItem(
    {
      ...item,
      cover: item.cover || state.current?.cover || '',
    },
    'bind',
  )

  const onPlay = () => mediaPlay(audio)
  const onPause = () => mediaPause(audio)
  const onPrev = () => {
    if (audio && audio.currentTime > 3) {
      audio.currentTime = 0
      return
    }
    if (audio && typeof audio.playPrev === 'function') {
      audio.playPrev()
      return
    }
    const prev = pickPrevTrack(getPlayerState?.() || {})
    if (prev.url) {
      applyEndedAdvance(audio, prev.url)
    }
  }
  const onNext = () => {
    if (audio && typeof audio.playNext === 'function') {
      audio.playNext()
      return
    }
    const next = pickNextTrack(getPlayerState?.() || {})
    if (next.replay) {
      audio.currentTime = 0
      mediaPlay(audio)
      return
    }
    if (next.url) {
      applyEndedAdvance(audio, next.url)
    }
  }

  const actions = {
    play: onPlay,
    pause: onPause,
    previoustrack: onPrev,
    nexttrack: onNext,
  }
  Object.keys(actions).forEach((name) => {
    try {
      navigator.mediaSession.setActionHandler(name, actions[name])
    } catch {
      // ignore unsupported
    }
  })

  return () => {
    Object.keys(actions).forEach((name) => {
      try {
        navigator.mediaSession.setActionHandler(name, null)
      } catch {
        // ignore
      }
    })
  }
}
