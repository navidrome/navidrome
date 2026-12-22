import React, { useRef } from 'react'
import {
  GridList,
  GridListTile,
  Typography,
  GridListTileBar,
  useMediaQuery,
} from '@material-ui/core'
import { makeStyles } from '@material-ui/core/styles'
import withWidth from '@material-ui/core/withWidth'
import { Link } from 'react-router-dom'
import { linkToRecord, useListContext } from 'react-admin'
import { withContentRect } from 'react-measure'
import { useRollChanged } from './useRollChanged'
import { useAlbumDrag } from './useAlbumDrag'
import {
  AlbumContextMenu,
  PlayButton,
  ArtistLinkField,
  OverflowTooltip,
} from '../common'
import clsx from 'clsx'
import { AlbumDatesField } from './AlbumDatesField.jsx'
import Skeleton from '@material-ui/lab/Skeleton'
import { AlbumSpotlight } from './AlbumSpotlight'
import { Artwork } from '../common/Artwork'

const useStyles = makeStyles(
  (theme) => ({
    root: {
      margin: '20px',
      animation: 'nd-reveal 280ms ease-out',
      '--album-surface': theme.palette.background.paper,
      '--album-hover': theme.palette.action.hover,
      minWidth: 0,
      gridTemplateColumns: 'minmax(0,1fr)',
      display: 'grid',
    },
    skeleton: { borderRadius: 14, aspectRatio: '1', height: 'auto' },
    tileBar: {
      transition: 'opacity 210ms ease-out, transform 240ms ease-out',
      transform: 'translateY(8px)',
      opacity: 0,
      pointerEvents: 'none',
      textAlign: 'left',
      background:
        'linear-gradient(to top, rgba(0,0,0,0.7) 0%,rgba(0,0,0,0.4) 70%,rgba(0,0,0,0) 100%)',
    },
    tileBarMobile: {
      textAlign: 'left',
      background:
        'linear-gradient(to top, rgba(0,0,0,0.7) 0%,rgba(0,0,0,0.4) 70%,rgba(0,0,0,0) 100%)',
    },
    albumArtistName: {
      whiteSpace: 'nowrap',
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      textAlign: 'left',
      fontSize: '1em',
    },
    albumName: {
      fontSize: '15px',
      fontWeight: 650,
      marginTop: 10,
      color: theme.palette.type === 'dark' ? '#eee' : 'black',
      overflow: 'hidden',
      whiteSpace: 'nowrap',
      textOverflow: 'ellipsis',
    },
    missingAlbum: {
      opacity: 0.3,
    },
    albumVersion: {
      fontSize: '13px',
      color: theme.palette.type === 'dark' ? '#c5c5c5' : '#696969',
      overflow: 'hidden',
      whiteSpace: 'nowrap',
      textOverflow: 'ellipsis',
    },
    albumSubtitle: {
      fontSize: '13px',
      color: theme.palette.type === 'dark' ? '#c5c5c5' : '#696969',
      overflow: 'hidden',
      whiteSpace: 'nowrap',
      textOverflow: 'ellipsis',
    },
    link: {
      position: 'relative',
      display: 'block',
      textDecoration: 'none',
      borderRadius: 14,
      overflow: 'hidden',
      background: theme.palette.action.hover,
      '& img': {
        transition:
          'transform 450ms cubic-bezier(.2,.75,.2,1), opacity 150ms ease-out',
        cursor: 'pointer',
      },
      '&:hover img, &:focus-visible img': { transform: 'scale(1.055)' },
      '&:hover $tileBar, &:focus-within $tileBar': {
        opacity: 1,
        transform: 'translateY(0)',
        pointerEvents: 'auto',
      },
    },
    albumLink: {
      position: 'relative',
      display: 'block',
      textDecoration: 'none',
    },
    albumContainer: {},
    albumPlayButton: {
      color: '#15151b',
      background: 'white',
      padding: 7,
      '&:hover': { background: '#ece1ff', transform: 'scale(1.08)' },
    },
  }),
  { name: 'NDAlbumGridView' },
)

const useCoverStyles = makeStyles({
  coverContainer: {
    width: '100%',
    aspectRatio: '1',
    overflow: 'hidden',
  },
  cover: {
    display: 'inline-block',
    width: '100%',
    objectFit: 'contain',
    // The image fills this box absolutely, so it lends no height: a remount that has not been
    // re-measured yet would collapse the tile and blank the cover for a frame.
    aspectRatio: '1',
    height: (props) => props.height,
    transition: 'opacity 0.3s ease-in-out',
  },
})

const getColsForWidth = (width) => {
  if (width === 'xs') return 2
  if (width === 'sm') return 3
  if (width === 'md') return 4
  if (width === 'lg') return 6
  return 9
}

