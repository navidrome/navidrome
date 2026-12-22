import { describe, it, expect } from 'vitest'
import {
  formatTomlValue,
  buildTomlSections,
  configToToml,
  separateAndSortConfigs,
  flattenConfig,
  escapeTomlKey,
} from './aboutUtils'

describe('formatTomlValue', () => {
  it.each([
    [null, '""'],
    [undefined, '""'],
    ['', '""'],
    ['true', 'true'],
    [false, 'false'],
    ['-456', '-456'],
    [789, '789'],
    ['-67.89', '-67.89'],
    ['0.0', '0.0'],
    ['300ms', '"300ms"'],
    ['1.5s', '"1.5s"'],
    ['2h', '"2h"'],
  ])('formats %j as %s', (input, expected) => {
    expect(formatTomlValue(input)).toBe(expected)
  })

  it('handles JSON arrays and objects', () => {
    expect(formatTomlValue('{"key": "value"}')).toBe('"""{"key": "value"}"""')
    expect(formatTomlValue('["genre", "tcon", "©gen"]')).toBe(
      '[ "genre", "tcon", "©gen" ]',
    )
    expect(formatTomlValue('[42, "test", true]')).toBe('[ 42, "test", true ]')
    expect(formatTomlValue('[]')).toBe('[ ]')
    expect(
      formatTomlValue('["item with spaces", "item\\"with\\"quotes"]'),
    ).toBe('[ "item with spaces", "item\\"with\\"quotes" ]')
  })

  it('handles invalid JSON as regular strings', () => {
    expect(formatTomlValue('[invalid json')).toBe('"[invalid json"')
    expect(formatTomlValue('{broken')).toBe('"{broken"')
  })

  it('escapes backslashes and quotes in strings', () => {
    expect(formatTomlValue('/path/to/file')).toBe('"/path/to/file"')
    expect(formatTomlValue('C:\\Program Files\\app')).toBe(
      '"C:\\\\Program Files\\\\app"',
    )
    expect(formatTomlValue('backslash\\ and "quote"')).toBe(
      '"backslash\\\\ and \\"quote\\""',
    )
  })
})

describe('buildTomlSections', () => {
  it('separates root keys from nested keys', () => {
    const configs = [
      { key: 'RootKey1', value: 'value1' },
      { key: 'Section.NestedKey', value: 'value2' },
      { key: 'RootKey2', value: 'value3' },
      { key: 'Section.AnotherKey', value: 'value4' },
      { key: 'AnotherSection.Key', value: 'value5' },
    ]

    const result = buildTomlSections(configs)

    expect(result.rootKeys).toEqual([
      { key: 'RootKey1', value: 'value1' },
      { key: 'RootKey2', value: 'value3' },
    ])

    expect(result.sections).toEqual({
      Section: [
        { key: 'NestedKey', value: 'value2' },
        { key: 'AnotherKey', value: 'value4' },
      ],
      AnotherSection: [{ key: 'Key', value: 'value5' }],
    })
  })

  it('handles deeply nested keys', () => {
    const configs = [{ key: 'Section.SubSection.DeepKey', value: 'deepValue' }]

    const result = buildTomlSections(configs)

    expect(result.rootKeys).toEqual([])
    expect(result.sections).toEqual({
      Section: [{ key: 'SubSection.DeepKey', value: 'deepValue' }],
    })
  })
})

