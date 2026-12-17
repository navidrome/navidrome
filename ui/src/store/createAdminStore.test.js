import { describe, it, expect, beforeEach, vi } from 'vitest'
import { createMemoryHistory } from 'history'
import createAdminStore from './createAdminStore'
import { loadState } from './persistState'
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
})
