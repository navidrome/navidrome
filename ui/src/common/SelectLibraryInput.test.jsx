import * as React from 'react'
import { render, screen, fireEvent, cleanup } from '@testing-library/react'
import { SelectLibraryInput } from './SelectLibraryInput'
import { useGetList } from 'react-admin'
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

// Mock Material-UI components
vi.mock('@material-ui/core', () => ({
  List: ({ children }) => <div>{children}</div>,
  ListItem: ({ children, button, onClick, dense, className }) => (
    <button onClick={onClick} className={className}>
      {children}
    </button>
  ),
  ListItemIcon: ({ children }) => <span>{children}</span>,
  ListItemText: ({ primary }) => <span>{primary}</span>,
  Typography: ({ children, variant }) => <span>{children}</span>,
  Box: ({ children, className }) => <div className={className}>{children}</div>,
  Checkbox: ({
    checked,
    indeterminate,
    onChange,
    size,
    className,
    ...props
  }) => (
    <input
      type="checkbox"
      checked={checked}
      ref={(el) => {
        if (el) el.indeterminate = indeterminate
      }}
      onChange={onChange}
      className={className}
      {...props}
    />
  ),
  makeStyles: () => () => ({}),
}))

// Mock Material-UI icons
vi.mock('@material-ui/icons', () => ({
  CheckBox: () => <span>☑</span>,
  CheckBoxOutlineBlank: () => <span>☐</span>,
}))

// Mock the react-admin hook
vi.mock('react-admin', () => ({
  useGetList: vi.fn(),
  useTranslate: vi.fn(() => (key) => key), // Simple translation mock
}))

