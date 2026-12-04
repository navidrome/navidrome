import { shouldUseSimpleMobile } from './simpleMobile'

const DEFAULT_LABELS = {
  play: 'Play',
  pause: 'Pause',
  prev: 'Previous track',
  next: 'Next track',
  shuffle: 'Play random songs',
  full: 'Open full version',
  hint: 'Nothing playing',
  shuffleHint: 'Shuffle to start',
}

let nowPlayingOverride = null

export const setNowPlayingOverride = (item) => {
  nowPlayingOverride = item || null
  return nowPlayingOverride
}

export const getNowPlayingOverride = () => nowPlayingOverride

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

export const playerSnapshot = (playerState, audio) => {
  const queue = playerState?.queue || []
  const current = nowPlayingOverride || playerState?.current || {}
  const idx = queueIndex({ ...playerState, current })
  const queued = queue[idx] || queue[0] || {}
  const song = current.song || queued.song || {}
  const title = song.title || current.name || queued.name || ''
  const artist = song.artist || current.singer || queued.singer || ''
  const cover = current.cover || queued.cover || ''
  const hasTrack = queue.length > 0 || Boolean(title)
  const playing = !!(audio && audio.paused === false)
  const canPrev = hasTrack && idx > 0
  const canNext = hasTrack && idx < queue.length - 1
  const elapsedRaw = Number(audio?.currentTime)
  const fromAudio = Number(audio?.duration)
  const fromSong = Number(song.duration)
  const duration =
    Number.isFinite(fromAudio) && fromAudio > 0
      ? fromAudio
      : Number.isFinite(fromSong) && fromSong > 0
        ? fromSong
        : 0
  return {
    title,
    artist,
    cover,
    hasTrack,
    playing,
    canPrev,
    canNext,
    elapsed: Number.isFinite(elapsedRaw) && elapsedRaw > 0 ? elapsedRaw : 0,
    duration,
  }
}

export const formatClock = (sec) => {
  const s = Math.max(0, Math.floor(Number(sec) || 0))
  const m = Math.floor(s / 60)
  const r = s % 60
  return `${m}:${r.toString().padStart(2, '0')}`
}

export const paintSimpleProgress = (
  { elapsed = 0, duration = 0 } = {},
  doc = document,
) => {
  if (typeof doc === 'undefined' || !doc.getElementById) {
    return
  }
  const fillEl = doc.getElementById('nd-static-progress-fill')
  const elapsedEl = doc.getElementById('nd-static-elapsed')
  const remainingEl = doc.getElementById('nd-static-remaining')
  const ratio = duration > 0 ? Math.min(1, Math.max(0, elapsed / duration)) : 0
  if (fillEl) {
    fillEl.style.width = `${Math.round(ratio * 1000) / 10}%`
  }
  if (elapsedEl) {
    elapsedEl.textContent = formatClock(elapsed)
  }
  if (remainingEl) {
    remainingEl.textContent = `-${formatClock(Math.max(0, duration - elapsed))}`
  }
}

export const paintSimpleShell = (state, doc = document) => {
  if (typeof doc === 'undefined' || !doc.getElementById) {
    return
  }
  const shell = doc.getElementById('nd-static-simple')
  if (!shell) {
    return
  }

  const {
    title = '',
    artist = '',
    cover = '',
    hasTrack = false,
    playing = false,
    canPrev = false,
    canNext = false,
    elapsed = 0,
    duration = 0,
    labels = {},
  } = state || {}
  const text = { ...DEFAULT_LABELS, ...labels }

  shell.dataset.hasTrack = hasTrack ? '1' : '0'
  shell.dataset.playing = playing ? '1' : '0'
  if (hasTrack) {
    shell.dataset.shuffleBusy = '0'
  }

  const titleEl = doc.getElementById('nd-static-title')
  const artistEl = doc.getElementById('nd-static-artist')
  const coverEl = doc.getElementById('nd-static-cover')
  const playBtn = doc.getElementById('nd-static-play')
  const prevBtn = doc.getElementById('nd-static-prev')
  const nextBtn = doc.getElementById('nd-static-next')
  const shuffleBtn = doc.getElementById('nd-static-shuffle')
  const fullBtn = doc.getElementById('nd-static-full')
  const hintEl = doc.getElementById('nd-static-hint')
  const hintSubEl = doc.getElementById('nd-static-hint-sub')

  if (titleEl) {
    titleEl.textContent = title
  }
  if (artistEl) {
    artistEl.textContent = artist
  }

  if (coverEl) {
    if (cover) {
      coverEl.alt = title
      if (coverEl.getAttribute('src') !== cover) {
        coverEl.hidden = false
        coverEl.src = cover
      }
    } else {
      coverEl.removeAttribute('src')
      coverEl.alt = ''
      coverEl.hidden = true
    }
  }

  if (playBtn) {
    const playLabel = playing ? text.pause : text.play
    playBtn.setAttribute('aria-label', playLabel)
    playBtn.setAttribute('aria-pressed', playing ? 'true' : 'false')
    playBtn.disabled = !hasTrack
  }
  if (prevBtn) {
    prevBtn.setAttribute('aria-label', text.prev)
    prevBtn.disabled = !canPrev
  }
  if (nextBtn) {
    nextBtn.setAttribute('aria-label', text.next)
    nextBtn.disabled = !canNext
  }

  paintSimpleProgress({ elapsed, duration }, doc)

  if (shuffleBtn) {
    const labelEl = doc.getElementById('nd-static-shuffle-label')
    if (labelEl) {
      labelEl.textContent = text.shuffle
    } else {
      shuffleBtn.textContent = text.shuffle
    }
  }
  if (fullBtn) {
    fullBtn.textContent = text.full
  }
  if (hintEl) {
    hintEl.textContent = text.hint
  }
  if (hintSubEl) {
    hintSubEl.textContent = text.shuffleHint
  }
}

