import React from 'react'
import { render } from '@testing-library/react'
import { describe, it, expect, vi } from 'vitest'
import { RatingField } from './RatingField'

vi.mock('react-admin', async (importOriginal) => {
  const actual = await importOriginal()
  return {
    ...actual,
    useNotify: () => vi.fn(),
    useRefresh: () => vi.fn(),
    useDataProvider: () => ({ getOne: vi.fn() }),
  }
})

const filledStars = (container) =>
  container.querySelectorAll('.MuiRating-iconFilled').length

describe('RatingField', () => {
  it('shows a rating that arrives after the first render', () => {
    // The API omits rating for unrated songs, so a row is first rendered without one
    const unrated = { id: '1', mediaFileId: 'mf1' }
    const { container, rerender } = render(
      <RatingField resource="song" record={unrated} />,
    )
    expect(filledStars(container)).toBe(0)

    rerender(<RatingField resource="song" record={{ ...unrated, rating: 3 }} />)

    expect(filledStars(container)).toBe(3)
  })
})
