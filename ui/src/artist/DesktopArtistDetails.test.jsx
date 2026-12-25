import React from 'react'
import { render } from '@testing-library/react'
import { describe, it, expect, vi } from 'vitest'
import DesktopArtistDetails from './DesktopArtistDetails'

vi.mock('../common', () => ({
  LoveButton: () => null,
  RatingField: () => null,
  ImageUploadOverlay: () => null,
}))
vi.mock('../common/Artwork', () => ({ Artwork: () => null }))
vi.mock('./ArtistExternalLink', () => ({ default: () => null }))
vi.mock('../dialogs/ExpandInfoDialog', () => ({ default: () => null }))
vi.mock('../album/AlbumInfo', () => ({ default: () => null }))

describe('DesktopArtistDetails', () => {
  it('shows the line breaks of the biography', () => {
    const { container } = render(
      <DesktopArtistDetails
        record={{ id: 'ar1', name: 'Artist' }}
        biography={'One.\n\nTwo.'}
      />,
    )

    const biography = container.querySelector(
      '[class*="NDDesktopArtistDetails-biography"]',
    )
    expect(biography).toHaveTextContent('One. Two.')
    expect(biography).toHaveStyle({ whiteSpace: 'pre-line' })
  })
})
