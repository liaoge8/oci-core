<script setup lang="ts">
/**
 * 容量监控。
 *
 * 数据来自 Oracle 官方的容量报告接口——只读，不创建任何资源、不消耗配额。
 * 和"守候"（反复调创建接口去撞）是两个性质，所以这一页可以放心地定期刷。
 *
 * 页面上必须反复讲清楚一件事：报告说有容量 ≠ 一定能开。它反映的是宿主机池
 * 的整体状态，真正的分配还要看那一瞬间的争抢。把它写成"抢到了"会得到一个
 * 总是骗人的界面。
 *
 * 容错域（FD）：报告按 FD 分行返回。一个 AD 里 FD-3 有货、FD-1/2 没有是常态，
 * 所以监控项要能按 FD 盯、列表要显示每个监控项盯的是哪个 FD、有货的 FD 行
 * 上直接有「去 FD-X 开机器」（带入创建抽屉，账号、规格、FD 都填好）。
 * 后端没实现 FD 字段时（旧版本），界面退回 AD 一行的老样子，不报错。
 */
import { t } from '@/i18n'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useStore } from '@/store'
import { acctColor } from '@/lib/format'
import { relativeTime, shortFd, fdLabel } from '@/lib/adapt'
import {
  capacity as capApi, errorText,
  type CapacityWatchDTO, type CapacityProbeResult, type CapacityFdRow
} from '@/api'
import SectionCard from '@/components/SectionCard.vue'
import EmptyState from '@/components/EmptyState.vue'
import SkeletonRows from '@/components/SkeletonRows.vue'
import LoadingBar from '@/components/LoadingBar.vue'
import CheckList from '@/components/CheckList.vue'
import SelectMenu from '@/components/SelectMenu.vue'
import AccountChip from '@/components/AccountChip.vue'

const { state, accountById, ask, toast, toastError, openDrawer } = useStore()

/* ---------- 监控项 ---------- */

const watches = ref<CapacityWatchDTO[]>([])
const probeInterval = ref(300)
const loading = ref(false)
const loadError = ref('')

/**
 * 手动刷新。只有点「刷新」才调暗列表、走进度条；定时轮询和操作后的重拉
 * 保持安静，否则每隔十几秒整页闪一下。
 */
const refreshing = ref(false)
async function refresh() {
  refreshing.value = true
  try { await load() } finally { refreshing.value = false }
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await capApi.list()
    watches.value = res.watches
    probeInterval.value = res.probeIntervalSeconds
  } catch (err) {
    loadError.value = errorText(err)
  } finally {
    loading.value = false
  }
}

// 后台每 5 分钟查一轮，页面 30 秒刷一次就够跟上了。
let timer = 0
onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (!document.hidden) void load()
  }, 30_000)
})
onUnmounted(() => window.clearInterval(timer))

/* ---------- 手动查询 ---------- */

const usableAccounts = computed(() =>
  state.accounts.filter(a => a.status !== 'error' && a.status !== 'disabled'))

/** 容错域选项：'' 是全部，对应接口里的空串。 */
const FD_OPTIONS = [
  { value: '', label: t.capNotify.cap.fdAll },
  { value: 'FAULT-DOMAIN-1', label: 'FD-1' },
  { value: 'FAULT-DOMAIN-2', label: 'FD-2' },
  { value: 'FAULT-DOMAIN-3', label: 'FD-3' }
]

const form = ref({
  accountId: usableAccounts.value[0]?.id ?? '',
  shape: 'VM.Standard.A1.Flex',
  ocpus: 2,
  memoryGb: 12,
  faultDomain: ''
})

const accountGroups = computed(() => [{
  label: t.capNotify.cap.account,
  options: usableAccounts.value.map(a => ({
    value: a.id, label: `${a.code} · ${a.alias}`, dot: acctColor(a.colorIndex)
  }))
}])

/** 只给这两个规格的快捷项：其余规格自己填，免费额度里也就这两种值得盯。 */
const shapeGroups = computed(() => [{
  label: t.capNotify.cap.shape,
  options: [
    { value: 'VM.Standard.A1.Flex', label: 'A1.Flex（ARM）' },
    { value: 'VM.Standard.E2.1.Micro', label: 'E2.1.Micro（AMD）' }
  ]
}])

