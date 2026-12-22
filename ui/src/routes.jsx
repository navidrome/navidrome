import React from 'react'
import { Route } from 'react-router-dom'
import Discover from './discover/Discover'
import Home from './discover/Home'
import Personal from './personal/Personal'

const routes = [
  <Route exact path="/home" component={Home} key="home" />,
  <Route exact path="/discover" component={Discover} key="discover" />,
  <Route exact path="/personal" render={() => <Personal />} key={'personal'} />,
]

export default routes
