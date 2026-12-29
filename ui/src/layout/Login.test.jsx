import React from 'react'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, beforeEach, afterEach, vi } from 'vitest'
import { Provider } from 'react-redux'
import { createStore } from 'redux'
import { createMuiTheme } from '@material-ui/core/styles'
import Login from './Login'
import config from '../config'
import { restoreReturnPath } from '../loginReturnPath'
import { rememberLogout } from '../authProvider'

const mocks = vi.hoisted(() => ({
  checkAuth: vi.fn(),
  location: {},
  notify: vi.fn(),
  push: vi.fn(),
  replace: vi.fn(),
}))

vi.mock('react-admin', () => ({
  createMuiTheme: (theme) => theme,
  useCheckAuth: () => mocks.checkAuth,
  useLogin: () => vi.fn(() => Promise.resolve()),
  useNotify: () => mocks.notify,
  useTranslate: () => (x) => x,
  useVersion: () => 1,
}))

vi.mock('react-router-dom', () => ({
  useHistory: () => ({ push: mocks.push, replace: mocks.replace }),
  useLocation: () => mocks.location,
}))

vi.mock('../themes/useCurrentTheme', () => ({
  default: () => createMuiTheme({}),
}))

vi.mock('./Notification', () => ({
  default: () => <div />,
}))

const renderLogin = (location = {}) =>
  render(
    <Provider store={createStore(() => ({}))}>
      <Login location={location} />
    </Provider>,
  )