/** Micro 是固定规格，带 ShapeConfig 会被 OCI 拒。 */
const isFlexible = computed(() => form.value.shape.includes('Flex'))

const probing = ref(false)
const probeResult = ref<CapacityProbeResult | null>(null)
const probeError = ref('')

/**
 * 查出这份结果时用的参数。
 *
 * 结果里的区域和可用域只属于当时那个账号。查完再把下拉框切到别的账号，
 * 「加入监控」如果读的是表单当前值，就会建出一个「B 账号 + A 的可用域」的
 * 任务——它会一直拿别人租户的可用域去轮询 Oracle，次次失败。
 */
const probedWith = ref<{ accountId: string; shape: string; ocpus?: number; memoryGb?: number; faultDomain?: string } | null>(null)

/** 查询代次。查询途中换了账号或规格，回来的结果直接作废。 */
let probeSeq = 0

async function probe() {
  if (!form.value.accountId) return
  const params = {
    accountId: form.value.accountId,
    shape: form.value.shape,
    ocpus: isFlexible.value ? form.value.ocpus : undefined,
    memoryGb: isFlexible.value ? form.value.memoryGb : undefined,
    faultDomain: form.value.faultDomain || undefined
  }
  probing.value = true
  probeError.value = ''
  probeResult.value = null
  probedWith.value = null
  const seq = ++probeSeq
  try {
    const res = await capApi.probe(params)
    if (seq !== probeSeq) return
    probeResult.value = res
    probedWith.value = params
  } catch (err) {
    if (seq === probeSeq) probeError.value = errorText(err)
  } finally {
    if (seq === probeSeq) probing.value = false
  }
}

// 换了账号、规格或容错域，旧结果就不再对应表单：收起它，在途的查询也作废，
// 避免误点「加入监控」。
watch(() => [form.value.accountId, form.value.shape, form.value.faultDomain], () => {
  probeSeq++
  probing.value = false
  probeResult.value = null
  probedWith.value = null
  probeError.value = ''
})

/**
 * 监控项的完整身份：一行写全账号、区域、可用域、规格、算力、容错域。
 * 加入确认与删除确认共用——只写规格加可用域，分不清盯的是哪一项。
 * 固定规格（E2.1.Micro）没有算力参数，那一段直接省略。
 */
function watchIdentity(accountId: string, region: string, adShort: string, shape: string,
  ocpus?: number, memoryGb?: number, faultDomain?: string): string {
  const a = accountById(accountId)
  const parts = [`${a.code} · ${a.alias}`, region, adShort, shape]
  if (ocpus && ocpus > 0) parts.push(`${ocpus}C / ${memoryGb ?? 0}G`)
  parts.push(fdLabel(faultDomain))
  return parts.join(' · ')
}

/** 把手动查出来的某个 AD（或其中某个 FD）加入持续监控：先确认再保存。 */
function watchThis(ad: string, faultDomain?: string) {
  const p = probedWith.value
  if (!p || !probeResult.value) return
  const region = probeResult.value.region
  const adShort = probeResult.value.results.find(r => r.availabilityDomain === ad)?.short ?? ad
  ask({
    level: 2,
    title: t.capNotify.cap.addConfirmTitle,
    body: t.capNotify.cap.addConfirmBody(watchIdentity(
      p.accountId, region, adShort, p.shape, p.ocpus, p.memoryGb, faultDomain)),
    okLabel: t.capNotify.cap.watch,
    onConfirm: async () => {
      try {
        const res = await capApi.create({
          accountId: p.accountId,
          region,
          availabilityDomain: ad,
          shape: p.shape,
          ocpus: p.ocpus,
          memoryGb: p.memoryGb,
          faultDomain: faultDomain || undefined
        })
        toast({ tone: 'success', title: t.capNotify.cap.added, body: res.notice })
        await load()
      } catch (err) {
        toastError(t.capNotify.cap.addFailed, err)
      }
    }
  })
}

const alreadyWatched = (ad: string, faultDomain?: string) =>
  !!probedWith.value && watches.value.some(w =>
    w.accountId === probedWith.value!.accountId &&
    w.availabilityDomain === ad &&
    w.shape === probedWith.value!.shape &&
    (w.faultDomain ?? '') === (faultDomain ?? ''))

/* ---------- 监控项操作 ---------- */

