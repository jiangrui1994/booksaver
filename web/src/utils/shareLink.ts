// 分享链接「能不能转存」只有三种网盘算数：夸克 / 百度 / 115。
// 频道直传附件记的是 t.me 帖子地址，能搜到但转存不了，
// 按钮得按这个判断置灰，否则用户点下去只能收到一个错误弹窗。
const KEYS: Record<string, string> = {
  'pan.quark.cn': 'quark',
  'pan.baidu.com': 'baidu',
  '115.com': '115',
  '115cdn.com': '115'
}

const LABELS: Record<string, string> = {
  quark: '夸克',
  baidu: '百度',
  '115': '115',
  aliyun: '阿里云盘',
  mock: '模拟盘'
}

/** 链接属于哪个网盘，返回账号类型（quark / baidu / 115）；认不出来就是空 */
export function platformOf(url: string): string {
  if (!url) return ''
  try {
    return KEYS[new URL(url).hostname.toLowerCase()] || ''
  } catch {
    return ''
  }
}

/** 网盘类型的中文名，报错和提示里统一用它 */
export function driveLabel(type: string): string {
  return LABELS[type] || type || '网盘'
}

/** 能一键转存的网盘（阿里云盘只认链接、没有驱动，不算） */
export const TRANSFERABLE = ['quark', 'baidu', '115']

/** 全站认识、但还没接驱动的网盘。卡片上给个灰标签说明「看到链接了，只是还存不了」 */
export const KNOWN = ['quark', 'baidu', '115', 'aliyun']

/** 有链接、但还没接驱动、暂时转存不了的平台（目前就是阿里云盘） */
export function unsupportedPlatforms(
  offers?: { driveType: string }[],
  shareUrl?: string
): string[] {
  const set = new Set<string>()
  for (const o of offers || []) {
    if (KNOWN.includes(o.driveType) && !TRANSFERABLE.includes(o.driveType)) set.add(o.driveType)
  }
  const p = platformOf(shareUrl || '')
  if (KNOWN.includes(p) && !TRANSFERABLE.includes(p)) set.add(p)
  return KNOWN.filter((x) => set.has(x))
}

/** 这本书到底能存到哪几个网盘：卡片标签和转存弹窗的账号下拉都按这个口径 */
export function transferablePlatforms(
  offers?: { driveType: string }[],
  shareUrl?: string
): string[] {
  const set = new Set<string>()
  for (const o of offers || []) {
    if (TRANSFERABLE.includes(o.driveType)) set.add(o.driveType)
  }
  const p = platformOf(shareUrl || '')
  if (TRANSFERABLE.includes(p)) set.add(p)
  return TRANSFERABLE.filter((x) => set.has(x))
}

export function driveOf(url: string): string {
  const p = platformOf(url)
  return p ? driveLabel(p) : ''
}

export function canTransfer(url: string): boolean {
  return TRANSFERABLE.includes(platformOf(url))
}
