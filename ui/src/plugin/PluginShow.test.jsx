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

const page = () => (
  <ThemeProvider theme={createMuiTheme()}>
    <PluginShow />
  </ThemeProvider>
)

const renderPlugin = (fields, permissions = { users: {}, auth: {} }) => {
  mocks.record = {
    id: 'oidc',
    manifest: JSON.stringify({ name: 'OIDC', permissions }),
    ...fields,
  }
  return render(page())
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

describe('<PluginShow /> allowed hosts', () => {
  const restrictSwitch = 'resources.plugin.fields.restrictHosts'
  const hostsField = 'resources.plugin.fields.allowedHosts'

  beforeEach(() => mocks.update.mockClear())

  it.each([['http'], ['websocket']])(
    'shows and saves them for a plugin with only the %s permission',
    async (permission) => {
      renderPlugin({}, { [permission]: {} })
      await userEvent.click(screen.getByLabelText(restrictSwitch))
      expect(await save()).toMatchObject({
        restrictHosts: true,
        allowedHosts: '[]',
      })
    },
  )

  it('leaves them out for a plugin without a network permission', async () => {
    renderPlugin(
      { restrictHosts: true, allowedHosts: '["a.com"]' },
      { users: {} },
    )
    expect(screen.queryByLabelText(restrictSwitch)).toBeNull()

    await userEvent.click(screen.getByLabelText(allUsersSwitch))
    const saved = await save()
    expect(saved).not.toHaveProperty('restrictHosts')
    expect(saved).not.toHaveProperty('allowedHosts')
  })

  it('shows the saved list and saves the edited one without blank lines', async () => {
    renderPlugin(
      { restrictHosts: true, allowedHosts: '["a.com","10.0.0.0/8"]' },
      { http: {} },
    )
    expect(screen.getByLabelText(restrictSwitch)).toBeChecked()
    expect(screen.getByLabelText(hostsField)).toHaveValue('a.com\n10.0.0.0/8')

    await userEvent.type(
      screen.getByLabelText(hostsField),
      '{enter}{enter}  *.b.com  {enter}',
    )
    expect(await save()).toMatchObject({
      restrictHosts: true,
      allowedHosts: '["a.com","10.0.0.0/8","*.b.com"]',
    })
  })

  it('disables the list but keeps its content when the limit is off', async () => {
    renderPlugin(
      { restrictHosts: true, allowedHosts: '["a.com"]' },
      { http: {} },
    )
    expect(screen.getByLabelText(hostsField)).toBeEnabled()
    await userEvent.click(screen.getByLabelText(restrictSwitch))

    expect(screen.getByLabelText(hostsField)).toBeDisabled()
    expect(await save()).toMatchObject({
      restrictHosts: false,
      allowedHosts: '["a.com"]',
    })
  })

  it('shows an empty list when the stored one is broken', () => {
    renderPlugin(
      { restrictHosts: true, allowedHosts: '["a.com"' },
      { http: {} },
    )
    expect(screen.getByLabelText(hostsField)).toHaveValue('')
  })

  it('follows a refreshed record only while there are no unsaved edits', async () => {
    const { rerender } = renderPlugin(
      { restrictHosts: true, allowedHosts: '["a.com"]' },
      { http: {} },
    )
    mocks.record = { ...mocks.record, allowedHosts: '["b.com"]' }
    rerender(page())
    expect(screen.getByLabelText(hostsField)).toHaveValue('b.com')

    await userEvent.type(screen.getByLabelText(hostsField), '.br')
    mocks.record = { ...mocks.record, allowedHosts: '["c.com"]' }
    rerender(page())
    expect(screen.getByLabelText(hostsField)).toHaveValue('b.com.br')
  })

  it('shows what each network permission asks for, without repeats', () => {
    renderPlugin(
      {},
      {
        http: { reason: 'Sync', requiredHosts: ['a.com', 'b.com'] },
        websocket: { reason: 'Sync', requiredHosts: ['b.com', 'c.com'] },
      },
    )
    expect(screen.getAllByText(/messages\.permissionReason/)).toHaveLength(1)
    expect(screen.getByText(/messages\.requiredHosts/)).toHaveTextContent(
      /: a\.com, b\.com, c\.com$/,
    )
  })

  it('shows both reasons when they differ, and no hosts line without hosts', () => {
    renderPlugin(
      {},
      { http: { reason: 'Sync' }, websocket: { reason: 'Push' } },
    )
    expect(screen.getByText(/: Sync$/)).toBeInTheDocument()
    expect(screen.getByText(/: Push$/)).toBeInTheDocument()
    expect(screen.queryByText(/messages\.requiredHosts/)).toBeNull()
  })
})

describe('<PluginShow /> SQLite size limit', () => {
  const sizeField = 'resources.plugin.fields.sqliteMaxSize'

  beforeEach(() => mocks.update.mockClear())

  it('shows the requested size and saves the edited limit', async () => {
    renderPlugin(
      { sqliteMaxSize: 16000 },
      { sqlite: { reason: 'Index plays', maxSize: '10MB' } },
    )
    expect(screen.getByText(/: Index plays$/)).toBeInTheDocument()
    expect(screen.getByText(/messages\.sqliteRequestedSize/)).toHaveTextContent(
      /: 10MB$/,
    )
    expect(screen.getByLabelText(sizeField)).toHaveValue('16KB')

    await userEvent.clear(screen.getByLabelText(sizeField))
    await userEvent.type(screen.getByLabelText(sizeField), ' 5MB ')
    expect(await save()).toMatchObject({ sqliteMaxSize: '5MB' })
  })

  it('shows the default size and an empty limit, and saves the empty limit', async () => {
    renderPlugin({}, { sqlite: {} })
    expect(screen.getByText(/messages\.sqliteRequestedSize/)).toHaveTextContent(
      /: 1MiB$/,
    )
    expect(screen.getByLabelText(sizeField)).toHaveValue('')

    await userEvent.type(screen.getByLabelText(sizeField), '2KB')
    await userEvent.clear(screen.getByLabelText(sizeField))
    expect(await save()).toMatchObject({ sqliteMaxSize: '' })
  })

  it.each([
    [1048576, '1MiB'],
    [3000000, '3MB'],
    [2 ** 30, '1GiB'],
    [1500, '1500B'],
  ])('shows a stored limit of %d bytes as %s', (bytes, text) => {
    renderPlugin({ sqliteMaxSize: bytes }, { sqlite: {} })
    expect(screen.getByLabelText(sizeField)).toHaveValue(text)
  })

  it('leaves it out for a plugin without the sqlite permission', async () => {
    renderPlugin({ sqliteMaxSize: 16000 }, { users: {} })
    expect(screen.queryByLabelText(sizeField)).toBeNull()

    await userEvent.click(screen.getByLabelText(allUsersSwitch))
    expect(await save()).not.toHaveProperty('sqliteMaxSize')
  })
})
