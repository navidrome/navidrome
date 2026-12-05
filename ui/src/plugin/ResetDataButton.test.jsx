import React from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { ThemeProvider, createTheme } from '@material-ui/core/styles'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  record: {},
  notify: vi.fn(),
  refresh: vi.fn(),
  resetPluginData: vi.fn(),
}))

vi.mock('react-admin', async () => ({
  ...(await vi.importActual('react-admin')),
  useNotify: () => mocks.notify,
  useRefresh: () => mocks.refresh,
  useTranslate: () => (key) => key,
  useRecordContext: () => mocks.record,
}))

vi.mock('../dataProvider', () => ({
  useDirectDataProvider: () => ({ resetPluginData: mocks.resetPluginData }),
}))

import ResetDataButton from './ResetDataButton'

describe('ResetDataButton', () => {
  const renderButton = (record, permissions) => {
    mocks.record = { id: 'my-plugin', enabled: false, ...record }
    render(
      <ThemeProvider theme={createTheme()}>
        <ResetDataButton manifest={{ permissions }} />
      </ThemeProvider>,
    )
  }
  const button = () =>
    screen.queryByRole('button', { name: 'resources.plugin.actions.resetData' })

  beforeEach(() => {
    vi.clearAllMocks()
    mocks.resetPluginData.mockResolvedValue({ data: { id: 'my-plugin' } })
  })

  it.each(['kvstore', 'storage', 'taskqueue'])(
    'is shown for plugins with the %s permission',
    (permission) => {
      renderButton({}, { [permission]: {} })
      expect(button()).toBeEnabled()
    },
  )

  it('is shown when there is leftover data', () => {
    renderButton({ leftoverData: true })
    expect(button()).toBeEnabled()
  })

  it('is hidden for plugins that store no data', () => {
    renderButton({}, { http: {}, cache: {} })
    expect(button()).not.toBeInTheDocument()
  })

  it('is disabled, with an explanation, while the plugin is enabled', async () => {
    renderButton({ enabled: true }, { kvstore: {} })
    expect(button()).toBeDisabled()

    fireEvent.mouseOver(button().parentElement)
    expect(
      await screen.findByText('resources.plugin.actions.resetDataDisabled'),
    ).toBeInTheDocument()
  })

  it('resets the data only after confirmation', async () => {
    renderButton({}, { kvstore: {} })
    fireEvent.click(button())
    expect(mocks.resetPluginData).not.toHaveBeenCalled()

    fireEvent.click(screen.getByText('ra.action.confirm'))

    expect(mocks.resetPluginData).toHaveBeenCalledWith('my-plugin')
    await waitFor(() => expect(mocks.refresh).toHaveBeenCalled())
    expect(mocks.notify).toHaveBeenCalledWith(
      'resources.plugin.notifications.dataReset',
      { type: 'info' },
    )
  })

  it('reports a failed reset', async () => {
    mocks.resetPluginData.mockRejectedValue(new Error('Conflict'))
    renderButton({}, { kvstore: {} })
    fireEvent.click(button())
    fireEvent.click(screen.getByText('ra.action.confirm'))

    await waitFor(() => expect(mocks.refresh).toHaveBeenCalled())
    expect(mocks.notify.mock.calls).toEqual([
      ['resources.plugin.notifications.resetDataError', { type: 'warning' }],
    ])
  })
})
