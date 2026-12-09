import { isDateSet, urlValidate } from './validations'

describe('urlValidate', () => {
  it('returns undefined for valid URLs', () => {
    expect(urlValidate('https://example.com')).toBeUndefined()
    expect(urlValidate('http://localhost:3000')).toBeUndefined()
    expect(urlValidate('ftp://files.example.com')).toBeUndefined()
  })

  it('returns undefined for empty values', () => {
    expect(urlValidate('')).toBeUndefined()
    expect(urlValidate(null)).toBeUndefined()
    expect(urlValidate(undefined)).toBeUndefined()
  })

  it('returns error for invalid URLs', () => {
    expect(urlValidate('not-a-url')).toEqual('ra.validation.url')
    expect(urlValidate('example.com')).toEqual('ra.validation.url')
    expect(urlValidate('://missing-protocol')).toEqual('ra.validation.url')
  })
})

describe('isDateSet', () => {
  it.each([null, undefined, '', '0001-01-01T00:00:00Z'])(
    'returns false for %j',
    (value) => {
      expect(isDateSet(value)).toBe(false)
    },
  )

  it.each([
    '2024-01-15T10:30:00Z',
    '2024-01-15',
    new Date('2024-01-15T10:30:00Z'),
    123,
  ])('returns true for %j', (value) => {
    expect(isDateSet(value)).toBe(true)
  })
})
