<script setup lang="ts">
import { useStore } from '@/store'
import BrandMark from '@/components/BrandMark.vue'
import { useNavItems } from '@/lib/nav'
import { locale, setLocale, t } from '@/i18n'

const { state } = useStore()

/** 13 项导航见 lib/nav.ts，与移动端 logo 下拉同一份来源。 */
const items = useNavItems()
</script>

<template>
  <nav class="side" :class="{ 'is-collapsed': state.sidebarCollapsed }" :aria-label="t.nav.mainNav">
    <div class="side__brand">
      <BrandMark class="side__mark" :size="18" />
      <span class="side__name">OCI Core</span>
    </div>

    <div class="side__nav">
      <RouterLink v-for="(item, n) in items" :key="item.to" :to="item.to" class="side__item">
        <span class="mono side__num">{{ String(n + 1).padStart(2, '0') }}</span>
        <span class="side__icon">{{ item.icon }}</span>
        <span class="side__label">{{ item.label }}</span>
        <span v-if="item.badge" class="side__badge mono" :class="{ 'is-live': item.live }">{{ item.badge }}</span>
      </RouterLink>
    </div>

    <div class="side__foot">
      <button class="side__item side__item--btn" @click="state.sidebarCollapsed = !state.sidebarCollapsed">
        <span class="side__icon">{{ state.sidebarCollapsed ? '»' : '«' }}</span>
        <span class="side__label">{{ state.sidebarCollapsed ? t.nav.expand : t.nav.collapse }}</span>
      </button>
      <button class="side__item side__item--btn" :title="t.common.language"
              @click="setLocale(locale === 'zh-CN' ? 'en' : 'zh-CN')">
        <span class="side__icon">{{ locale === 'zh-CN' ? 'EN' : '中' }}</span>
        <span class="side__label">{{ t.nav.switchLanguage }}</span>
      </button>
    </div>
  </nav>
</template>

<style scoped>
.side {
  width: var(--sidebar-w); flex: 0 0 auto; display: flex; flex-direction: column;
  background: var(--bg-base); border-right: 1px solid var(--border-subtle);
  transition: width var(--dur-normal) var(--ease-standard);
}
.side.is-collapsed { width: var(--sidebar-w-collapsed); }
.side.is-collapsed .side__label, .side.is-collapsed .side__badge, .side.is-collapsed .side__name, .side.is-collapsed .side__num { opacity: 0; }

.side__brand {
  height: var(--topbar-h); display: flex; align-items: center; gap: 9px; padding: 0 18px;
  border-bottom: 1px solid var(--border-subtle); overflow: hidden;
}
.side__mark { flex: 0 0 auto; color: var(--accent); }
.side__name { font-size: 14px; font-weight: 600; white-space: nowrap; transition: opacity var(--dur-fast); }

.side__nav { position: relative; flex: 1 1 auto; padding: 10px 8px; overflow: hidden; }
.side__item {
  display: flex; align-items: center; gap: 11px; height: 40px; padding: 0 12px; margin-bottom: 2px;
  border: 1px solid transparent; width: 100%; border-radius: var(--radius-md); background: transparent;
  color: var(--text-secondary); font-size: 13px; cursor: pointer; text-align: left;
  transition: background var(--dur-fast), color var(--dur-fast);
}
.side__item:hover { background: var(--bg-hover); color: var(--text-primary); }
.side__item:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
/* 草图里的选中态：白卡 + 1px 细线 + 焦橙图标，不用侧边指示条。 */
.side__item.router-link-active { background: var(--bg-surface); border-color: var(--border-default); color: var(--text-primary); font-weight: 600; }
.side__item.router-link-active .side__icon { color: var(--accent); }
.side__num { width: 18px; flex: 0 0 auto; font-size: 11px; color: var(--text-tertiary); transition: opacity var(--dur-fast); }
.side__item.router-link-active .side__num { color: var(--accent); }
.side__icon { width: 18px; flex: 0 0 auto; text-align: center; font-size: 14px; }
.side__label { flex: 1 1 auto; white-space: nowrap; transition: opacity var(--dur-fast); }
.side__badge {
  min-width: 20px; height: 18px; padding: 0 6px; display: flex; align-items: center; justify-content: center;
  border-radius: var(--radius-full); background: var(--bg-inset); border: 1px solid var(--border-subtle);
  color: var(--text-secondary); font-size: 11px; font-weight: 500; transition: opacity var(--dur-fast);
}
.side__badge.is-live { border-color: var(--accent); color: var(--accent); }
.side__foot {
  padding: 10px 8px; border-top: 1px solid var(--border-subtle);
  display: flex; flex-direction: column; gap: 2px;
}
.side__item--btn { height: 34px; }

/* 草图里侧边栏在 ≥920px 才出现，920px 以下导航收进顶栏 logo 下拉。
   之前在 ≤1279px 就收成 64px 图标轨，1024px 的桌面屏上文字导航全没了。 */
@media (max-width: 919px) {
  .side { width: var(--sidebar-w-collapsed); }
  .side .side__label, .side .side__badge, .side .side__name, .side .side__num { opacity: 0; }
}

/* 移动端：左侧图标轨整个收掉，导航收进顶栏 logo 下拉（见 AppTopBar）。
   display: none 而不是收窄——64px 的轨在 390px 屏上也要吃掉近两成宽度。 */
@media (max-width: 767px) {
  .side { display: none; }
}
</style>
