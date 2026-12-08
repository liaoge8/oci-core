/**
 * 导航唯一来源：桌面侧边栏与移动端 logo 下拉共用同一份 13 项导航。
 *
 * 顺序、图标、徽标（账号数 / 未终止实例数 / 进行中任务数）以这里为准，
 * 别处不要再手写一份——两边一旦对不上，手机上点的就是另一页。
 */
import { computed } from 'vue'
import { useStore } from '@/store'
import { t } from '@/i18n'

export interface NavItem {
  to: string
  icon: string
  label: string
  badge?: number
  live?: boolean
}

export function useNavItems() {
  const { state, visibleInstances, activeJobCount } = useStore()
  return computed<NavItem[]>(() => [
    { to: '/overview', icon: '▦', label: t.nav.side.overview },
    { to: '/accounts', icon: '⬡', label: t.nav.side.accounts, badge: state.accounts.length },
    { to: '/instances', icon: '▤', label: t.nav.side.instances, badge: visibleInstances.value.filter(i => i.state !== 'TERMINATED').length },
    { to: '/network', icon: '⌗', label: t.nav.side.network },
    { to: '/storage', icon: '◱', label: t.nav.side.storage },
    // 按账号盘点：网络、存储两页按资源类型跨账号聚合，这一页反过来按账号看。
    { to: '/resources', icon: '▣', label: t.nav.side.resources },
    // 徽标只数进行中的：已结束的任务不需要注意力。
    { to: '/jobs', icon: '◷', label: t.nav.side.jobs, badge: activeJobCount.value, live: activeJobCount.value > 0 },
    { to: '/capacity', icon: '◇', label: t.nav.side.capacity },
    { to: '/billing', icon: '¤', label: t.nav.side.billing },
    { to: '/hunt', icon: '◈', label: t.nav.side.hunt },
    { to: '/proxies', icon: '⇄', label: t.nav.side.proxies },
    { to: '/notifications', icon: '✎', label: t.nav.side.notifications },
    { to: '/settings', icon: '⚙', label: t.nav.side.settings }
  ])
}
