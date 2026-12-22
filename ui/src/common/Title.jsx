import React from 'react'
import { makeStyles } from '@material-ui/core'
import { useTranslate } from 'react-admin'

const useStyles = makeStyles((theme) => ({
  title: {
    display: 'flex',
    alignItems: 'center',
    fontWeight: 650,
    letterSpacing: '-0.025em',
    fontSize: 17,
    [theme.breakpoints.down('xs')]: { fontSize: 14 },
  },
  name: {
    overflow: 'hidden',
    whiteSpace: 'nowrap',
    textOverflow: 'ellipsis',
    '@media(max-width: 380px)': {
      display: '-webkit-box',
      whiteSpace: 'normal',
      WebkitLineClamp: 2,
      WebkitBoxOrient: 'vertical',
      lineHeight: 1.25,
    },
  },
  brand: {
    display: 'flex',
    alignItems: 'center',
    gap: 10,
    fontSize: 21,
    fontWeight: 750,
    letterSpacing: '-0.04em',
    [theme.breakpoints.up('md')]: {
      minWidth: 185,
      marginRight: 'clamp(24px, 3vw, 64px)',
    },
    [theme.breakpoints.down('sm')]: { display: 'none' },
  },
  mark: { color: theme.palette.primary.main },
}))

export const Title = ({ subTitle, args }) => {
  const translate = useTranslate()
  const classes = useStyles()
  const text = translate(subTitle, { ...args, _: subTitle })
  return (
    <span className={classes.title}>
      <span className={classes.brand}>
        <svg
          className={classes.mark}
          width="29"
          height="30"
          viewBox="0 0 30 30"
          fill="none"
          stroke="currentColor"
          strokeWidth="4"
          strokeLinecap="round"
          aria-hidden="true"
        >
          <path d="M3 13v5m6-10v15M15 4v22m6-16v10m6-7v4" />
        </svg>
        Navidrome
      </span>
      <span className={classes.name}>{text}</span>
    </span>
  )
}
