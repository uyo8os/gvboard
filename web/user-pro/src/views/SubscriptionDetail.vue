<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ArrowLeftIcon, CopyIcon, CheckIcon, QrCodeIcon, DownloadIcon, ChevronDownIcon, RotateCcwIcon, RefreshCwIcon,
  TriangleAlertIcon, EyeIcon, EyeOffIcon, SearchIcon, RadioIcon,
} from '@lucide/vue'
import { daysLeft, formatBytes, formatTime } from '@gv/shared'
import { Card, CardContent, CardFooter, CardHeader, CardTitle, CardAction } from '@gv/shared/ui/card'
import { Button } from '@gv/shared/ui/button'
import { Input } from '@gv/shared/ui/input'
import { Switch } from '@gv/shared/ui/switch'
import { Label } from '@gv/shared/ui/label'
import { Skeleton } from '@gv/shared/ui/skeleton'
import { Alert, AlertDescription } from '@gv/shared/ui/alert'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@gv/shared/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@gv/shared/ui/dropdown-menu'
import { cfg, http } from '@base/api'
import { confirm, copy, errText, run, toast } from '@base/ui'
import { biz, clientOnly, loadBiz, subAvailable, subName } from '@base/store'
import type { ServerView, Subscription } from '@base/types'
import QrCode from '@base/components/QrCode.vue'
import ClientDownloads from '@base/components/ClientDownloads.vue'
import StatusBadge from '../components/common/StatusBadge.vue'
import DataTable from '../components/common/DataTable.vue'

const { t, locale } = useI18n()
const isZh = computed(() => String(locale.value).startsWith('zh'))
const route = useRoute()
const router = useRouter()
const id = Number(route.params.id)
const sub = ref<Subscription | null>(null)
const servers = ref<ServerView[]>([])
const loading = ref(true)
const serversLoading = ref(false)
const missing = ref(false)
const qr = ref(false)
const saving = ref(false)
const copied = ref(false)
const maskUrl = ref(false)
const nodeQuery = ref('')
const onlineOnly = ref(false)
const settings = ref({ name: '', auto_renewal: false, remind_expire: false, remind_traffic: false })

async function load() {
  try {
    const s = await http.get<Subscription>(`/user/subscriptions/${id}`)
    sub.value = s
    settings.value = { name: s.name, auto_renewal: s.auto_renewal, remind_expire: s.remind_expire, remind_traffic: s.remind_traffic }
  } catch (e) {
    missing.value = true
    toast('error', errText(e))
  }
}

async function loadServers() {
  serversLoading.value = true
  try {
    servers.value = (await http.get<ServerView[]>(`/user/subscriptions/${id}/servers`)) || []
  } catch {
    servers.value = []
  } finally {
    serversLoading.value = false
  }
}

onMounted(async () => {
  await Promise.all([load(), loadServers(), loadBiz().catch(() => {})])
  loading.value = false
})

const used = computed(() => (sub.value ? sub.value.u + sub.value.d : 0))
const remaining = computed(() => (sub.value ? Math.max(0, sub.value.transfer_enable - used.value) : 0))
const pct = computed(() => (sub.value?.transfer_enable ? Math.min(100, Math.round((used.value / sub.value.transfer_enable) * 100)) : 0))
const exhausted = computed(() => !!sub.value && used.value >= sub.value.transfer_enable)

// SVG 全息圆环参数
const ringRadius = 46
const ringCirc = 2 * Math.PI * ringRadius
const ringOffset = computed(() => ringCirc * (1 - pct.value / 100))

const infos = computed(() => {
  const s = sub.value
  if (!s) return []
  const out = [
    { label: t('sub.expire'), value: !s.plan ? '-' : s.expired_at === null ? t('sub.forever') : daysLeft(s.expired_at) ? formatTime(s.expired_at) : t('sub.expired') },
    { label: t('sub.devices'), value: `${s.alive_ip} / ${s.device_limit ?? '∞'}` },
    { label: t('sub.speedLimit'), value: s.speed_limit ? `${s.speed_limit} Mbps` : t('common.unlimited') },
  ]
  out.push({ label: t('sub.resetLabel'), value: formatTime(s.next_reset_at) })
  return out
})

