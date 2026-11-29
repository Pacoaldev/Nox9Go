<script lang="ts">
  import { onMount } from 'svelte'
  import { Copy, Loader2, RefreshCw, Smartphone, Trash2 } from 'lucide-svelte'
  import {
    api,
    clearDeviceToken,
    getStoredDeviceToken,
    storeDeviceToken,
    type DeviceToken,
    type ProviderConnection,
  } from '../../api/client'
  import { connectUsageStream } from '../analytics/usageStream'

  interface StatusSnapshot {
    gateway?: { ok?: boolean }
    database?: { ok?: boolean }
    tunnel?: { enabled?: boolean; running?: boolean }
    today?: { requests?: number; promptTokens?: number; completionTokens?: number }
    alerts?: { connections?: number; locked?: number }
  }

  let status = $state<StatusSnapshot | null>(null)
  let connections = $state<ProviderConnection[]>([])
  let activeRequests = $state(0)
  let errorProvider = $state('')
  let loading = $state(true)
  let failure = $state('')

  let pairedToken = $state('')
  let deviceName = $state('Desk phone')
  let minted = $state<(DeviceToken & { token: string }) | null>(null)
  let tokens = $state<DeviceToken[]>([])
  let pairingError = $state('')
  let busy = $state(false)

  // A connection is worth showing on a phone only when it needs attention: the
  // panel is a glance, not a management screen.
  const problemConnections = $derived(
    connections.filter((connection) => connection.isActive === 0 || (connection.lastError || '').trim() !== ''),
  )
  const healthyCount = $derived(connections.length - problemConnections.length)
  const canPair = $derived(pairedToken === '')

  function compact(value: number | undefined): string {
    return new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 }).format(value || 0)
  }

  async function load() {
    loading = true
    failure = ''
    try {
      const [snapshot, conns] = await Promise.all([api.getDashboardStatus(), api.getConnections()])
      status = snapshot
      connections = conns
    } catch (err) {
      failure = err instanceof Error ? err.message : String(err)
    } finally {
      loading = false
    }
  }

  async function loadTokens() {
    try {
      const listed = await api.getDeviceTokens()
      tokens = listed.tokens
    } catch {
      // A device credential reaches the panel reads only; the pairing list is an
      // admin read and answers 403 here. That is the expected phone case.
      tokens = []
    }
  }

  async function pair() {
    busy = true
    pairingError = ''
    try {
      minted = await api.createDeviceToken(deviceName.trim() || 'Phone')
      await loadTokens()
    } catch (err) {
      pairingError = err instanceof Error ? err.message : String(err)
    } finally {
      busy = false
    }
  }

  function useOnThisPhone() {
    if (!minted) return
    storeDeviceToken(minted.token)
    pairedToken = minted.token
    minted = null
    void load()
    void loadTokens()
  }

  function forgetThisPhone() {
    clearDeviceToken()
    pairedToken = ''
  }

  async function revoke(id: string) {
    busy = true
    pairingError = ''
    try {
      await api.revokeDeviceToken(id)
      await loadTokens()
    } catch (err) {
      pairingError = err instanceof Error ? err.message : String(err)
    } finally {
      busy = false
    }
  }

  onMount(() => {
    pairedToken = getStoredDeviceToken()
    void load()
    void loadTokens()
    const closeStream = connectUsageStream((payload) => {
      activeRequests = payload.activeRequests?.length || 0
      errorProvider = payload.errorProvider || ''
    })
    return closeStream
  })
</script>

