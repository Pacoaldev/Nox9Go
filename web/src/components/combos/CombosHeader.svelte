<script lang="ts">
  import Button from '../../lib/ui/Button.svelte'
  import { globalStrategyOptions, resolveComboStrategy } from './types'

  interface Props {
    onCreateClick: () => void
    globalStrategy?: string | null
    onSetGlobalStrategy?: (strategy: string) => void
  }

  let { onCreateClick, globalStrategy = null, onSetGlobalStrategy }: Props = $props()

  let globalStrategyValue = $derived(resolveComboStrategy(globalStrategy))
  let strategyOptions = $derived(globalStrategyOptions())
</script>

<div class="flex flex-col gap-4">
  <div class="min-w-0">
    <p class="text-sm text-text-muted">
      Group models under one name, then pick a strategy per combo:
    </p>
    <ul class="text-sm text-text-muted mt-2 flex flex-col gap-1">
      <li>
        <span class="font-medium text-text-main">Fallback</span> — tries models in order (next on failure)
      </li>
      <li>
        <span class="font-medium text-text-main">Round Robin</span> — rotates models across requests to spread load
      </li>
      <li>
        <span class="font-medium text-text-main">Cache Optimized</span> — keeps a prompt prefix on the model that already cached it
      </li>
      <li>
        <span class="font-medium text-text-main">LKGP</span> — orders providers by least recent usage first
      </li>
      <li>
        <span class="font-medium text-text-main">Quota Weighted</span> — prefers the account with the most quota left
      </li>
      <li>
        <span class="font-medium text-text-main">Reset Aware</span> — orders by rate-limit window pressure
      </li>
      <li>
        <span class="font-medium text-text-main">Auto Score</span> — weighs health, quota, cost, latency and cache
      </li>
      <li>
        <span class="font-medium text-text-main">Fusion</span> — queries all models in parallel, then a judge
        synthesizes one answer. Best quality, but costs the most: every request bills all panel models + the judge
        (N+1 calls)
      </li>
    </ul>
  </div>

  <!-- Upstream parity: the header carries one control. Bulk actions live in the
       selection bar next to the combos, so a destructive button never sits
       permanently beside Create. -->
  <div
    class="flex flex-wrap items-center gap-2 border-t border-border pt-4"
    role="group"
    aria-label="Combo actions"
  >
    <Button icon="add" size="sm" onclick={onCreateClick} class="whitespace-nowrap">
      Create Combo
    </Button>
    <div class="flex items-center gap-2">
      <label for="global-combo-strategy" class="text-xs font-medium text-text-muted whitespace-nowrap">
        Combo Routing Mode
      </label>
      <select
        id="global-combo-strategy"
        value={globalStrategyValue}
        onchange={(e) => onSetGlobalStrategy?.(e.currentTarget.value)}
        class="w-full min-w-[200px] sm:w-[260px] bg-surface-2 border border-border rounded-lg px-2.5 py-1.5 text-xs text-text-main focus:outline-none focus:border-brand-500 cursor-pointer"
      >
        {#each strategyOptions as strategy (strategy.value)}
          <option value={strategy.value}>{strategy.label}</option>
        {/each}
      </select>
    </div>
  </div>
</div>
