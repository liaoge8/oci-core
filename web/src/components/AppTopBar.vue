<script setup lang="ts">
import { t } from '@/i18n'
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useStore } from '@/store'
import { acctColor } from '@/lib/format'
import { pageTitle } from '@/router'
import { useNavItems } from '@/lib/nav'
import AccountChip from './AccountChip.vue'
import BrandMark from './BrandMark.vue'

const route = useRoute()
const router = useRouter()
const {
  state, transitioning, allRegions,
  toggleAccountFilter, selectAllAccounts,
  toggleRegionFilter, clearRegionFilter, logout
} = useStore()

const popOpen = ref(false)
const regionOpen = ref(false)
const userOpen = ref(false)

/** 移动端 logo 下拉导航：与侧边栏同一份 13 项（lib/nav.ts）。切页后自动收起。 */
const navOpen = ref(false)
const navItems = useNavItems()
watch(() => route.path, () => { navOpen.value = false })

const crumb = computed(() => pageTitle(route.name))
const allSelected = computed(() => state.accountFilter.size === state.accounts.length)
const filterLabel = computed(() =>
  allSelected.value ? t.ui.allAccounts : t.ui.nAccounts(state.accountFilter.size)
)
const dots = computed(() =>
  state.accounts.filter(a => state.accountFilter.has(a.id)).map(a => acctColor(a.colorIndex))
)

/** 区域筛选：空集即"全部区域"。 */
const regionLabel = computed(() =>
  state.regionFilter.size === 0 ? t.ui.allRegions : t.ui.nRegions(state.regionFilter.size)
)

const initial = computed(() => (state.username || 'A').charAt(0).toUpperCase())

async function doLogout() {
  userOpen.value = false
  await logout()
  router.push('/login')
}

/**
 * 顶栏四个下拉（导航 / 账号 / 区域 / 用户）全部 Teleport 到 body、fixed 定位，
 * 与 SelectMenu / ColumnPicker / InstanceRowActions 同一套做法。
 *
 * 之前弹层留在 sticky 顶栏里：顶栏带 backdrop-filter（.glass），fixed 的遮罩
 * 会被它截成顶栏大小（点外面关不掉）；而弹层本身又卡在顶栏 z-index 20 的
 * 层叠上下文里，手机浏览器上行点不动——只能看见名字选不上，
 * 表现和 SelectMenu 注释里记的那次一模一样（「下拉框点不动」）。
 * 挪到 body 后遮罩真正盖住全屏（z 48），弹层压过抽屉（z 49），点行必中。
 */
const GAP = 6
const MARGIN = 8

type PopKey = 'nav' | 'account' | 'region' | 'user'
const navTriggerEl = ref<HTMLButtonElement>()
const accountTriggerEl = ref<HTMLButtonElement>()
const regionTriggerEl = ref<HTMLButtonElement>()
const userTriggerEl = ref<HTMLButtonElement>()
const navPanelEl = ref<HTMLElement>()
const accountPanelEl = ref<HTMLElement>()
const regionPanelEl = ref<HTMLElement>()
const userPanelEl = ref<HTMLElement>()

const navPos = ref({ top: 0, left: 0, maxHeight: 0 })
const accountPos = ref({ top: 0, left: 0, maxHeight: 0 })
const regionPos = ref({ top: 0, left: 0, maxHeight: 0 })
const userPos = ref({ top: 0, left: 0, maxHeight: 0 })

const anyOpen = computed(() => navOpen.value || popOpen.value || regionOpen.value || userOpen.value)

function closeAll() {
  navOpen.value = false
  popOpen.value = false
  regionOpen.value = false
  userOpen.value = false
}

