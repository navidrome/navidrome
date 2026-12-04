import { decisionService } from '../transcode'
import subsonic from '../subsonic'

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

export const applyEndedAdvance = (audio, nextUrl) => {
  if (!audio || !nextUrl) {
    return false
  }
  audio.src = nextUrl
  mediaPlay(audio)
  return true
}

const installSrcGuard = (audio) => {
  let endedSrc = ''
  let heldUrl = ''
  const proto = Object.getOwnPropertyDescriptor(
    HTMLMediaElement.prototype,
    'src',
  )
  const canGuard =
    proto &&
    typeof HTMLMediaElement !== 'undefined' &&
    audio instanceof HTMLMediaElement

  if (canGuard) {
    Object.defineProperty(audio, 'src', {
      configurable: true,
      enumerable: true,
      get() {
        return proto.get.call(audio)
      },
      set(value) {
        if (endedSrc && sameSrc(value, endedSrc)) {
          return
        }
        const alreadyHeld = !!(heldUrl && sameSrc(readSrc(audio), heldUrl))
        proto.set.call(audio, value)
        if (alreadyHeld && heldUrl && sameSrc(value, heldUrl)) {
          endedSrc = ''
        }
        if (heldUrl && !sameSrc(value, heldUrl)) {
          heldUrl = ''
          endedSrc = ''
        }
      },
    })
  }

  const nativeLoad =
    typeof audio.load === 'function' ? audio.load.bind(audio) : null
  if (nativeLoad) {
    audio.load = function guardedLoad() {
      if (heldUrl && sameSrc(readSrc(audio), heldUrl)) {
        return
      }
      return nativeLoad()
    }
  }

  return {
    blockEnded(url) {
      endedSrc = url || ''
    },
    hold(url) {
      heldUrl = url || ''
    },
    teardown() {
      if (canGuard) {
        delete audio.src
      }
      if (nativeLoad) {
        delete audio.load
      }
    },
  }
}

export const bindBackgroundAdvance = (audio, getPlayerState, deps) => {
  if (!audio || typeof audio.addEventListener !== 'function') {
    return () => {}
  }
  const resolve = deps || defaultDeps()
  const guard = installSrcGuard(audio)
  try {
    audio.playsInline = true
    audio.setAttribute?.('playsinline', '')
  } catch {
    // ignore
  }

  const onEnded = () => {
    const next = pickNextTrack(getPlayerState?.() || {}, resolve)
    if (next.replay) {
      audio.currentTime = 0
      mediaPlay(audio)
      return
    }
    if (!next.url) {
      return
    }
    guard.blockEnded(readSrc(audio))
    guard.hold(next.url)
    applyEndedAdvance(audio, next.url)
  }

  audio.addEventListener('ended', onEnded, { capture: true })
  return () => {
    audio.removeEventListener('ended', onEnded, { capture: true })
    guard.teardown()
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
  const item = queue[idx] || state.current || {}
  const song = item.song || {}
  const title = song.title || item.name || ''
  const artist = song.artist || item.singer || ''
  const cover = item.cover || state.current?.cover || ''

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
