import React from 'react'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { render, screen, cleanup } from '@testing-library/react'
import { renderHook } from '@testing-library/react-hooks'
import { TestContext } from 'ra-test'
import { Filter, ListContextProvider, SearchInput } from 'react-admin'
import { useSearchRefocus } from './useSearchRefocus'

const mockLocation = { pathname: '/album', search: '' }
vi.mock('react-router-dom', async (importOriginal) => ({
  ...(await importOriginal()),
  useLocation: () => mockLocation,
}))

describe('useSearchRefocus', () => {
  let input
  let rafCallbacks

  beforeEach(() => {
    rafCallbacks = []
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
      rafCallbacks.push(cb)
      return rafCallbacks.length
    })

    render(
      <TestContext>
        <ListContextProvider
          value={{
            resource: 'album',
            filterValues: {},
            displayedFilters: {},
            setFilters: vi.fn(),
            showFilter: vi.fn(),
            hideFilter: vi.fn(),
          }}
        >
          <Filter>
            <SearchInput source="name" alwaysOn />
          </Filter>
        </ListContextProvider>
      </TestContext>,
    )
    input = screen.getByRole('textbox')
    mockLocation.pathname = '/album'
    mockLocation.search = ''
  })

  afterEach(() => {
    vi.restoreAllMocks()
    cleanup()
  })

  const flushRAF = () => {
    rafCallbacks.forEach((cb) => cb())
    rafCallbacks = []
  }

  it('focuses the input when search filter is cleared', () => {
    const focusSpy = vi.spyOn(input, 'focus')

    mockLocation.search = '?filter={"name":"test"}'
    const { rerender } = renderHook(() => useSearchRefocus())

    expect(focusSpy).not.toHaveBeenCalled()

    mockLocation.search = '?filter={}'
    rerender()
    flushRAF()

    expect(focusSpy).toHaveBeenCalledTimes(1)
  })

  it('does not focus if filter was already empty', () => {
    const focusSpy = vi.spyOn(input, 'focus')

    mockLocation.search = '?filter={}'
    const { rerender } = renderHook(() => useSearchRefocus())

    mockLocation.search = '?filter={}'
    rerender()
    flushRAF()

    expect(focusSpy).not.toHaveBeenCalled()
  })

  it('does not focus if filter value changed but not cleared', () => {
    const focusSpy = vi.spyOn(input, 'focus')

    mockLocation.search = '?filter={"name":"test"}'
    const { rerender } = renderHook(() => useSearchRefocus())

    mockLocation.search = '?filter={"name":"other"}'
    rerender()
    flushRAF()

    expect(focusSpy).not.toHaveBeenCalled()
  })

  it('does not focus when another page opens', () => {
    const focusSpy = vi.spyOn(input, 'focus')

    mockLocation.search = '?filter={"name":"test"}'
    const { rerender } = renderHook(() => useSearchRefocus())

    mockLocation.pathname = '/song'
    mockLocation.search = ''
    rerender()
    flushRAF()

    expect(focusSpy).not.toHaveBeenCalled()
  })
})
