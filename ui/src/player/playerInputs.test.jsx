import { describe, it, expect, vi, afterEach } from 'vitest'
import config from '../config'
import { playerInputs } from './playerInputs'

vi.mock('../config', () => ({ default: { enableReportRealPaths: true } }))

const inputKeys = (permissions) => playerInputs(permissions).map((i) => i.key)

describe('playerInputs', () => {
  afterEach(() => {
    config.enableReportRealPaths = true
  })

  it('shows Report Real Path to regular users when it is enabled', () => {
    expect(inputKeys('user')).toContain('reportRealPath')
  })

  it('hides Report Real Path from regular users when it is disabled', () => {
    config.enableReportRealPaths = false
    expect(inputKeys('user')).not.toContain('reportRealPath')
  })

  it('shows Report Real Path to admins when it is disabled', () => {
    config.enableReportRealPaths = false
    expect(inputKeys('admin')).toContain('reportRealPath')
  })
})
