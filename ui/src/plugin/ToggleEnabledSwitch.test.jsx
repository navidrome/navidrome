import React from 'react'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  waitForElementToBeRemoved,
} from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  record: {},
  toggleEnabled: vi.fn(),
  notify: vi.fn(),
  refresh: vi.fn(),
  resetPluginData: vi.fn(),
}))

vi.mock('react-admin', () => ({
  useUpdate: (resource, id, data) => [
    () => mocks.toggleEnabled(resource, id, data),
    { loading: false },
  ],
  useNotify: () => mocks.notify,
  useRefresh: () => mocks.refresh,
  useTranslate: () => (key) => key,
  useResourceContext: () => 'plugin',
  useRecordContext: () => mocks.record,
}))

vi.mock('../dataProvider', () => ({
  useDirectDataProvider: () => ({ resetPluginData: mocks.resetPluginData }),
}))

import ToggleEnabledSwitch from './ToggleEnabledSwitch'

const keepData = 'resources.plugin.actions.keepData'
const startFresh = 'resources.plugin.actions.startFresh'

describe('ToggleEnabledSwitch', () => {
  const rowClick = vi.fn()

  // Same nesting as a Datagrid row with rowClick
  const renderInRow = (record, props) => {
    mocks.record = { id: 'my-plugin', enabled: false, ...record }
    return render(
      <div onClick={rowClick}>
        <ToggleEnabledSwitch {...props} />
      </div>,
    )
  }
  const clickSwitch = () => fireEvent.click(screen.getByRole('checkbox'))
  const expectToggledTo = (enabled) => {
    expect(mocks.toggleEnabled).toHaveBeenCalledTimes(1)
    expect(mocks.toggleEnabled).toHaveBeenCalledWith('plugin', 'my-plugin', {
      enabled,
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    mocks.resetPluginData.mockResolvedValue({ data: { id: 'my-plugin' } })
  })

  it('enables right away when there is no leftover data', () => {
    renderInRow()
    clickSwitch()

    expectToggledTo(true)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('disables right away, even with leftover data', () => {
    renderInRow({ enabled: true, leftoverData: true })
    clickSwitch()

    expectToggledTo(false)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it.each([{ showLabel: false }, { showLabel: true }])(
    'asks before enabling when there is leftover data (%o)',
    (props) => {
      renderInRow({ leftoverData: true }, props)
      clickSwitch()

      expect(screen.getByRole('dialog')).toBeInTheDocument()
      expect(mocks.toggleEnabled).not.toHaveBeenCalled()
    },
  )

  it('does nothing on cancel', async () => {
    renderInRow({ leftoverData: true })
    clickSwitch()
    fireEvent.click(screen.getByText('ra.action.cancel'))

    await waitForElementToBeRemoved(() => screen.queryByRole('dialog'))
    expect(mocks.toggleEnabled).not.toHaveBeenCalled()
    expect(mocks.resetPluginData).not.toHaveBeenCalled()
  })

  it('enables without resetting when the data is kept', () => {
    renderInRow({ leftoverData: true })
    clickSwitch()
    fireEvent.click(screen.getByText(keepData))

    expectToggledTo(true)
    expect(mocks.resetPluginData).not.toHaveBeenCalled()
  })

  it('enables only after the reset is done when starting fresh', async () => {
    let finishReset
    mocks.resetPluginData.mockReturnValue(
      new Promise((resolve) => (finishReset = resolve)),
    )
    renderInRow({ leftoverData: true })
    clickSwitch()
    fireEvent.click(screen.getByText(startFresh))

    expect(mocks.resetPluginData).toHaveBeenCalledWith('my-plugin')
    expect(screen.getByRole('checkbox', { hidden: true })).toBeDisabled()
    expect(mocks.toggleEnabled).not.toHaveBeenCalled()

    await act(async () => finishReset({ data: {} }))

    expectToggledTo(true)
  })

  it('does not enable when the reset fails', async () => {
    mocks.resetPluginData.mockRejectedValue(new Error('Conflict'))
    renderInRow({ leftoverData: true })
    clickSwitch()
    fireEvent.click(screen.getByText(startFresh))

    await waitFor(() =>
      expect(mocks.notify).toHaveBeenCalledWith(
        'resources.plugin.notifications.resetDataError',
        { type: 'warning' },
      ),
    )
    expect(mocks.refresh).toHaveBeenCalled()
    expect(mocks.toggleEnabled).not.toHaveBeenCalled()
  })

  it.each([
    ['the text', () => screen.getByText(/leftoverDataContent/)],
    ['the cancel button', () => screen.getByText('ra.action.cancel')],
    ['the keep button', () => screen.getByText(keepData)],
    ['the start fresh button', () => screen.getByText(startFresh)],
    ['the backdrop', () => screen.getByRole('dialog').parentElement],
  ])('does not open the plugin page on a click on %s', async (_, target) => {
    const { container } = renderInRow({ leftoverData: true })
    clickSwitch()
    await act(async () => {
      fireEvent.click(target())
    })

    expect(rowClick).not.toHaveBeenCalled()
    fireEvent.click(container.firstChild)
    expect(rowClick).toHaveBeenCalledTimes(1)
  })
})