<div class="mx-auto w-full max-w-md space-y-4 pb-10">
  <header class="flex items-center justify-between gap-3">
    <div class="flex items-center gap-2">
      <Smartphone class="w-5 h-5 text-brand-500" />
      <h1 class="text-lg font-semibold text-text-main">Phone panel</h1>
    </div>
    <button
      class="flex items-center gap-1.5 rounded-[10px] border border-border px-2.5 py-1.5 font-code text-xs text-text-muted hover:bg-surface-2"
      onclick={load}
      disabled={loading}
    >
      {#if loading}<Loader2 class="w-3.5 h-3.5 animate-spin" />{:else}<RefreshCw class="w-3.5 h-3.5" />{/if}
      Refresh
    </button>
  </header>

  {#if failure}
    <p class="rounded-[14px] border border-red-500/40 bg-red-500/10 p-3 font-code text-xs text-red-300">
      {failure}
    </p>
  {/if}

  <section class="rounded-[14px] border border-border bg-surface-2 p-4">
    <div class="flex flex-wrap gap-2 font-code text-[11px]">
      <span class="rounded-full px-2 py-1 {status?.gateway?.ok ? 'bg-emerald-500/15 text-emerald-300' : 'bg-red-500/15 text-red-300'}">
        gateway {status?.gateway?.ok ? 'up' : 'down'}
      </span>
      <span class="rounded-full px-2 py-1 {status?.database?.ok ? 'bg-emerald-500/15 text-emerald-300' : 'bg-red-500/15 text-red-300'}">
        database {status?.database?.ok ? 'ok' : 'down'}
      </span>
      {#if status?.tunnel?.enabled}
        <span class="rounded-full px-2 py-1 {status.tunnel.running ? 'bg-sky-500/15 text-sky-300' : 'bg-amber-500/15 text-amber-300'}">
          tunnel {status.tunnel.running ? 'running' : 'stopped'}
        </span>
      {/if}
      <span class="rounded-full bg-surface-3 px-2 py-1 text-text-muted">
        {activeRequests} in flight
      </span>
    </div>

    <div class="mt-4 grid grid-cols-3 gap-2 text-center">
      <div>
        <p class="font-code text-2xl text-text-main">{compact(status?.today?.requests)}</p>
        <p class="text-[11px] text-text-muted">requests today</p>
      </div>
      <div>
        <p class="font-code text-2xl text-text-main">{compact(status?.today?.promptTokens)}</p>
        <p class="text-[11px] text-text-muted">prompt tokens</p>
      </div>
      <div>
        <p class="font-code text-2xl text-text-main">{compact(status?.today?.completionTokens)}</p>
        <p class="text-[11px] text-text-muted">completion tokens</p>
      </div>
    </div>
  </section>

  <section class="rounded-[14px] border border-border bg-surface-2 p-4">
    <div class="flex items-baseline justify-between">
      <h2 class="text-sm font-semibold text-text-main">Connections</h2>
      <span class="font-code text-[11px] text-text-muted">{healthyCount} healthy</span>
    </div>
    {#if problemConnections.length === 0}
      <p class="mt-2 text-xs text-emerald-300">Every connection is healthy.</p>
    {:else}
      <ul class="mt-2 space-y-2">
        {#each problemConnections.slice(0, 8) as connection (connection.id)}
          <li class="rounded-[10px] border border-border-subtle bg-surface p-2.5">
            <p class="text-xs text-text-main">
              {connection.displayName || connection.name || connection.provider}
            </p>
            <p class="mt-0.5 font-code text-[11px] text-amber-300">
              {connection.isActive === 0 ? 'disabled' : (connection.lastError || 'error')}
            </p>
          </li>
        {/each}
      </ul>
      {#if problemConnections.length > 8}
        <p class="mt-2 font-code text-[11px] text-text-subtle">+{problemConnections.length - 8} more</p>
      {/if}
    {/if}
    {#if errorProvider}
      <p class="mt-2 font-code text-[11px] text-red-300">last failure: {errorProvider}</p>
    {/if}
  </section>

  <section class="rounded-[14px] border border-border bg-surface-2 p-4">
    <h2 class="text-sm font-semibold text-text-main">This device</h2>
    <p class="mt-1 text-[11px] text-text-muted">
      A paired device reads this panel and nothing else. It cannot change connections, keys or settings.
    </p>

    {#if pairedToken}
      <p class="mt-3 rounded-[10px] bg-emerald-500/10 p-2 font-code text-[11px] text-emerald-300">
        paired: {pairedToken.slice(0, 12)}…
      </p>
      <button
        class="mt-2 rounded-[10px] border border-border px-2.5 py-1.5 font-code text-xs text-text-muted hover:bg-surface-3"
        onclick={forgetThisPhone}
      >Forget on this phone</button>
    {:else if canPair}
      <div class="mt-3 space-y-2">
        <input
          class="w-full rounded-[10px] border border-border bg-surface px-2.5 py-2 text-xs text-text-main"
          bind:value={deviceName}
          placeholder="Desk phone"
          aria-label="Device name"
        />
        <button
          class="flex items-center gap-1.5 rounded-[10px] bg-brand-500 px-2.5 py-1.5 font-code text-xs text-white disabled:opacity-50"
          onclick={pair}
          disabled={busy}
        >Pair this phone</button>
        {#if pairingError}<p class="font-code text-[11px] text-red-300">{pairingError}</p>{/if}
      </div>
    {/if}

    {#if minted}
      <div class="mt-3 rounded-[10px] border border-brand-500/40 bg-brand-500/10 p-2.5">
        <p class="text-[11px] text-text-main">Copy this token into the phone now. It is shown once.</p>
        <code class="mt-1 block break-all font-code text-[11px] text-brand-300">{minted.token}</code>
        <div class="mt-2 flex gap-2">
          <button
            class="flex items-center gap-1 rounded-[10px] border border-border px-2 py-1 font-code text-[11px] text-text-muted hover:bg-surface-3"
            onclick={() => navigator.clipboard?.writeText(minted?.token || '')}
          ><Copy class="w-3 h-3" />Copy</button>
          <button
            class="rounded-[10px] bg-brand-500 px-2 py-1 font-code text-[11px] text-white"
            onclick={useOnThisPhone}
          >Use on this phone</button>
        </div>
      </div>
    {/if}

    {#if tokens.length > 0}
      <ul class="mt-3 space-y-1.5">
        {#each tokens as token (token.id)}
          <li class="flex items-center justify-between gap-2 rounded-[10px] bg-surface p-2">
            <span class="text-[11px] text-text-main">{token.name}</span>
            <button
              class="flex items-center gap-1 font-code text-[11px] text-red-300 hover:underline"
              onclick={() => revoke(token.id)}
              disabled={busy}
            ><Trash2 class="w-3 h-3" />Revoke</button>
          </li>
        {/each}
      </ul>
    {/if}
  </section>
</div>