describe('configToToml', () => {
  const mockTranslate = (key) => {
    const translations = {
      'about.config.devFlagsHeader':
        'Development Flags (subject to change/removal)',
      'about.config.devFlagsComment':
        'These are experimental settings and may be removed in future versions',
    }
    return translations[key] || key
  }

  it('generates TOML with header and timestamp', () => {
    const configData = {
      config: [{ key: 'TestKey', value: 'testValue' }],
    }

    const result = configToToml(configData, mockTranslate)

    expect(result).toContain('# Navidrome Configuration')
    expect(result).toContain('# Generated on')
    expect(result).toContain('TestKey = "testValue"')
  })

  it('separates and sorts regular and dev configs', () => {
    const configData = {
      config: [
        { key: 'ZRegularKey', value: 'regularValue' },
        { key: 'DevTestFlag', value: 'true' },
        { key: 'ARegularKey', value: 'anotherValue' },
        { key: 'DevAnotherFlag', value: 'false' },
      ],
    }

    const result = configToToml(configData, mockTranslate)

    // Check that regular configs come first and are sorted
    const lines = result.split('\n')
    const aRegularIndex = lines.findIndex((line) =>
      line.includes('ARegularKey'),
    )
    const zRegularIndex = lines.findIndex((line) =>
      line.includes('ZRegularKey'),
    )
    const devHeaderIndex = lines.findIndex((line) =>
      line.includes('Development Flags'),
    )
    const devAnotherIndex = lines.findIndex((line) =>
      line.includes('DevAnotherFlag'),
    )
    const devTestIndex = lines.findIndex((line) => line.includes('DevTestFlag'))

    expect(aRegularIndex).toBeLessThan(zRegularIndex)
    expect(zRegularIndex).toBeLessThan(devHeaderIndex)
    expect(devHeaderIndex).toBeLessThan(devAnotherIndex)
    expect(devAnotherIndex).toBeLessThan(devTestIndex)
  })

  it('handles sections correctly', () => {
    const configData = {
      config: [
        { key: 'RootKey', value: 'rootValue' },
        { key: 'Section.NestedKey', value: 'nestedValue' },
        { key: 'Section.AnotherKey', value: 'anotherValue' },
        { key: 'DevA', value: 'DevValue' },
      ],
    }

    const result = configToToml(configData, mockTranslate)
    // Fields in a section are sorted alphabetically
    const fields = [
      'RootKey = "rootValue"',
      'DevA = "DevValue"',
      '[Section]',
      'AnotherKey = "anotherValue"',
      'NestedKey = "nestedValue"',
    ]

    for (let idx = 0; idx < fields.length - 1; idx++) {
      expect(result).toContain(fields[idx])

      const idxA = result.indexOf(fields[idx])
      const idxB = result.indexOf(fields[idx + 1])

      expect(idxA).toBeLessThan(idxB)
    }

    expect(result).toContain(fields[fields.length - 1])
  })

  it('includes dev flags header when dev configs exist', () => {
    const configData = {
      config: [
        { key: 'RegularKey', value: 'regularValue' },
        { key: 'DevTestFlag', value: 'true' },
      ],
    }

    const result = configToToml(configData, mockTranslate)

    expect(result).toContain('# Development Flags (subject to change/removal)')
    expect(result).toContain(
      '# These are experimental settings and may be removed in future versions',
    )
    expect(result).toContain('DevTestFlag = true')
  })

  it('does not include dev flags header when no dev configs exist', () => {
    const configData = {
      config: [{ key: 'RegularKey', value: 'regularValue' }],
    }

    const result = configToToml(configData, mockTranslate)

    expect(result).not.toContain('Development Flags')
    expect(result).toContain('RegularKey = "regularValue"')
  })

  it('handles missing config array', () => {
    const configData = {}

    const result = configToToml(configData, mockTranslate)

    expect(result).toContain('# Navidrome Configuration')
    expect(result).not.toContain('Development Flags')
  })

  it('handles nested config object format correctly', () => {
    const configData = {
      config: {
        Address: '127.0.0.1',
        Port: 4533,
        EnableDownloads: true,
        DevLogSourceLine: false,
        LastFM: {
          Enabled: true,
          ApiKey: 'secret123',
          Language: 'en',
        },
        Scanner: {
          Schedule: 'daily',
          Enabled: true,
        },
      },
    }

    const result = configToToml(configData, mockTranslate)

    // Should contain regular configs
    expect(result).toContain('Address = "127.0.0.1"')
    expect(result).toContain('Port = 4533')
    expect(result).toContain('EnableDownloads = true')

    // Should contain dev configs with header
    expect(result).toContain('# Development Flags (subject to change/removal)')
    expect(result).toContain('DevLogSourceLine = false')

    // Should contain sections
    expect(result).toContain('[LastFM]')
    expect(result).toContain('Enabled = true')
    expect(result).toContain('ApiKey = "secret123"')
    expect(result).toContain('Language = "en"')

    expect(result).toContain('[Scanner]')
    expect(result).toContain('Schedule = "daily"')
  })

  it('properly escapes keys with special characters in sections', () => {
    const configData = {
      config: [
        { key: 'DevLogLevels.persistence/sql_base_repository', value: 'trace' },
        { key: 'DevLogLevels.core/scanner', value: 'debug' },
        { key: 'DevLogLevels.regular_key', value: 'info' },
        { key: 'Tags.genre.Aliases', value: '["tcon","genre","©gen"]' },
      ],
    }

    const result = configToToml(configData, mockTranslate)

    // Keys with forward slashes should be quoted
    expect(result).toContain('"persistence/sql_base_repository" = "trace"')
    expect(result).toContain('"core/scanner" = "debug"')

    // Regular keys should not be quoted
    expect(result).toContain('regular_key = "info"')

    // Arrays should be formatted correctly
    expect(result).toContain('"genre.Aliases" = [ "tcon", "genre", "©gen" ]')

    // Should contain proper sections
    expect(result).toContain('[DevLogLevels]')
    expect(result).toContain('[Tags]')
  })
})

