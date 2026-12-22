import { describe, it, expect } from 'vitest'
import { validateJson, formatJson } from './jsonValidation'

describe('validateJson', () => {
  it.each(['', '   '])('returns valid for blank input %j', (input) => {
    expect(validateJson(input)).toEqual({
      valid: true,
      error: null,
      parsed: null,
    })
  })

  it('returns the parsed object for valid JSON', () => {
    const result = validateJson('{"outer": {"inner": 123}}')
    expect(result.valid).toBe(true)
    expect(result.error).toBeNull()
    expect(result.parsed).toEqual({ outer: { inner: 123 } })
  })

  it.each(['[1, 2, 3]', '"hello"', '42', 'null'])(
    'returns invalid for non-object JSON %s',
    (input) => {
      const result = validateJson(input)
      expect(result.valid).toBe(false)
      expect(result.error).toBe('Configuration must be a JSON object')
    },
  )

  it.each(['{"key": }', '{"key": "value"', '{"key": "value",}'])(
    'returns invalid for malformed JSON %s',
    (input) => {
      const result = validateJson(input)
      expect(result.valid).toBe(false)
      expect(result.error).toContain('Invalid JSON')
    },
  )
})

describe('formatJson', () => {
  it.each(['', '  ', '{"key": }'])('returns %j unchanged', (input) => {
    expect(formatJson(input)).toBe(input)
  })

  it('formats compact JSON with indentation', () => {
    expect(formatJson('{"outer":{"inner":123}}')).toBe(
      '{\n  "outer": {\n    "inner": 123\n  }\n}',
    )
  })
})
