<script setup lang="ts">
/**
 * §4.6 存储：引导卷 / 块存储 / 备份。
 *
 * 引导卷直接读实例缓存（同步时已带回容量与 VPU），块存储要按
 * （账号 × 区域）逐个拉——OCI 没有跨账号的卷列表接口。
 */
import { t, fmtDateTime } from '@/i18n'
import { computed, onMounted, ref, watch } from 'vue'
import { useStore } from '@/store'
import { acctColor } from '@/lib/format'
import { storage, errorText, type AccountBackupDTO, type BackupQuotaDTO, type BootVolumeDTO } from '@/api'
import SectionCard from '@/components/SectionCard.vue'
import PageTabs from '@/components/PageTabs.vue'
import AccountChip from '@/components/AccountChip.vue'
import EmptyState from '@/components/EmptyState.vue'
import SkeletonRows from '@/components/SkeletonRows.vue'
import LoadingBar from '@/components/LoadingBar.vue'
import AccountGroupRow from '@/components/AccountGroupRow.vue'
import { groupByAccount } from '@/lib/grouping'

const { state, accountById, openDrawer, visibleInstances, ask, toast, toastError } = useStore()
const TABS = ['boot', 'block', 'backups']
const active = ref('boot')

/** 引导卷来自实例缓存：同步时已经把容量与 VPU 一并带回来了。 */
const boots = computed(() => visibleInstances.value.filter(i => i.state !== 'TERMINATED'))
const totalGb = computed(() => boots.value.reduce((n, i) => n + i.bootGb, 0))

interface LocatedVolume { accountId: string; region: string; item: BootVolumeDTO }

const blocks = ref<LocatedVolume[]>([])

const grouped = <T extends { accountId: string }>(rows: T[]) =>
  groupByAccount(rows, state.groupByAccount, accountById)

const bootGroups = computed(() => grouped(boots.value))
const blockGroups = computed(() => grouped(blocks.value))
const loading = ref(false)
const loadError = ref('')

const targets = computed(() =>
  state.accounts
    .filter(a => state.accountFilter.has(a.id) && a.status !== 'disabled')
    // 顶栏区域筛选器同样要参与——和网络页一样，它以前在这里也是个摆设。
    .flatMap(a => a.regions
      .filter(r => state.regionFilter.size === 0 || state.regionFilter.has(r))
      .map(region => ({ accountId: a.id, region })))
)

/** 拉取代次，理由同网络页：筛选器连点时旧的一轮不能覆盖新的。 */
let blocksSeq = 0

async function loadBlocks() {
  const seq = ++blocksSeq
  if (targets.value.length === 0) {
    loading.value = false
    blocks.value = []
    return
  }

  loading.value = true
  loadError.value = ''
  const next: LocatedVolume[] = []
  const failures: string[] = []

  // 每批 4 个，避免在同一租户上堆太多并发触发限流。
  for (let i = 0; i < targets.value.length; i += 4) {
    await Promise.all(targets.value.slice(i, i + 4).map(async ({ accountId, region }) => {
      try {
        const { volumes } = await storage.volumes(accountId, region)
        // ?? [] 是必需的，不是防御性冗余：后端的空列表曾经序列化成 null，
        // 直接 .forEach 会抛 "Cannot read properties of null"，
        // 而且这个异常会被下面的 catch 抓住、伪装成"这个区域查询失败"。
        ;(volumes ?? []).forEach(item => next.push({ accountId, region, item }))
      } catch (err) {
        failures.push(`${accountById(accountId).alias} · ${region}：${errorText(err)}`)
      }
    }))
  }

  if (seq !== blocksSeq) return
  blocks.value = next
  loadError.value = failures.join('\n')
  loading.value = false
}

/** VPU 与预估性能的对应关系，来自 Oracle 的块存储性能档位说明。 */
function iopsHint(vpu: number): string {
  if (vpu === 0) return t.storagePage.lowCost
  if (vpu >= 30) return t.storagePage.ultraHigh
  if (vpu >= 20) return t.storagePage.iops25k
  return t.storagePage.iops3k
}

/** 备份：按（账号 × 区域）拉全账号列表——OCI 没有跨账号的备份接口。 */
interface LocatedBackup { accountId: string; region: string; item: AccountBackupDTO; quota: BackupQuotaDTO }

const backups = ref<LocatedBackup[]>([])
const quotaByAccount = ref<Record<string, BackupQuotaDTO>>({})
const deletingBackup = ref('')

