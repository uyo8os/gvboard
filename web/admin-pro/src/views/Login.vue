<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Loader2Icon, SparklesIcon, EyeIcon, EyeOffIcon, CopyIcon, CheckIcon, ShieldCheckIcon, MoonIcon, SunIcon } from '@lucide/vue'
import { Button } from '@gv/shared/ui/button'
import { Input } from '@gv/shared/ui/input'
import { Label } from '@gv/shared/ui/label'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@gv/shared/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@gv/shared/ui/dialog'
import { cfg, admin, setToken } from '@base/api'
import { message, errText } from '@base/ui'
import { colorMode } from '../theme'

const route = useRoute()
const router = useRouter()
const form = reactive({ email: '', password: '' })
const loading = ref(false)
const forgot = ref(false)
const showPwd = ref(false)
const copiedCmd = ref(false)

const bg = computed(() => cfg.value.theme.background_url || '')
const resetCmd = 'gvboard reset-password 管理员邮箱'

async function copyResetCmd() {
  try {
    await navigator.clipboard.writeText(resetCmd)
    copiedCmd.value = true
    message.success('已复制命令')
    setTimeout(() => (copiedCmd.value = false), 1500)
  } catch {
    message.error('复制失败')
  }
}

async function submit() {
  if (!form.email || !form.password) {
    message.warning('请输入邮箱和密码')
    return
  }
  loading.value = true
  try {
    const res = await admin.post<{ token: string; is_admin: boolean }>('/auth/login', form)
    if (!res.is_admin) {
      message.error('该账号不是管理员')
      return
    }
    setToken(res.token)
    await admin.get('/system/status')
    const to = typeof route.query.redirect === 'string' ? route.query.redirect : '/dashboard'
    router.replace(to)
  } catch (e) {
    message.error(errText(e))
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div
    class="relative flex min-h-svh flex-col items-center justify-center overflow-hidden bg-background bg-cover bg-center p-4"
    :style="bg ? { backgroundImage: `url(${bg})` } : undefined"
  >
    <div v-if="bg" class="pointer-events-none absolute inset-0 bg-background/72 backdrop-blur-sm" />
    <div v-else class="pro-admin-aurora pointer-events-none absolute inset-0" />
    <div v-if="!bg" class="pro-admin-grid pointer-events-none absolute inset-0 opacity-85" />

    <!-- 脉冲科技光环 -->
    <div
      class="pointer-events-none absolute left-1/2 top-1/2 size-[520px] -translate-x-1/2 -translate-y-1/2 rounded-full opacity-20 blur-3xl"
      style="background: radial-gradient(circle, var(--pro-accent), var(--pro-accent-2) 55%, transparent 72%)"
    />

    <!-- 右上角明暗切换 -->
    <Button
      variant="ghost"
      size="icon"
      class="absolute right-4 top-4 z-10 size-9 rounded-xl border border-border/70 bg-card/80 backdrop-blur"
      @click="colorMode = colorMode === 'dark' ? 'light' : 'dark'"
    >
      <SunIcon v-if="colorMode === 'dark'" class="size-4" />
      <MoonIcon v-else class="size-4" />
    </Button>

    <div class="relative z-10 w-full max-w-sm">
      <div class="mb-6 flex flex-col items-center text-center">
        <img v-if="cfg.site.logo" :src="cfg.site.logo" alt="" class="mb-3 h-11 object-contain" />
        <div
          v-else
          class="mb-3 flex size-12 items-center justify-center rounded-2xl text-white shadow-xl"
          style="background: linear-gradient(135deg, var(--pro-accent), var(--pro-accent-2)); box-shadow: 0 10px 30px -8px var(--pro-glow)"
        >
          <SparklesIcon class="size-6" />
        </div>
        <span class="inline-flex items-center gap-1.5 rounded-full border border-primary/30 bg-primary/10 px-2.5 py-0.5 font-mono text-[10px] tracking-widest text-primary uppercase">
          <ShieldCheckIcon class="size-3" />OPS CONTROL CONSOLE
        </span>
      </div>

      <Card class="overflow-hidden border-primary/25 shadow-2xl">
        <div class="h-1 w-full" style="background: linear-gradient(90deg, var(--pro-accent), var(--pro-accent-2))" />
        <CardHeader class="text-center">
          <CardTitle class="text-xl font-bold tracking-tight">{{ cfg.site.name || '管理中心' }}</CardTitle>
          <CardDescription>输入管理员凭据以接入控制中枢</CardDescription>
        </CardHeader>
        <CardContent class="pb-7">
          <form class="grid gap-4" @submit.prevent="submit">
            <div class="grid gap-2">
              <Label for="email">管理员邮箱</Label>
              <Input id="email" v-model="form.email" type="email" autocomplete="username" placeholder="admin@example.com" class="h-10" />
            </div>
            <div class="grid gap-2">
              <div class="flex items-center">
                <Label for="password">密码</Label>
                <button type="button" class="ml-auto text-xs text-muted-foreground transition-colors hover:text-primary" @click="forgot = true">
                  忘记密码？
                </button>
              </div>
              <div class="relative">
                <Input
                  id="password"
                  v-model="form.password"
                  :type="showPwd ? 'text' : 'password'"
                  autocomplete="current-password"
                  class="h-10 pr-9"
                />
                <button
                  type="button"
                  class="absolute right-2.5 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                  @click="showPwd = !showPwd"
                >
                  <EyeOffIcon v-if="showPwd" class="size-4" />
                  <EyeIcon v-else class="size-4" />
                </button>
              </div>
            </div>
            <Button type="submit" size="lg" class="mt-1 w-full" :disabled="loading">
              <Loader2Icon v-if="loading" class="animate-spin" />
              登录控制中枢
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>

    <Dialog v-model:open="forgot">
      <DialogContent class="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>找回管理员密码</DialogTitle>
          <DialogDescription>在服务器终端中执行以下命令重置管理员密码</DialogDescription>
        </DialogHeader>
        <div class="flex items-center gap-2 rounded-xl border border-primary/25 bg-muted/60 px-3.5 py-2.5">
          <pre class="flex-1 overflow-x-auto font-mono text-xs">{{ resetCmd }}</pre>
          <Button variant="ghost" size="icon" class="size-7 shrink-0" @click="copyResetCmd">
            <CheckIcon v-if="copiedCmd" class="size-3.5 text-emerald-500" />
            <CopyIcon v-else class="size-3.5" />
          </Button>
        </div>
        <DialogFooter><Button @click="forgot = false">我知道了</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
