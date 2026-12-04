import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import {
  syncStreamUrl,
  pickNextTrack,
  applyEndedAdvance,
  bindBackgroundAdvance,
  bindMediaSession,
} from './backgroundPlayback'

const queue = [
  {
    uuid: 'a',
    trackId: 's1',
    name: 'One',
    singer: 'A',
    cover: '/one.jpg',
    musicSrc: 'https://example/stream/s1',
    song: { title: 'One', artist: 'A' },
  },
  {
    uuid: 'b',
    trackId: 's2',
    name: 'Two',
    singer: 'B',
    cover: '/two.jpg',
    musicSrc: 'https://example/stream/s2',
    song: { title: 'Two', artist: 'B' },
  },
  {
    uuid: 'c',
    trackId: 's3',
    name: 'Three',
    singer: 'C',
    cover: '/three.jpg',
    musicSrc: 'https://example/stream/s3',
    song: { title: 'Three', artist: 'C' },
  },
]

const stateAt = (uuid, extra = {}) => ({
  queue,
  current: queue.find((item) => item.uuid === uuid),
  savedPlayIndex: queue.findIndex((item) => item.uuid === uuid),
  ...extra,
})

const fakeAudio = (src = queue[0].musicSrc) => {
  const listeners = {}
  const audio = {
    src,
    currentSrc: src,
    paused: false,
    currentTime: 12,
    duration: 180,
    play: vi.fn(() => {
      audio.paused = false
      return undefined
    }),
    pause: vi.fn(() => {
      audio.paused = true
    }),
    load: vi.fn(),
    addEventListener: vi.fn((name, fn) => {
      listeners[name] = listeners[name] || []
      listeners[name].push(fn)
    }),
    removeEventListener: vi.fn((name, fn) => {
      listeners[name] = (listeners[name] || []).filter((h) => h !== fn)
    }),
    emit(name, event) {
      ;(listeners[name] || []).forEach((h) => h(event || { type: name }))
    },
  }
  return audio
}

describe('syncStreamUrl', () => {
  it('uses a string musicSrc as-is', () => {
    expect(syncStreamUrl({ musicSrc: 'https://cdn/a.mp3' })).toBe(
      'https://cdn/a.mp3',
    )
  })

  it('resolves a function musicSrc from the transcode cache without awaiting', () => {
    const url = syncStreamUrl(
      { musicSrc: () => Promise.resolve('nope'), trackId: 's2' },
      {
        getCachedDecision: (id) =>
          id === 's2' ? { transcodeParams: 'tok' } : null,
        buildStreamUrl: (id, tok) => `https://t/${id}?p=${tok}`,
        streamUrl: (id) => `https://raw/${id}`,
      },
    )
    expect(url).toBe('https://t/s2?p=tok')
  })

  it('falls back to the sync subsonic stream URL when the cache is cold', () => {
    const url = syncStreamUrl(
      { musicSrc: () => Promise.resolve('nope'), trackId: 's9' },
      {
        getCachedDecision: () => null,
        streamUrl: (id) => `https://raw/${id}`,
      },
    )
    expect(url).toBe('https://raw/s9')
  })
})

describe('pickNextTrack', () => {
  it('picks the next queue item in order', () => {
    const next = pickNextTrack(stateAt('a'))
    expect(next.item.uuid).toBe('b')
    expect(next.url).toBe('https://example/stream/s2')
    expect(next.replay).toBe(false)
  })

  it('stops at the end of the queue in order mode', () => {
    expect(pickNextTrack(stateAt('c', { mode: 'order' }))).toMatchObject({
      item: null,
      url: '',
      replay: false,
    })
  })

  it('wraps in orderLoop', () => {
    const next = pickNextTrack(stateAt('c', { mode: 'orderLoop' }))
    expect(next.item.uuid).toBe('a')
    expect(next.url).toBe('https://example/stream/s1')
  })

  it('replays the same track in singleLoop without changing src', () => {
    const next = pickNextTrack(stateAt('b', { mode: 'singleLoop' }))
    expect(next.replay).toBe(true)
    expect(next.item.uuid).toBe('b')
  })
})

