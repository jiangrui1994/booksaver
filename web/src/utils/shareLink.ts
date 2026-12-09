// 分享链接「能不能转存」只有三种网盘算数：夸克 / 百度 / 115。
// 频道直传附件记的是 t.me 帖子地址，能搜到但转存不了，
// 按钮得按这个判断置灰，否则用户点下去只能收到一个错误弹窗。
const DRIVES: Record<string, string> = {
  'pan.quark.cn': '夸克',
  'pan.baidu.com': '百度',
  '115.com': '115',
  '115cdn.com': '115'
}

export function driveOf(url: string): string {
  if (!url) return ''
  try {
    const host = new URL(url).hostname.toLowerCase()
    return DRIVES[host] || ''
  } catch {
    return ''
  }
}

export function canTransfer(url: string): boolean {
  return !!driveOf(url)
}