describe('flattenConfig', () => {
  it('flattens simple nested objects correctly', () => {
    const config = {
      Address: '0.0.0.0',
      Port: 4533,
      EnableDownloads: true,
      LastFM: {
        Enabled: true,
        ApiKey: 'secret123',
        Language: 'en',
      },
    }

    const result = flattenConfig(config)

    expect(result).toContainEqual({
      key: 'Address',
      envVar: 'ND_ADDRESS',
      value: '0.0.0.0',
    })

    expect(result).toContainEqual({
      key: 'Port',
      envVar: 'ND_PORT',
      value: '4533',
    })

    expect(result).toContainEqual({
      key: 'EnableDownloads',
      envVar: 'ND_ENABLEDOWNLOADS',
      value: 'true',
    })

    expect(result).toContainEqual({
      key: 'LastFM.Enabled',
      envVar: 'ND_LASTFM_ENABLED',
      value: 'true',
    })

    expect(result).toContainEqual({
      key: 'LastFM.ApiKey',
      envVar: 'ND_LASTFM_APIKEY',
      value: 'secret123',
    })

    expect(result).toContainEqual({
      key: 'LastFM.Language',
      envVar: 'ND_LASTFM_LANGUAGE',
      value: 'en',
    })
  })

  it('handles deeply nested objects', () => {
    const config = {
      Scanner: {
        Schedule: 'daily',
        Options: {
          ExtractorType: 'taglib',
          ArtworkPriority: 'cover.jpg',
        },
      },
    }

    const result = flattenConfig(config)

    expect(result).toContainEqual({
      key: 'Scanner.Schedule',
      envVar: 'ND_SCANNER_SCHEDULE',
      value: 'daily',
    })

    expect(result).toContainEqual({
      key: 'Scanner.Options.ExtractorType',
      envVar: 'ND_SCANNER_OPTIONS_EXTRACTORTYPE',
      value: 'taglib',
    })

    expect(result).toContainEqual({
      key: 'Scanner.Options.ArtworkPriority',
      envVar: 'ND_SCANNER_OPTIONS_ARTWORKPRIORITY',
      value: 'cover.jpg',
    })
  })

  it('handles arrays correctly', () => {
    const config = {
      DeviceList: ['device1', 'device2'],
      Settings: {
        EnabledFormats: ['mp3', 'flac', 'ogg'],
      },
    }

    const result = flattenConfig(config)

    expect(result).toContainEqual({
      key: 'DeviceList',
      envVar: 'ND_DEVICELIST',
      value: '["device1","device2"]',
    })

    expect(result).toContainEqual({
      key: 'Settings.EnabledFormats',
      envVar: 'ND_SETTINGS_ENABLEDFORMATS',
      value: '["mp3","flac","ogg"]',
    })
  })

  it('handles null and undefined values', () => {
    const config = {
      NullValue: null,
      UndefinedValue: undefined,
      EmptyString: '',
      ZeroValue: 0,
    }

    const result = flattenConfig(config)

    expect(result).toContainEqual({
      key: 'NullValue',
      envVar: 'ND_NULLVALUE',
      value: 'null',
    })

    expect(result).toContainEqual({
      key: 'UndefinedValue',
      envVar: 'ND_UNDEFINEDVALUE',
      value: 'undefined',
    })

    expect(result).toContainEqual({
      key: 'EmptyString',
      envVar: 'ND_EMPTYSTRING',
      value: '',
    })

    expect(result).toContainEqual({
      key: 'ZeroValue',
      envVar: 'ND_ZEROVALUE',
      value: '0',
    })
  })

  it.each([{}, null, undefined, 'string', 123])(
    'returns an empty list for %j',
    (input) => {
      expect(flattenConfig(input)).toEqual([])
    },
  )
})

