import * as React from 'react'
import { render, screen } from '@testing-library/react'
import UserEdit from './UserEdit'
import { describe, it, expect, vi } from 'vitest'
import { renewQueueCredentials } from '../actions'

const defaultUser = {
  id: 'user1',
  userName: 'testuser',
  name: 'Test User',
  email: 'test@example.com',
  isAdmin: false,
  libraries: [
    { id: 1, name: 'Library 1', path: '/music1' },
    { id: 2, name: 'Library 2', path: '/music2' },
  ],
  lastLoginAt: '2023-01-01T12:00:00Z',
  lastAccessAt: '2023-01-02T12:00:00Z',
  updatedAt: '2023-01-03T12:00:00Z',
  createdAt: '2023-01-04T12:00:00Z',
}

const adminUser = {
  ...defaultUser,
  id: 'admin1',
  userName: 'admin',
  name: 'Admin User',
  isAdmin: true,
}

const hooks = vi.hoisted(() => ({
  save: null,
  formData: {},
  mutate: vi.fn(),
  notify: vi.fn(),
  redirect: vi.fn(),
  refresh: vi.fn(),
  dispatch: vi.fn(),
}))

vi.mock('react-redux', () => ({ useDispatch: () => hooks.dispatch }))

// Mock React-Admin completely with simpler implementations
vi.mock('react-admin', () => ({
  Edit: ({ children, title }) => (
    <div data-testid="edit-component">
      {title}
      {children}
    </div>
  ),
  SimpleForm: ({ children, save }) => {
    hooks.save = save
    return <form data-testid="simple-form">{children}</form>
  },
  TextInput: ({ source }) => <input data-testid={`text-input-${source}`} />,
  BooleanInput: ({ source }) => (
    <input type="checkbox" data-testid={`boolean-input-${source}`} />
  ),
  PasswordInput: ({ source }) => (
    <input type="password" data-testid={`password-input-${source}`} />
  ),
  Toolbar: ({ children }) => <div data-testid="toolbar">{children}</div>,
  SaveButton: () => <button data-testid="save-button">Save</button>,
  FormDataConsumer: ({ children }) => children({ formData: hooks.formData }),
  Typography: ({ children }) => <p>{children}</p>,
  required: () => () => null,
  email: () => () => null,
  useMutation: () => [hooks.mutate],
  useNotify: () => hooks.notify,
  useRedirect: () => hooks.redirect,
  useRefresh: () => hooks.refresh,
  usePermissions: () => ({ permissions: 'admin' }),
  useTranslate: () => (key) => key,
}))

vi.mock('./LibrarySelectionField.jsx', () => ({
  LibrarySelectionField: () => <div data-testid="library-selection-field" />,
}))

vi.mock('./DeleteUserButton', () => ({
  __esModule: true,
  default: () => <button data-testid="delete-user-button">Delete</button>,
}))

vi.mock('../common', () => ({
  Title: ({ subTitle }) => <div data-testid="title">{subTitle}</div>,
  ReadOnlyDateField: ({ source }) => (
    <div data-testid={`date-field-${source}`}>Date</div>
  ),
}))

// Mock Material-UI
vi.mock('@material-ui/core/styles', () => ({
  makeStyles: () => () => ({}),
}))

vi.mock('@material-ui/core', () => ({
  Typography: ({ children }) => <p>{children}</p>,
}))

