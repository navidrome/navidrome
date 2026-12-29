import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { createMemoryHistory } from 'history'
import createAdminStore from './createAdminStore'
import { loadState } from './persistState'
import config from '../config'
import { playerReducer } from '../reducers'
import { USER_LOGOUT } from 'react-admin'
import {
  currentPlaying,
  playTracks,
  setPlayMode,
  setTrack,
  setVolume,
} from '../actions'

const newStore = () =>
  createAdminStore({
    authProvider: {},
    dataProvider: {},
    history: createMemoryHistory(),
    customReducers: { player: playerReducer },
  })

describe('createAdminStore', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('restores the player play mode after a reload', async () => {
    newStore().dispatch(setPlayMode('orderLoop'))
    await vi.waitFor(() => expect(loadState()?.player?.mode).toBe('orderLoop'))

    expect(newStore().getState().player.mode).toBe('orderLoop')
  })

  it('keeps the player volume but clears the queue on logout', async () => {
    const store = newStore()
    store.dispatch(setVolume(0.2))
    store.dispatch(setTrack({ id: 'song-1', title: 'Song' }))
    store.dispatch({ type: USER_LOGOUT })

    expect(store.getState().player.volume).toBe(0.2)
    expect(store.getState().player.queue).toEqual([])
    await vi.waitFor(() => expect(loadState()?.player?.queue).toEqual([]))
    expect(newStore().getState().player.volume).toBe(0.2)
  })

  it('selects no track after a reload when the queue had ended', async () => {
    const store = newStore()
    store.dispatch(setTrack({ id: 'song-1', title: 'Song' }))
    store.dispatch(currentPlaying(store.getState().player.queue[0]))
    store.dispatch(currentPlaying({ ended: true }))
    await vi.waitFor(() => expect(loadState()?.player?.savedPlayIndex).toBe(-1))

    expect(newStore().getState().player.playIndex).toBeUndefined()
  })

  it('selects the saved track after a reload', async () => {
    const store = newStore()
    store.dispatch(playTracks({ 1: { title: 'One' }, 2: { title: 'Two' } }))
    const [first, second] = store.getState().player.queue
    store.dispatch(currentPlaying(first))
    store.dispatch(currentPlaying(second))
    await vi.waitFor(() => expect(loadState()?.player?.savedPlayIndex).toBe(1))

    expect(newStore().getState().player.playIndex).toBe(1)
  })

  describe('when the page brings a login', () => {
    afterEach(() => {
      delete config.session
      delete config.auth
    })

    const saveQueue = async () => {
      const store = newStore()
      store.dispatch(setPlayMode('orderLoop'))
      store.dispatch(playTracks({ 1: { title: 'One' }, 2: { title: 'Two' } }))
      const [first, second] = store.getState().player.queue
      store.dispatch(currentPlaying(first))
      store.dispatch(currentPlaying(second))
      store.dispatch(setVolume(0.2))
      await vi.waitFor(() =>
        expect(loadState()?.player?.savedPlayIndex).toBe(1),
      )
    }

    it('drops only the saved queue after a plugin login', async () => {
      await saveQueue()
      config.session = { id: '2' }

      const { player } = newStore().getState()
      expect(player.queue).toEqual([])
      expect(player.playIndex).toBeUndefined()
      expect(player.volume).toBe(0.2)
      expect(player.mode).toBe('orderLoop')
    })

    it('keeps the saved queue with a reverse proxy login', async () => {
      await saveQueue()
      config.auth = { id: '1' }

      expect(newStore().getState().player.queue).toHaveLength(2)
    })
  })
})
