import { renderHook } from '@testing-library/react-hooks'
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { useSelector } from 'react-redux'
import {
  useSelectedLibraries,
  useLibraryFilter,
  useIsLibrarySelected,
} from './useLibrarySelection'

vi.mock('react-redux', () => ({
  useSelector: vi.fn(),
}))

describe('Library Selection Hooks', () => {
  const mockLibraries = [
    { id: '1', name: 'Music Library' },
    { id: '2', name: 'Podcasts' },
    { id: '3', name: 'Audiobooks' },
  ]

  beforeEach(() => {
    vi.clearAllMocks()
  })

  const setupSelector = (userLibraries, selectedLibraries) => {
    vi.mocked(useSelector).mockImplementation((selector) =>
      selector({ library: { userLibraries, selectedLibraries } }),
    )
  }

  describe('useSelectedLibraries', () => {
    it.each([
      ['the explicit selection', mockLibraries, ['2'], ['2']],
      [
        'all user libraries when none is selected',
        mockLibraries,
        [],
        ['1', '2', '3'],
      ],
      ['an empty array when the user has no libraries', [], [], []],
    ])('returns %s', (_, userLibraries, selected, expected) => {
      setupSelector(userLibraries, selected)
      const { result } = renderHook(() => useSelectedLibraries())
      expect(result.current).toEqual(expected)
    })
  })

  describe('useLibraryFilter', () => {
    it.each([
      ['the user has only one library', [mockLibraries[0]], ['1'], {}],
      ['the user has no libraries', [], [], {}],
      [
        'some libraries are selected',
        mockLibraries,
        ['1', '2'],
        { libraryIds: ['1', '2'] },
      ],
      [
        'nothing is selected (defaults to all)',
        mockLibraries,
        [],
        { libraryIds: ['1', '2', '3'] },
      ],
    ])('when %s', (_, userLibraries, selected, expected) => {
      setupSelector(userLibraries, selected)
      const { result } = renderHook(() => useLibraryFilter())
      expect(result.current).toEqual(expected)
    })
  })

  describe('useIsLibrarySelected', () => {
    it.each([
      ['an explicitly selected library', mockLibraries, ['1', '3'], '3', true],
      ['an unselected library', mockLibraries, ['1', '3'], '2', false],
      [
        'any user library when nothing is selected',
        mockLibraries,
        [],
        '2',
        true,
      ],
      [
        'an unknown library when nothing is selected',
        mockLibraries,
        [],
        '999',
        false,
      ],
      ['a user with no libraries', [], [], '1', false],
      ['an undefined id', mockLibraries, ['1'], undefined, false],
    ])('for %s', (_, userLibraries, selected, id, expected) => {
      setupSelector(userLibraries, selected)
      const { result } = renderHook(() => useIsLibrarySelected(id))
      expect(result.current).toBe(expected)
    })
  })
})
