import React from 'react'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, expect, beforeEach, vi } from 'vitest'
import LibrarySelector from './LibrarySelector'

// Mock dependencies
const mockDispatch = vi.fn()
const mockDataProvider = {
  getOne: vi.fn(),
}
const mockIdentity = { username: 'testuser' }
const mockRefresh = vi.fn()
const mockTranslate = vi.fn((key, options = {}) => {
  const translations = {
    'menu.librarySelector.allLibraries': `All Libraries (${options.count || 0})`,
    'menu.librarySelector.multipleLibraries': `${options.selected || 0} of ${options.total || 0} Libraries`,
    'menu.librarySelector.none': 'None',
    'menu.librarySelector.selectLibraries': 'Select Libraries',
  }
  return translations[key] || key
})

vi.mock('react-redux', () => ({
  useDispatch: () => mockDispatch,
  useSelector: vi.fn(),
}))

vi.mock('react-admin', () => ({
  useDataProvider: () => mockDataProvider,
  useGetIdentity: () => ({ identity: mockIdentity }),
  useTranslate: () => mockTranslate,
  useRefresh: () => mockRefresh,
}))

// Mock Material-UI components
vi.mock('@material-ui/core', () => ({
  Box: ({ children, className, ...props }) => (
    <div className={className} {...props}>
      {children}
    </div>
  ),
  Chip: ({ label, onClick, onDelete, deleteIcon, icon, ...props }) => (
    <button onClick={onClick} {...props}>
      {icon}
      {label}
      {deleteIcon && <span onClick={onDelete}>{deleteIcon}</span>}
    </button>
  ),
  ClickAwayListener: ({ children, onClickAway }) => (
    <div data-testid="click-away-listener" onMouseDown={onClickAway}>
      {children}
    </div>
  ),
  Collapse: ({ children, in: inProp }) =>
    inProp ? <div>{children}</div> : null,
  FormControl: ({ children }) => <div>{children}</div>,
  FormGroup: ({ children }) => <div>{children}</div>,
  FormControlLabel: ({ control, label }) => (
    <label>
      {control}
      {label}
    </label>
  ),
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
  Typography: ({ children, variant, ...props }) => (
    <span {...props}>{children}</span>
  ),
  Paper: ({ children, className }) => (
    <div className={className}>{children}</div>
  ),
  Popper: ({ open, children, anchorEl, placement, className }) =>
    open ? (
      <div className={className} data-testid="popper">
        {children}
      </div>
    ) : null,
  makeStyles: (styles) => () => {
    if (typeof styles === 'function') {
      return styles({
        spacing: (value) => `${value * 8}px`,
        palette: { divider: '#ccc' },
        shape: { borderRadius: 4 },
      })
    }
    return styles
  },
}))

vi.mock('@material-ui/icons', () => ({
  ExpandMore: () => <span data-testid="expand-more">▼</span>,
  ExpandLess: () => <span data-testid="expand-less">▲</span>,
  LibraryMusic: () => <span data-testid="library-music">🎵</span>,
}))

// Mock actions
vi.mock('../actions', () => ({
  setSelectedLibraries: (libraries) => ({
    type: 'SET_SELECTED_LIBRARIES',
    data: libraries,
  }),
  setUserLibraries: (libraries) => ({
    type: 'SET_USER_LIBRARIES',
    data: libraries,
  }),
}))