describe('applyEndedAdvance', () => {
  it('sets src on the same element and calls play in the same turn', () => {
    const audio = fakeAudio()
    const created = []
    const Original = window.Audio
    window.Audio = class {
      constructor() {
        created.push(this)
      }
    }

    const ok = applyEndedAdvance(audio, 'https://example/stream/s2')

    expect(ok).toBe(true)
    expect(audio.src).toBe('https://example/stream/s2')
    expect(audio.play).toHaveBeenCalledTimes(1)
    expect(created).toHaveLength(0)
    window.Audio = Original
  })

  it('does not use timers or rAF to start the next track', () => {
    const audio = fakeAudio()
    const raf = vi.spyOn(window, 'requestAnimationFrame')
    const timeout = vi.spyOn(window, 'setTimeout')
    applyEndedAdvance(audio, 'https://example/stream/s2')
    expect(audio.play).toHaveBeenCalledTimes(1)
    expect(raf).not.toHaveBeenCalled()
    expect(timeout).not.toHaveBeenCalled()
    raf.mockRestore()
    timeout.mockRestore()
  })
})

describe('bindBackgroundAdvance', () => {
  it('on ended, swaps src of the same element and plays before any timeout', () => {
    const audio = fakeAudio()
    const stop = bindBackgroundAdvance(audio, () => stateAt('a'))
    const endedHandler = audio.addEventListener.mock.calls.find(
      (call) => call[0] === 'ended',
    )
    expect(endedHandler).toBeTruthy()
    expect(endedHandler[2]).toEqual({ capture: true })

    audio.emit('ended')
    expect(audio.src).toBe('https://example/stream/s2')
    expect(audio.play).toHaveBeenCalledTimes(1)
    stop()
  })

  it('replays the current src in singleLoop', () => {
    const audio = fakeAudio(queue[1].musicSrc)
    audio.currentTime = 90
    const stop = bindBackgroundAdvance(audio, () =>
      stateAt('b', { mode: 'singleLoop' }),
    )
    audio.emit('ended')
    expect(audio.src).toBe(queue[1].musicSrc)
    expect(audio.currentTime).toBe(0)
    expect(audio.play).toHaveBeenCalled()
    stop()
  })

  it('stops React from writing the ended src back onto the element', () => {
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined)
    const el = document.createElement('audio')
    el.src = 'https://example/stream/s1'

    const stop = bindBackgroundAdvance(el, () => stateAt('a'))
    el.dispatchEvent(new Event('ended'))
    expect(el.src).toContain('s2')

    el.src = 'https://example/stream/s1'
    expect(el.src).toContain('s2')
    el.src = 'https://example/stream/s3'
    expect(el.src).toContain('s3')
    el.src = 'https://example/stream/s1'
    expect(el.src).toContain('s1')
    stop()
  })
})

describe('bindMediaSession', () => {
  let handlers

  beforeEach(() => {
    handlers = {}
    navigator.mediaSession = {
      metadata: null,
      setActionHandler: vi.fn((name, fn) => {
        handlers[name] = fn
      }),
    }
    window.MediaMetadata = class {
      constructor(init) {
        Object.assign(this, init)
      }
    }
  })

  afterEach(() => {
    delete navigator.mediaSession
    delete window.MediaMetadata
  })

  it('sets title, artist, artwork and wires play/pause/prev/next', () => {
    const audio = fakeAudio()
    const stop = bindMediaSession(audio, () => stateAt('b'))
    expect(navigator.mediaSession.metadata.title).toBe('Two')
    expect(navigator.mediaSession.metadata.artist).toBe('B')
    expect(navigator.mediaSession.metadata.artwork[0].src).toContain('two.jpg')
    expect(handlers.play).toBeTypeOf('function')
    expect(handlers.pause).toBeTypeOf('function')
    expect(handlers.previoustrack).toBeTypeOf('function')
    expect(handlers.nexttrack).toBeTypeOf('function')

    handlers.pause()
    expect(audio.pause).toHaveBeenCalled()
    audio.paused = true
    handlers.play()
    expect(audio.play).toHaveBeenCalled()
    stop()
  })
})
