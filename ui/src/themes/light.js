import stylesheet from './light.css.js'
import { modernTheme } from './modern'

export default {
  themeName: 'Light',
  ...modernTheme(false),
  player: {
    theme: 'light',
    stylesheet,
  },
}
