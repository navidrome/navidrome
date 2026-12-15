import * as React from 'react'
import { cleanup, render, screen } from '@testing-library/react'
import { createMemoryHistory } from 'history'
import { Router } from 'react-router-dom'
import StarIcon from '@material-ui/icons/Star'
import StarBorderIcon from '@material-ui/icons/StarBorder'
import DynamicMenuIcon from './DynamicMenuIcon'

describe('<DynamicMenuIcon />', () => {
  afterEach(cleanup)

  it.each([
    ['icon if no activeIcon is specified', undefined, 'path', 'icon'],
    [
      'icon if path does not match the URL',
      StarBorderIcon,
      'otherpath',
      'icon',
    ],
    [
      'activeIcon if path matches the URL',
      StarBorderIcon,
      'path',
      'activeIcon',
    ],
  ])('renders %s', (_, activeIcon, path, testId) => {
    const history = createMemoryHistory()
    history.push('/path')

    render(
      <Router history={history}>
        <DynamicMenuIcon icon={StarIcon} activeIcon={activeIcon} path={path} />
      </Router>,
    )
    expect(screen.getByTestId(testId)).not.toBeNull()
  })
})
