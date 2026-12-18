import React from 'react'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMuiTheme, ThemeProvider } from '@material-ui/core/styles'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PluginShow from './PluginShow'

const mocks = vi.hoisted(() => ({ record: {}, update: vi.fn() }))

vi.mock('react-admin', () => ({
  ShowContextProvider: ({ children }) => children,
  Title: () => null,
  useGetList: () => ({ data: {}, loading: false }),
  useNotify: () => vi.fn(),
  useRefresh: () => vi.fn(),
  useShowContext: () => ({ record: mocks.record }),
  useShowController: () => ({}),
  useTranslate: () => (key) => key,
  useUpdate: () => [mocks.update, { loading: false }],
}))
vi.mock('../common', () => ({ Title: () => null, useResourceRefresh: vi.fn() }))
vi.mock('./StatusCard', () => ({ StatusCard: () => null }))
vi.mock('./InfoCard', () => ({ InfoCard: () => null }))

const linkSwitch = 'resources.plugin.fields.linkByUsername'
const createSwitch = 'resources.plugin.fields.createUsers'
const allUsersSwitch = 'resources.plugin.fields.allUsers'

const renderPlugin = (fields, permissions = { users: {}, auth: {} }) => {
  mocks.record = {
    id: 'oidc',
    manifest: JSON.stringify({ name: 'OIDC', permissions }),
    ...fields,
  }
  render(
    <ThemeProvider theme={createMuiTheme()}>
      <PluginShow />
    </ThemeProvider>,
  )
}

const save = async () => {
  await userEvent.click(screen.getByRole('button', { name: 'ra.action.save' }))
  return mocks.update.mock.calls[0][2]
}

describe('<PluginShow /> login settings', () => {
  beforeEach(() => mocks.update.mockClear())

  it('shows the saved settings and saves the changed ones', async () => {
    renderPlugin({ allUsers: true, linkByUsername: true })
    expect(screen.getByLabelText(linkSwitch)).toBeChecked()
    expect(screen.getByLabelText(createSwitch)).not.toBeChecked()

    await userEvent.click(screen.getByLabelText(linkSwitch))
    await userEvent.click(screen.getByLabelText(createSwitch))

    expect(await save()).toMatchObject({
      linkByUsername: false,
      createUsers: true,
    })
  })

  it('stops creating users when the plugin is no longer allowed for all users', async () => {
    renderPlugin({ allUsers: true, createUsers: true })
    await userEvent.click(screen.getByLabelText(allUsersSwitch))

    expect(screen.getByLabelText(createSwitch)).toBeDisabled()
    expect(await save()).toMatchObject({ allUsers: false, createUsers: false })
  })

  it('leaves them out for a plugin that does not log users in', async () => {
    renderPlugin({}, { users: {} })
    expect(screen.queryByLabelText(linkSwitch)).toBeNull()

    await userEvent.click(screen.getByLabelText(allUsersSwitch))
    expect(await save()).not.toHaveProperty('linkByUsername')
  })
})
