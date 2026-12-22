import React from 'react'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, afterEach, vi } from 'vitest'
import UserMenu from './UserMenu'
import config from '../config'

vi.mock('react-admin', () => ({
  useTranslate: () => (x) => x,
  useGetIdentity: () => ({ loaded: false }),
}))

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
}))

vi.mock('../authProvider', () => ({
  default: { checkAuth: () => Promise.reject() },
}))

const user = { id: '1', username: 'jane', subsonicSalt: 's' }

const openMenu = async () => {
  render(<UserMenu logout={<div>logout</div>} />)
  await userEvent.click(screen.getByRole('button'))
}

describe('<UserMenu />', () => {
  afterEach(() => {
    delete config.auth
    delete config.session
    delete config.extAuthLogoutURL
  })

  it('shows Logout to a user who logged in through a plugin', async () => {
    config.session = { ...user, token: 'jwt' }

    await openMenu()

    expect(screen.getByText('logout')).toBeInTheDocument()
  })

  it('hides Logout from a reverse proxy user when there is no proxy logout URL', async () => {
    config.auth = user

    await openMenu()

    expect(screen.queryByText('logout')).not.toBeInTheDocument()
  })
})