/** 按触发器当前位置放弹层：触发器下方，导航左对齐、其余右对齐；下方放不下就翻到上方。 */
function place(key: PopKey) {
  const trigger = { nav: navTriggerEl.value, account: accountTriggerEl.value, region: regionTriggerEl.value, user: userTriggerEl.value }[key]
  const panel = { nav: navPanelEl.value, account: accountPanelEl.value, region: regionPanelEl.value, user: userPanelEl.value }[key]
  const pos = { nav: navPos, account: accountPos, region: regionPos, user: userPos }[key]
  if (!trigger || !panel) return
  const r = trigger.getBoundingClientRect()
  const h = panel.offsetHeight
  const w = panel.offsetWidth
  let top = r.bottom + GAP
  let maxHeight = 0
  if (top + h > window.innerHeight - MARGIN) {
    top = Math.max(MARGIN, r.top - GAP - h)
    if (r.top - GAP - MARGIN > 120) maxHeight = r.top - GAP - MARGIN
  }
  const anchor = key === 'nav' ? r.left : r.right - w
  const left = Math.max(MARGIN, Math.min(anchor, window.innerWidth - w - MARGIN))
  pos.value = { top, left, maxHeight }
}

function placeOpen() {
  // 导航触发器只在手机端渲染；窗口拉宽到桌面后正在开着的导航要收掉。
  if (window.innerWidth >= 768 && navOpen.value) navOpen.value = false
  if (navOpen.value) place('nav')
  if (popOpen.value) place('account')
  if (regionOpen.value) place('region')
  if (userOpen.value) place('user')
}

function popStyle(pos: { top: number; left: number; maxHeight: number }) {
  return {
    top: `${pos.top}px`,
    left: `${pos.left}px`,
    ...(pos.maxHeight ? { maxHeight: `${pos.maxHeight}px` } : {}),
  }
}

async function toggleNav() {
  navOpen.value = !navOpen.value
  if (navOpen.value) { await nextTick(); place('nav') }
}
async function toggleAccount() {
  popOpen.value = !popOpen.value
  if (popOpen.value) { await nextTick(); place('account') }
}
async function toggleRegion() {
  regionOpen.value = !regionOpen.value
  if (regionOpen.value) { await nextTick(); place('region') }
}
async function toggleUser() {
  userOpen.value = !userOpen.value
  if (userOpen.value) { await nextTick(); place('user') }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') closeAll()
}

// 弹层脱离了文档流，滚动与缩放时得自己跟上。capture 是必须的：真正滚动的是内容区，不是 window。
watch(anyOpen, isOpen => {
  const fn = isOpen ? window.addEventListener : window.removeEventListener
  fn('scroll', placeOpen, true)
  fn('resize', placeOpen)
  fn('keydown', onKeydown as EventListener)
})

onBeforeUnmount(() => {
  window.removeEventListener('scroll', placeOpen, true)
  window.removeEventListener('resize', placeOpen)
  window.removeEventListener('keydown', onKeydown as EventListener)
})
</script>

