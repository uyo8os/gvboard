<script setup lang="ts">
import { computed, onMounted, ref, type Component } from 'vue'
import { useRoute, useRouter, RouterLink } from 'vue-router'
import {
  LayoutDashboardIcon, SettingsIcon, CreditCardIcon, PaletteIcon, PuzzleIcon, ServerIcon, UsersRoundIcon, RouteIcon,
  PackageIcon, ReceiptIcon, TicketPercentIcon, GiftIcon, UserIcon, MegaphoneIcon, MessageSquareIcon, HistoryIcon, BookOpenIcon,
  ShieldIcon, ActivityIcon, ScrollTextIcon, LogOutIcon, MoonIcon, SunIcon, TagIcon, EyeIcon, HardDriveIcon, GaugeIcon,
  FerrisWheelIcon, WalletIcon, SearchIcon, SparklesIcon, ExternalLinkIcon, CheckIcon, RotateCcwIcon,
} from '@lucide/vue'
import {
  Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarHeader,
  SidebarInset, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarRail, SidebarTrigger,
} from '@gv/shared/ui/sidebar'
import { Separator } from '@gv/shared/ui/separator'
import { Button } from '@gv/shared/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@gv/shared/ui/tooltip'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@gv/shared/ui/dropdown-menu'
import { admin, cfg, setToken } from '@base/api'
import { menu } from '@base/router'
import { features, loadFeatures } from '@base/features'
import { activeAdminPreset, adminAccent, adminPresets, colorMode, setAdminAccent } from '../theme'
import CommandPalette from '../components/CommandPalette.vue'

const route = useRoute()
const router = useRouter()
const cmdOpen = ref(false)

const icons: Record<string, Component> = {
  '/dashboard': LayoutDashboardIcon,
  '/config': SettingsIcon,
  '/payments': CreditCardIcon,
  '/themes': PaletteIcon,
  '/plugins': PuzzleIcon,
  '/servers': ServerIcon,
  '/groups': UsersRoundIcon,
  '/routes': RouteIcon,
  '/audit': EyeIcon,
  '/machines': HardDriveIcon,
  '/dynamic-speed': GaugeIcon,
  '/plans': PackageIcon,
  '/orders': ReceiptIcon,
  '/balance-logs': WalletIcon,
  '/coupons': TicketPercentIcon,
  '/giftcards': GiftIcon,
  '/users': UserIcon,
  '/notices': MegaphoneIcon,
  '/tickets': MessageSquareIcon,
  '/traffic-advances': HistoryIcon,
  '/knowledge': BookOpenIcon,
  '/guard': ShieldIcon,
  '/lucky-wheel': FerrisWheelIcon,
  '/system': ActivityIcon,
  '/logs': ScrollTextIcon,
}

const visibleMenu = computed(() => menu.filter((m) => !m.feature || features.value[m.feature]))
const groups = computed(() => {
  const out: { name: string; items: typeof menu }[] = []
  for (const m of visibleMenu.value) {
    let g = out.find((x) => x.name === m.group)
    if (!g) out.push((g = { name: m.group, items: [] }))
    g.items.push(m)
  }
  return out
})

const current = computed(() => menu.find((m) => m.path === route.path))
const logoFailed = ref(false)

const releasesURL = 'https://github.com/uyo8os/gvboard/releases'
const version = ref<{ version: string; build_time: string } | null>(null)
const sysStatus = ref<{ schedule: boolean; queue: boolean } | null>(null)

const sysHealthy = computed(() => !sysStatus.value || (sysStatus.value.schedule && sysStatus.value.queue))
const versionTip = computed(() => {
  const v = version.value
  if (!v) return ''
  const built = v.build_time ? `，构建于 ${v.build_time.slice(0, 16).replace('T', ' ')}` : ''
  return `当前版本 ${v.version}${built}，点击查看版本发布`
})

onMounted(async () => {
  loadFeatures()
  try {
    const [ver, st] = await Promise.all([
      admin.get<{ version: string; build_time: string }>('/system/version').catch(() => null),
      admin.get<{ schedule: boolean; queue: boolean }>('/system/status').catch(() => null),
    ])
    version.value = ver
    sysStatus.value = st
  } catch {
    /* 忽略非关键遥测失败 */
  }
})

function toggleDark() {
  colorMode.value = colorMode.value === 'dark' ? 'light' : 'dark'
}

function logout() {
  setToken('')
  router.replace('/login')
}
</script>

