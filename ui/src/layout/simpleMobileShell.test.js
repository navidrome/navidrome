import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { SIMPLE_MOBILE_KEY } from './simpleMobile'
import {
  playerSnapshot,
  paintSimpleShell,
  paintNowPlayingFromItem,
  setNowPlayingOverride,
  bindSimpleMobilePlayer,
  unbindSimpleMobilePlayer,
  bindShellPressFeedback,
  callPlayerToggle,
  callPlayerPlay,
  callPlayerPause,
  callPlayerPrev,
  callPlayerNext,
  callPlayRandom,
  syncSimpleMobilePlayer,
  formatClock,
} from './simpleMobileShell'

const mountShell = () => {
  document.body.innerHTML = `
    <div id="nd-static-simple" data-has-track="0" data-playing="0">
      <button type="button" id="nd-static-full">Open full version</button>
      <img id="nd-static-cover" alt="" hidden />
      <div id="nd-static-title"></div>
      <div id="nd-static-artist"></div>
      <div id="nd-static-progress-fill"></div>
      <span id="nd-static-elapsed"></span>
      <span id="nd-static-remaining"></span>
      <p id="nd-static-hint">Nothing playing</p>
      <p id="nd-static-hint-sub">Shuffle to start</p>
      <button type="button" id="nd-static-prev" aria-label="Previous track"></button>
      <button type="button" id="nd-static-play" aria-label="Play"></button>
      <button type="button" id="nd-static-next" aria-label="Next track"></button>
      <button type="button" id="nd-static-shuffle">
        <span id="nd-static-shuffle-label">Play random songs</span>
      </button>
    </div>
  `
}