<template>
  <header class="top glass">
    <!-- 移动端 logo 下拉：侧边栏在 ≤767px 整个隐藏，导航收进这里。桌面端不渲染。 -->
    <div class="top__logo-wrap">
      <button ref="navTriggerEl" class="top__logo" :aria-expanded="navOpen" aria-haspopup="menu" @click="toggleNav()">
        <BrandMark class="top__logo-mark" :size="18" />
        <span class="top__logo-name">OCI Core</span>
        <span class="dim-3 top__logo-caret">{{ navOpen ? '▴' : '▾' }}</span>
      </button>
    </div>

    <nav class="top__crumbs" :aria-label="t.ui.breadcrumb">
      <span class="dim">OCI Core</span>
      <span class="dim-3">/</span>
      <span class="top__here">{{ crumb }}</span>
    </nav>

    <button class="top__search" @click="state.paletteOpen = true">
      <span>⌕</span>
      <span class="top__search-label">{{ t.ui.searchHint }}</span>
      <span class="top__kbd mono">⌘K</span>
    </button>

    <span class="top__spacer" />

    <div class="top__filter-wrap">
      <button ref="accountTriggerEl" class="top__control" :class="{ 'is-active': !allSelected }" @click="toggleAccount()"
              aria-haspopup="listbox" :aria-expanded="popOpen">
        <span class="top__dots">
          <span v-for="c in dots" :key="c" class="top__dot" :style="{ background: c }" />
        </span>
        <span>{{ filterLabel }}</span>
        <span class="dim-3">▾</span>
      </button>
    </div>

    <div class="top__filter-wrap">
      <button ref="regionTriggerEl" class="top__control" :class="{ 'is-active': state.regionFilter.size > 0 }"
              @click="toggleRegion()" aria-haspopup="listbox" :aria-expanded="regionOpen">
        <span>{{ regionLabel }}</span><span class="dim-3">▾</span>
      </button>
    </div>

    <button v-if="transitioning.length" class="top__transitions" @click="router.push('/instances')">
      <span class="top__pulse"><span /></span>
      <span class="mono">{{ transitioning.length }}</span>
      <span>{{ t.ui.transitioning }}</span>
    </button>

    <span class="top__sep" />

    <span class="top__sep" />

    <div class="top__filter-wrap">
      <button ref="userTriggerEl" class="top__avatar" :title="state.username" @click="toggleUser()">
        {{ initial }}
      </button>
    </div>
  </header>

  <!-- 四个下拉全部 Teleport 到 body：见 script 里的说明。点行就选中并收起，结果一眼可见。 -->
  <Teleport to="body">
    <div v-if="anyOpen" class="top__scrim" @click="closeAll()" />
    <div v-if="navOpen" ref="navPanelEl" class="top__nav" role="menu" :style="popStyle(navPos)">
      <RouterLink v-for="(item, n) in navItems" :key="item.to" :to="item.to" class="top__nav-item"
                  role="menuitem" @click="navOpen = false">
        <span class="mono top__nav-num">{{ String(n + 1).padStart(2, '0') }}</span>
        <span class="top__nav-icon">{{ item.icon }}</span>
        <span class="top__nav-label">{{ item.label }}</span>
        <span v-if="item.badge" class="mono top__nav-badge" :class="{ 'is-live': item.live }">{{ item.badge }}</span>
      </RouterLink>
    </div>
    <div v-if="popOpen" ref="accountPanelEl" class="top__pop" role="listbox" :style="popStyle(accountPos)">
      <button class="top__pop-all" @click="selectAllAccounts(); popOpen = false">{{ t.ui.selectAll }} <span class="mono">{{ state.accounts.length }}</span></button>
      <hr />
      <button v-for="a in state.accounts" :key="a.id" class="top__pop-row"
              role="option" :aria-selected="state.accountFilter.has(a.id)"
              @click="toggleAccountFilter(a.id); popOpen = false">
        <span class="top__check" :class="{ 'is-on': state.accountFilter.has(a.id) }">✓</span>
        <AccountChip :account="a" variant="full" />
      </button>
    </div>
    <div v-if="regionOpen" ref="regionPanelEl" class="top__pop" role="listbox" :style="popStyle(regionPos)">
      <button class="top__pop-all" @click="clearRegionFilter(); regionOpen = false">
        {{ t.ui.allRegions }} <span class="mono">{{ allRegions.length }}</span>
      </button>
      <hr />
      <button v-for="r in allRegions" :key="r" class="top__pop-row"
              role="option" :aria-selected="state.regionFilter.has(r)"
              @click="toggleRegionFilter(r); regionOpen = false">
        <span class="top__check" :class="{ 'is-on': state.regionFilter.has(r) }">✓</span>
        <span class="mono t-xs">{{ r }}</span>
      </button>
    </div>
    <div v-if="userOpen" ref="userPanelEl" class="top__pop top__pop--user" :style="popStyle(userPos)">
      <p class="top__user">{{ state.username || t.ui.notSignedIn }}</p>
      <hr />
      <button class="top__pop-row" @click="userOpen = false; router.push('/settings')">{{ t.ui.settings }}</button>
      <button class="top__pop-row" @click="doLogout()">{{ t.ui.signOut }}</button>
    </div>
  </Teleport>
