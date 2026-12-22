import stylesheet from './dark.css.js'
import { modernTheme } from './modern'

export default {
  themeName: 'Dark',
  ...modernTheme(true),
  player: {
    theme: 'dark',
    stylesheet,
  },
}
