<script lang="ts">
  // Error investigation subpanel for the Console Log page: one card per
  // distinct error message in the buffer, with every field the line carries
  // (subsystem tag, provider, model, status code, request id, first/last
  // occurrence) plus a Locate action that pivots the parent's search to the
  // error so the operator lands on the exact lines that failed.
  import { ChevronDown, Copy, Search, Target, X } from 'lucide-svelte'
  import { notifications } from '../lib/notifications'
  import { collectErrorGroups, type ConsoleEntry, type ErrorGroup } from '../lib/consoleLog'

  interface Props {
    entries: ConsoleEntry[]
    /** Pivots the console search to one card's error (literal text). */
    onLocate: (query: string) => void
  }

  let { entries, onLocate }: Props = $props()

  let open = $state(true)
  let filter = $state('')

  const groups = $derived(collectErrorGroups(entries))
  const errorCount = $derived(groups.reduce((sum, g) => sum + g.count, 0))
  const needle = $derived(filter.trim().toLowerCase())
  const visibleGroups = $derived(
    needle === ''
      ? groups
      : groups.filter((g) =>
          `${g.tag} ${g.message} ${g.provider} ${g.model} ${g.status} ${g.reqId ?? ''}`
            .toLowerCase()
            .includes(needle)
        )
  )

  function locate(group: ErrorGroup) {
    onLocate(group.message)
  }

  function locateRequest(group: ErrorGroup) {
    if (group.reqId) onLocate(group.reqId)
  }

  async function copySample() {
    // The sample text is copied from an event-triggered clipboard call.
    const line = visibleGroups.map((g) => g.sample).join('\n')
    try {
      await navigator.clipboard.writeText(line)
      notifications.success(
        `Copied ${visibleGroups.length} error ${visibleGroups.length === 1 ? 'line' : 'lines'}`
      )
    } catch {
      notifications.error('Clipboard is unavailable in this browser')
    }
  }
</script>

<div class="border-b border-border-subtle bg-surface-3/40 px-4 py-2.5">
  <div class="flex items-center gap-2">
    <button
      type="button"
      aria-expanded={open}
      onclick={() => (open = !open)}
      class="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[8px] border px-2 text-[11px] font-semibold transition-colors duration-150 {errorCount >
      0
        ? 'border-red-500/40 bg-red-500/10 text-red-700 dark:text-red-400'
        : 'border-border text-text-muted hover:bg-surface-2'}"
    >
      <ChevronDown class="h-3.5 w-3.5 transition-transform duration-150 {open ? '' : '-rotate-90'}" />
      Errors
      <span
        class="inline-flex h-4 min-w-4 items-center justify-center rounded-full px-1 tabular-nums {errorCount > 0
          ? 'bg-red-500 text-white dark:text-red-50'
          : 'bg-surface-2 text-text-muted'}"
      >
        {errorCount}
      </span>
    </button>

    {#if open && groups.length > 0}
      <div class="relative w-full max-w-xs">
        <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-text-muted" />
        <input
          type="search"
          bind:value={filter}
          placeholder="Search detected errors…"
          aria-label="Search detected errors"
          class="w-full rounded-[8px] border border-border bg-surface py-1.5 pl-8 pr-7 text-xs text-text-main placeholder:text-text-muted focus:border-brand-500 focus:outline-none focus:ring-2 focus:ring-brand-500/30"
        />
        {#if filter}
          <button
            type="button"
            aria-label="Clear error search"
            onclick={() => (filter = '')}
            class="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer text-text-muted hover:text-text-main"
          >
            <X class="h-3.5 w-3.5" />
          </button>
        {/if}
      </div>
      <button
        type="button"
        title="Copy every matched error line"
        onclick={copySample}
        class="ml-auto inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-[8px] border border-border text-text-muted transition-colors duration-150 hover:bg-surface-2 hover:text-text-main"
      >
        <Copy class="h-3.5 w-3.5" />
      </button>
    {/if}
  </div>

  {#if open}
    {#if visibleGroups.length === 0}
      <p class="py-2 text-xs {needle ? 'text-text-muted' : 'text-text-subtle'}">
        {needle ? 'No detected error matches that search.' : 'No errors in the buffered lines.'}
      </p>
    {:else}
      <div class="custom-scrollbar mt-2 max-h-56 overflow-y-auto pr-1">
        <div class="grid grid-cols-1 gap-2 lg:grid-cols-2">
          {#each visibleGroups as group (group.tag + '|' + group.message)}
            <div class="rounded-[10px] border border-border bg-surface p-2.5">
              <div class="flex items-center gap-2">
                <span class="shrink-0 text-[11px] font-bold text-red-700 dark:text-red-400">ERR</span>
                {#if group.tag}
                  <span class="shrink-0 rounded-full border border-border px-1.5 font-mono text-[10px] text-text-muted">
                    [{group.tag}]
                  </span>
                {/if}
                {#if group.count > 1}
                  <span
                    class="shrink-0 rounded-full border border-red-500/40 bg-red-500/10 px-1.5 text-[10px] font-semibold tabular-nums text-red-700 dark:text-red-400"
                    title="This failure was seen {group.count} times in the buffer"
                  >
                    ×{group.count}
                  </span>
                {/if}
                <time class="ml-auto shrink-0 tabular-nums text-[10px] text-text-muted" title="Newest occurrence">
                  {group.lastTime.replace('T', ' ').replace('Z', '')}
                </time>
              </div>

              <p class="mt-1 break-words font-mono text-[11px] leading-4 text-text-main" title={group.sample}>
                {group.message}
              </p>

              <div class="mt-1.5 flex flex-wrap items-center gap-1.5 text-[10px]">
                {#if group.provider}
                  <span
                    class="rounded-[4px] bg-surface-2 px-1.5 py-0.5 font-mono text-text-muted"
                    title="Provider the failing request belongs to"
                  >
                    provider={group.provider}
                  </span>
                {/if}
                {#if group.model}
                  <span class="rounded-[4px] bg-surface-2 px-1.5 py-0.5 font-mono text-text-muted" title="Model">
                    model={group.model}
                  </span>
                {/if}
                {#if group.status}
                  <span
                    class="rounded-[4px] bg-surface-2 px-1.5 py-0.5 font-mono text-text-muted"
                    title="Upstream HTTP status"
                  >
                    status={group.status}
                  </span>
                {/if}
                {#if group.reqId}
                  <button
                    type="button"
                    title="Show every line of {group.reqId}"
                    onclick={() => locateRequest(group)}
                    class="cursor-pointer rounded-[4px] border border-border px-1.5 py-0.5 font-mono text-text-muted hover:bg-surface-3 hover:text-text-main"
                  >
                    {group.reqId}
                  </button>
                {/if}
              </div>

              <button
                type="button"
                onclick={() => locate(group)}
                class="mt-1.5 inline-flex cursor-pointer items-center gap-1 rounded-[6px] border border-border px-2 py-0.5 text-[10px] font-medium text-text-main transition-colors duration-150 hover:bg-surface-2 hover:border-brand-500/40"
              >
                <Target class="h-3 w-3" />
                Locate
              </button>
            </div>
          {/each}
        </div>
      </div>
    {/if}
  {/if}
</div>