</template>

<style scoped>
/* 磨砂 pill：浮在纸面背景上的圆角条，1px 描边 + 约 8px 模糊（.glass）。
   只给顶栏这层 sticky 导航用，数据卡片不沾磨砂。 */
.top {
  height: var(--topbar-h); flex: 0 0 auto; display: flex; align-items: center; gap: 12px;
  padding: 0 20px; margin: 12px 16px 0;
  border: 1px solid var(--border-default); border-radius: var(--radius-lg);
  position: sticky; top: 12px; z-index: 20;
}

/* 移动端 logo 下拉：桌面端整个不渲染。 */
.top__logo-wrap { position: relative; display: none; }
.top__logo {
  display: flex; align-items: center; gap: 8px; height: 32px; padding: 0 10px;
  border: 1px solid var(--border-default); border-radius: var(--radius-md);
  background: var(--bg-surface); color: var(--text-primary);
  font-size: 13px; font-weight: 600; cursor: pointer; white-space: nowrap;
}
.top__logo-mark { color: var(--accent); flex: 0 0 auto; }
.top__logo-name { white-space: nowrap; }
.top__logo-caret { font-size: 10px; }
/* 13 项要能在手机上滑完：最高 70vh，内部滚动。 */
.top__nav {
  position: fixed; z-index: 49;
  width: min(300px, calc(100vw - 24px)); max-height: min(70vh, 560px); overflow-y: auto;
  padding: 6px; border-radius: var(--radius-lg); border: 1px solid var(--border-default);
  background: var(--bg-elevated); box-shadow: var(--shadow-3);
  animation: rise var(--dur-fast) var(--ease-decelerate);
}
.top__nav-item {
  display: flex; align-items: center; gap: 10px; height: 40px; padding: 0 10px;
  border-radius: var(--radius-md); color: var(--text-secondary); font-size: 13px; text-decoration: none;
}
.top__nav-item:hover { background: var(--bg-hover); color: var(--text-primary); }
.top__nav-item.router-link-active { background: var(--accent-soft); color: var(--accent); font-weight: 600; }
.top__nav-num { font-size: 11px; color: var(--text-tertiary); width: 20px; flex: 0 0 auto; }
.top__nav-item.router-link-active .top__nav-num { color: var(--accent); }
.top__nav-icon { width: 18px; flex: 0 0 auto; text-align: center; font-size: 14px; }
.top__nav-label { flex: 1 1 auto; white-space: nowrap; }
.top__nav-badge {
  min-width: 20px; height: 18px; padding: 0 6px; display: flex; align-items: center; justify-content: center;
  border-radius: var(--radius-full); background: var(--bg-inset); border: 1px solid var(--border-subtle);
  color: var(--text-secondary); font-size: 11px;
}
.top__nav-badge.is-live { border-color: var(--accent); color: var(--accent); }
.top__crumbs { display: flex; align-items: center; gap: 8px; font-size: 13px; min-width: 0; }
.top__here { color: var(--text-primary); font-weight: 500; white-space: nowrap; }
.top__spacer { flex: 1 1 auto; }

.top__search {
  display: flex; align-items: center; gap: 10px; width: 250px; height: 32px; padding: 0 10px;
  border-radius: var(--radius-md); border: 1px solid var(--border-default);
  background: var(--bg-inset); color: var(--text-tertiary); font-size: 12px; cursor: pointer;
}
.top__search:hover { border-color: var(--border-strong); }
.top__search-label { flex: 1 1 auto; text-align: left; }
.top__kbd { font-size: 11px; padding: 1px 5px; border-radius: var(--radius-sm); border: 1px solid var(--border-default); }