describe('LibrarySelector', () => {
  const mockLibraries = [
    { id: '1', name: 'Music Library', path: '/music' },
    { id: '2', name: 'Podcasts', path: '/podcasts' },
    { id: '3', name: 'Audiobooks', path: '/audiobooks' },
  ]

  const defaultState = {
    userLibraries: mockLibraries,
    selectedLibraries: ['1'],
  }

  let mockUseSelector

  beforeEach(async () => {
    vi.clearAllMocks()
    const { useSelector } = await import('react-redux')
    mockUseSelector = vi.mocked(useSelector)
    mockDataProvider.getOne.mockResolvedValue({
      data: { libraries: mockLibraries },
    })
    // Setup localStorage mock
    Object.defineProperty(window, 'localStorage', {
      value: {
        getItem: vi.fn(() => null), // Default to null to prevent API calls
        setItem: vi.fn(),
      },
      writable: true,
    })
  })

  const renderLibrarySelector = (selectorState = defaultState) => {
    mockUseSelector.mockImplementation((selector) =>
      selector({ library: selectorState }),
    )

    return render(<LibrarySelector />)
  }

  const openDropdown = async (selectorState) => {
    renderLibrarySelector(selectorState)
    await userEvent.setup().click(screen.getByRole('button'))
    return screen.getAllByRole('checkbox')
  }

  it.each([
    ['no libraries', []],
    ['only one library', [mockLibraries[0]]],
  ])('renders nothing when the user has %s', (_, userLibraries) => {
    const { container } = renderLibrarySelector({
      userLibraries,
      selectedLibraries: [],
    })
    expect(container.firstChild).toBeNull()
  })

  describe('when user has multiple libraries', () => {
    it.each([
      [['1'], '1 of 3 Libraries'],
      [['1', '2', '3'], 'All Libraries (3)'],
      [[], 'None (0 of 3)'],
    ])('labels the chip for selection %j as %s', (selected, label) => {
      renderLibrarySelector({
        userLibraries: mockLibraries,
        selectedLibraries: selected,
      })

      expect(screen.getByText(label)).toBeInTheDocument()
    })

    it('opens a dropdown listing the library names, without paths', async () => {
      await openDropdown()

      expect(screen.getByTestId('expand-less')).toBeInTheDocument()
      expect(screen.getByTestId('popper')).toBeInTheDocument()
      expect(screen.getByText('Music Library')).toBeInTheDocument()
      expect(screen.getByText('Podcasts')).toBeInTheDocument()
      expect(screen.getByText('Audiobooks')).toBeInTheDocument()
      expect(screen.queryByText('/music')).not.toBeInTheDocument()
      expect(screen.queryByText('/podcasts')).not.toBeInTheDocument()
      expect(screen.queryByText('/audiobooks')).not.toBeInTheDocument()
    })

    describe('master checkbox', () => {
      it.each([
        ['all', ['1', '2', '3'], true, false],
        ['none', [], false, false],
        ['some', ['1', '2'], false, true],
      ])(
        'reflects %s libraries selected',
        async (_, selected, checked, indeterminate) => {
          const [masterCheckbox] = await openDropdown({
            userLibraries: mockLibraries,
            selectedLibraries: selected,
          })
          expect(masterCheckbox.checked).toBe(checked)
          expect(masterCheckbox.indeterminate).toBe(indeterminate)
        },
      )

      it.each([
        ['none', [], ['1', '2', '3']],
        ['all', ['1', '2', '3'], []],
        ['some', ['1'], ['1', '2', '3']],
      ])(
        'when clicked with %s selected, selects %j',
        async (_, selected, expected) => {
          const [masterCheckbox] = await openDropdown({
            userLibraries: mockLibraries,
            selectedLibraries: selected,
          })
          mockDispatch.mockClear()

          fireEvent.click(masterCheckbox)

          expect(mockDispatch).toHaveBeenCalledWith({
            type: 'SET_SELECTED_LIBRARIES',
            data: expected,
          })
        },
      )
    })

    describe('individual library checkboxes', () => {
      it('should show correct checked state for each library', async () => {
        const checkboxes = await openDropdown({
          userLibraries: mockLibraries,
          selectedLibraries: ['1', '3'],
        })

        expect(checkboxes[1].checked).toBe(true)
        expect(checkboxes[2].checked).toBe(false)
        expect(checkboxes[3].checked).toBe(true)
      })

      it.each([
        ['adds an unchecked library', ['1'], 2, ['1', '2']],
        ['removes a checked library', ['1', '2'], 1, ['2']],
      ])('%s to the selection', async (_, selected, index, expected) => {
        const checkboxes = await openDropdown({
          userLibraries: mockLibraries,
          selectedLibraries: selected,
        })
        mockDispatch.mockClear()

        fireEvent.click(checkboxes[index])

        expect(mockDispatch).toHaveBeenCalledWith({
          type: 'SET_SELECTED_LIBRARIES',
          data: expected,
        })
      })
    })

    it('should close dropdown when clicking away', async () => {
      await openDropdown()

      fireEvent.mouseDown(screen.getByTestId('click-away-listener'))

      await waitFor(() => {
        expect(screen.queryByTestId('popper')).not.toBeInTheDocument()
      })
      expect(mockRefresh).toHaveBeenCalledTimes(1)
    })

    it('should load user libraries on mount', async () => {
      window.localStorage.getItem.mockReturnValue('user123')

      renderLibrarySelector({ userLibraries: [], selectedLibraries: [] })

      await waitFor(() => {
        expect(mockDispatch).toHaveBeenCalledWith({
          type: 'SET_USER_LIBRARIES',
          data: mockLibraries,
        })
      })
      expect(mockDataProvider.getOne).toHaveBeenCalledWith('user', {
        id: 'user123',
      })
    })

    it('should not load libraries when userId is not available', () => {
      window.localStorage.getItem.mockReturnValue(null)

      renderLibrarySelector({ userLibraries: [], selectedLibraries: [] })

      expect(mockDataProvider.getOne).not.toHaveBeenCalled()
    })
  })
})
