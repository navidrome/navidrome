import { describe, it, expect, beforeEach, vi } from 'vitest'
import { createMemoryHistory } from 'history'
import createAdminStore from './createAdminStore'
import { loadState } from './persistState'
import { playerReducer } from '../reducers'
import { USER_LOGOUT } from 'react-admin'
import { setPlayMode, setTrack, setVolume } from '../actions'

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
})
