import { vi } from 'vitest'
import * as React from 'react'
import * as Redux from 'react-redux'
import { useRefreshOnEvents } from './useRefreshOnEvents'

vi.mock('react', async () => {
  const actual = await vi.importActual('react')
  return {
    ...actual,
    useState: vi.fn(),
    useEffect: vi.fn(),
  }
})

vi.mock('react-redux', async () => {
  const actual = await vi.importActual('react-redux')
  return {
    ...actual,
    useSelector: vi.fn(),
  }
})

describe('useRefreshOnEvents', () => {
  const setState = vi.fn()
  const useStateMock = (initState) => [initState, setState]
  const onRefresh = vi.fn().mockResolvedValue()
  let lastTime
  let mockUseEffect

  beforeEach(() => {
    vi.spyOn(React, 'useState').mockImplementation(useStateMock)
    mockUseEffect = vi.spyOn(React, 'useEffect')
    lastTime = new Date(new Date().valueOf() + 1000)
    onRefresh.mockClear()
    setState.mockClear()
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  const mockResources = (resources) =>
    vi
      .spyOn(Redux, 'useSelector')
      .mockImplementation(() => ({ lastReceived: lastTime, resources }))

  it("does not run again if lastTime didn't change", () => {
    vi.spyOn(React, 'useState').mockImplementation(() => [lastTime, setState])
    vi.spyOn(Redux, 'useSelector').mockImplementation(() => ({
      lastReceived: lastTime,
    }))
    mockUseEffect.mockImplementation((callback) => callback())

    useRefreshOnEvents({
      events: ['library'],
      onRefresh,
    })

    expect(setState).not.toHaveBeenCalled()
    expect(onRefresh).not.toHaveBeenCalled()
  })

  describe('Event listening and refresh triggering', () => {
    beforeEach(() => {
      mockUseEffect.mockImplementation((callback) => callback())
    })

    it.each([
      ['a watched event', ['library'], { library: ['lib-1', 'lib-2'] }],
      [
        'one of several watched events',
        ['library', 'user'],
        { user: ['user-1'], album: ['album-1'] },
      ],
      ['a global refresh event', ['library'], { '*': '*' }],
      ['any event when listening to "*"', ['*'], { song: ['song-1'] }],
    ])('triggers refresh on %s', (_, events, resources) => {
      mockResources(resources)

      useRefreshOnEvents({ events, onRefresh })

      expect(onRefresh).toHaveBeenCalledTimes(1)
      expect(setState).toHaveBeenCalledWith(lastTime)
    })

    it.each([
      ['unwatched events', ['library', 'user'], { album: ['album-1'] }],
      ['an empty events list', [], { library: ['lib-1'] }],
    ])('does not trigger refresh for %s', (_, events, resources) => {
      mockResources(resources)

      useRefreshOnEvents({ events, onRefresh })

      expect(onRefresh).not.toHaveBeenCalled()
      expect(setState).not.toHaveBeenCalled()
    })

    it('handles missing onRefresh function gracefully', () => {
      mockResources({ library: ['lib-1'] })

      expect(() => {
        useRefreshOnEvents({ events: ['library'] })
      }).not.toThrow()

      expect(setState).toHaveBeenCalledWith(lastTime)
    })

    it('handles onRefresh errors gracefully', async () => {
      const consoleWarnSpy = vi
        .spyOn(console, 'warn')
        .mockImplementation(() => {})
      const failingRefresh = vi
        .fn()
        .mockRejectedValue(new Error('Refresh failed'))
      mockResources({ library: ['lib-1'] })

      useRefreshOnEvents({
        events: ['library'],
        onRefresh: failingRefresh,
      })

      expect(failingRefresh).toHaveBeenCalledTimes(1)
      expect(setState).toHaveBeenCalledWith(lastTime)

      await vi.waitFor(() =>
        expect(consoleWarnSpy).toHaveBeenCalledWith(
          'Error in useRefreshOnEvents onRefresh callback:',
          expect.any(Error),
        ),
      )

      consoleWarnSpy.mockRestore()
    })
  })
})