const backupGroups = computed(() => grouped(backups.value))

/** 拉取代次，理由同网络页：筛选器连点时旧的一轮不能覆盖新的。 */
let backupsSeq = 0

async function loadBackups() {
  const seq = ++backupsSeq
  if (targets.value.length === 0) {
    loading.value = false
    backups.value = []
    return
  }

  loading.value = true
  loadError.value = ''
  const next: LocatedBackup[] = []
  const quotas: Record<string, BackupQuotaDTO> = {}
  const failures: string[] = []

  // 每批 4 个，避免在同一租户上堆太多并发触发限流。
  for (let i = 0; i < targets.value.length; i += 4) {
    await Promise.all(targets.value.slice(i, i + 4).map(async ({ accountId, region }) => {
      try {
        const res = await storage.allBackups(accountId, region)
        ;(res.backups ?? []).forEach(item => next.push({ accountId, region, item, quota: res.quota }))
        quotas[accountId] = res.quota
      } catch (err) {
        failures.push(`${accountById(accountId).alias} · ${region}：${errorText(err)}`)
      }
    }))
  }

  if (seq !== backupsSeq) return
  backups.value = next
  quotaByAccount.value = quotas
  loadError.value = failures.join('\n')
  loading.value = false
}

function backupStateText(state: string): string {
  if (state === 'AVAILABLE') return t.storagePage.backupStateAvailable
  if (state === 'FAILED' || state === 'FAULTY') return t.storagePage.backupStateFailed
  return t.storagePage.backupStateCreating
}

async function createVolumeBackup(b: LocatedVolume) {
  // 先拉一次该卷的备份列表拿到最新名额，再弹确认框。
  let used = quotaByAccount.value[b.accountId]?.used ?? 0
  let limit = quotaByAccount.value[b.accountId]?.limit ?? 5
  try {
    const res = await storage.volumeBackups(b.item.id, b.accountId, b.region)
    used = res.quota.used
    limit = res.quota.limit
    quotaByAccount.value = { ...quotaByAccount.value, [b.accountId]: res.quota }
  } catch (err) {
    toastError(t.storagePage.backupLoadFailed, err)
    return
  }
  if (used >= limit) {
    toast({ tone: 'warning', title: t.storagePage.backupCreateFailed, body: t.storagePage.backupQuota(used, limit) })
    return
  }
  ask({
    level: 2,
    title: t.storagePage.backupCreateTitle(b.item.displayName),
    body: t.storagePage.backupCreateBody(used, limit),
    okLabel: t.storagePage.backupCreate,
    onConfirm: async () => {
      try {
        await storage.createVolumeBackup(b.item.id, b.accountId, b.region)
        toast({ tone: 'success', title: t.storagePage.backupCreated })
        await loadBackups()
      } catch (err) {
        toastError(t.storagePage.backupCreateFailed, err)
      }
    }
  })
}

async function deleteBackup(r: LocatedBackup) {
  const volumeId = r.item.volumeId
  if (!volumeId) return
  ask({
    level: 2,
    title: t.storagePage.backupDeleteTitle(r.item.displayName),
    body: t.storagePage.backupDeleteBody,
    okLabel: t.common.delete,
    onConfirm: async () => {
      deletingBackup.value = r.item.id
      try {
        if (r.item.kind === 'boot') {
          await storage.deleteBootVolumeBackup(volumeId, r.item.id, r.accountId, r.region)
        } else {
          await storage.deleteVolumeBackup(volumeId, r.item.id, r.accountId, r.region)
        }
        toast({ tone: 'success', title: t.storagePage.backupDeleted })
        await loadBackups()
      } catch (err) {
        toastError(t.storagePage.backupDeleteFailed, err)
      } finally {
        deletingBackup.value = ''
      }
    }
  })
}