describe('simpleMobileShell', () => {
  beforeEach(() => {
    localStorage.clear()
    unbindSimpleMobilePlayer()
    setNowPlayingOverride(null)
    delete window.__ndPlayRandom
    document.body.innerHTML = ''
  })

  afterEach(() => {
    unbindSimpleMobilePlayer()
    delete window.__ndPlayRandom
    document.body.innerHTML = ''
  })

  it('reads now-playing fields from current song', () => {
    expect(
      playerSnapshot(
        {
          current: {
            name: 'Fallback',
            singer: 'Also fallback',
            cover: 'https://example/cover.jpg',
            song: { title: 'Helplessness Blues', artist: 'Fleet Foxes' },
          },
          queue: [{ name: 'Queued' }],
          savedPlayIndex: 0,
        },
        { paused: false },
      ),
    ).toEqual({
      title: 'Helplessness Blues',
      artist: 'Fleet Foxes',
      cover: 'https://example/cover.jpg',
      hasTrack: true,
      playing: true,
      canPrev: false,
      canNext: false,
      elapsed: 0,
      duration: 0,
    })
  })

  it('falls back to the queued track after a reload (current is not persisted)', () => {
    expect(
      playerSnapshot(
        {
          current: {},
          savedPlayIndex: 1,
          queue: [
            { name: 'First', singer: 'A', cover: '/a.jpg' },
            {
              name: 'Second',
              singer: 'B',
              cover: '/b.jpg',
              song: { title: 'Second', artist: 'B' },
            },
          ],
        },
        { paused: true },
      ),
    ).toMatchObject({
      title: 'Second',
      artist: 'B',
      cover: '/b.jpg',
      hasTrack: true,
      playing: false,
      canPrev: true,
      canNext: false,
    })
  })

  it('enables prev/next from the current queue position', () => {
    const queue = [
      { uuid: 'a', name: 'First' },
      { uuid: 'b', name: 'Second' },
      { uuid: 'c', name: 'Third' },
    ]
    expect(
      playerSnapshot(
        { current: { uuid: 'b' }, queue, savedPlayIndex: 1 },
        { paused: true },
      ),
    ).toMatchObject({ canPrev: true, canNext: true })
    expect(
      playerSnapshot(
        { current: { uuid: 'a' }, queue, savedPlayIndex: 0 },
        { paused: true },
      ),
    ).toMatchObject({ canPrev: false, canNext: true })
    expect(
      playerSnapshot(
        { current: { uuid: 'c' }, queue, savedPlayIndex: 2 },
        { paused: true },
      ),
    ).toMatchObject({ canPrev: true, canNext: false })
  })

  it('is empty when the queue and current track are missing', () => {
    expect(playerSnapshot({ queue: [], current: {} }, null)).toEqual({
      title: '',
      artist: '',
      cover: '',
      hasTrack: false,
      playing: false,
      canPrev: false,
      canNext: false,
      elapsed: 0,
      duration: 0,
    })
  })

  it('paints now-playing from a queue item onto the static shell', () => {
    mountShell()
    paintNowPlayingFromItem(
      {
        name: 'Two',
        singer: 'B',
        cover: '/two.jpg',
        song: { title: 'Two', artist: 'B' },
      },
      { paused: false, currentTime: 1, duration: 80 },
    )
    expect(document.getElementById('nd-static-title').textContent).toBe('Two')
    expect(document.getElementById('nd-static-artist').textContent).toBe('B')
    expect(document.getElementById('nd-static-cover').getAttribute('src')).toBe(
      '/two.jpg',
    )
    expect(document.getElementById('nd-static-simple').dataset.hasTrack).toBe(
      '1',
    )
  })

  it('keeps an override track in playerSnapshot until Redux catches up', () => {
    setNowPlayingOverride({
      uuid: 'b',
      name: 'Two',
      singer: 'B',
      cover: '/two.jpg',
      song: { title: 'Two', artist: 'B' },
    })
    expect(
      playerSnapshot(
        {
          current: {
            uuid: 'a',
            name: 'One',
            singer: 'A',
            cover: '/one.jpg',
            song: { title: 'One', artist: 'A' },
          },
          queue: [
            { uuid: 'a', name: 'One' },
            { uuid: 'b', name: 'Two' },
          ],
          savedPlayIndex: 0,
        },
        { paused: false },
      ),
    ).toMatchObject({
      title: 'Two',
      artist: 'B',
      cover: '/two.jpg',
    })
  })

  it('paints title, artist, cover, and play/pause into the static shell', () => {
    mountShell()
    paintSimpleShell({
      title: 'Helplessness Blues',
      artist: 'Fleet Foxes',
      cover: 'https://example/cover.jpg',
      hasTrack: true,
      playing: true,
      labels: { pause: 'Pause', play: 'Play' },
    })
    const shell = document.getElementById('nd-static-simple')
    expect(shell.dataset.hasTrack).toBe('1')
    expect(shell.dataset.playing).toBe('1')
    expect(document.getElementById('nd-static-title').textContent).toBe(
      'Helplessness Blues',
    )
    expect(document.getElementById('nd-static-artist').textContent).toBe(
      'Fleet Foxes',
    )
    expect(document.getElementById('nd-static-cover').src).toContain(
      'https://example/cover.jpg',
    )
    expect(document.getElementById('nd-static-cover').hidden).toBe(false)
    const play = document.getElementById('nd-static-play')
    expect(play.getAttribute('aria-label')).toBe('Pause')
    expect(play.getAttribute('aria-pressed')).toBe('true')
    expect(play.disabled).toBe(false)
    const prev = document.getElementById('nd-static-prev')
    const next = document.getElementById('nd-static-next')
    expect(prev.disabled).toBe(true)
    expect(next.disabled).toBe(true)

    paintSimpleShell({
      title: 'Helplessness Blues',
      artist: 'Fleet Foxes',
      cover: 'https://example/cover.jpg',
      hasTrack: true,
      playing: true,
      canPrev: true,
      canNext: true,
      labels: { prev: 'Previous track', next: 'Next track' },
    })
    expect(prev.disabled).toBe(false)
    expect(next.disabled).toBe(false)
    expect(prev.getAttribute('aria-label')).toBe('Previous track')
    expect(next.getAttribute('aria-label')).toBe('Next track')

    paintSimpleShell({
      title: 'Helplessness Blues',
      artist: 'Fleet Foxes',
      cover: 'https://example/cover.jpg',
      hasTrack: true,
      playing: false,
      labels: { pause: 'Pause', play: 'Play' },
    })
    expect(shell.dataset.playing).toBe('0')
    expect(play.getAttribute('aria-label')).toBe('Play')
    expect(play.getAttribute('aria-pressed')).toBe('false')
  })

  it('hides cover and disables play in the empty state', () => {
    mountShell()
    paintSimpleShell({
      hasTrack: false,
      playing: false,
      labels: {
        hint: 'Nothing playing',
        shuffleHint: 'Shuffle to start',
        shuffle: 'Play random songs',
      },
    })
    const shell = document.getElementById('nd-static-simple')
    expect(shell.dataset.hasTrack).toBe('0')
    expect(document.getElementById('nd-static-cover').hidden).toBe(true)
    expect(document.getElementById('nd-static-play').disabled).toBe(true)
    expect(document.getElementById('nd-static-prev').disabled).toBe(true)
    expect(document.getElementById('nd-static-next').disabled).toBe(true)
    expect(document.getElementById('nd-static-hint').textContent).toBe(
      'Nothing playing',
    )
    expect(document.getElementById('nd-static-hint-sub').textContent).toBe(
      'Shuffle to start',
    )
  })

  it('toggles the bound audio instance and reports via callPlayerToggle', () => {
    const audio = {
      paused: true,
      togglePlay: vi.fn(),
      play: vi.fn(),
      pause: vi.fn(),
    }
    bindSimpleMobilePlayer(audio)
    expect(callPlayerToggle()).toBe(true)
    expect(audio.play).toHaveBeenCalledTimes(1)
    expect(audio.togglePlay).not.toHaveBeenCalled()
    audio.paused = false
    expect(callPlayerToggle()).toBe(true)
    expect(audio.pause).toHaveBeenCalled()
    expect(audio.togglePlay).not.toHaveBeenCalled()
  })

  it('resumes the paused track and never starts a new shuffle', () => {
    const audio = {
      paused: true,
      currentSrc: 'https://example/stream/track-a',
      play: vi.fn(),
      pause: vi.fn(),
      togglePlay: vi.fn(),
    }
    window.__ndPlayRandom = vi.fn()
    bindSimpleMobilePlayer(audio)

    expect(callPlayerPlay()).toBe(true)
    expect(audio.play).toHaveBeenCalledTimes(1)
    expect(audio.togglePlay).not.toHaveBeenCalled()
    expect(window.__ndPlayRandom).not.toHaveBeenCalled()

    audio.paused = false
    expect(callPlayerPause()).toBe(true)
    expect(audio.pause).toHaveBeenCalledTimes(1)
    expect(window.__ndPlayRandom).not.toHaveBeenCalled()

    audio.paused = true
    expect(callPlayerToggle()).toBe(true)
    expect(audio.play).toHaveBeenCalledTimes(2)
    expect(window.__ndPlayRandom).not.toHaveBeenCalled()
  })

  it('skips tracks through the bound audio instance', () => {
    const audio = {
      paused: false,
      playPrev: vi.fn(),
      playNext: vi.fn(),
    }
    bindSimpleMobilePlayer(audio)
    expect(callPlayerPrev()).toBe(true)
    expect(audio.playPrev).toHaveBeenCalledTimes(1)
    expect(callPlayerNext()).toBe(true)
    expect(audio.playNext).toHaveBeenCalledTimes(1)
    audio.playPrev = undefined
    audio.playNext = undefined
    expect(callPlayerPrev()).toBe(true)
    expect(callPlayerNext()).toBe(true)
  })

  it('callPlayRandom hits the shuffle bridge when present', () => {
    expect(callPlayRandom()).toBe(false)
    window.__ndPlayRandom = vi.fn()
    expect(callPlayRandom()).toBe(true)
    expect(window.__ndPlayRandom).toHaveBeenCalled()
  })

  it('syncs and listens for play/pause only when simple mode is on', () => {
    mountShell()
    const audio = {
      paused: true,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }
    const off = syncSimpleMobilePlayer({
      playerState: { queue: [], current: {} },
      audio,
    })
    expect(audio.addEventListener).not.toHaveBeenCalled()
    off()

    localStorage.setItem(SIMPLE_MOBILE_KEY, '1')
    const audio2 = {
      paused: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }
    const stop = syncSimpleMobilePlayer({
      playerState: {
        current: { song: { title: 'Go', artist: 'Artist' }, cover: '' },
        queue: [{ name: 'Go' }],
      },
      audio: audio2,
      labels: { pause: 'Pause' },
    })
    expect(window.__ndPlayer).toBeTruthy()
    expect(document.getElementById('nd-static-title').textContent).toBe('Go')
    expect(
      document.getElementById('nd-static-play').getAttribute('aria-label'),
    ).toBe('Pause')
    expect(audio2.addEventListener).toHaveBeenCalledWith(
      'play',
      expect.any(Function),
    )
    stop()
    expect(audio2.removeEventListener).toHaveBeenCalled()
    expect(window.__ndPlayer).toBeUndefined()
  })

  it('keeps the play bridge across a pause-state resync', () => {
    mountShell()
    localStorage.setItem(SIMPLE_MOBILE_KEY, '1')
    const audio = {
      paused: false,
      play: vi.fn(),
      pause: vi.fn(),
      togglePlay: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }
    const track = {
      current: { song: { title: 'Helplessness Blues', artist: 'Fleet Foxes' } },
      queue: [{ name: 'Helplessness Blues', uuid: 'a' }],
      savedPlayIndex: 0,
    }
    const stopPlay = syncSimpleMobilePlayer({
      playerState: track,
      audio,
      unbindOnCleanup: false,
      labels: { pause: 'Pause', play: 'Play' },
    })
    const playerWhilePlaying = window.__ndPlayer
    expect(playerWhilePlaying).toBeTruthy()

    audio.paused = true
    const stopPause = syncSimpleMobilePlayer({
      playerState: track,
      audio,
      unbindOnCleanup: false,
      labels: { pause: 'Pause', play: 'Play' },
    })
    expect(window.__ndPlayer).toBeTruthy()
    expect(typeof window.__ndPlayer.play).toBe('function')

    window.__ndPlayRandom = vi.fn()
    expect(window.__ndPlayer.play()).toBeUndefined()
    expect(audio.play).toHaveBeenCalled()
    expect(audio.togglePlay).not.toHaveBeenCalled()
    expect(window.__ndPlayRandom).not.toHaveBeenCalled()

    stopPlay()
    stopPause()
    expect(window.__ndPlayer).toBeTruthy()
    unbindSimpleMobilePlayer()
  })

  it('paints elapsed, remaining, and progress fill', () => {
    mountShell()
    paintSimpleShell({
      hasTrack: true,
      playing: true,
      elapsed: 65,
      duration: 200,
    })
    expect(document.getElementById('nd-static-elapsed').textContent).toBe(
      '1:05',
    )
    expect(document.getElementById('nd-static-remaining').textContent).toBe(
      '-2:15',
    )
    expect(document.getElementById('nd-static-progress-fill').style.width).toBe(
      '32.5%',
    )
    expect(formatClock(0)).toBe('0:00')
  })

  it('marks a button pressed on pointerdown and flips play immediately', () => {
    mountShell()
    const vibrate = vi.fn()
    navigator.vibrate = vibrate
    bindShellPressFeedback()
    const play = document.getElementById('nd-static-play')
    play.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    expect(play.classList.contains('nd-pressed')).toBe(true)
    expect(document.getElementById('nd-static-simple').dataset.playing).toBe(
      '1',
    )
    expect(vibrate).toHaveBeenCalled()
    play.dispatchEvent(new Event('pointerup', { bubbles: true }))
    expect(play.classList.contains('nd-pressed')).toBe(false)

    const shuffle = document.getElementById('nd-static-shuffle')
    shuffle.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    expect(
      document.getElementById('nd-static-simple').dataset.shuffleBusy,
    ).toBe('1')
    delete navigator.vibrate
  })
})
