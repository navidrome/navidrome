import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import {
  logPlayback,
  readPlaybackLog,
  clearPlaybackLog,
  isDebugView,
  paintPlaybackDebug,
} from './playbackDebug'

describe('playbackDebug', () => {
  beforeEach(() => {
    localStorage.clear()
    window.history.replaceState({}, '', '/')
    document.body.innerHTML = ''
  })

  afterEach(() => {
    clearPlaybackLog()
    document.body.innerHTML = ''
  })

  it('keeps a ring buffer and strips query strings from urls', () => {
    logPlayback('ended', { src: 'https://host/rest/stream?id=1&t=secret' })
    logPlayback('play', { src: 'https://host/rest/stream?id=2&t=secret' })
    const log = readPlaybackLog()
    expect(log).toHaveLength(2)
    expect(log[0].e).toBe('ended')
    expect(log[0].src).toContain('/rest/stream')
    expect(log[0].src).not.toContain('secret')
    expect(log[1].e).toBe('play')
  })

  it('drops oldest entries when over the cap', () => {
    for (let i = 0; i < 90; i++) {
      logPlayback('n', { i })
    }
    const log = readPlaybackLog()
    expect(log.length).toBeLessThanOrEqual(80)
    expect(log[0].i).toBeGreaterThan(0)
    expect(log[log.length - 1].i).toBe(89)
  })

  it('isDebugView is on for ?nddebug=1', () => {
    expect(isDebugView()).toBe(false)
    window.history.replaceState({}, '', '/?nddebug=1')
    expect(isDebugView()).toBe(true)
  })

  it('isDebugView turns off for ?nddebug=0', () => {
    window.history.replaceState({}, '', '/?nddebug=1')
    expect(isDebugView()).toBe(true)
    window.history.replaceState({}, '', '/?nddebug=0')
    expect(isDebugView()).toBe(false)
  })

  it('paints a log overlay when debug view is on', () => {
    window.history.replaceState({}, '', '/?nddebug=1')
    logPlayback('ended', { src: 'https://x/stream' })
    paintPlaybackDebug()
    const el = document.getElementById('nd-playback-debug')
    expect(el).toBeTruthy()
    expect(el.hidden).toBe(false)
    expect(el.textContent).toContain('ended')
  })
})
