import { renderToString } from 'react-dom/server'
import { Page } from './page'

/** The page as HTML, for readers that do not run scripts. */
export const html = () => renderToString(<Page />)