async function toggle(w: CapacityWatchDTO) {
  try {
    const res = w.enabled ? await capApi.disable(w.id) : await capApi.enable(w.id)
    const i = watches.value.findIndex(x => x.id === w.id)
    if (i >= 0) watches.value[i] = res.watch
  } catch (err) {
    toastError(t.capNotify.cap.actionFailed, err)
  }
}

function remove(w: CapacityWatchDTO) {
  ask({
    level: 2,
    title: t.capNotify.cap.deleteTitle(watchIdentity(
      w.accountId, w.region, w.availabilityDomainShort, w.shape, w.ocpus, w.memoryGb, w.faultDomain)),
    body: t.capNotify.cap.deleteBody,
    okLabel: t.common.delete,
    onConfirm: async () => {
      try {
        await capApi.remove(w.id)
        watches.value = watches.value.filter(x => x.id !== w.id)
        if (selectedWatchId.value === w.id) { selectedWatchId.value = ''; fdDetail.value = null }
        toast({ tone: 'success', title: t.capNotify.cap.deleted })
      } catch (err) {
        toastError(t.capNotify.cap.deleteFailed, err)
      }
    }
  })
}

/* ---------- 容错域分行 ---------- */

/** FD 行的状态文案：报告里只有状态码，人话映射在前端（与监控项的 statusText 同一套意思）。 */
const fdStatusText = (status: string) => t.capNotify.cap.fdStatus[status] ?? status

/** 有货的 FD 行直接去开机器：账号、规格、容错域都带进创建抽屉。 */
function goLaunch(w: { accountId: string; shape: string; ocpus?: number; memoryGb?: number }, faultDomain: string) {
  openDrawer({
    kind: 'create-instance',
    preset: {
      accountId: w.accountId,
      shape: w.shape,
      ocpus: w.ocpus || undefined,
      memoryGb: w.memoryGb || undefined,
      faultDomain
    }
  })
}

/** 从手动查询结果的 FD 行去开机器：参数来自查出这份结果时的表单。 */
function goLaunchFromProbe(faultDomain: string) {
  const p = probedWith.value
  if (!p) return
  goLaunch(p, faultDomain)
}

const selectedWatchId = ref('')
const fdDetail = ref<{ watch: CapacityWatchDTO; rows: CapacityFdRow[]; region: string } | null>(null)
const fdLoading = ref(false)
const fdError = ref('')

/**
 * 点开某个监控项的容错域分行。
 *
 * 只盯一个域的：分行就是它自己的一行，用监控项自己的状态，不用再查。
 * 盯整个可用域的：现查一次该账号/规格的容量报告，取其中这个 AD 的分行。
 * 旧后端不返回分行时明说，不假装有数据。
 */
async function toggleFdDetail(w: CapacityWatchDTO) {
  if (selectedWatchId.value === w.id) {
    selectedWatchId.value = ''
    fdDetail.value = null
    fdError.value = ''
    return
  }
  selectedWatchId.value = w.id
  fdError.value = ''
  if (w.faultDomain) {
    fdDetail.value = {
      watch: w,
      rows: [{ faultDomain: w.faultDomain, status: w.lastStatus, count: w.lastCount }],
      region: w.region
    }
    return
  }
  fdLoading.value = true
  try {
    const res = await capApi.probe({
      accountId: w.accountId,
      region: w.region,
      availabilityDomain: w.availabilityDomain,
      shape: w.shape,
      ocpus: w.ocpus || undefined,
      memoryGb: w.memoryGb || undefined
    })
    const row = res.results.find(r => r.availabilityDomain === w.availabilityDomain) ?? res.results[0]
    fdDetail.value = { watch: w, rows: row?.faultDomains ?? [], region: res.region }
    if (!row?.faultDomains?.length) fdError.value = t.capNotify.cap.fdNoRows
  } catch (err) {
    fdError.value = errorText(err)
    fdDetail.value = null
  } finally {
    fdLoading.value = false
  }
}

/** 某个监控项的实例如果落在某个 FD，升级只能等那个 FD 腾地方——分行备注里标出来。 */
function fdTag(w: CapacityWatchDTO, fd: string): string {
  const inst = state.instances.find(i =>
    i.accountId === w.accountId && i.region === w.region && i.faultDomain === fd && i.state !== 'TERMINATED')
  return inst ? inst.name : ''
}

