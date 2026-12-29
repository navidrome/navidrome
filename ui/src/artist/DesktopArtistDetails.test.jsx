import React from 'react'
import { render, screen } from '@testing-library/react'
import { describe, it, expect, vi } from 'vitest'
import DesktopArtistDetails from './DesktopArtistDetails'

vi.mock('../common', () => ({
  LoveButton: () => null,
  RatingField: () => null,
  ImageUploadOverlay: () => null,
}))
vi.mock('../dialogs/ExpandInfoDialog', () => ({ default: () => null }))

describe('DesktopArtistDetails', () => {
  it('shows the line breaks of the biography', () => {
    render(
      <DesktopArtistDetails
        record={{ id: 'ar1', name: 'Artist' }}
        biography={'One.\n\nTwo.'}
      />,
    )

    const biography = screen
      .getByText(/One\./)
      .closest('[class*="NDDesktopArtistDetails-biography"]')
    expect(biography).toHaveStyle({ whiteSpace: 'pre-line' })
    expect(biography.textContent).toBe('One.\n\nTwo.')
  })
})
