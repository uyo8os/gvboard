<script setup lang="ts">
import { computed, onMounted, ref, type Component } from 'vue'
import { useRouter, type RouteLocationRaw } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  WalletIcon, CoinsIcon, MessageSquareIcon, UsersIcon, BookOpenIcon, DownloadIcon, RefreshCwIcon, LifeBuoyIcon,
  ChevronRightIcon, TriangleAlertIcon, CopyIcon, CheckIcon, SparklesIcon, ShoppingBagIcon, ArrowUpRightIcon,
} from '@lucide/vue'
import { Card, CardContent } from '@gv/shared/ui/card'
import { Button } from '@gv/shared/ui/button'
import { Alert, AlertDescription } from '@gv/shared/ui/alert'
import { Skeleton } from '@gv/shared/ui/skeleton'
import { cfg, http } from '@base/api'
import { copy, errText, toast } from '@base/ui'
import { biz, clientOnly, loadBiz, loadMe, loadStat, loadSubs, me, money, stat, subAvailable, subs } from '@base/store'
import { useNoticePopup } from '@base/noticePopup'
import type { Notice } from '@base/types'
import ClientDownloads from '@base/components/ClientDownloads.vue'
import NoticeDialog from '@base/components/NoticeDialog.vue'
import SubCard from '../components/SubCard.vue'
import NoticeCarousel from '../components/NoticeCarousel.vue'
import PluginWidgets from '../components/PluginWidgets.vue'
import PluginBanners from '../components/PluginBanners.vue'

const { t, locale } = useI18n()
const router = useRouter()
const isZh = computed(() => String(locale.value).startsWith('zh'))
const loading = ref(true)
const notices = ref<Notice[]>([])
const notice = ref<Notice | null>(null)
const noticeShow = ref(false)
const copiedQuick = ref(false)

const primary = computed(() => subs.value.find((s) => s.is_primary) || subs.value[0])
const activeSubsCount = computed(() => subs.value.filter((s) => subAvailable(s)).length)

const cards = computed(() => [
  { label: t('dashboard.balance'), value: money(me.value?.balance), icon: WalletIcon, to: '/wallet', tone: 'from-cyan-500 to-blue-500' },
  { label: t('dashboard.commission'), value: money(me.value?.commission_balance), icon: CoinsIcon, to: '/invite', tone: 'from-violet-500 to-fuchsia-500' },
  { label: t('dashboard.openTickets'), value: stat.value?.open_tickets ?? 0, icon: MessageSquareIcon, to: '/tickets', tone: 'from-amber-500 to-orange-500' },
  { label: t('dashboard.invitees'), value: stat.value?.invitees ?? 0, icon: UsersIcon, to: '/invite', tone: 'from-emerald-500 to-teal-500' },
])

const showDownloads = () => document.getElementById('client-downloads')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
const shortcuts = computed<{ title: string; desc: string; icon: Component; to?: RouteLocationRaw; action?: () => void }[]>(() => [
  { title: t('dashboard.tutorial'), desc: t('dashboard.tutorialDesc', { site: cfg.value.site.name }), icon: BookOpenIcon, to: '/knowledge' },
  clientOnly.value
    ? { title: t('client.title'), desc: t('client.shortcutDesc'), icon: DownloadIcon, action: showDownloads }
    : {
        title: t('dashboard.oneClick'),
        desc: t('dashboard.oneClickDesc'),
        icon: DownloadIcon,
        to: primary.value ? `/subscriptions/${primary.value.id}` : '/plans',
      },
  {
    title: t('dashboard.renew'),
    desc: t('dashboard.renewDesc'),
    icon: RefreshCwIcon,
    to: primary.value?.plan ? { path: `/plans/${primary.value.plan.id}`, query: { sub: primary.value.id } } : '/plans',
  },
  { title: t('dashboard.problem'), desc: t('dashboard.problemDesc'), icon: LifeBuoyIcon, to: '/tickets' },
])

function openNotice(n: Notice) {
  notice.value = n
  noticeShow.value = true
}

async function quickCopy() {
  if (!primary.value?.subscribe_url) return
  await copy(primary.value.subscribe_url)
  copiedQuick.value = true
  setTimeout(() => (copiedQuick.value = false), 1600)
}

