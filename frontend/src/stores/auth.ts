import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '@/api/client'
import type { Role, User } from '@/api/types'

const rank: Record<Role, number> = { viewer: 0, operator: 1, owner: 2 }

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const loaded = ref(false)

  /** Load the current user once; returns null when signed out. */
  async function fetchMe(): Promise<User | null> {
    try {
      user.value = await api.me()
    } catch {
      user.value = null
    }
    loaded.value = true
    return user.value
  }

  /** Step 1. Returns a challenge when the account has 2FA on. */
  async function login(username: string, password: string): Promise<{ challenge: string } | null> {
    const res = await api.login(username, password)
    if (res.totp_required) return { challenge: res.challenge }
    user.value = res.user
    loaded.value = true
    return null
  }

  /** Step 2 (only with 2FA). */
  async function verifyTotp(challenge: string, code: string) {
    const res = await api.verifyTotp(challenge, code)
    user.value = res.user
    loaded.value = true
  }

  async function logout() {
    try { await api.logout() } finally { user.value = null }
  }

  const can = (role: Role) => computed(() => !!user.value && rank[user.value.role] >= rank[role])

  return { user, loaded, fetchMe, login, verifyTotp, logout, can }
})
