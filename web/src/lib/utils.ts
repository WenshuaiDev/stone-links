import { timestampDate, type Timestamp } from '@bufbuild/protobuf/wkt'

const shanghai = new Intl.DateTimeFormat('sv-SE', {
  timeZone: 'Asia/Shanghai', hourCycle: 'h23',
  year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit',
})

export function dateTime(instant?: Timestamp) {
  return instant ? shanghai.format(timestampDate(instant)) : '从未登录'
}

export function roleName(platformAdmin: boolean) {
  return platformAdmin ? '平台管理员' : '普通用户'
}
