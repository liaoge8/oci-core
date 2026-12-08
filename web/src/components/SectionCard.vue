<script setup lang="ts">
defineProps<{ title: string; note?: string }>()
</script>

<template>
  <section class="card sec">
    <header class="sec__head">
      <h3 class="sec__title">{{ title }}</h3>
      <span v-if="note" class="sec__note">{{ note }}</span>
      <slot name="action" />
    </header>
    <slot />
  </section>
</template>

<style scoped>
.sec { overflow: hidden; }
.sec__head {
  display: flex; align-items: center; gap: 10px; padding: 13px 16px;
  border-bottom: 1px solid var(--border-subtle);
}
.sec__title { margin: 0; font-size: 13px; font-weight: 600; }
.sec__note { flex: 1 1 auto; font-size: 11px; color: var(--text-tertiary); }

/* 窄屏上表格列放不下时，让卡片横向滚动而不是静默裁掉右侧列
   （与实例表的 .table overflow-x: auto 同一套做法）。
   卡片里的下拉菜单都是 position: fixed，不受这个滚动容器裁剪。 */
@media (max-width: 767px) {
  .sec { overflow-x: auto; }
}
</style>
