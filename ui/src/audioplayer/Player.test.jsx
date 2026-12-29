import * as React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render } from '@testing-library/react'
import { Provider } from 'react-redux'
import { combineReducers, legacy_createStore as createStore } from 'redux'
import { Player } from './Player'
import { playerReducer } from '../reducers/playerReducer'
import { currentPlaying, renewQueueCredentials } from '../actions'
import subsonic from '../subsonic'

const music = vi.hoisted(() => ({ mounts: 0, props: null }))

vi.mock('navidrome-music-player', async () => {
  const { useEffect } = await import('react')
  const MusicPlayer = (props) => {
    music.props = props
    useEffect(() => {
      music.mounts++
    }, [])
    return null
  }
  return { default: MusicPlayer }
})
vi.mock('react-admin', async () => ({
  ...(await vi.importActual('react-admin')),
  useAuthState: () => ({ authenticated: true }),
  useDataProvider: () => ({ getOne: () => Promise.resolve({}) }),
  useTranslate: () => (key) => key,
}))
vi.mock('../themes/useCurrentTheme', () => ({ default: () => ({}) }))
vi.mock('./PlayerToolbar', () => ({ default: () => null }))
vi.mock('../transcode', () => ({
  detectBrowserProfile: () => null,
  decisionService: {
    setProfile: vi.fn(),
    getProfile: () => null,
    resolveStreamUrl: (id) => Promise.resolve(`/rest/stream?id=${id}`),
    prefetchDecisions: vi.fn(),
    invalidateAll: vi.fn(),
  },
}))

describe('<Player />', () => {
  let store

  beforeEach(async () => {
    music.mounts = 0
    localStorage.setItem('subsonic-token', 'new-token')
    localStorage.setItem('subsonic-salt', 'salt')
    store = createStore(
      combineReducers({
        player: playerReducer,
        settings: (state = {}) => state,
        replayGain: (state = {}) => state,
      }),
      { player: { queue: [{ trackId: 'song-1', uuid: 'a' }], current: {} } },
    )
    await act(async () => {
      render(
        <Provider store={store}>
          <Player />
        </Provider>,
      )
    })
  })

  afterEach(() => {
    localStorage.clear()
  })

  const renew = () => act(async () => store.dispatch(renewQueueCredentials()))

  it('is created again when the credentials change before the first play', async () => {
    await renew()
    expect(music.mounts).toBe(2)
  })

  it('stays the same when the credentials change after a song started', async () => {
    const { uuid } = store.getState().player.queue[0]
    await act(async () => store.dispatch(currentPlaying({ uuid })))
    await renew()
    expect(music.mounts).toBe(1)
  })

  describe('when a radio plays', () => {
    const radio = {
      trackId: 'radio-1',
      isRadio: true,
      duration: Infinity,
      currentTime: 0,
      song: {},
    }
    const song = { trackId: 'song-1', duration: 100, currentTime: 0, song: {} }
    const fire = (event, ...args) =>
      act(async () => void music.props[event]?.(...args))

    beforeEach(async () => {
      vi.spyOn(subsonic, 'reportPlayback').mockResolvedValue()
      vi.spyOn(subsonic, 'reportPlaybackKeepalive').mockReturnValue()
      await fire('onAudioPlay', radio)
      await fire('onAudioProgress', { ...radio, currentTime: 45.6 })
    })

    afterEach(() => {
      vi.restoreAllMocks()
    })

    it.each([
      ['the track changes', () => fire('onAudioPlayTrackChange')],
      ['the stream ends', () => fire('onAudioEnded', 'a', [], radio)],
      [
        'the player is closed',
        () =>
          act(async () => {
            await music.props.onBeforeDestroy().catch(() => {})
          }),
      ],
      ['a song starts', () => fire('onAudioPlay', song)],
    ])('reports one stop when %s', async (_, stop) => {
      expect(subsonic.reportPlayback).not.toHaveBeenCalled()
      await stop()
      await fire('onAudioPlayTrackChange')
      const stops = subsonic.reportPlayback.mock.calls.filter(
        ([id]) => id === 'radio-1',
      )
      expect(stops).toEqual([['radio-1', 45600, 'stopped', 'radio']])
    })

    it('reports the stop when the page closes', () => {
      window.dispatchEvent(new Event('pagehide'))
      expect(subsonic.reportPlaybackKeepalive.mock.calls).toEqual([
        ['radio-1', 45600, 'stopped', 'radio'],
      ])
    })

    it('keeps the time already played after a pause and a reconnect', async () => {
      await fire('onAudioPause', radio)
      await fire('onAudioPlay', radio)
      await fire('onAudioProgress', { ...radio, currentTime: 2 })
      await fire('onAudioPlayTrackChange')
      expect(subsonic.reportPlayback.mock.calls).toEqual([
        ['radio-1', 45600, 'stopped', 'radio'],
      ])
    })
  })

  describe('when a song fails with an old token', () => {
    const info = { trackId: 'song-1', duration: 100, currentTime: 42, song: {} }
    let audio

    beforeEach(async () => {
      vi.spyOn(subsonic, 'reportPlayback').mockResolvedValue()
      audio = document.createElement('audio')
      audio.setAttribute('src', '/rest/stream?t=old-token&s=salt')
      audio.play = vi.fn().mockResolvedValue()
      Object.defineProperty(audio, 'error', { value: { code: 2 } })
      await act(async () => music.props.getAudioInstance(audio))
      await act(async () => music.props.onAudioPlay(info))
    })

    afterEach(() => {
      vi.restoreAllMocks()
    })

    const fail = () =>
      act(async () => music.props.onAudioError(audio.error, 'a', [], info))

    it('loads it again and goes on playing', async () => {
      await fail()
      expect(audio.getAttribute('src')).toBe('/rest/stream?t=new-token&s=salt')
      expect(audio.play).toHaveBeenCalled()
    })

    it('loads it again but does not play it when the user paused it', async () => {
      await act(async () => music.props.onAudioPause(info))
      await fail()
      expect(audio.getAttribute('src')).toBe('/rest/stream?t=new-token&s=salt')
      expect(audio.play).not.toHaveBeenCalled()
    })
  })
})