const Cover = withContentRect('bounds')(({
  record,
  measureRef,
  contentRect,
}) => {
  // Force height to be the same as the width determined by the GridList
  // noinspection JSSuspiciousNameCombination
  const classes = useCoverStyles({ height: contentRect.bounds.width })
  const dragAlbumRef = useAlbumDrag(record.id)

  return (
    <div ref={measureRef} className={classes.coverContainer}>
      <div ref={dragAlbumRef}>
        <Artwork
          record={record}
          square
          className={classes.cover}
          title={record.name}
        />
      </div>
    </div>
  )
})

const AlbumGridTile = ({ showArtist, record, basePath, ...props }) => {
  const classes = useStyles()
  const isDesktop = useMediaQuery(
    (theme) => theme.breakpoints.up('md') + ' and (hover: hover)',
    {
      noSsr: true,
    },
  )
  if (!record) {
    return null
  }
  const computedClasses = clsx(
    classes.albumContainer,
    record.missing && classes.missingAlbum,
  )
  return (
    <div className={computedClasses}>
      <Link
        className={classes.link}
        to={linkToRecord(basePath, record.id, 'show')}
      >
        <Cover record={record} />
        <GridListTileBar
          className={isDesktop ? classes.tileBar : classes.tileBarMobile}
          subtitle={
            !record.missing && (
              <PlayButton
                className={classes.albumPlayButton}
                record={record}
                size="small"
              />
            )
          }
          actionIcon={<AlbumContextMenu record={record} color={'white'} />}
        />
      </Link>
      <Link
        className={classes.albumLink}
        to={linkToRecord(basePath, record.id, 'show')}
      >
        <span>
          <OverflowTooltip title={record.name}>
            <Typography className={classes.albumName}>{record.name}</Typography>
          </OverflowTooltip>
          {record.tags && record.tags['albumversion'] && (
            <Typography className={classes.albumVersion}>
              {record.tags['albumversion']}
            </Typography>
          )}
        </span>
      </Link>
      {showArtist ? (
        <ArtistLinkField record={record} className={classes.albumSubtitle} />
      ) : (
        <AlbumDatesField record={record} className={classes.albumSubtitle} />
      )}
    </div>
  )
}

const LoadedAlbumGrid = ({ ids, data, basePath, width, albumListType }) => {
  const classes = useStyles()
  const { filterValues, page, total } = useListContext()
  const isArtistView = !!(filterValues && filterValues.artist_id)
  const spotlight =
    albumListType === 'recentlyAdded' &&
    page === 1 &&
    !Object.keys(filterValues || {}).length
  const albums = spotlight
    ? ids.map((id) => data[id]).filter((album) => album && !album.missing)
    : []
  const single = albums.length === 1 && total === 1
  return (
    <div className={classes.root}>
      {albums.length > 0 && (
        <AlbumSpotlight albums={albums} basePath={basePath} single={single} />
      )}
      {!single && (
        <GridList
          component={'div'}
          cellHeight={'auto'}
          cols={getColsForWidth(width)}
          spacing={20}
        >
          {ids.map((id) => (
            <GridListTile className={classes.gridListTile} key={id}>
              <AlbumGridTile
                record={data[id]}
                basePath={basePath}
                showArtist={!isArtistView}
              />
            </GridListTile>
          ))}
        </GridList>
      )}
    </div>
  )
}

const AlbumGridView = ({
  albumListType,
  loaded,
  loading,
  seed,
  shownSeed,
  ...props
}) => {
  // ArtistShow renders this grid too, with no roll to track, so own a ref when none is passed.
  const ownSeed = useRef(null)
  // A re-roll replaces every album, so the previous roll must not linger while it loads.
  const rerolling =
    useRollChanged(shownSeed ?? ownSeed, seed, loading) &&
    albumListType === 'random'
  const classes = useStyles()
  if (
    rerolling ||
    !props.data ||
    !props.ids ||
    (loading && !loaded && !props.ids.length)
  ) {
    const cols = getColsForWidth(props.width)
    return (
      <div
        className={classes.root}
        role="status"
        aria-busy="true"
        style={{
          gridTemplateColumns: 'repeat(' + cols + ',minmax(0,1fr))',
          gap: 20,
        }}
      >
        {Array.from({ length: cols }, (_, i) => (
          <Skeleton key={i} className={classes.skeleton} variant="rect" />
        ))}
      </div>
    )
  }
  return <LoadedAlbumGrid albumListType={albumListType} {...props} />
}

const AlbumGridViewWithWidth = withWidth()(AlbumGridView)

export default AlbumGridViewWithWidth