describe('separateAndSortConfigs', () => {
  it('separates regular and dev configs correctly with array input', () => {
    const configs = [
      { key: 'RegularKey1', value: 'value1' },
      { key: 'DevTestFlag', value: 'true' },
      { key: 'AnotherRegular', value: 'value2' },
      { key: 'DevAnotherFlag', value: 'false' },
    ]

    const result = separateAndSortConfigs(configs)

    expect(result.regularConfigs).toEqual([
      { key: 'AnotherRegular', value: 'value2' },
      { key: 'RegularKey1', value: 'value1' },
    ])

    expect(result.devConfigs).toEqual([
      { key: 'DevAnotherFlag', value: 'false' },
      { key: 'DevTestFlag', value: 'true' },
    ])
  })

  it('separates regular and dev configs correctly with nested object input', () => {
    const config = {
      Address: '127.0.0.1',
      Port: 4533,
      DevAutoLoginUsername: 'testuser',
      DevLogSourceLine: true,
      LastFM: {
        Enabled: true,
        ApiKey: 'secret123',
      },
    }

    const result = separateAndSortConfigs(config)

    expect(result.regularConfigs).toEqual([
      { key: 'Address', envVar: 'ND_ADDRESS', value: '127.0.0.1' },
      { key: 'LastFM.ApiKey', envVar: 'ND_LASTFM_APIKEY', value: 'secret123' },
      { key: 'LastFM.Enabled', envVar: 'ND_LASTFM_ENABLED', value: 'true' },
      { key: 'Port', envVar: 'ND_PORT', value: '4533' },
    ])

    expect(result.devConfigs).toEqual([
      {
        key: 'DevAutoLoginUsername',
        envVar: 'ND_DEVAUTOLOGINUSERNAME',
        value: 'testuser',
      },
      { key: 'DevLogSourceLine', envVar: 'ND_DEVLOGSOURCELINE', value: 'true' },
    ])
  })

  it('skips ConfigFile entries', () => {
    const configs = [
      { key: 'ConfigFile', value: '/path/to/config.toml' },
      { key: 'RegularKey', value: 'value' },
      { key: 'DevFlag', value: 'true' },
    ]

    const result = separateAndSortConfigs(configs)

    expect(result.regularConfigs).toEqual([
      { key: 'RegularKey', value: 'value' },
    ])
    expect(result.devConfigs).toEqual([{ key: 'DevFlag', value: 'true' }])
  })

  it('handles null/undefined input', () => {
    const result1 = separateAndSortConfigs(null)
    const result2 = separateAndSortConfigs(undefined)

    expect(result1.regularConfigs).toEqual([])
    expect(result1.devConfigs).toEqual([])
    expect(result2.regularConfigs).toEqual([])
    expect(result2.devConfigs).toEqual([])
  })
})

describe('escapeTomlKey', () => {
  it.each([
    ['regular_key', 'regular_key'],
    ['Key-with-hyphens', 'Key-with-hyphens'],
    ['persistence/sql_base_repository', '"persistence/sql_base_repository"'],
    ['Section.NestedKey', '"Section.NestedKey"'],
    ['key with spaces', '"key with spaces"'],
    ['key"with"quotes', '"key\\"with\\"quotes"'],
    ['path\\to\\file', '"path\\\\to\\\\file"'],
    ['', '""'],
    [null, 'null'],
  ])('escapes %j as %s', (input, expected) => {
    expect(escapeTomlKey(input)).toBe(expected)
  })
})
