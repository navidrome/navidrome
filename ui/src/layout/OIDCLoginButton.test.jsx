import React from 'react'
import { render, screen, cleanup } from '@testing-library/react'
import { describe, it, expect, afterEach, vi } from 'vitest'
import config from '../config'
import OIDCLoginButton from './OIDCLoginButton'

vi.mock('react-admin', () => ({ useTranslate: () => (key) => key }))
vi.mock('../config', () => ({ default: {} }))
vi.mock('../utils', () => ({ baseUrl: (path) => `/music${path}` }))

describe('OIDCLoginButton', () => {
  afterEach(() => {
    cleanup()
    delete config.oidcEnabled
    delete config.oidcButtonText
  })

  it('is hidden when OIDC is disabled', () => {
    render(<OIDCLoginButton />)
    expect(screen.queryByText('ra.auth.sign_in_sso')).toBeNull()
  })

  it('links to the login endpoint under the base path', () => {
    config.oidcEnabled = true
    render(<OIDCLoginButton />)
    expect(screen.getByRole('link').getAttribute('href')).toBe(
      '/music/auth/oidc/login',
    )
  })

  it('uses the configured button text in place of the translation', () => {
    config.oidcEnabled = true
    config.oidcButtonText = 'Sign in with Pocket ID'
    render(<OIDCLoginButton />)
    expect(
      screen.getByRole('link', { name: 'Sign in with Pocket ID' }),
    ).toBeInTheDocument()
    expect(screen.queryByText('ra.auth.sign_in_sso')).toBeNull()
  })
})
