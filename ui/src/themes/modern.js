import config from '../config'

// Shared surfaces for the default light and dark themes.
export const modernTheme = (dark) => {
  const accent = dark ? '#c4acff' : '#6440b8'
  const base = dark ? '#101016' : '#f5f5fa'
  const panel = dark ? '#1b1b24' : '#fff'
  const text = dark ? '#faf9ff' : '#1c1926'
  const muted = dark ? '#b0afc0' : '#605d70'
  const line = dark ? '#ffffff14' : '#29164e17'
  const glass = {
    backgroundColor: dark ? '#18181feb' : '#ffffffeb',
    backdropFilter: 'blur(24px) saturate(140%)',
    color: text,
  }
  const hover = dark ? '#ffffff0d' : '#352d650e'
  const selected = dark ? '#c4acff26' : '#6440b81a'
  const desktop = '@media (min-width: 960px)'
  const pill = {
    borderRadius: 30,
    fontWeight: 600,
    letterSpacing: 0,
    textTransform: 'none',
  }

  return {
    palette: {
      type: dark ? 'dark' : 'light',
      primary: { main: accent, contrastText: dark ? '#20162f' : '#fff' },
      secondary: { main: dark ? '#ada9ed' : '#534598' },
      background: { default: base, paper: panel },
      text: { primary: text, secondary: muted },
      divider: line,
      action: { hover, selected },
    },
    typography: {
      fontFamily: 'system-ui, sans-serif',
    },
    overrides: {
      RaLayout: {
        root: {
          color: text,
          '& :focus-visible:not(input,textarea)': {
            outline: '2px solid ' + accent,
            outlineOffset: 2,
          },
        },
        appFrame: { '&&': { marginTop: 64 } },
        content: {
          minWidth: 0,
          '&&': {
            padding: '0 12px 24px',
            [desktop]: { padding: '0 clamp(24px, 3vw, 64px) 36px' },
          },
        },
      },
      MuiAppBar: {
        colorSecondary: {
          ...glass,
          boxShadow: 'none',
          borderBottom: '1px solid ' + line,
        },
      },
      RaAppBar: {
        toolbar: {
          minHeight: 63,
          '@media(max-width: 380px)': {
            paddingRight: 4,
            '& .MuiIconButton-root': { padding: 9 },
          },
          '& .MuiIconButton-root': { color: muted, '&:hover': { color: text } },
        },
      },
      RaSidebar: {
        fixed: {
          height: 'calc(100vh - 64px)',
          backgroundColor: panel,
          borderRight: '1px solid ' + line,
        },
      },
      NDMenu: {
        root: {
          '& .MuiMenuItem-root': {
            fontSize: 14,
            fontWeight: 500,
            minHeight: 42,
            borderRadius: 11,
            transition: 'background-color 180ms, color 180ms',
            '&:hover': { color: text },
          },
          '& .MuiListItemIcon-root': {
            minWidth: 34,
            color: 'inherit',
            '& svg': { width: 21, height: 21 },
          },
          '& .MuiDivider-root': { margin: '16px 14px' },
        },
        open: {
          padding: '8px 12px',
          boxSizing: 'border-box',
          '& .MuiMenuItem-root': { paddingLeft: 14 },
        },
        closed: {
          '& .MuiMenuItem-root': { paddingLeft: 17, overflow: 'hidden' },
          '& .MuiListItemIcon-root': { minWidth: 42 },
        },
        active: {
          '&&.MuiMenuItem-root': {
            backgroundColor: selected,
            color: accent,
            fontWeight: 650,
          },
        },
      },
      NDSubMenu: {
        headerText: { fontWeight: 700, color: text },
        actionIcon: { opacity: 0.8 },
      },
      RaList: {
        content: {
          animation: 'nd-reveal 240ms ease-out',
          '.album-grid-page &': {
            animation: 'none',
            backgroundColor: 'transparent',
            overflow: 'visible',
            borderRadius: 0,
          },
        },
      },
      NDAlbumGridView: { root: { '.album-grid-page &': { margin: 0 } } },
      RaListToolbar: {
        toolbar: {
          minHeight: 80,
          alignItems: 'center',
          '@media(max-width:959px)': {
            backgroundColor: 'transparent',
            paddingLeft: 0,
          },
        },
        actions: {
          '@media(max-width:959px)': {
            backgroundColor: 'transparent',
            paddingLeft: 0,
          },
        },
      },
      RaSearchInput: {
        input: {
          '& .MuiOutlinedInput-root': {
            borderRadius: 40,
            backgroundColor: panel,
            paddingLeft: 6,
            transition: 'box-shadow 200ms',
            '& fieldset': { borderColor: line },
            '&.Mui-focused': { boxShadow: '0 0 0 4px ' + selected },
          },
        },
      },
      MuiButton: { root: pill, contained: { boxShadow: 'none' } },
      MuiCard: { root: { borderRadius: 18, boxShadow: 'none' } },
      MuiDialog: { paper: { borderRadius: 22 } },
      MuiSnackbarContent: { root: { borderRadius: 14 } },
      MuiPopover: {
        paper: {
          ...glass,
          border: '1px solid ' + line,
          borderRadius: 16,
          boxShadow: '0 12px 48px #0003',
        },
      },
      MuiTableCell: {
        root: { borderBottom: '1px solid ' + line },
        head: { color: muted, fontWeight: 600 },
      },
      MuiTableRow: { root: { transition: 'background-color 160ms' } },
      RaPaginationActions: {
        currentPageButton: { backgroundColor: selected, color: accent },
      },
      NDAlbumDetails: {
        root: {
          marginTop: 20,
          animation: 'nd-reveal 280ms ease-out',
          backgroundImage:
            'linear-gradient(115deg,' + selected + ',transparent 70%)',
        },
        details: { minWidth: 0 },
        recordName: {
          fontWeight: 750,
          letterSpacing: '-.04em',
          fontSize: 'clamp(21px,2.5vw,48px)',
          overflowWrap: 'anywhere',
        },
        notes: { '& .MuiTypography-root': { fontSize: 14, color: muted } },
        coverParent: {
          borderRadius: 14,
          overflow: 'hidden',
          boxShadow: '0 10px 24px #0003',
        },
      },
      NDAudioPlayer: {
        audioTitle: { color: text },
        songInfo: { color: muted, fontSize: 13 },
        player: {
          '&& .react-jinke-music-player-mobile.default-bg': {
            color: text,
            background:
              'radial-gradient(ellipse at 50% 25%, ' +
              selected +
              ', transparent 72%), ' +
              base,
            '& .react-jinke-music-player-mobile-cover': {
              boxShadow: '0 16px 45px #0004',
              overflow: 'hidden',
            },
            '& .rc-slider-track, & .rc-slider-handle': {
              backgroundColor: accent,
            },
          },
          '&& .music-player-panel': {
            animation: 'nd-reveal 300ms ease-out',
            ...glass,
            border: '1px solid ' + line,
            boxSizing: 'border-box',
            boxShadow: '0 10px 32px #0003',
            '@media(min-width: 811px)': {
              bottom: 12,
              left: 16,
              width: 'calc(100% - 32px)',
              borderRadius: 20,
            },
            '& .group svg': { transition: 'transform 200ms ease, color 180ms' },
            '& .group:hover svg': { transform: 'scale(1.1)', color: accent },
            '& .play-btn svg': { color: accent, width: 34, height: 34 },
            '& .panel-content .rc-slider-track, & .panel-content .rc-slider-handle':
              {
                backgroundColor: accent,
              },
          },
        },
      },
      NDLogin: {
        main: {
          justifyContent: 'center',
          backgroundColor: base,
          backgroundImage:
            'radial-gradient(ellipse at 22% 5%, #a68cffad, transparent 64%), radial-gradient(ellipse at 95% 90%, #568ceaa6, transparent 55%), url(' +
            config.loginBackgroundURL +
            ')',
        },
        card: {
          ...glass,
          border: '1px solid ' + line,
          borderRadius: 26,
          margin: '40px auto',
          padding: '22px 16px',
          width: 'min(390px, 92vw)',
          boxSizing: 'border-box',
          boxShadow: '0 30px 100px #0003',
        },
        avatar: { margin: '10px auto' },
        icon: { height: 64, width: 64 },
        systemNameLink: {
          color: text,
          fontSize: 26,
          fontWeight: 750,
          letterSpacing: '-0.04em',
        },
        welcome: { color: muted },
        button: { minHeight: 46, marginTop: 16 },
      },
      NDMobileArtistDetails: {
        bgContainer: {
          background: 'linear-gradient(transparent, ' + base + ')!important',
        },
      },
    },
  }
}