onMounted(loadBlocks)
watch(() => [active.value, [...state.accountFilter].join(','), [...state.regionFilter].join(',')].join('|'), () => {
  if (active.value === 'block') void loadBlocks()
  if (active.value === 'backups') void loadBackups()
})
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1 class="page-title">{{ t.storagePage.title }}</h1>
        <p class="page-sub">
          {{ t.storagePage.subtitle(boots.length, blocks.length, totalGb) }}
        </p>
      </div>
      <div class="st-actions">
        <button class="pill" :class="{ 'is-active': state.groupByAccount }"
                @click="state.groupByAccount = !state.groupByAccount">{{ t.storagePage.groupByAccount }}</button>
        <button v-if="active === 'block' || active === 'backups'" class="btn" :disabled="loading" @click="active === 'block' ? loadBlocks() : loadBackups()">
          <span v-if="loading" class="btn-spin" aria-hidden="true" />{{ loading ? t.storagePage.loadingShort : t.common.refresh }}
        </button>
      </div>
    </header>

    <LoadingBar :active="loading && ((active === 'block' && blocks.length > 0) || (active === 'backups' && backups.length > 0))" />
    <PageTabs :tabs="TABS" :labels="t.storagePage.tabs" v-model:active="active" />

    <p v-if="loadError && (active === 'block' || active === 'backups')" class="warn">{{ loadError }}</p>

    <Transition name="swap" mode="out-in">
    <SectionCard v-if="active === 'boot'" :title="t.storagePage.bootTitle"
                 :note="t.storagePage.bootNote">
      <EmptyState v-if="boots.length === 0" :title="t.storagePage.noInstances"
                  :body="t.storagePage.noInstancesBody" />
      <template v-else>
        <div class="head cols-boot">
          <span>{{ t.storagePage.colInstance }}</span><span>{{ t.storagePage.colAccount }}</span><span>{{ t.storagePage.colRegion }}</span><span>{{ t.storagePage.colSize }}</span><span>{{ t.storagePage.colVpu }}</span><span>{{ t.storagePage.colPerf }}</span><span />
        </div>
        <template v-for="g in bootGroups" :key="g.key">
        <AccountGroupRow v-if="g.account" :account="g.account" :count="g.rows.length" unit="bootVolume" />
        <div v-for="i in g.rows" :key="i.id" class="row cols-boot">
          <span class="acct-bar" :style="{ background: acctColor(accountById(i.accountId).colorIndex) }" />
          <span class="mono t-xs">{{ i.name }}</span>
          <AccountChip :account="accountById(i.accountId)" />
          <span class="mono t-xs dim">{{ i.region }}</span>
          <span class="mono t-xs">{{ i.bootGb > 0 ? `${i.bootGb} GB` : '—' }}</span>
          <span class="mono t-xs dim">{{ i.bootGb > 0 ? `VPU ${i.vpu}` : '—' }}</span>
          <span class="mono t-xs dim">{{ i.bootGb > 0 ? iopsHint(i.vpu) : '—' }}</span>
          <button class="btn btn--sm" @click="openDrawer({ kind: 'instance', id: i.id, tab: 'storage' })">
            {{ t.storagePage.manage }}
          </button>
        </div>
        </template>
      </template>
    </SectionCard>

    <SectionCard v-else-if="active === 'block'" :title="t.storagePage.blockTitle" :note="t.storagePage.blockNote" class="stale-able"
                 :class="{ 'is-stale': loading && blocks.length > 0 }">
      <!-- 已有数据时刷新只调暗，不再整块换回骨架 -->
      <SkeletonRows v-if="loading && blocks.length === 0" :rows="3" />
      <EmptyState v-else-if="blocks.length === 0" :title="t.storagePage.noBlocks"
                  :body="t.storagePage.noBlocksBody" />
      <template v-else>
        <div class="head cols-blk">
          <span>{{ t.storagePage.colName }}</span><span>{{ t.storagePage.colAccount }}</span><span>{{ t.storagePage.colRegion }}</span><span>{{ t.storagePage.colSize }}</span><span>{{ t.storagePage.colVpu }}</span><span>{{ t.storagePage.colState }}</span><span />
        </div>
        <template v-for="g in blockGroups" :key="g.key">
        <AccountGroupRow v-if="g.account" :account="g.account" :count="g.rows.length" unit="volume" />
        <div v-for="b in g.rows" :key="b.item.id" class="row cols-blk">
          <span class="acct-bar" :style="{ background: acctColor(accountById(b.accountId).colorIndex) }" />
          <span class="mono t-xs">{{ b.item.displayName }}</span>
          <AccountChip :account="accountById(b.accountId)" />
          <span class="mono t-xs dim">{{ b.region }}</span>
          <span class="mono t-xs">{{ b.item.sizeInGBs }} GB</span>
          <span class="mono t-xs dim">VPU {{ b.item.vpusPerGB }}</span>
          <span class="t-xs" :class="{ dim: b.item.lifecycleState !== 'AVAILABLE' }">
            {{ b.item.lifecycleState }}
          </span>
          <button class="btn btn--sm" @click="createVolumeBackup(b)">{{ t.storagePage.backupCreate }}</button>
        </div>
        </template>
      </template>
    </SectionCard>

    <SectionCard v-else :title="t.storagePage.backupTitle" :note="t.storagePage.backupNote" class="stale-able"
                 :class="{ 'is-stale': loading && backups.length > 0 }">
      <div v-if="Object.keys(quotaByAccount).length > 0" class="quota-lines">
        <span v-for="(q, accountId) in quotaByAccount" :key="accountId" class="mono t-xs dim">
          {{ accountById(accountId).alias }} · {{ t.storagePage.backupQuota(q.used, q.limit) }}
        </span>
      </div>
      <!-- 已有数据时刷新只调暗，不再整块换回骨架 -->
      <SkeletonRows v-if="loading && backups.length === 0" :rows="3" />
      <EmptyState v-else-if="backups.length === 0" :title="t.storagePage.noBackups"
                  :body="t.storagePage.noBackupsBody" />
      <template v-else>
        <div class="head cols-bkp">
          <span>{{ t.storagePage.colName }}</span><span>{{ t.storagePage.colAccount }}</span><span>{{ t.storagePage.colKind }}</span><span>{{ t.storagePage.colSource }}</span><span>{{ t.storagePage.colSize }}</span><span>{{ t.storagePage.colState }}</span><span>{{ t.storagePage.colCreated }}</span><span />
        </div>
        <template v-for="g in backupGroups" :key="g.key">
        <AccountGroupRow v-if="g.account" :account="g.account" :count="g.rows.length" unit="volume" />
        <div v-for="r in g.rows" :key="r.item.id" class="row cols-bkp">
          <span class="acct-bar" :style="{ background: acctColor(accountById(r.accountId).colorIndex) }" />
          <span class="mono t-xs">{{ r.item.displayName }}</span>
          <AccountChip :account="accountById(r.accountId)" />
          <span class="t-xs">{{ r.item.kind === 'boot' ? t.storagePage.backupKindBoot : t.storagePage.backupKindVolume }}</span>
          <span class="mono t-xs dim">{{ r.item.volumeName || r.item.volumeId }}</span>
          <span class="mono t-xs">{{ r.item.sizeInGBs }} GB</span>
          <span class="t-xs" :class="{ dim: r.item.lifecycleState !== 'AVAILABLE' }">
            {{ backupStateText(r.item.lifecycleState) }}
          </span>
          <span class="mono t-xs dim">{{ fmtDateTime(r.item.timeCreated) }}</span>
          <button class="btn btn--sm btn--warning" :disabled="deletingBackup === r.item.id"
                  @click="deleteBackup(r)">{{ deletingBackup === r.item.id ? t.storagePage.backupDeleting : t.common.delete }}</button>
        </div>
        </template>
      </template>
    </SectionCard>
    </Transition>
  </div>