/* ---------- 展示 ---------- */

const STATUS_TONE: Record<string, string> = {
  AVAILABLE: 'var(--success)',
  OUT_OF_HOST_CAPACITY: 'var(--warning)',
  // FD 分行的状态码是 OUT_OF_CAPACITY（与 AD 行的 OUT_OF_HOST_CAPACITY 不同）。
  OUT_OF_CAPACITY: 'var(--warning)',
  HARDWARE_NOT_SUPPORTED: 'var(--warning)'
}

const toneOf = (status: string) => STATUS_TONE[status] ?? 'var(--text-3)'

function checkedText(w: CapacityWatchDTO): string {
  if (!w.lastCheckedAt || w.lastCheckedAt.startsWith('1970')) return t.capNotify.cap.neverChecked
  // relativeTime 自己读全局时钟，不用再传时间进去
  return t.capNotify.cap.checked(relativeTime(w.lastCheckedAt))
}

const availableCount = computed(() =>
  watches.value.filter(w => w.lastStatus === 'AVAILABLE').length)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1 class="page-title">{{ t.capNotify.cap.title }}</h1>
        <p class="page-sub">
          {{ t.capNotify.cap.subtitle(watches.length, availableCount) }}
        </p>
      </div>
      <div class="head-actions">
        <button class="btn" :disabled="refreshing" @click="refresh()">
          <span v-if="refreshing" class="btn-spin" aria-hidden="true" />{{ t.common.refresh }}
        </button>
      </div>
    </header>
    <LoadingBar :active="refreshing" />

    <p v-if="loadError" class="load-err">{{ loadError }}</p>

    <CheckList class="warn-box" :items="[
      { tone: 'info',
        text: t.capNotify.cap.noteReadonly },
      { tone: 'warn',
        text: t.capNotify.cap.noteMayFail },
      { tone: 'info',
        text: t.capNotify.cap.noteSubscribed }
    ]" />

    <!-- 手动查询放在最前：先让人点一下看看返回对不对，
         再决定要不要把持续监控打开 -->
    <SectionCard :title="t.capNotify.cap.probeTitle" :note="t.capNotify.cap.probeNote">
      <div class="pad">
        <div class="probe">
          <SelectMenu v-model="form.accountId" :groups="accountGroups"
                      :placeholder="t.capNotify.cap.pickAccount" :aria-label="t.capNotify.cap.account" :min-width="200" />
          <SelectMenu v-model="form.shape" :groups="shapeGroups"
                      :placeholder="t.capNotify.cap.pickShape" :aria-label="t.capNotify.cap.shape" :min-width="200" />
          <template v-if="isFlexible">
            <label class="probe__num">
              <span class="t-2xs dim-3">OCPU</span>
              <input v-model.number="form.ocpus" class="input mono" type="number" min="1" max="64" />
            </label>
            <label class="probe__num">
              <span class="t-2xs dim-3">{{ t.capNotify.cap.memGb }}</span>
              <input v-model.number="form.memoryGb" class="input mono" type="number" min="1" max="512" />
            </label>
          </template>
          <button class="btn btn--primary" :disabled="probing || !form.accountId"
                  @click="probe()">{{ probing ? t.capNotify.cap.probing : t.capNotify.cap.probe }}</button>
        </div>

        <!-- 容错域：选单个域就只查那一行；全部则分行返回。 -->
        <div class="fd-pick">
          <span class="t-xs dim">{{ t.capNotify.cap.fd }}</span>
          <div class="seg" role="group" :aria-label="t.capNotify.cap.fd">
            <button v-for="o in FD_OPTIONS" :key="o.value" type="button"
                    :class="{ 'is-on': form.faultDomain === o.value }"
                    @click="form.faultDomain = o.value">{{ o.label }}</button>
          </div>
          <span class="t-2xs dim-3">{{ t.capNotify.cap.fdHint }}</span>
        </div>

        <p v-if="probeError" class="t-xs probe__err">{{ probeError }}</p>

        <div v-if="probeResult" class="results">
          <p class="t-2xs dim-3 results__head">
            {{ probeResult.region }} · {{ probeResult.shape }}
          </p>
          <template v-for="r in probeResult.results" :key="r.availabilityDomain">
            <div class="result">
              <span class="mono t-xs result__ad">{{ r.short }}</span>
              <span class="t-xs result__st" :style="{ color: toneOf(r.status) }">
                {{ r.statusText }}
              </span>
              <span v-if="r.availableCount > 0" class="mono t-2xs dim-3">
                {{ t.capNotify.cap.available(r.availableCount) }}
              </span>
              <span v-if="r.error" class="mono t-2xs result__err">{{ r.error }}</span>
              <span class="results__spacer" />
              <button v-if="!r.error && !r.faultDomains?.length" class="btn btn--xs"
                      :disabled="alreadyWatched(r.availabilityDomain)"
                      @click="watchThis(r.availabilityDomain)">
                {{ alreadyWatched(r.availabilityDomain) ? t.capNotify.cap.watched : t.capNotify.cap.watch }}
              </button>
            </div>
            <!-- 报告按容错域分行时，每行单独加监控、单独去开机器：
                 AD 一行有货不等于每个 FD 都有货，盯错行等于白盯。 -->
            <div v-if="r.faultDomains?.length" class="fd-rows">
              <div v-for="f in r.faultDomains" :key="f.faultDomain" class="fd-row"
                   :class="{ 'has': f.status === 'AVAILABLE' }">
                <span class="fd-name mono">{{ shortFd(f.faultDomain) }}</span>
                <span class="t-xs fd-st" :style="{ color: toneOf(f.status) }">
                  {{ fdStatusText(f.status) }}
                </span>
                <span v-if="f.count > 0" class="mono t-2xs dim-3">
                  {{ t.capNotify.cap.available(f.count) }}
                </span>
                <span class="fd-sp" />
                <button v-if="f.status === 'AVAILABLE'" class="btn btn--xs btn--primary"
                        @click="goLaunchFromProbe(f.faultDomain)">
                  {{ t.capNotify.cap.goLaunch(shortFd(f.faultDomain)) }}
                </button>
                <button class="btn btn--xs"
                        :disabled="alreadyWatched(r.availabilityDomain, f.faultDomain)"
                        @click="watchThis(r.availabilityDomain, f.faultDomain)">
                  {{ alreadyWatched(r.availabilityDomain, f.faultDomain) ? t.capNotify.cap.watched : t.capNotify.cap.watch }}
                </button>
              </div>
            </div>
          </template>
        </div>
      </div>
    </SectionCard>

    <SectionCard :title="t.capNotify.cap.watchTitle" class="stale-able" :class="{ 'is-stale': refreshing && watches.length > 0 }"
                 :note="t.capNotify.cap.watchNote(Math.round(probeInterval / 60))">
      <SkeletonRows v-if="loading && watches.length === 0" :rows="3" />

      <EmptyState v-else-if="watches.length === 0" :title="t.capNotify.cap.emptyTitle"
                  :body="t.capNotify.cap.emptyBody" />

      <!-- 桌面端表格：草图里的列。点一行看它的容错域分行。 -->
      <div v-else class="wtable-wrap">
        <table class="wtable">
          <thead>
            <tr>
              <th>{{ t.capNotify.cap.colShape }}</th>
              <th>{{ t.capNotify.cap.colAccount }}</th>
              <th>{{ t.capNotify.cap.colRegionAd }}</th>
              <th>{{ t.capNotify.cap.colFd }}</th>
              <th>{{ t.capNotify.cap.colInterval }}</th>
              <th>{{ t.capNotify.cap.colLast }}</th>
              <th>{{ t.capNotify.cap.colStatus }}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <tr v-for="w in watches" :key="w.id" class="wrow"
                :class="{ 'is-off': !w.enabled, 'is-selected': selectedWatchId === w.id }"
                @click="toggleFdDetail(w)">
              <td>
                <span class="mono t-xs watch__shape">{{ w.shape }}</span>
                <span v-if="w.ocpus > 0" class="mono t-2xs dim-3 wsub">{{ w.ocpus }}C / {{ w.memoryGb }}G</span>
              </td>
              <td><AccountChip :account="accountById(w.accountId)" /></td>
              <td class="mono t-xs dim-3">{{ w.region }} · {{ w.availabilityDomainShort }}</td>
              <td class="mono t-xs">{{ fdLabel(w.faultDomain) }}</td>
              <td class="mono t-xs">{{ t.capNotify.cap.everyMin(Math.round(probeInterval / 60)) }}</td>
              <td class="mono t-2xs dim-3">{{ checkedText(w) }}</td>
              <td>
                <span class="t-xs watch__status" :style="{ color: toneOf(w.lastStatus) }">
                  {{ w.statusText }}
                </span>
                <span v-if="w.lastError" class="mono t-2xs watch__err" :title="w.lastError">{{ w.lastError }}</span>
              </td>
              <td>
                <div class="row-actions">
                  <button v-if="w.faultDomain && w.lastStatus === 'AVAILABLE'" class="btn btn--xs btn--primary"
                          @click.stop="goLaunch(w, w.faultDomain)">
                    {{ t.capNotify.cap.goLaunch(shortFd(w.faultDomain)) }}
                  </button>
                  <button class="btn btn--xs" @click.stop="toggleFdDetail(w)">
                    {{ selectedWatchId === w.id ? t.capNotify.cap.hideFd : t.capNotify.cap.viewFd }}
                  </button>
                  <button class="btn btn--xs" @click.stop="toggle(w)">{{ w.enabled ? t.capNotify.cap.pause : t.capNotify.cap.resume }}</button>
                  <button class="btn btn--xs btn--warning" @click.stop="remove(w)">{{ t.common.delete }}</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- 移动端卡片：与表格同一份数据，点卡片同样看分行。 -->
      <div v-if="watches.length" class="wcards">
        <article v-for="w in watches" :key="w.id" class="wcard card"
                 :class="{ 'is-off': !w.enabled, 'is-selected': selectedWatchId === w.id }"
                 @click="toggleFdDetail(w)">
          <div class="wcard__head">
            <span class="mono t-xs watch__shape">{{ w.shape }}</span>
            <span v-if="w.ocpus > 0" class="mono t-2xs dim-3">{{ w.ocpus }}C / {{ w.memoryGb }}G</span>
            <AccountChip :account="accountById(w.accountId)" />
            <span class="wcard__status t-xs" :style="{ color: toneOf(w.lastStatus) }">{{ w.statusText }}</span>
          </div>
          <div class="mono t-2xs dim-3 wcard__meta">
            {{ w.region }} · {{ w.availabilityDomainShort }} · {{ fdLabel(w.faultDomain) }}
            <br>{{ t.capNotify.cap.everyMin(Math.round(probeInterval / 60)) }} · {{ checkedText(w) }}
          </div>
          <p v-if="w.lastError" class="mono t-2xs wcard__err">{{ w.lastError }}</p>
          <div class="wcard__actions">
            <button v-if="w.faultDomain && w.lastStatus === 'AVAILABLE'" class="btn btn--xs btn--primary"
                    @click.stop="goLaunch(w, w.faultDomain)">
              {{ t.capNotify.cap.goLaunch(shortFd(w.faultDomain)) }}
            </button>
            <button class="btn btn--xs" @click.stop="toggleFdDetail(w)">
              {{ selectedWatchId === w.id ? t.capNotify.cap.hideFd : t.capNotify.cap.viewFd }}
            </button>
            <button class="btn btn--xs" @click.stop="toggle(w)">{{ w.enabled ? t.capNotify.cap.pause : t.capNotify.cap.resume }}</button>
            <button class="btn btn--xs btn--warning" @click.stop="remove(w)">{{ t.common.delete }}</button>
          </div>
        </article>
      </div>
    </SectionCard>

    <!-- 选中监控项的容错域分行 -->
    <SectionCard v-if="selectedWatchId && fdDetail" :title="t.capNotify.cap.fdDetailTitle"
                 :note="`${fdDetail.watch.shape} · ${fdDetail.watch.region} · ${fdDetail.watch.availabilityDomainShort}`">
      <p v-if="fdError" class="t-xs pad" style="color: var(--warning)">{{ fdError }}</p>
      <div v-else class="fd-table-wrap">
        <table class="wtable fd-table">
          <thead>
            <tr>
              <th>{{ t.capNotify.cap.colFdName }}</th>
              <th>{{ t.capNotify.cap.colStatus }}</th>
              <th>{{ t.capNotify.cap.colNote }}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <tr v-for="f in fdDetail.rows" :key="f.faultDomain" :class="{ 'fd-has': f.status === 'AVAILABLE' }">
              <td><span class="fd-name mono">{{ shortFd(f.faultDomain) }}</span></td>
              <td>
                <span class="t-xs fd-st" :style="{ color: toneOf(f.status) }">{{ fdStatusText(f.status) }}</span>
                <span v-if="f.count > 0" class="mono t-2xs dim-3 wsub">{{ t.capNotify.cap.available(f.count) }}</span>
              </td>
              <td>
                <span v-if="fdTag(fdDetail.watch, f.faultDomain)" class="fd-tag">{{ fdTag(fdDetail.watch, f.faultDomain) }}</span>
                <span v-else class="t-xs dim-3">—</span>
              </td>
              <td>
                <div class="row-actions">
                  <button v-if="f.status === 'AVAILABLE'" class="btn btn--xs btn--primary"
                          @click="goLaunch(fdDetail.watch, f.faultDomain)">
                    {{ t.capNotify.cap.goLaunch(shortFd(f.faultDomain)) }}
                  </button>
                  <span v-else class="t-xs dim-3">—</span>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="!fdDetail.rows.length && !fdError" class="pad t-xs dim-3">{{ t.capNotify.cap.fdNoRows }}</div>
      <!-- 手机上分行表改用卡片行：与桌面表格同一份数据。 -->
      <div v-if="fdDetail.rows.length && !fdError" class="fd-rows fd-detail-mobile">
        <div v-for="f in fdDetail.rows" :key="f.faultDomain" class="fd-row"
             :class="{ 'has': f.status === 'AVAILABLE' }">
          <span class="fd-name mono">{{ shortFd(f.faultDomain) }}</span>
          <span class="t-xs fd-st" :style="{ color: toneOf(f.status) }">{{ fdStatusText(f.status) }}</span>
          <span v-if="f.count > 0" class="mono t-2xs dim-3">{{ t.capNotify.cap.available(f.count) }}</span>
          <span v-if="fdTag(fdDetail.watch, f.faultDomain)" class="fd-tag">{{ fdTag(fdDetail.watch, f.faultDomain) }}</span>
          <span class="fd-sp" />
          <button v-if="f.status === 'AVAILABLE'" class="btn btn--xs btn--primary"
                  @click="goLaunch(fdDetail.watch, f.faultDomain)">
            {{ t.capNotify.cap.goLaunch(shortFd(f.faultDomain)) }}
          </button>
        </div>
      </div>
    </SectionCard>
    <SectionCard v-else-if="selectedWatchId && fdLoading" :title="t.capNotify.cap.fdDetailTitle">
      <SkeletonRows :rows="3" />
    </SectionCard>
    <p v-else-if="selectedWatchId && fdError" class="t-xs" style="color: var(--warning)">{{ fdError }}</p>

    <SectionCard :title="t.capNotify.cap.howToTitle" class="howto">
      <p class="pad t-sm dim">{{ t.capNotify.cap.howToBody }}</p>
    </SectionCard>
  </div>
