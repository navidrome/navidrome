import React from 'react'
import { describe, it, expect, vi } from 'vitest'
import { render } from '@testing-library/react'
import { ThemeProvider, createTheme } from '@material-ui/core/styles'
import { Provider } from 'react-redux'
import { createStore } from 'redux'
import { SchemaConfigEditor } from './SchemaConfigEditor'

const theme = createTheme()

// JSONForms requires Redux
const mockStore = createStore(() => ({}))

const renderWithProviders = (component) => {
  return render(
    <Provider store={mockStore}>
      <ThemeProvider theme={theme}>{component}</ThemeProvider>
    </Provider>,
  )
}

describe('SchemaConfigEditor', () => {
  const basicSchema = {
    type: 'object',
    properties: {
      name: {
        type: 'string',
        title: 'Name',
      },
      enabled: {
        type: 'boolean',
        title: 'Enabled',
      },
    },
  }

  it('renders nothing when schema is null', () => {
    const { container } = renderWithProviders(
      <SchemaConfigEditor schema={null} data={{}} onChange={vi.fn()} />,
    )
    expect(container.firstChild).toBeNull()
  })

  it('passes data and errors to onChange callback', () => {
    const onChange = vi.fn()
    const initialData = { name: 'Test Value' }

    renderWithProviders(
      <SchemaConfigEditor
        schema={basicSchema}
        data={initialData}
        onChange={onChange}
      />,
    )

    // Check that onChange was called with data and errors
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'Test Value' }),
      expect.any(Array),
    )
  })

  describe('array validation errors', () => {
    // Without an initial width, MUI's Hidden renders nothing in jsdom
    const sizedTheme = createTheme({
      props: { MuiWithWidth: { initialWidth: 'lg' } },
    })

    const renderArray = (itemSchema, items, uiSchema) => {
      const schema = {
        type: 'object',
        properties: {
          items: { type: 'array', maxItems: 2, items: itemSchema },
        },
      }
      const { container } = render(
        <Provider store={mockStore}>
          <ThemeProvider theme={sizedTheme}>
            <SchemaConfigEditor
              schema={schema}
              uiSchema={uiSchema}
              data={{ items }}
              onChange={vi.fn()}
            />
          </ThemeProvider>
        </Provider>,
      )
      return container.querySelector('.MuiBadge-badge')?.textContent
    }

    const flatItem = {
      type: 'object',
      properties: { name: { type: 'string' } },
    }
    const nestedItem = {
      type: 'object',
      properties: {
        name: { type: 'string' },
        meta: { type: 'object', properties: { key: { type: 'string' } } },
      },
    }

    const listWithDetail = {
      type: 'VerticalLayout',
      elements: [{ type: 'ListWithDetail', scope: '#/properties/items' }],
    }

    it.each([
      ['table', flatItem, undefined],
      ['nested layout', nestedItem, undefined],
      ['list with detail', flatItem, listWithDetail],
    ])('counts an error on the %s array once', (_, itemSchema, uiSchema) => {
      expect(renderArray(itemSchema, [{}, {}, {}], uiSchema)).toBe('1')
    })

    it('still counts errors inside array items', () => {
      const itemSchema = { ...flatItem, required: ['name'] }
      expect(renderArray(itemSchema, [{ name: 'a' }, {}])).toBe('1')
    })
  })
})