<template>
  <SidebarProvider class="relative h-svh">
    <!-- 运维指挥舱环境光效与点阵网格 -->
    <div class="pro-admin-aurora pointer-events-none fixed inset-0 -z-10" />
    <div class="pro-admin-grid pointer-events-none fixed inset-0 -z-10" />

    <Sidebar collapsible="icon" class="border-sidebar-border/80 backdrop-blur-xl">
      <SidebarHeader class="border-b border-sidebar-border/60 py-3">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" as-child class="hover:bg-primary/10">
              <RouterLink to="/dashboard">
                <img v-if="cfg.site.logo && !logoFailed" :src="cfg.site.logo" alt="" class="size-8 shrink-0 rounded-lg object-contain" @error="logoFailed = true" />
                <div
                  v-else
                  class="flex aspect-square size-8 shrink-0 items-center justify-center rounded-xl text-white shadow-md"
                  style="background: linear-gradient(135deg, var(--pro-accent), var(--pro-accent-2)); box-shadow: 0 4px 16px -4px var(--pro-glow)"
                >
                  <SparklesIcon class="size-4" />
                </div>
                <div class="grid flex-1 text-left leading-tight">
                  <span class="truncate text-sm font-semibold tracking-tight">{{ cfg.site.name || '管理后台' }}</span>
                  <span class="truncate font-mono text-[10px] tracking-widest text-primary/80 uppercase">OPS PRO</span>
                </div>
              </RouterLink>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>

      <SidebarContent class="px-1.5 py-2">
        <SidebarGroup v-for="g in groups" :key="g.name" class="py-1.5">
          <SidebarGroupLabel v-if="g.name" class="px-2.5 text-[10px] font-semibold tracking-[0.14em] text-sidebar-foreground/45 uppercase">
            {{ g.name }}
          </SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu class="gap-0.5">
              <SidebarMenuItem v-for="m in g.items" :key="m.path">
                <SidebarMenuButton
                  as-child
                  :is-active="route.path === m.path"
                  :tooltip="m.title"
                  class="group relative h-9 rounded-xl transition-all duration-200 hover:bg-primary/10 data-[active=true]:bg-primary/14 data-[active=true]:font-medium data-[active=true]:text-primary data-[active=true]:shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--pro-accent)_34%,transparent)]"
                >
                  <RouterLink :to="m.path">
                    <span
                      v-if="route.path === m.path"
                      class="absolute left-0 top-1/2 h-4.5 w-1 -translate-y-1/2 rounded-r-full"
                      style="background: linear-gradient(180deg, var(--pro-accent), var(--pro-accent-2)); box-shadow: 0 0 10px var(--pro-glow)"
                    />
                    <component :is="icons[m.path]" class="transition-transform duration-200 group-hover:scale-105" />
                    <span>{{ m.title }}</span>
                  </RouterLink>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>

      <SidebarFooter class="border-t border-sidebar-border/60 p-2">
        <SidebarMenu>
          <SidebarMenuItem v-if="version">
            <SidebarMenuButton as-child :tooltip="versionTip" class="rounded-lg text-sidebar-foreground/65 hover:bg-primary/10">
              <a :href="releasesURL" target="_blank" rel="noopener noreferrer" :title="versionTip">
                <TagIcon />
                <span class="font-mono text-xs">版本 {{ version.version }}</span>
              </a>
            </SidebarMenuButton>
          </SidebarMenuItem>
          <SidebarMenuItem>
            <SidebarMenuButton tooltip="退出登录" class="rounded-lg hover:bg-destructive/12 hover:text-destructive" @click="logout">
              <LogOutIcon />
              <span>退出登录</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>

    <SidebarInset class="min-w-0 overflow-hidden bg-transparent">
      <header class="sticky top-0 z-20 flex h-14 shrink-0 items-center gap-2 border-b border-border/70 bg-background/72 px-4 backdrop-blur-xl">
        <SidebarTrigger class="-ml-1 rounded-lg hover:bg-primary/10 hover:text-primary" />
        <Separator orientation="vertical" class="mr-1 data-[orientation=vertical]:h-4" />
        <nav class="flex min-w-0 items-center gap-1.5 text-sm">
          <span class="size-1.5 shrink-0 rounded-full bg-primary shadow-[0_0_8px_var(--pro-glow)]" />
          <span v-if="current?.group" class="hidden text-muted-foreground sm:inline">{{ current.group }}</span>
          <span v-if="current?.group" class="hidden text-muted-foreground/60 sm:inline">/</span>
          <span class="truncate font-medium">{{ current?.title }}</span>
        </nav>

        <div class="ml-auto flex items-center gap-1.5">
          <!-- 实时后台健康状态指示胶囊 -->
          <Tooltip v-if="sysStatus">
            <TooltipTrigger as-child>
              <RouterLink
                to="/system"
                :class="[
                  'hidden h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition-colors md:inline-flex',
                  sysHealthy
                    ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 hover:bg-emerald-500/15 dark:text-emerald-400'
                    : 'border-destructive/40 bg-destructive/12 text-destructive hover:bg-destructive/18',
                ]"
              >
                <span class="relative flex size-2">
                  <span :class="['absolute inline-flex size-full animate-ping rounded-full opacity-75', sysHealthy ? 'bg-emerald-500' : 'bg-destructive']" />
                  <span :class="['relative inline-flex size-2 rounded-full', sysHealthy ? 'bg-emerald-500' : 'bg-destructive']" />
                </span>
                <span>{{ sysHealthy ? '系统正常' : '服务异常' }}</span>
              </RouterLink>
            </TooltipTrigger>
            <TooltipContent>
              定时任务：{{ sysStatus.schedule ? '运行中' : '未运行' }} · 队列处理器：{{ sysStatus.queue ? '运行中' : '未运行' }}
            </TooltipContent>
          </Tooltip>

          <!-- 全局 Ctrl+K 指令按钮 -->
          <button
            type="button"
            class="hidden h-8 items-center gap-2 rounded-lg border border-border/80 bg-muted/45 px-2.5 text-xs text-muted-foreground transition-all hover:border-primary/40 hover:bg-primary/8 hover:text-foreground sm:inline-flex"
            @click="cmdOpen = true"
          >
            <SearchIcon class="size-3.5 text-primary" />
            <span>快速跳转...</span>
            <kbd class="ml-2 rounded border border-border/70 bg-background/80 px-1.5 py-0.2 font-mono text-[10px]">Ctrl K</kbd>
          </button>
          <Button variant="ghost" size="icon" class="size-8 sm:hidden" @click="cmdOpen = true">
            <SearchIcon class="size-4" />
          </Button>

          <!-- 科技配色快切 -->
          <DropdownMenu>
            <DropdownMenuTrigger as-child>
              <Button variant="ghost" size="icon" class="size-8 rounded-lg hover:bg-primary/10" title="切换科技配色">
                <span class="size-3.5 rounded-full ring-2 ring-background shadow-sm" :style="{ background: activeAdminPreset.swatch }" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" class="w-44">
              <DropdownMenuLabel class="flex items-center gap-1.5 text-xs text-muted-foreground">
                <SparklesIcon class="size-3.5 text-primary" />管理端科技配色
              </DropdownMenuLabel>
              <DropdownMenuSeparator />
              <DropdownMenuItem v-for="p in adminPresets" :key="p.id" @click="setAdminAccent(p.id)">
                <span class="size-3.5 shrink-0 rounded-full" :style="{ background: p.swatch }" />
                <span class="flex-1">{{ p.label }}</span>
                <CheckIcon v-if="activeAdminPreset.id === p.id" class="size-3.5 text-primary" />
              </DropdownMenuItem>
              <template v-if="adminAccent">
                <DropdownMenuSeparator />
                <DropdownMenuItem @click="setAdminAccent('')">
                  <RotateCcwIcon class="size-3.5" />
                  <span>跟随系统配置</span>
                </DropdownMenuItem>
              </template>
            </DropdownMenuContent>
          </DropdownMenu>

          <!-- 打开用户端前台 -->
          <Tooltip>
            <TooltipTrigger as-child>
              <Button variant="ghost" size="icon" class="size-8 rounded-lg hover:bg-primary/10 hover:text-primary" as-child>
                <a href="/" target="_blank" rel="noopener noreferrer">
                  <ExternalLinkIcon class="size-4" />
                </a>
              </Button>
            </TooltipTrigger>
            <TooltipContent>打开用户端前台</TooltipContent>
          </Tooltip>

          <!-- 深浅色切换 -->
          <Tooltip>
            <TooltipTrigger as-child>
              <Button variant="ghost" size="icon" class="size-8 rounded-lg hover:bg-primary/10 hover:text-primary" @click="toggleDark">
                <SunIcon v-if="colorMode === 'dark'" class="size-4" />
                <MoonIcon v-else class="size-4" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{{ colorMode === 'dark' ? '切换浅色模式' : '切换深色模式' }}</TooltipContent>
          </Tooltip>
        </div>
      </header>

      <main class="flex-1 overflow-y-auto">
        <div class="w-full p-4 md:p-6">
          <RouterView v-slot="{ Component }">
            <Transition name="pro-page" mode="out-in">
              <component :is="Component" :key="route.path" />
            </Transition>
          </RouterView>
        </div>
      </main>
    </SidebarInset>

    <CommandPalette v-model:open="cmdOpen" :items="visibleMenu" :icons="icons" />
  </SidebarProvider>
</template>