const siteName = computed(() => cfg.value.site.name || 'Subscription')
const imports = computed(() => {
  const url = sub.value?.subscribe_url || ''
  const u = encodeURIComponent(url)
  const n = encodeURIComponent(siteName.value)
  const b64 = btoa(unescape(encodeURIComponent(url))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  return [
    { label: 'Clash / Clash Verge / Mihomo', key: `clash://install-config?url=${u}&name=${n}` },
    { label: 'Stash', key: `stash://install-config?url=${u}&name=${n}` },
    { label: 'Shadowrocket', key: `shadowrocket://add/sub://${b64}?remark=${n}` },
    {
      label: 'Quantumult X',
      key: `quantumult-x:///update-configuration?remote-resource=${encodeURIComponent(JSON.stringify({ server_remote: [`${url}, tag=${siteName.value}`] }))}`,
    },
    { label: 'Surge', key: `surge:///install-config?url=${u}` },
    { label: 'Loon', key: `loon://import?sub=${u}` },
    { label: 'sing-box', key: `sing-box://import-remote-profile?url=${u}#${n}` },
    { label: 'Hiddify', key: `hiddify://import/${url}#${n}` },
    { label: 'v2rayNG', key: `v2rayng://install-sub?url=${u}&name=${n}` },
  ]
})

function openImport(link: string) {
  window.location.href = link
}

async function copySub() {
  if (!sub.value?.subscribe_url) return
  await copy(sub.value.subscribe_url)
  copied.value = true
  setTimeout(() => (copied.value = false), 1600)
}

function resetSecurity() {
  confirm(
    t('sub.resetSecurityConfirm'),
    async () => {
      const url = await http.post<string>(`/user/subscriptions/${id}/reset-security`)
      if (sub.value) sub.value.subscribe_url = url
    },
    t('sub.resetSecuritySuccess'),
    true,
  )
}

function newPeriod() {
  const s = sub.value
  if (!s) return
  confirm(t('sub.newPeriodConfirm', { time: formatTime(s.next_reset_at) }), () => http.post(`/user/subscriptions/${id}/new-period`), t('sub.newPeriodSuccess')).then((ok) => {
    if (ok) load()
  })
}

async function saveSettings() {
  const v = settings.value
  saving.value = true
  const ok = await run(
    () =>
      http.put(`/user/subscriptions/${id}`, {
        name: v.name.trim(),
        auto_renewal: v.auto_renewal ? 1 : 0,
        remind_expire: v.remind_expire ? 1 : 0,
        remind_traffic: v.remind_traffic ? 1 : 0,
      }),
    t('common.saved'),
  )
  saving.value = false
  if (ok) load()
}

const filteredServers = computed(() => {
  const q = nodeQuery.value.trim().toLowerCase()
  return servers.value.filter((s) => {
    if (onlineOnly.value && !s.is_online) return false
    if (!q) return true
    return s.name.toLowerCase().includes(q) || (s.tags || []).some((tg) => tg.toLowerCase().includes(q))
  })
})
const onlineCount = computed(() => servers.value.filter((s) => s.is_online).length)

const serverCols = computed(() => [
  { key: 'name', title: t('sub.nodeName') },
  { key: 'is_online', title: t('common.status'), class: 'w-24' },
  { key: 'rate', title: t('sub.rate'), class: 'w-20' },
  { key: 'tags', title: t('sub.tags') },
])
</script>

<template>
  <div>
    <div v-if="loading" class="grid gap-6 xl:grid-cols-2">
      <Skeleton v-for="i in 4" :key="i" class="h-60 rounded-2xl" />
    </div>

    <div v-else-if="missing" class="flex flex-col items-center gap-4 py-20 text-center">
      <p class="text-lg font-medium">{{ t('sub.notFound') }}</p>
      <Button variant="outline" @click="router.push('/subscriptions')"><ArrowLeftIcon />{{ t('common.back') }}</Button>
    </div>

    <template v-else-if="sub">
      <div class="mb-6 flex flex-wrap items-center gap-2.5">
        <Button variant="ghost" size="sm" class="rounded-lg" @click="router.push('/subscriptions')">
          <ArrowLeftIcon class="rtl:rotate-180" />{{ t('common.back') }}
        </Button>
        <h1 class="text-xl font-bold tracking-tight sm:text-2xl">{{ subName(sub) }}</h1>
        <StatusBadge v-if="sub.is_primary" tone="primary">{{ t('sub.primary') }}</StatusBadge>
        <StatusBadge v-if="sub.banned" tone="danger" dot>{{ t('sub.banned') }}</StatusBadge>
        <StatusBadge v-else :tone="subAvailable(sub) ? 'success' : 'warning'" dot>
          {{ subAvailable(sub) ? t('sub.available') : t('sub.unavailable') }}
        </StatusBadge>
      </div>

      <div class="grid gap-6 xl:grid-cols-2">
        <!-- 全息流量仪表舱 -->
        <Card class="overflow-hidden">
          <div class="h-1 w-full" style="background: linear-gradient(90deg, var(--pro-accent), var(--pro-accent-2))" />
          <CardHeader>
            <CardTitle class="text-base">{{ sub.plan?.name || t('sub.noPlan') }}</CardTitle>
          </CardHeader>
          <CardContent>
            <div class="flex flex-col items-center gap-6 sm:flex-row">
              <!-- SVG 环形流量进度仪 -->
              <div class="relative flex size-32 shrink-0 items-center justify-center">
                <svg class="size-full -rotate-90" viewBox="0 0 112 112">
                  <defs>
                    <linearGradient :id="`sub-ring-${sub.id}`" x1="0" y1="0" x2="1" y2="1">
                      <stop offset="0%" stop-color="var(--pro-accent)" />
                      <stop offset="100%" stop-color="var(--pro-accent-2)" />
                    </linearGradient>
                  </defs>
                  <circle cx="56" cy="56" :r="ringRadius" fill="none" stroke="currentColor" stroke-width="9" class="text-muted/60" />
                  <circle
                    cx="56"
                    cy="56"
                    :r="ringRadius"
                    fill="none"
                    :stroke="pct >= 90 ? 'var(--destructive)' : pct >= 70 ? 'var(--warning)' : `url(#sub-ring-${sub.id})`"
                    stroke-width="9"
                    stroke-linecap="round"
                    :stroke-dasharray="ringCirc"
                    :stroke-dashoffset="ringOffset"
                    class="transition-all duration-700"
                  />
                </svg>
                <div class="absolute inset-0 flex flex-col items-center justify-center text-center">
                  <span class="font-mono text-2xl font-bold tabular-nums">{{ pct }}%</span>
                  <span class="text-[10px] text-muted-foreground">{{ isZh ? '已用' : 'USED' }}</span>
                </div>
              </div>

              <div class="w-full min-w-0 flex-1 space-y-4">
                <div class="rounded-xl border border-border/60 bg-muted/35 px-3.5 py-2.5 text-xs">
                  <div class="flex flex-wrap justify-between gap-2">
                    <span class="font-medium">{{ t('sub.used', { used: formatBytes(used), total: formatBytes(sub.transfer_enable) }) }}</span>
                    <span class="font-mono text-primary tabular-nums">{{ t('sub.remaining', { n: formatBytes(remaining) }) }}</span>
                  </div>
                </div>
                <dl class="grid grid-cols-2 gap-x-4 gap-y-3 text-sm">
                  <div v-for="i in infos" :key="i.label">
                    <dt class="text-xs text-muted-foreground">{{ i.label }}</dt>
                    <dd class="mt-0.5 font-medium tabular-nums">{{ i.value }}</dd>
                  </div>
                </dl>
              </div>
            </div>
          </CardContent>
          <CardFooter class="flex-wrap gap-2 border-t border-border/60 pt-4">
            <Button v-if="sub.plan" @click="router.push({ path: `/plans/${sub.plan.id}`, query: { sub: sub.id } })">{{ t('sub.renew') }}</Button>
            <Button v-if="!sub.plan || biz?.plan_change !== false" variant="outline" @click="router.push({ path: '/plans', query: { sub: sub.id } })">
              {{ sub.plan ? t('sub.changePlan') : t('dashboard.buyNow') }}
            </Button>
            <Button
              v-if="sub.plan && exhausted"
              variant="outline"
              @click="router.push({ path: `/plans/${sub.plan.id}`, query: { sub: sub.id, period: 'reset_price' } })"
            >
              {{ t('sub.buyReset') }}
            </Button>
            <Button v-if="sub.allow_new_period && sub.can_advance && exhausted" variant="secondary" @click="newPeriod">
              <RotateCcwIcon />{{ t('sub.newPeriod') }}
            </Button>
          </CardFooter>
        </Card>

        <!-- 订阅连接与客户端导入舱 -->
        <Card v-if="clientOnly">
          <CardHeader>
            <CardTitle>{{ t('client.title') }}</CardTitle>
          </CardHeader>
          <CardContent class="space-y-4">
            <p class="text-sm text-muted-foreground">{{ t('client.tip') }}</p>
            <ClientDownloads :clients="biz?.clients || []" />
          </CardContent>
          <CardFooter>
            <Button variant="ghost" class="text-destructive hover:text-destructive" @click="resetSecurity">{{ t('sub.resetSecurity') }}</Button>
          </CardFooter>
        </Card>

        <Card v-else>
          <CardHeader>
            <CardTitle>{{ t('sub.link') }}</CardTitle>
            <CardAction>
              <Button
                variant="ghost"
                size="icon"
                class="size-8"
                :title="maskUrl ? (isZh ? '显示订阅链接' : 'Show link') : (isZh ? '隐藏订阅链接' : 'Hide link')"
                @click="maskUrl = !maskUrl"
              >
                <EyeOffIcon v-if="maskUrl" class="size-4" />
                <EyeIcon v-else class="size-4" />
              </Button>
            </CardAction>
          </CardHeader>
          <CardContent class="space-y-3.5">
            <Alert class="rounded-xl border-warning/40 bg-warning/10">
              <TriangleAlertIcon class="text-warning" />
              <AlertDescription class="text-xs text-foreground">{{ t('sub.linkWarning') }}</AlertDescription>
            </Alert>
            <div class="relative rounded-xl border border-primary/25 bg-muted/50 px-3.5 py-3 font-mono text-xs break-all select-all">
              {{ maskUrl ? '••••••••••••••••••••••••••••••••••••••••••••••••' : sub.subscribe_url }}
            </div>
          </CardContent>
          <CardFooter class="flex-wrap gap-2 border-t border-border/60 pt-4">
            <Button @click="copySub">
              <CheckIcon v-if="copied" />
              <CopyIcon v-else />
              {{ copied ? t('common.copied') : t('sub.copyLink') }}
            </Button>
            <Button variant="outline" @click="qr = true"><QrCodeIcon />{{ t('sub.qrcode') }}</Button>
            <DropdownMenu>
              <DropdownMenuTrigger as-child>
                <Button variant="outline"><DownloadIcon />{{ t('sub.oneClick') }}<ChevronDownIcon /></Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" class="w-56">
                <DropdownMenuItem v-for="i in imports" :key="i.label" @click="openImport(i.key)">{{ i.label }}</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <Button variant="ghost" class="ms-auto text-destructive hover:text-destructive" @click="resetSecurity">{{ t('sub.resetSecurity') }}</Button>
          </CardFooter>
        </Card>

        <!-- 订阅设置 -->
        <Card>
          <CardHeader>
            <CardTitle>{{ t('sub.settings') }}</CardTitle>
          </CardHeader>
          <CardContent class="space-y-4">
            <div class="grid gap-1.5">
              <Label for="sub-name">{{ t('sub.name') }}</Label>
              <Input id="sub-name" v-model="settings.name" maxlength="64" :placeholder="t('sub.namePlaceholder')" />
            </div>
            <label class="flex items-center justify-between gap-4 rounded-xl border border-border/60 bg-muted/25 px-3.5 py-3 text-sm">
              <span>{{ t('sub.autoRenewal') }}</span>
              <Switch v-model="settings.auto_renewal" />
            </label>
            <label class="flex items-center justify-between gap-4 rounded-xl border border-border/60 bg-muted/25 px-3.5 py-3 text-sm">
              <span>{{ t('sub.remindExpire') }}</span>
              <Switch v-model="settings.remind_expire" />
            </label>
            <label class="flex items-center justify-between gap-4 rounded-xl border border-border/60 bg-muted/25 px-3.5 py-3 text-sm">
              <span>{{ t('sub.remindTraffic') }}</span>
              <Switch v-model="settings.remind_traffic" />
            </label>
          </CardContent>
          <CardFooter>
            <Button :disabled="saving" @click="saveSettings">{{ t('common.save') }}</Button>
          </CardFooter>
        </Card>

        <!-- 节点矩阵（支持搜索与在线过滤） -->
        <Card>
          <CardHeader>
            <CardTitle class="flex items-center gap-2">
              <span>{{ t('sub.nodes') }}</span>
              <StatusBadge tone="success" dot>{{ onlineCount }} / {{ servers.length }}</StatusBadge>
            </CardTitle>
            <CardAction>
              <Button variant="ghost" size="icon" class="size-8" :title="t('common.refresh')" @click="loadServers">
                <RefreshCwIcon :class="serversLoading ? 'animate-spin' : ''" />
              </Button>
            </CardAction>
          </CardHeader>
          <CardContent class="space-y-3">
            <div class="flex flex-wrap items-center gap-2">
              <div class="relative min-w-44 flex-1">
                <SearchIcon class="pointer-events-none absolute start-3 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input
                  v-model="nodeQuery"
                  :placeholder="isZh ? '筛选节点名或标签...' : 'Filter nodes or tags...'"
                  class="h-8.5 ps-8 text-xs"
                />
              </div>
              <Button
                size="sm"
                :variant="onlineOnly ? 'default' : 'outline'"
                class="h-8.5 gap-1.5 text-xs"
                @click="onlineOnly = !onlineOnly"
              >
                <RadioIcon class="size-3.5" />
                {{ isZh ? '仅看在线' : 'Online only' }}
              </Button>
            </div>
            <div class="max-h-96 overflow-y-auto">
              <DataTable :columns="serverCols" :rows="filteredServers" :row-key="(s) => `${s.type}-${s.id}`" :empty="t('sub.noNodes')">
                <template #cell-is_online="{ row }">
                  <StatusBadge :tone="row.is_online ? 'success' : 'default'" dot>{{ row.is_online ? t('sub.online') : t('sub.offline') }}</StatusBadge>
                </template>
                <template #cell-rate="{ row }">
                  <span class="font-mono text-xs tabular-nums">{{ Number(row.rate) }}x</span>
                </template>
                <template #cell-tags="{ row }">
                  <div class="flex flex-wrap gap-1">
                    <StatusBadge v-for="tg in row.tags || []" :key="tg">{{ tg }}</StatusBadge>
                  </div>
                </template>
              </DataTable>
            </div>
          </CardContent>
        </Card>
      </div>
    </template>

    <Dialog v-model:open="qr">
      <DialogContent class="sm:max-w-xs">
        <DialogHeader>
          <DialogTitle>{{ t('sub.qrcode') }}</DialogTitle>
          <DialogDescription>{{ t('sub.scanTip') }}</DialogDescription>
        </DialogHeader>
        <div class="flex justify-center rounded-xl bg-white p-3">
          <QrCode :text="sub?.subscribe_url || ''" :size="240" />
        </div>
      </DialogContent>
    </Dialog>
  </div>
</template>
