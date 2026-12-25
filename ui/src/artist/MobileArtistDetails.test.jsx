import React from 'react'
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, it, expect, vi } from 'vitest'
import MobileArtistDetails from './MobileArtistDetails'

vi.mock('../common', () => ({
  LoveButton: () => null,
  RatingField: () => null,
  ImageUploadOverlay: () => null,
}))
vi.mock('../common/Artwork', () => ({ Artwork: () => null }))
vi.mock('../subsonic', () => ({ default: { getCoverArtUrl: vi.fn() } }))

describe('MobileArtistDetails', () => {
  it('shows the line breaks of the biography only when expanded', () => {
    render(
      <MobileArtistDetails
        record={{ id: 'ar1', name: 'Artist' }}
        biography={'One.\n\nTwo.'}
      />,
    )

    const biography = screen.getByText(/One\./).closest('p')
    expect(biography).toHaveStyle({ whiteSpace: 'nowrap' })

    fireEvent.click(biography)

    expect(biography).toHaveStyle({ whiteSpace: 'pre-line' })
  })
})