describe('<SelectLibraryInput />', () => {
  const mockOnChange = vi.fn()
  const twoLibraries = {
    ids: ['1', '2'],
    data: {
      1: { id: '1', name: 'Library 1' },
      2: { id: '2', name: 'Library 2' },
    },
  }

  beforeEach(() => {
    mockOnChange.mockClear()
    useGetList.mockReturnValue(twoLibraries)
  })

  afterEach(cleanup)

  it('should render empty message when no libraries available', () => {
    useGetList.mockReturnValue({ ids: [], data: {} })

    render(<SelectLibraryInput onChange={mockOnChange} value={[]} />)
    expect(screen.getByText('No libraries available')).not.toBeNull()
  })

  it.each([
    [[], ['1']],
    [['1'], []],
  ])(
    'with value %j, clicking a library changes it to %j',
    (value, expected) => {
      render(<SelectLibraryInput onChange={mockOnChange} value={value} />)

      fireEvent.click(screen.getByText('Library 1').closest('button'))
      expect(mockOnChange).toHaveBeenCalledWith(expected)
    },
  )

  it.each([
    ['IDs', ['1'], [true, false]],
    ['objects', [{ id: '2' }], [false, true]],
  ])('checks the libraries in a value of %s', (_, value, expected) => {
    render(<SelectLibraryInput onChange={mockOnChange} value={value} />)

    const checkboxes = screen.getAllByRole('checkbox')
    expect(checkboxes.slice(1).map((c) => c.checked)).toEqual(expected)
  })

  it('should render master checkbox when there are multiple libraries', () => {
    render(<SelectLibraryInput onChange={mockOnChange} value={[]} />)

    expect(screen.getAllByRole('checkbox')).toHaveLength(3)
    expect(
      screen.getByText('resources.user.message.selectAllLibraries'),
    ).not.toBeNull()
  })

  it('should not render master checkbox when there is only one library', () => {
    useGetList.mockReturnValue({
      ids: ['1'],
      data: { 1: { id: '1', name: 'Library 1' } },
    })

    render(<SelectLibraryInput onChange={mockOnChange} value={[]} />)

    expect(screen.getAllByRole('checkbox')).toHaveLength(1)
  })

  it.each([
    [[], ['1', '2']],
    [['1'], ['1', '2']],
    [['1', '2'], []],
  ])(
    'with value %j, the master checkbox changes it to %j',
    (value, expected) => {
      render(<SelectLibraryInput onChange={mockOnChange} value={value} />)

      const [masterCheckbox] = screen.getAllByRole('checkbox')
      expect(masterCheckbox.checked).toBe(value.length === 2)
      fireEvent.click(masterCheckbox)
      expect(mockOnChange).toHaveBeenCalledWith(expected)
    },
  )

  describe('New User Default Library Selection', () => {
    // Helper function to create mock libraries with configurable default settings
    const createMockLibraries = (libraryConfigs) => {
      const libraries = {}
      const ids = []

      libraryConfigs.forEach(({ id, name, defaultNewUsers }) => {
        libraries[id] = {
          id,
          name,
          ...(defaultNewUsers !== undefined && { defaultNewUsers }),
        }
        ids.push(id)
      })

      return { libraries, ids }
    }

    // Helper function to setup useGetList mock
    const setupMockLibraries = (libraryConfigs, isLoading = false) => {
      const { libraries, ids } = createMockLibraries(libraryConfigs)
      useGetList.mockReturnValue({
        ids,
        data: libraries,
        isLoading,
      })
      return { libraries, ids }
    }

    beforeEach(() => {
      mockOnChange.mockClear()
    })

    it('should pre-select default libraries for new users', () => {
      setupMockLibraries([
        { id: '1', name: 'Library 1', defaultNewUsers: true },
        { id: '2', name: 'Library 2', defaultNewUsers: false },
        { id: '3', name: 'Library 3', defaultNewUsers: true },
      ])

      render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]}
          isNewUser={true}
        />,
      )

      expect(mockOnChange).toHaveBeenCalledWith(['1', '3'])
    })

    it('should not pre-select default libraries if new user already has values', () => {
      setupMockLibraries([
        { id: '1', name: 'Library 1', defaultNewUsers: true },
        { id: '2', name: 'Library 2', defaultNewUsers: false },
      ])

      render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={['2']} // Already has a value
          isNewUser={true}
        />,
      )

      expect(mockOnChange).not.toHaveBeenCalled()
    })

    it('should not pre-select libraries while data is still loading', () => {
      setupMockLibraries(
        [{ id: '1', name: 'Library 1', defaultNewUsers: true }],
        true,
      ) // isLoading = true

      render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]}
          isNewUser={true}
        />,
      )

      expect(mockOnChange).not.toHaveBeenCalled()
    })

    it('should not pre-select anything if no libraries have defaultNewUsers flag', () => {
      setupMockLibraries([
        { id: '1', name: 'Library 1', defaultNewUsers: false },
        { id: '2', name: 'Library 2', defaultNewUsers: false },
      ])

      render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]}
          isNewUser={true}
        />,
      )

      expect(mockOnChange).not.toHaveBeenCalled()
    })

    it('should reset initialization state when isNewUser prop changes', () => {
      setupMockLibraries([
        { id: '1', name: 'Library 1', defaultNewUsers: true },
      ])

      const { rerender } = render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]}
          isNewUser={false} // Start as existing user
        />,
      )

      expect(mockOnChange).not.toHaveBeenCalled()

      // Change to new user
      rerender(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]}
          isNewUser={true}
        />,
      )

      expect(mockOnChange).toHaveBeenCalledWith(['1'])
    })

    it('should not override pre-selection when value prop is empty for new users', () => {
      setupMockLibraries([
        { id: '1', name: 'Library 1', defaultNewUsers: true },
        { id: '2', name: 'Library 2', defaultNewUsers: false },
      ])

      const { rerender } = render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]}
          isNewUser={true}
        />,
      )

      expect(mockOnChange).toHaveBeenCalledWith(['1'])
      mockOnChange.mockClear()

      // Re-render with empty value prop (simulating form state update)
      rerender(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]} // Still empty
          isNewUser={true}
        />,
      )

      expect(mockOnChange).not.toHaveBeenCalled()
    })

    it('should sync from value prop for existing users even when empty', () => {
      setupMockLibraries([
        { id: '1', name: 'Library 1', defaultNewUsers: true },
      ])

      render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]} // Empty value for existing user
          isNewUser={false}
        />,
      )

      // Check that no libraries are selected (checkboxes should be unchecked)
      const checkboxes = screen.getAllByRole('checkbox')
      // Only one checkbox since there's only one library and no master checkbox for single library
      expect(checkboxes[0].checked).toBe(false)
    })

    it('should handle libraries with missing defaultNewUsers property', () => {
      setupMockLibraries([
        { id: '1', name: 'Library 1', defaultNewUsers: true },
        { id: '2', name: 'Library 2' }, // Missing defaultNewUsers property
        { id: '3', name: 'Library 3', defaultNewUsers: false },
      ])

      render(
        <SelectLibraryInput
          onChange={mockOnChange}
          value={[]}
          isNewUser={true}
        />,
      )

      expect(mockOnChange).toHaveBeenCalledWith(['1'])
    })
  })
})
