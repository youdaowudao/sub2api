import adminAccessKeys from './adminAccessKeys'
import mcp from './mcp'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import channelMonitorV2 from './channelMonitorV2'
import batchImage from './batchImage'
import admin from './admin'
import checkin from './checkin'
import misc from './misc'
import videoSpecs from './videoSpecs'
import enterprise from './enterprise'

export default {
  enterprise,
  videoSpecs,
  adminAccessKeys,
  mcp,
  ...landing,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...batchImage,
  admin,
  checkin,
  ...misc,
}
