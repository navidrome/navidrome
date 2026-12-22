import React from 'react'
import { Provider } from 'react-redux'
import { createStore } from 'redux'
import mediaQuery from 'css-mediaquery'
import { renderHook } from '@testing-library/react-hooks'
import { render, screen } from '@testing-library/react'
import { createMuiTheme, ThemeProvider } from '@material-ui/core/styles'
import Switch from '@material-ui/core/Switch'
import themes from './index'
import useCurrentTheme from './useCurrentTheme'
import { themeReducer } from '../reducers/themeReducer'
import { AUTO_THEME_ID } from '../consts'

function createMatchMedia(theme) {
  return (query) => ({
    matches: mediaQuery.match(query, { 'prefers-color-scheme': theme }),
    addListener: () => {},
    removeListener: () => {},
  })
}

beforeEach(() => {
  document.body.style.backgroundColor = ''
})

const renderWithTheme = (theme) =>
  renderHook(() => useCurrentTheme(), {
    wrapper: ({ children }) => (
      <Provider store={createStore(themeReducer, { theme })}>
        {children}
      </Provider>
    ),
  })

describe('useCurrentTheme', () => {
  it.each([
    ['light', AUTO_THEME_ID, 'Light'],
    ['dark', AUTO_THEME_ID, 'Dark'],
    ['light', 'DarkTheme', 'Dark'],
    ['dark', 'LightTheme', 'Light'],
    ['dark', 'SpotifyTheme', 'Spotify-ish'],
  ])(
    'with user preference %s and stored theme %s, uses %s',
    (preference, theme, expected) => {
      window.matchMedia = createMatchMedia(preference)
      const { result } = renderWithTheme(theme)
      expect(result.current.themeName).toMatch(expected)
    },
  )

  it.each([
    ['DarkTheme', 'rgb(48, 48, 48)'],
    ['LightTheme', 'rgb(250, 250, 250)'],
    ['SpotifyTheme', 'rgb(18, 18, 18)'],
  ])('sets the body background for %s', (theme, expected) => {
    window.matchMedia = createMatchMedia('dark')
    renderWithTheme(theme)
    expect(document.body.style.backgroundColor).toBe(expected)
  })

  describe('switch color', () => {
    it.each(Object.keys(themes))(
      'renders switches with the primary color in %s',
      (theme) => {
        const { result } = renderWithTheme(theme)
        render(
          <ThemeProvider theme={createMuiTheme(result.current)}>
            <Switch checked onChange={() => {}} />
          </ThemeProvider>,
        )
        const switchBase = screen
          .getByRole('checkbox')
          .closest('.MuiSwitch-switchBase')
        expect(switchBase.classList).toContain('MuiSwitch-colorPrimary')
      },
    )
  })
})
