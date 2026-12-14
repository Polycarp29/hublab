<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import LhWallpaper from '@/components/LhWallpaper.vue'
import SecureNote from '@/components/SecureNote.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhButton from '@/components/LhButton.vue'
import { useAuthStore } from '@/stores/auth'
import { useThemeStore } from '@/stores/theme'
import { ApiError } from '@/api/client'

const auth = useAuthStore()
const theme = useThemeStore()
const router = useRouter()
const route = useRoute()

const step = ref<'password' | 'totp'>('password')
const username = ref('')
const password = ref('')
const code = ref('')
const challenge = ref('')
const busy = ref(false)
const error = ref('')
const codeInput = ref<HTMLInputElement | null>(null)

function done() {
  const next = typeof route.query.next === 'string' && route.query.next.startsWith('/') ? route.query.next : '/'
  void router.replace(next)
}

function message(e: unknown) {
  if (e instanceof ApiError) return e.status === 401 ? 'Wrong username or password.' : e.message
  return 'Could not reach the hub. Check your connection.'
}

async function submitPassword() {
  error.value = ''
  busy.value = true
  try {
    const res = await auth.login(username.value.trim(), password.value)
    if (res) {
      challenge.value = res.challenge
      step.value = 'totp'
      await nextTick()
      codeInput.value?.focus()
    } else done()
  } catch (e) {
    error.value = message(e)
  } finally {
    busy.value = false
  }
}

async function submitCode() {
  error.value = ''
  busy.value = true
  try {
    await auth.verifyTotp(challenge.value, code.value.replace(/\s/g, ''))
    done()
  } catch (e) {
    error.value = e instanceof ApiError && e.status === 401 ? 'That code didn\'t work. Try the newest one.' : message(e)
  } finally {
    busy.value = false
  }
}

function back() {
  step.value = 'password'
  code.value = ''
  error.value = ''
}

</script>

<template>
  <div class="wrap">
    <LhWallpaper />
    <LhButton size="sm" icon="sun" class="theme" @click="theme.toggle()">{{ theme.theme === 'light' ? 'Dark theme' : 'Light theme' }}</LhButton>
    <div class="brand"><LhIcon name="server" :size="40" /><span>labhub</span></div>
    <main class="panel">
      <form v-if="step === 'password'" class="form" @submit.prevent="submitPassword">
        <div><h1 style="font-size: 22px">Sign in</h1><p class="muted" style="margin: 6px 0 0">Use your labhub account.</p></div>
        <label class="fl">Username<input v-model="username" class="field" autocomplete="username" required autofocus></label>
        <label class="fl">Password<input v-model="password" class="field" type="password" autocomplete="current-password" required></label>
        <p v-if="error" class="err" role="alert">{{ error }}</p>
        <LhButton variant="primary" type="submit" :disabled="busy" style="width: 100%">{{ busy ? 'Signing in…' : 'Continue' }}</LhButton>
      </form>

      <form v-else class="form" @submit.prevent="submitCode">
        <span class="shield"><LhIcon name="shield" :size="24" /></span>
        <div><h1 style="font-size: 22px">Two-step check</h1><p class="muted" style="margin: 6px 0 0; line-height: 1.5">Enter the 6-digit code from your authenticator app.</p></div>
        <label class="fl">Authentication code
          <input
            ref="codeInput" v-model="code" class="field mono code" inputmode="numeric" autocomplete="one-time-code"
            pattern="[0-9 ]{6,7}" maxlength="7" placeholder="123 456" required
          >
        </label>
        <p v-if="error" class="err" role="alert">{{ error }}</p>
        <LhButton variant="primary" type="submit" :disabled="busy" style="width: 100%">{{ busy ? 'Checking…' : 'Verify and sign in' }}</LhButton>
        <button type="button" class="link" @click="back">Back</button>
      </form>
    </main>
    <SecureNote />
    <p class="note"><LhIcon name="lock" :size="15" />Reachable only over your private network</p>
  </div>
</template>

<style scoped>
.wrap { position: relative; z-index: 0; min-height: 100vh; padding: 72px 20px 40px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 28px; }
.brand { display: flex; align-items: center; gap: 14px; font-size: 30px; font-weight: 600; color: var(--accent); }
.brand span { color: var(--text); }
.panel { width: 100%; max-width: 440px; padding: 36px; background: var(--surface); clip-path: polygon(0 0, calc(100% - 44px) 0, 100% 44px, 100% 100%, 0 100%); }
.theme { position: absolute; top: 20px; right: 20px; }
.note { margin: 0; display: flex; align-items: center; gap: 8px; font-size: 13px; }
.form { width: 100%; display: flex; flex-direction: column; gap: 18px; }
.fl { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; }
.code { font-size: 22px; letter-spacing: .3em; text-align: center; height: 56px; }
.shield { width: 48px; height: 48px; border-radius: 8px; background: var(--accent-soft); color: var(--accent); display: inline-flex; align-items: center; justify-content: center; }
.link { align-self: flex-start; background: none; border: 0; padding: 0; min-height: 44px; color: var(--accent); font-weight: 500; cursor: pointer; }
</style>