function onSpot(e: PointerEvent) {
  const el = e.currentTarget as HTMLElement
  const r = el.getBoundingClientRect()
  el.style.setProperty('--mx', `${e.clientX - r.left}px`)
  el.style.setProperty('--my', `${e.clientY - r.top}px`)
}

useNoticePopup(notices, openNotice)

onMounted(async () => {
  try {
    loadBiz().catch(() => {})
    const [, , , n] = await Promise.all([
      loadMe(),
      loadStat(),
      loadSubs(),
      http.get<{ total: number; list: Notice[] }>('/user/notices', { current: 1, page_size: 5 }),
    ])
    notices.value = n.list || []
  } catch (e) {
    toast('error', errText(e))
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="space-y-6">
    <!-- 顶部科技欢迎舱 -->
    <section class="pro-glass relative overflow-hidden rounded-2xl border border-primary/20 p-5 sm:p-6">
      <div
        class="pointer-events-none absolute -end-16 -top-16 size-52 rounded-full opacity-25 blur-3xl"
        style="background: linear-gradient(135deg, var(--pro-accent), var(--pro-accent-2))"
      />
      <div class="relative flex flex-wrap items-center justify-between gap-4">
        <div class="min-w-0">
          <div class="mb-1.5 inline-flex items-center gap-2 rounded-full border border-primary/25 bg-primary/10 px-2.5 py-0.5 text-[11px] font-medium text-primary">
            <span class="relative flex size-1.5">
              <span class="absolute inline-flex size-full animate-ping rounded-full bg-primary opacity-75" />
              <span class="relative inline-flex size-1.5 rounded-full bg-primary" />
            </span>
            <span>{{ activeSubsCount > 0 ? (isZh ? `活跃订阅 · ${activeSubsCount}` : `ACTIVE SUBS · ${activeSubsCount}`) : (isZh ? '控制台就绪' : 'CONSOLE READY') }}</span>
          </div>
          <h1 class="truncate text-xl font-bold tracking-tight sm:text-2xl">
            {{ isZh ? '欢迎回来，' : 'Welcome back, ' }}
            <span class="pro-gradient-text">{{ (me?.email || '').split('@')[0] || cfg.site.name }}</span>
          </h1>
          <p class="mt-1 text-xs text-muted-foreground sm:text-sm">{{ me?.email || cfg.site.description }}</p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <Button v-if="!clientOnly && primary?.subscribe_url" size="sm" variant="outline" class="border-primary/30 bg-background/60" @click="quickCopy">
            <CheckIcon v-if="copiedQuick" class="text-emerald-500" />
            <CopyIcon v-else />
            {{ copiedQuick ? t('common.copied') : t('sub.copyLink') }}
          </Button>
          <Button size="sm" @click="router.push('/plans')">
            <ShoppingBagIcon />{{ t('nav.plans') }}
          </Button>
        </div>
      </div>
    </section>

    <Alert v-if="stat && stat.pending_orders > 0" class="rounded-xl border-warning/50 bg-warning/10 backdrop-blur">
      <TriangleAlertIcon class="text-warning" />
      <AlertDescription class="flex flex-wrap items-center justify-between gap-2 text-foreground">
        <span>{{ t('dashboard.pendingOrderTip', { n: stat.pending_orders }) }}</span>
        <Button size="sm" @click="router.push('/orders')">{{ t('dashboard.goPay') }}</Button>
      </AlertDescription>
    </Alert>

    <Skeleton v-if="loading" class="h-48 w-full rounded-2xl sm:h-56" />
    <NoticeCarousel v-else :notices="notices.slice(0, 5)" @open="openNotice" />

    <PluginBanners />

    <!-- Bento KPI 指标卡 -->
    <div class="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
      <Card
        v-for="c in cards"
        :key="c.label"
        class="pro-card-interactive group cursor-pointer gap-2 py-4"
        @pointermove="onSpot"
        @click="router.push(c.to)"
      >
        <div class="pro-card-spotlight pointer-events-none absolute inset-0 opacity-0 transition-opacity duration-300 group-hover:opacity-100" />
        <CardContent class="relative flex items-center justify-between gap-3 px-4">
          <div class="min-w-0">
            <div class="flex items-center gap-1 text-xs text-muted-foreground">
              <span class="truncate">{{ c.label }}</span>
              <ArrowUpRightIcon class="size-3 shrink-0 opacity-0 transition-opacity group-hover:opacity-100" />
            </div>
            <Skeleton v-if="loading" class="mt-2 h-7 w-20" />
            <div v-else class="mt-1.5 truncate font-mono text-xl font-bold tabular-nums sm:text-2xl">{{ c.value }}</div>
          </div>
          <div :class="['flex size-11 shrink-0 items-center justify-center rounded-xl bg-gradient-to-br text-white shadow-md', c.tone]">
            <component :is="c.icon" class="size-5" />
          </div>
        </CardContent>
      </Card>
    </div>

    <div class="space-y-6">
      <PluginWidgets />

      <!-- 我的订阅 -->
      <section>
        <div class="mb-3.5 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <span class="h-4 w-1 rounded-full bg-primary" />
            <h2 class="text-base font-semibold">{{ t('dashboard.mySubscriptions') }}</h2>
          </div>
          <Button variant="link" size="sm" class="px-0 text-primary" @click="router.push('/subscriptions')">
            {{ t('dashboard.manage') }}<ChevronRightIcon />
          </Button>
        </div>
        <div v-if="loading" class="space-y-3"><Skeleton class="h-44 w-full rounded-2xl" /></div>
        <div v-else :class="['grid gap-4', subs.length > 1 && 'lg:grid-cols-2']">
          <SubCard v-for="s in subs" :key="s.id" :sub="s" class="cursor-pointer" @click="router.push(`/subscriptions/${s.id}`)" />
        </div>
        <Card v-if="!loading && !subs.some((s) => s.plan)" class="mt-4 border-dashed border-primary/35">
          <CardContent class="flex flex-col items-center gap-3 py-8 text-center">
            <div class="flex size-12 items-center justify-center rounded-2xl bg-primary/12 text-primary">
              <SparklesIcon class="size-6" />
            </div>
            <span class="text-sm text-muted-foreground">{{ t('dashboard.noSubscription') }}</span>
            <Button @click="router.push('/plans')">{{ t('dashboard.buyNow') }}</Button>
          </CardContent>
        </Card>
      </section>

      <section v-if="biz && clientOnly" id="client-downloads">
        <div class="mb-3 flex items-center gap-2">
          <span class="h-4 w-1 rounded-full bg-primary" />
          <h2 class="text-base font-semibold">{{ t('client.title') }}</h2>
        </div>
        <Card>
          <CardContent class="space-y-4">
            <p class="text-sm text-muted-foreground">{{ t('client.tip') }}</p>
            <ClientDownloads :clients="biz.clients || []" />
          </CardContent>
        </Card>
      </section>

      <!-- 快捷操作 -->
      <section>
        <div class="mb-3.5 flex items-center gap-2">
          <span class="h-4 w-1 rounded-full bg-primary" />
          <h2 class="text-base font-semibold">{{ t('dashboard.shortcuts') }}</h2>
        </div>
        <div class="grid gap-3.5 sm:grid-cols-2">
          <button
            v-for="s in shortcuts"
            :key="s.title"
            type="button"
            class="pro-card-interactive pro-glass group flex w-full items-center gap-4 rounded-2xl border border-border/80 px-4 py-4 text-start"
            @pointermove="onSpot"
            @click="s.action ? s.action() : s.to && router.push(s.to)"
          >
            <div class="pro-card-spotlight pointer-events-none absolute inset-0 opacity-0 transition-opacity duration-300 group-hover:opacity-100" />
            <div class="relative flex size-10 shrink-0 items-center justify-center rounded-xl bg-primary/12 text-primary ring-1 ring-primary/25 transition-transform group-hover:scale-105">
              <component :is="s.icon" class="size-4.5" />
            </div>
            <div class="relative min-w-0 flex-1">
              <div class="font-semibold">{{ s.title }}</div>
              <div class="truncate text-xs text-muted-foreground">{{ s.desc }}</div>
            </div>
            <ChevronRightIcon class="relative size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5 rtl:rotate-180" />
          </button>
        </div>
      </section>
    </div>

    <NoticeDialog v-model:open="noticeShow" :notice="notice" />
  </div>
</template>