.top__control {
  display: flex; align-items: center; gap: 8px; height: 32px; padding: 0 10px;
  border-radius: var(--radius-md); border: 1px solid var(--border-default);
  background: var(--bg-inset); color: var(--text-primary); font-size: 12px; cursor: pointer; white-space: nowrap;
}
.top__control:hover { border-color: var(--border-strong); }
.top__control.is-active { border-color: var(--accent); }
.top__dots { display: flex; gap: 3px; }
.top__dot { width: 6px; height: 6px; border-radius: var(--radius-full); }

.top__filter-wrap { position: relative; }
/* 与 SelectMenu 同一套层级：遮罩 48 盖住全屏点外面关掉，弹层 49 压过抽屉（47）。 */
.top__scrim { position: fixed; inset: 0; z-index: 48; }
.top__pop {
  position: fixed; z-index: 49; width: 268px; padding: 6px;
  border-radius: var(--radius-md); border: 1px solid var(--border-default);
  background: var(--bg-elevated); box-shadow: var(--shadow-3);
  animation: rise var(--dur-fast) var(--ease-decelerate);
}
.top__pop hr { border: 0; border-top: 1px solid var(--border-subtle); margin: 4px 0; }
.top__pop-all, .top__pop-row {
  display: flex; align-items: center; gap: 9px; width: 100%; height: 34px; padding: 0 10px;
  border: 0; border-radius: var(--radius-sm); background: transparent; color: var(--text-primary);
  font-size: 12px; cursor: pointer; text-align: left;
}
.top__pop-all { height: 30px; color: var(--accent); justify-content: space-between; }
.top__pop-row:hover, .top__pop-all:hover { background: var(--bg-hover); }
.top__check {
  width: 14px; height: 14px; flex: 0 0 auto; display: flex; align-items: center; justify-content: center;
  border-radius: 4px; border: 1px solid var(--border-strong); color: transparent; font-size: 9px;
}
.top__check.is-on { background: var(--accent); border-color: var(--accent); color: var(--bg-base); }

.top__transitions {
  display: flex; align-items: center; gap: 8px; height: 32px; padding: 0 11px;
  border-radius: var(--radius-full); border: 1px solid var(--accent);
  background: var(--accent-soft); color: var(--accent);
  font-size: 12px; font-weight: 500; cursor: pointer; white-space: nowrap;
}
.top__pulse { position: relative; width: 6px; height: 6px; }
.top__pulse::before, .top__pulse > span {
  content: ''; position: absolute; inset: 0; border-radius: var(--radius-full); background: var(--accent);
}
.top__pulse::before { animation: pulse 2s ease-in-out infinite; }
.top__pulse > span { animation: ring 2s ease-out infinite; }

.top__sep { width: 1px; height: 22px; background: var(--border-subtle); }
.top__pop--user { min-width: 168px; }
.top__user { margin: 0; padding: 8px 12px; font-size: 12px; color: var(--text-secondary); }
.top__avatar {
  width: 28px; height: 28px; flex: 0 0 auto; border: 0; border-radius: var(--radius-full);
  background: var(--acct-5); color: #fff; font-size: 11px; font-weight: 600;
  display: flex; align-items: center; justify-content: center; cursor: pointer;
  padding: 0;
}

/* 移动端顶栏：390px 屏上内容区约 358px，要装 logo + 搜索图标 + 两个筛选 + 头像。
   之前间距和内边距太宽，「全部区域」被裁出屏外、头像直接看不见——
   这一轮把 margin/padding/gap 全部收紧（实测 360px 屏也刚好塞下）。 */
@media (max-width: 767px) {
  .top { padding: 0 8px; gap: 4px; margin: 8px 8px 0; }
  .top__logo-wrap { display: block; }
  .top__logo { padding: 0 6px; gap: 5px; }
  .top__crumbs { display: none; }
  .top__search { width: 32px; flex: 0 0 auto; padding: 0; justify-content: center; }
  .top__search-label, .top__kbd { display: none; }
  .top__control { padding: 0 6px; gap: 4px; }
  .top__dots { display: none; }
  .top__sep { display: none; }
  .top__transitions span:last-child { display: none; }
}
</style>