</template>

<style scoped>
.warn-box { margin-bottom: 16px; }

/* .pad 是各视图各自定义的工具类，不是全局的。这里用了却没定义过，
   于是整块查询表单直接贴在卡片边框上——标签压着上边框，看着像渲染坏了。 */
.pad { padding: 16px 20px; }

.page > .card + .card { margin-top: 16px; }

.probe { display: flex; align-items: flex-end; gap: 12px; flex-wrap: wrap; }
.probe__num { display: flex; flex-direction: column; gap: 5px; }
.probe__num .input { width: 92px; }
.probe__err { color: var(--danger); margin-top: 12px; line-height: 1.7; }

/* 容错域分段选择：草图里的 .seg，选中是焦橙实底。 */
.fd-pick { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; margin-top: 14px; }
.seg { display: flex; border: 1px solid var(--border-default); border-radius: 11px; overflow: hidden; background: #fff; }
.seg button {
  flex: 1; padding: 10px 14px; font-size: 14px; font-weight: 600; color: var(--text-secondary);
  min-height: 40px; border: 0; background: transparent; cursor: pointer; white-space: nowrap;
}
.seg button + button { border-left: 1px solid var(--border-subtle); }
.seg button.is-on { background: var(--accent); color: #fff; }

/* 结果区和上面的表单之间要有明确的分隔，否则查询条件和查询结果糊成一片 */
.results { margin-top: 18px; padding-top: 4px; border-top: 1px solid var(--border-subtle); }
.results__head { padding: 12px 0 8px; }
.results__spacer { flex: 1 1 auto; min-width: 12px; }

.result {
  display: flex; align-items: center; gap: 12px;
  height: 42px; border-bottom: 1px solid var(--border-subtle);
}
.result:last-child { border-bottom: none; }
.result__ad { width: 56px; flex: 0 0 auto; font-weight: 600; }
.result__st { font-weight: 600; }
/* 错误原文可能很长，截断而不是撑破整行 */
.result__err {
  color: var(--danger); min-width: 0;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}

/* 容错域分行：草图里的 .fd-rows，行内有货时整行淡淡的绿底。 */
.fd-rows { border: 1px solid var(--border-subtle); border-radius: 11px; overflow: hidden; margin: 10px 0 12px; }
.fd-row { display: flex; align-items: center; gap: 12px; padding: 11px 15px; flex-wrap: wrap; background: #fff; }
.fd-row + .fd-row { border-top: 1px solid var(--border-subtle); }
.fd-row.has { background: #fbfefc; }
.fd-name { font-weight: 700; font-size: 15px; min-width: 52px; }
.fd-st { font-weight: 600; white-space: nowrap; }
.fd-sp { flex: 1 1 auto; min-width: 8px; }
.fd-tag { font-size: 12px; color: var(--text-secondary); background: var(--bg-inset); border-radius: 999px; padding: 2px 9px; white-space: nowrap; }

/* 桌面端监控表：草图里的 .tbl-wrap 表格，白底、1px 细线、表头纸面底。 */
.wtable-wrap { overflow-x: auto; }
.wtable { width: 100%; border-collapse: collapse; }
.wtable th {
  font-size: 12.5px; font-weight: 600; color: var(--text-secondary); text-align: left;
  padding: 12px 16px; border-bottom: 1px solid var(--border-default);
  background: var(--bg-inset); white-space: nowrap;
}
.wtable td { padding: 13px 16px; vertical-align: middle; font-size: 14px; }
.wtable tbody tr + tr td { border-top: 1px solid var(--border-subtle); }
.wrow { cursor: pointer; }
.wrow:hover td { background: var(--bg-hover); }
.wrow.is-selected td { background: var(--bg-hover); }
.wrow.is-selected td:first-child { box-shadow: inset 3px 0 0 var(--accent); }
.wrow.is-off { opacity: 0.5; }
.watch__shape { font-weight: 600; display: block; }
.wsub { display: block; margin-top: 2px; }
.watch__status { font-weight: 600; white-space: nowrap; }
.watch__err {
  display: block; color: var(--danger); max-width: 240px; margin-top: 2px;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.row-actions { display: flex; gap: 8px; justify-content: flex-end; flex-wrap: wrap; }
tr.fd-has td { background: #fbfefc; }
tr.fd-has:hover td { background: #f4faf6; }
.fd-table-wrap { overflow-x: auto; }

/* 移动端卡片：≤767px 时表格整体隐藏，改用卡片列表。 */
.wcards { display: none; }
.fd-detail-mobile { display: none; }
.howto { margin-top: 16px; }
.howto .pad { margin: 0; line-height: 1.7; }

@media (max-width: 767px) {
  .wtable-wrap { display: none; }
  .wcards { display: flex; flex-direction: column; gap: 12px; padding: 14px 16px; }
  .wcard { padding: 14px 16px; cursor: pointer; }
  .wcard.is-off { opacity: 0.55; }
  .wcard.is-selected { border-color: var(--accent); }
  .wcard__head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .wcard__status { margin-left: auto; font-weight: 600; }
  .wcard__meta { margin-top: 8px; line-height: 1.75; }
  .wcard__err { margin: 8px 0 0; color: var(--danger); }
  .wcard__actions { display: flex; gap: 8px; flex-wrap: wrap; margin-top: 12px; }
  /* 分行表在手机上改用 .fd-rows 卡片行：表格列在 360px 屏上挤不下。 */
  .fd-table-wrap { display: none; }
  .fd-detail-mobile { display: block; margin: 12px 16px 16px; }
  .seg button { padding: 10px 8px; font-size: 13px; }
}
</style>
