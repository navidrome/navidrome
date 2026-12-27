import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Provider } from 'react-redux'
import { createStore } from 'redux'
import Logout from './Logout'
import { hasLoggedOut } from '../authProvider'

vi.mock('react-admin', () => ({
  Logout: () => <button>logout</button>,
}))

describe('<Logout />', () => {
  afterEach(() => localStorage.clear())

  it('remembers that the user chose to log out', () => {
    render(
      <Provider store={createStore(() => ({}))}>
        <Logout />
      </Provider>,
    )
    expect(hasLoggedOut()).toBe(false)

    fireEvent.click(screen.getByText('logout'))

    expect(hasLoggedOut()).toBe(true)
  })
})