export const paintNowPlayingFromItem = (
  item,
  audio,
  playerState,
  doc = document,
) => {
  if (!item) {
    return
  }
  setNowPlayingOverride(item)
  const snap = playerSnapshot(
    { ...(playerState || {}), current: item, queue: playerState?.queue || [] },
    audio,
  )
  paintSimpleShell({ ...snap, hasTrack: true }, doc)
}

export const callPlayRandom = () => {
  if (
    typeof window !== 'undefined' &&
    typeof window.__ndPlayRandom === 'function'
  ) {
    window.__ndPlayRandom()
    return true
  }
  return false
}

const callPlayerMethod = (name) => {
  if (
    typeof window !== 'undefined' &&
    window.__ndPlayer &&
    typeof window.__ndPlayer[name] === 'function'
  ) {
    window.__ndPlayer[name]()
    return true
  }
  return false
}

export const callPlayerToggle = () => callPlayerMethod('toggle')
export const callPlayerPlay = () => callPlayerMethod('play')
export const callPlayerPause = () => callPlayerMethod('pause')
export const callPlayerPrev = () => callPlayerMethod('prev')
export const callPlayerNext = () => callPlayerMethod('next')

// Resume/pause the actual media element. jinke's togglePlay() goes through
// loadAndPlayAudio(), which reloads from the player's playId and can start
// a different queue item after pause (Redux playIndex is cleared on CURRENT).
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

export const bindSimpleMobilePlayer = (audio) => {
  if (typeof window === 'undefined') {
    return
  }
  window.__ndPlayer = {
    getState: () => ({
      paused: !audio || audio.paused !== false,
    }),
    play: () => mediaPlay(audio),
    pause: () => mediaPause(audio),
    toggle: () => {
      if (!audio) {
        return
      }
      if (audio.paused) {
        return mediaPlay(audio)
      }
      mediaPause(audio)
    },
    prev: () => {
      if (audio && typeof audio.playPrev === 'function') {
        audio.playPrev()
      }
    },
    next: () => {
      if (audio && typeof audio.playNext === 'function') {
        audio.playNext()
      }
    },
  }
}

export const unbindSimpleMobilePlayer = () => {
  if (typeof window === 'undefined') {
    return
  }
  delete window.__ndPlayer
}

export const syncSimpleMobilePlayer = ({
  playerState,
  audio,
  labels,
  unbindOnCleanup = true,
} = {}) => {
  if (!shouldUseSimpleMobile()) {
    return () => {}
  }
  bindSimpleMobilePlayer(audio)
  bindShellPressFeedback()
  const paint = () =>
    paintSimpleShell({ ...playerSnapshot(playerState, audio), labels })
  paint()
  if (!audio || typeof audio.addEventListener !== 'function') {
    return () => {
      if (unbindOnCleanup) {
        unbindSimpleMobilePlayer()
      }
    }
  }
  const paintProgress = () =>
    paintSimpleProgress({
      elapsed: audio.currentTime,
      duration: audio.duration,
    })
  audio.addEventListener('play', paint)
  audio.addEventListener('pause', paint)
  audio.addEventListener('ended', paint)
  audio.addEventListener('timeupdate', paintProgress)
  return () => {
    audio.removeEventListener('play', paint)
    audio.removeEventListener('pause', paint)
    audio.removeEventListener('ended', paint)
    audio.removeEventListener('timeupdate', paintProgress)
    if (unbindOnCleanup) {
      unbindSimpleMobilePlayer()
    }
  }
}

const vibratePress = () => {
  try {
    if (typeof navigator !== 'undefined' && navigator.vibrate) {
      navigator.vibrate(12)
    }
  } catch {
    // iOS: no-op
  }
}

export const bindShellPressFeedback = (doc = document) => {
  const shell = doc.getElementById('nd-static-simple')
  if (!shell || shell.dataset.pressBound === '1') {
    return () => {}
  }
  shell.dataset.pressBound = '1'

  const press = (btn) => {
    if (!btn || btn.disabled) {
      return
    }
    btn.classList.add('nd-pressed')
    vibratePress()
    if (btn.id === 'nd-static-play') {
      shell.dataset.playing = shell.dataset.playing === '1' ? '0' : '1'
    }
    if (btn.id === 'nd-static-shuffle') {
      shell.dataset.shuffleBusy = '1'
    }
  }

  const release = (btn) => {
    if (btn) {
      btn.classList.remove('nd-pressed')
      return
    }
    shell.querySelectorAll('.nd-pressed').forEach((el) => {
      el.classList.remove('nd-pressed')
    })
  }

  const onPointerDown = (e) => {
    const btn = e.target.closest?.('button')
    if (!btn || !shell.contains(btn)) {
      return
    }
    press(btn)
  }
  const onPointerUp = (e) => {
    const btn = e.target.closest?.('button')
    release(btn)
  }

  shell.addEventListener('pointerdown', onPointerDown)
  shell.addEventListener('pointerup', onPointerUp)
  shell.addEventListener('pointercancel', onPointerUp)
  return () => {
    shell.removeEventListener('pointerdown', onPointerDown)
    shell.removeEventListener('pointerup', onPointerUp)
    shell.removeEventListener('pointercancel', onPointerUp)
    delete shell.dataset.pressBound
  }
}
