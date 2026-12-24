import { describe, it, expect, vi } from 'vitest'
import en from './en.json'
import enSource from './en.json?raw'
import './provider'

vi.mock('../dataProvider', () => ({ default: { getOne: vi.fn() } }))

describe('i18n provider', () => {
  it('does not mutate the bundled English translations', () => {
    expect(en).toEqual(JSON.parse(enSource))
  })
})