</template>

<style scoped>
.st-actions { display: flex; align-items: center; gap: 10px; }

.warn {
  margin: 0 0 12px; padding: 10px 14px; border-radius: var(--radius-md);
  border: 1px solid var(--warning); background: var(--warning-soft);
  color: var(--warning); font-size: 12px; line-height: 18px; white-space: pre-line;
}
.head, .row { display: grid; align-items: center; gap: 12px; padding: 0 20px 0 14px; }
.head { height: 34px; background: var(--bg-inset); border-bottom: 1px solid var(--border-subtle); font-size: 11px; color: var(--text-tertiary); }
.row { min-height: 46px; border-bottom: 1px solid var(--border-subtle); position: relative; }
.row:hover { background: var(--bg-hover); }
.row > span:not(.acct-bar), .head > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.row .btn { justify-self: end; }
.cols-boot { grid-template-columns: minmax(170px, 1.4fr) 78px 140px 100px 84px 110px 90px; }
.cols-blk { grid-template-columns: minmax(170px, 1.4fr) 78px 140px 100px 84px minmax(120px, 1fr) 90px; }
.cols-bkp { grid-template-columns: minmax(170px, 1.4fr) 78px 90px minmax(140px, 1fr) 90px 100px 150px 90px; }
.quota-lines { display: flex; flex-wrap: wrap; gap: 4px 16px; padding: 12px 20px 0; }

/* 移动端：同 ResourcesView，表格按内容定宽，随卡片横向滚动。 */
@media (max-width: 767px) {
  .head, .row { width: max-content; min-width: 100%; }
}
</style>