describe('<UserEdit />', () => {
  it('shows admin-only inputs to admins', () => {
    render(<UserEdit id="user1" permissions="admin" />)

    expect(screen.getByTestId('text-input-userName')).toBeInTheDocument()
    expect(screen.getByTestId('boolean-input-isAdmin')).toBeInTheDocument()
  })

  it('hides admin-only inputs from non-admin users', () => {
    render(<UserEdit id="user1" permissions="user" />)

    expect(screen.queryByTestId('text-input-userName')).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('boolean-input-isAdmin'),
    ).not.toBeInTheDocument()
    expect(screen.getByTestId('text-input-name')).toBeInTheDocument()
    expect(screen.getByTestId('text-input-email')).toBeInTheDocument()
  })

  describe('current password', () => {
    beforeEach(() => {
      localStorage.setItem('userId', 'user1')
    })

    afterEach(() => {
      hooks.formData = {}
      localStorage.removeItem('userId')
    })

    it('is asked when users change a password they know', () => {
      hooks.formData = { changePassword: true }
      render(<UserEdit id="user1" permissions="user" />)

      expect(
        screen.getByTestId('password-input-currentPassword'),
      ).toBeInTheDocument()
    })

    it('is not asked when the password was auto-generated', () => {
      hooks.formData = { changePassword: true, autogenPassword: true }
      render(<UserEdit id="user1" permissions="user" />)

      expect(
        screen.queryByTestId('password-input-currentPassword'),
      ).not.toBeInTheDocument()
      expect(screen.getByTestId('password-input-password')).toBeInTheDocument()
    })
  })

  describe('save', () => {
    beforeEach(() => {
      vi.clearAllMocks()
      hooks.save = null
    })

    it('notifies success and redirects when the update succeeds', async () => {
      hooks.mutate.mockResolvedValue({ data: defaultUser })
      render(<UserEdit id="user1" permissions="admin" />)

      await hooks.save({ id: 'user1', name: 'New Name' })

      expect(hooks.notify).toHaveBeenCalledWith(
        'resources.user.notifications.updated',
        'info',
        { smart_count: 1 },
      )
      expect(hooks.redirect).toHaveBeenCalledWith('/user')
    })

    describe('player queue', () => {
      const values = { id: 'user1', password: 'new' }
      // The data provider stores the new token
      const storeNewToken = () =>
        localStorage.setItem('subsonic-token', 'new-token')

      beforeEach(() => {
        localStorage.setItem('subsonic-token', 'old-token')
      })

      afterEach(() => {
        localStorage.removeItem('subsonic-token')
      })

      it.each([
        ['the update succeeds', async () => storeNewToken()],
        [
          'only the library update fails',
          async () => {
            storeNewToken()
            throw new Error('Forbidden')
          },
        ],
      ])('gets the new credentials when %s', async (_, update) => {
        hooks.mutate.mockImplementation(update)
        render(<UserEdit id="user1" permissions="admin" />)
        await hooks.save(values)
        expect(hooks.dispatch).toHaveBeenCalledWith(renewQueueCredentials())
      })

      it.each([
        ['the credentials do not change', async () => {}],
        [
          'the session ends',
          async () => {
            localStorage.removeItem('subsonic-token')
            throw new Error('Unauthorized')
          },
        ],
      ])('stays the same when %s', async (_, update) => {
        hooks.mutate.mockImplementation(update)
        render(<UserEdit id="user1" permissions="admin" />)
        await hooks.save(values)
        expect(hooks.notify).toHaveBeenCalled()
        expect(hooks.dispatch).not.toHaveBeenCalled()
      })
    })

    it('returns field errors when the update fails validation', async () => {
      const fieldErrors = { currentPassword: 'ra.validation.required' }
      hooks.mutate.mockRejectedValue({ body: { errors: fieldErrors } })
      render(<UserEdit id="user1" permissions="admin" />)

      const result = await hooks.save({ id: 'user1' })

      expect(result).toEqual(fieldErrors)
      expect(hooks.notify).not.toHaveBeenCalledWith(
        'resources.user.notifications.updated',
        'info',
        { smart_count: 1 },
      )
    })

    it('notifies an error when the update fails without field errors', async () => {
      hooks.mutate.mockRejectedValue(new Error('Forbidden'))
      render(<UserEdit id="user1" permissions="admin" />)

      await hooks.save({ id: 'user1' })

      expect(hooks.notify).toHaveBeenCalledWith('ra.page.error', 'warning')
      expect(hooks.redirect).not.toHaveBeenCalled()
    })

    it('notifies an error when the update rejects with a non-object error', async () => {
      hooks.mutate.mockRejectedValue(undefined)
      render(<UserEdit id="user1" permissions="admin" />)

      await hooks.save({ id: 'user1' })

      expect(hooks.notify).toHaveBeenCalledWith('ra.page.error', 'warning')
      expect(hooks.redirect).not.toHaveBeenCalled()
    })
  })
})
