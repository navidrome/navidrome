import React from 'react'
import { render } from '@testing-library/react'
import { PathField } from './PathField'
import { useGetOne, usePermissions, useRecordContext } from 'react-admin'
import config from '../config'

// Mock react-admin hooks
vi.mock('react-admin', () => ({
  useGetOne: vi.fn(),
  usePermissions: vi.fn(),
  useRecordContext: vi.fn(),
}))

// Mock config
vi.mock('../config', () => ({
  default: {
    separator: '/',
  },
}))

describe('PathField', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('renders path without the library path for non-admin users', () => {
    // Setup
    usePermissions.mockReturnValue({ permissions: 'user' })
    useRecordContext.mockReturnValue({ path: 'music/song.mp3', libraryId: 1 })
    useGetOne.mockReturnValue({ data: { path: '/data/media' } })

    // Act
    const { container } = render(<PathField />)

    // Assert
    expect(container.textContent).toBe('music/song.mp3')
    expect(useGetOne).toHaveBeenCalledWith('library', 1, { enabled: false })
  })

  it('renders combined path for admin users when the library path does not end with separator', () => {
    // Setup
    usePermissions.mockReturnValue({ permissions: 'admin' })
    useRecordContext.mockReturnValue({
      path: 'music/song.mp3',
      libraryId: 1,
    })
    useGetOne.mockReturnValue({ data: { path: '/data/media' } })

    // Act
    const { container } = render(<PathField />)

    // Assert
    expect(container.textContent).toBe('/data/media/music/song.mp3')
  })

  it('renders combined path for admin users when the library path ends with separator', () => {
    // Setup
    usePermissions.mockReturnValue({ permissions: 'admin' })
    useRecordContext.mockReturnValue({
      path: 'music/song.mp3',
      libraryId: 1,
    })
    useGetOne.mockReturnValue({ data: { path: '/data/media/' } })

    // Act
    const { container } = render(<PathField />)

    // Assert
    expect(container.textContent).toBe('/data/media/music/song.mp3')
  })

  it('works with a different separator from config', () => {
    // Setup
    config.separator = '\\'
    usePermissions.mockReturnValue({ permissions: 'admin' })
    useRecordContext.mockReturnValue({
      path: 'music\\song.mp3',
      libraryId: 1,
    })
    useGetOne.mockReturnValue({ data: { path: 'C:\\data' } })

    // Act
    const { container } = render(<PathField />)

    // Assert
    expect(container.textContent).toBe('C:\\data\\music\\song.mp3')
  })
})