describe('<Login />', () => {
  beforeEach(() => {
    mocks.checkAuth.mockReset()
    mocks.checkAuth.mockRejectedValue()
    mocks.notify.mockReset()
    mocks.push.mockReset()
    mocks.replace.mockReset()
  })

  it('replaces the login page with the home page when already signed in', async () => {
    mocks.checkAuth.mockResolvedValue()

    renderLogin()

    await waitFor(() => expect(mocks.replace).toHaveBeenCalledWith('/'))
    expect(mocks.checkAuth).toHaveBeenCalledWith({}, false)
    expect(mocks.push).not.toHaveBeenCalled()
  })

  it('shows the login form when the user is not signed in', async () => {
    mocks.checkAuth.mockRejectedValue()

    renderLogin()

    await waitFor(() => expect(mocks.checkAuth).toHaveBeenCalledWith({}, false))
    expect(screen.getByText('ra.auth.sign_in')).toBeInTheDocument()
    expect(mocks.replace).not.toHaveBeenCalled()
    expect(mocks.push).not.toHaveBeenCalled()
  })

  describe('plugin logins', () => {
    afterEach(() => {
      delete config.pluginLogins
      delete config.loginError
      config.hidePasswordLogin = false
      config.firstTime = false
    })

    it('links one button to each plugin login', async () => {
      config.pluginLogins = [
        { label: 'Sign in with Google', url: '/auth/plugin/oidc/google/login' },
        { label: 'Sign in with GitHub', url: '/auth/plugin/oidc/github/login' },
      ]

      renderLogin()

      await waitFor(() =>
        expect(screen.getByText('Sign in with Google')).toBeInTheDocument(),
      )
      expect(
        screen.getByRole('link', { name: 'Sign in with Google' }),
      ).toHaveAttribute('href', '/auth/plugin/oidc/google/login')
      expect(
        screen.getByRole('link', { name: 'Sign in with GitHub' }),
      ).toHaveAttribute('href', '/auth/plugin/oidc/github/login')
    })

    it('keeps the username field from validating when a plugin button is pressed', async () => {
      config.pluginLogins = [
        { label: 'Sign in with Google', url: '/auth/plugin/oidc/google/login' },
      ]
      renderLogin()
      const button = await screen.findByRole('link', {
        name: 'Sign in with Google',
      })
      expect(document.activeElement).toHaveAttribute('name', 'username')

      await userEvent.pointer({ keys: '[MouseLeft>]', target: button })

      expect(screen.queryByText('ra.validation.required')).toBeNull()
    })

    describe('after leaving the page for a plugin login', () => {
      const clickPluginLogin = async (state) => {
        mocks.location = { state }
        config.pluginLogins = [{ label: 'Sign in with Google', url: '#idp' }]
        const { unmount } = renderLogin()
        await userEvent.click(
          await screen.findByRole('link', { name: 'Sign in with Google' }),
        )
        unmount()
        window.location.hash = ''
      }

      afterEach(() => {
        mocks.location = {}
        delete config.session
        window.location.hash = ''
      })

      it.each([
        ['succeeds', { session: { id: '1' } }],
        ['is refused', { loginError: 'failed' }],
      ])('returns to the same page when it %s', async (_, outcome) => {
        await clickPluginLogin({
          nextPathname: '/song',
          nextSearch: '?sort=title',
        })

        Object.assign(config, outcome)
        restoreReturnPath()

        expect(window.location.hash).toBe('#/song?sort=title')
      })

      it('forgets the page when the user comes back without finishing it', async () => {
        await clickPluginLogin({ nextPathname: '/song' })

        restoreReturnPath()
        expect(window.location.hash).toBe('')

        config.session = { id: '1' }
        restoreReturnPath()
        expect(window.location.hash).toBe('')
      })

      it('forgets the page of an earlier login when there is none to return to', async () => {
        await clickPluginLogin({ nextPathname: '/song' })
        await clickPluginLogin(undefined)

        config.session = { id: '1' }
        restoreReturnPath()

        expect(window.location.hash).toBe('#/')
      })
    })

    it('does not show plugin logins on the first-time admin form', async () => {
      config.firstTime = true
      config.pluginLogins = [
        { label: 'Sign in with Google', url: '/auth/plugin/oidc/google/login' },
      ]

      renderLogin()

      await waitFor(() =>
        expect(
          screen.getByText('ra.auth.buttonCreateAdmin'),
        ).toBeInTheDocument(),
      )
      expect(screen.queryByText('Sign in with Google')).not.toBeInTheDocument()
    })

    describe('with hidePasswordLogin', () => {
      beforeEach(() => {
        config.hidePasswordLogin = true
        config.pluginLogins = [{ label: 'Sign in with Google', url: '#idp' }]
      })

      it('shows only the plugin logins', async () => {
        renderLogin()

        expect(
          await screen.findByRole('link', { name: 'Sign in with Google' }),
        ).toBeInTheDocument()
        expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
        expect(screen.queryByText('ra.auth.sign_in')).not.toBeInTheDocument()
      })

      it.each([[[]], [undefined]])(
        'keeps the password form when the plugin logins are %j',
        async (pluginLogins) => {
          config.pluginLogins = pluginLogins

          renderLogin()

          expect(await screen.findByText('ra.auth.sign_in')).toBeInTheDocument()
        },
      )

      it('shows the password form when the URL asks for it', async () => {
        renderLogin({ search: '?password' })

        expect(await screen.findByText('ra.auth.sign_in')).toBeInTheDocument()
        expect(
          screen.getByRole('link', { name: 'Sign in with Google' }),
        ).toBeInTheDocument()
      })

      describe('and a single plugin login', () => {
        const visit = { state: { nextPathname: '/song', nextSearch: '?a=b' } }

        // Settles the promise chain that starts the redirect
        const openLogin = async (location) => {
          const { unmount } = renderLogin(location)
          await act(async () => {})
          const { hash } = window.location
          unmount()
          window.location.hash = ''
          return hash
        }

        afterEach(() => {
          vi.useRealTimers()
          sessionStorage.clear()
          localStorage.clear()
          delete config.session
          window.location.hash = ''
        })

        it('opens it without a click, then returns to the page', async () => {
          expect(await openLogin(visit)).toBe('#idp')

          config.session = { id: '1' }
          restoreReturnPath()
          expect(window.location.hash).toBe('#/song?a=b')
        })

        it.each([
          ['when the login page itself was opened', {}, {}],
          [
            'when the URL asks for the password form',
            { ...visit, search: '?password' },
            {},
          ],
          ['after a failed login', visit, { loginError: 'failed' }],
          [
            'when the password form is shown',
            visit,
            { hidePasswordLogin: false },
          ],
          ['on the first-time admin form', visit, { firstTime: true }],
          [
            'when there is another plugin login',
            visit,
            {
              pluginLogins: [
                { label: 'Sign in with Google', url: '#idp' },
                { label: 'Sign in with GitHub', url: '#other' },
              ],
            },
          ],
        ])('waits for a click %s', async (_, location, overrides) => {
          Object.assign(config, overrides)

          expect(await openLogin(location)).toBe('')
        })

        it('waits for a click when a user already signed in opens the page', async () => {
          mocks.checkAuth.mockResolvedValue()

          expect(await openLogin(visit)).toBe('')
        })

        it('waits for a click after a logout in another tab', async () => {
          rememberLogout()

          expect(await openLogin(visit)).toBe('')
        })

        it('stays on the page when the URL is changed to ask for the password form', async () => {
          vi.useFakeTimers({ toFake: ['Date'] })
          await openLogin(visit)
          const store = createStore(() => ({}))
          const page = (location) => (
            <Provider store={store}>
              <Login location={location} />
            </Provider>
          )
          const { rerender } = render(page(visit))
          await act(async () => {})

          vi.advanceTimersByTime(60_000)
          rerender(page({ search: '?password' }))
          await act(async () => {})

          expect(window.location.hash).toBe('')
          expect(screen.getByText('ra.auth.sign_in')).toBeInTheDocument()
        })

        it('does not loop when the login comes back without a session', async () => {
          vi.useFakeTimers({ toFake: ['Date'] })
          expect(await openLogin(visit)).toBe('#idp')

          vi.advanceTimersByTime(5_000)
          expect(await openLogin(visit)).toBe('')

          vi.advanceTimersByTime(60_000)
          expect(await openLogin(visit)).toBe('#idp')
        })
      })
    })

    it.each([
      ['not_allowed', 'ra.auth.pluginLoginNotAllowed'],
      ['failed', 'ra.auth.pluginLoginFailed'],
      ['unknown_key', 'ra.auth.pluginLoginFailed'],
    ])('shows the %s plugin login error once', async (loginError, message) => {
      config.loginError = loginError

      const { unmount } = renderLogin()
      await waitFor(() =>
        expect(mocks.notify).toHaveBeenCalledWith(message, 'warning'),
      )
      unmount()

      renderLogin()
      await waitFor(() => expect(mocks.checkAuth).toHaveBeenCalledTimes(2))
      expect(mocks.notify).toHaveBeenCalledTimes(1)
    })

    it('shows no error when the server sent none', async () => {
      renderLogin()
      await waitFor(() => expect(mocks.checkAuth).toHaveBeenCalled())
      expect(mocks.notify).not.toHaveBeenCalled()
    })
  })
})
