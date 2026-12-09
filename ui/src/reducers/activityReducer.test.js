import { activityReducer } from './activityReducer'
import {
  EVENT_SCAN_STATUS,
  EVENT_SERVER_START,
  EVENT_NOW_PLAYING_COUNT,
} from '../actions'

describe('activityReducer', () => {
  const initialState = activityReducer(undefined, {})

  it('converts a string elapsedTime in EVENT_SCAN_STATUS to a number', () => {
    const action = {
      type: EVENT_SCAN_STATUS,
      data: {
        scanning: true,
        folderCount: 5,
        count: 100,
        error: '',
        elapsedTime: '123456789',
      },
    }

    const newState = activityReducer(initialState, action)
    expect(newState.scanStatus).toEqual({
      ...action.data,
      elapsedTime: 123456789,
    })
  })

  it('parses the start time and preserves the scanStatus on EVENT_SERVER_START', () => {
    const currentState = {
      ...initialState,
      scanStatus: { ...initialState.scanStatus, scanning: true, count: 100 },
    }

    const action = {
      type: EVENT_SERVER_START,
      data: {
        version: '1.0.0',
        startTime: '2023-01-01T00:00:00Z',
      },
    }

    const newState = activityReducer(currentState, action)
    expect(newState.scanStatus).toEqual(currentState.scanStatus)
    expect(newState.serverStart).toEqual({
      version: '1.0.0',
      startTime: Date.parse('2023-01-01T00:00:00Z'),
    })
  })

  it('records the count and update time on EVENT_NOW_PLAYING_COUNT', () => {
    const beforeTimestamp = Date.now()
    const newState = activityReducer(initialState, {
      type: EVENT_NOW_PLAYING_COUNT,
      data: { count: 3 },
    })

    expect(newState.nowPlayingCount).toEqual(3)
    expect(newState.nowPlayingLastUpdate).toBeGreaterThanOrEqual(
      beforeTimestamp,
    )
  })
})
