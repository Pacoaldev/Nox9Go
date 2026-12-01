<script lang="ts">
  import { onMount } from 'svelte'
  import { Loader2 } from 'lucide-svelte'
  import {
    api,
    getStoredAPIKey,
    getStoredDeviceToken,
    onUnauthorized,
    type APIKey,
    type Combo,
    type ProviderConnection,
    type ProviderNode,
    type Settings
  } from './api/client'
  import AnalyticsView from './components/analytics/AnalyticsView.svelte'
  import ComboFlowView from './components/analytics/ComboFlowView.svelte'
  import CliToolsView from './components/CliToolsView.svelte'
  import CombosView from './components/combos/CombosView.svelte'
  import ConnectionsView from './components/connections/ConnectionsView.svelte'
  import OAuthCallbackView from './components/connections/OAuthCallbackView.svelte'
  import EndpointView from './components/EndpointView.svelte'
  import LoginView from './components/LoginView.svelte'
  import MediaKindView from './components/media/MediaKindView.svelte'
  import MediaProviderDetail from './components/media/MediaProviderDetail.svelte'
  import ProxyPoolsView from './components/ProxyPoolsView.svelte'
  import ChannelsView from './views/ChannelsView.svelte'
  import DevelopmentView from './views/DevelopmentView.svelte'
  import ProfileSettingsView from './components/ProfileSettingsView.svelte'
  import MediaWebView from './components/media/MediaWebView.svelte'
  import PanelView from './components/panel/PanelView.svelte'
  import QuotaTrackerView from './components/QuotaTrackerView.svelte'
  import SkillsView from './components/SkillsView.svelte'
  import SettingsView from './components/SettingsView.svelte'
  import SecurityPanel from './components/security/SecurityPanel.svelte'
  import PlansView from './components/plans/PlansView.svelte'
  import Sidebar from './components/Sidebar.svelte'
  import UpdateModal from './components/UpdateModal.svelte'
  import type { SystemVersionInfo } from './api/client'
  import Toasts from './lib/ui/Toasts.svelte'
  import TerminalView from './components/TerminalView.svelte'
  import TokenSaverView from './components/TokenSaverView.svelte'
  import TopBar from './components/TopBar.svelte'
  import {
    startDashboardStatusPolling,
    stopDashboardStatusPolling,
  } from './lib/systemStatus.svelte'
  import { parseMediaProvider, parseProviderId, pathToTab, providerPath, mediaProviderPath, TAB_ROUTES, type ActiveTab, type MediaProviderRoute } from './lib/router'
  import { PROVIDER_CATALOG } from './lib/providers'
  import { getIconPath } from './components/connections/types'
  import { isNavHidden, normalizeHiddenNav, normalizeNavOrder } from './lib/nav'
  import { DEVICE_MODE_TAB, isTabAllowed, resolveAccessMode } from './lib/accessMode'
  import { setHiddenNavEntries } from './lib/navVisibility.svelte'
  import { setDisplayCurrency } from './lib/currency.svelte'

  let activeTab = $state<ActiveTab>(
    typeof window !== 'undefined' ? pathToTab(window.location.pathname) : 'endpoint'
  )
  let connections = $state<ProviderConnection[]>([])
  let providerNodes = $state<ProviderNode[]>([])
  let combos = $state<Combo[]>([])
  let apiKeys = $state<APIKey[]>([])
  // Why the key list is empty, when it is empty because the read failed. A read
  // refused by a read-only device credential used to render as "No API keys
  // yet", which reads as data loss; the card now reports the failure instead.
  let apiKeysError = $state<string | null>(null)
  let settings = $state<Settings>({})
  // True once the boot fetch has resolved, so the visibility guard can tell
  // "this deployment stores no hide list" from "the list has not arrived yet".
  let settingsLoaded = $state(false)

  // Feature Visibility: the entries the operator hid, and the arrangement they
  // moved them into. The sidebar and this guard read the same settings
  // (web/src/lib/nav.ts).
  let hiddenNav = $derived(normalizeHiddenNav(settings.navVisibility))
  let navOrder = $derived(normalizeNavOrder(settings.navVisibility))

  // Mirror the list for the components that read it outside the settings flow
  // (the API-key editor drops its Plan field with the entry).
  $effect(() => setHiddenNavEntries(hiddenNav))

  // A hidden tab must not stay reachable by its own URL: the panel promises the
  // entry is gone, and a bookmark or a back navigation would otherwise reopen
  // it. Endpoint & Key is never hideable, so the redirect always terminates.
  //
  // The guard waits for the boot fetch: until it resolves `settings` is empty,
  // so the fallback list would bounce a deep link to an entry the operator has
  // since made visible.
  $effect(() => {
    if (!settingsLoaded) return
    if (isNavHidden(activeTab, hiddenNav)) {
      navigate('endpoint', true)
    }
  })

  let isLoading = $state(true)
  let isAuthChecking = $state(true)
  // Two credentials, kept apart because they are not the same authorization:
  // the server-verified password session, and the read-only token a paired
  // phone stores. Collapsing both into one "logged in" flag is what let a
  // stored device token draw the whole dashboard (lib/accessMode.ts).
  let sessionAuthenticated = $state(false)
  let deviceToken = $state('')
  let requireLogin = $state(false)
  const accessMode = $derived(
    resolveAccessMode({ requireLogin, sessionAuthenticated, deviceToken })
  )
  const isAuthenticatedState = $derived(accessMode !== 'anonymous')

  // The same rule for a URL this component never routed through navigate():
  // a bookmark, a back navigation, or a first load on /dashboard/quota.
  $effect(() => {
    if (!isAuthChecking && accessMode === 'device' && !isTabAllowed(accessMode, activeTab)) {
      navigate(DEVICE_MODE_TAB, true)
    }
  })
  let isCreateComboOpen = $state(false)
  let isMobileMenuOpen = $state(false)
  let selectedProviderId = $state<string | null>(
    typeof window !== 'undefined' ? parseProviderId(window.location.pathname) : null
  )
  let selectedMedia = $state<MediaProviderRoute | null>(
    typeof window !== 'undefined' ? parseMediaProvider(window.location.pathname) : null
  )
  // OAuth callback tab (provider redirect target): standalone page, no login
  // gate — it only hands the code over to the dashboard tab via storage.
  let isOAuthCallback = $state(
    typeof window !== 'undefined' && window.location.pathname.replace(/\/+$/, '') === '/callback'
  )

  function navigate(tab: ActiveTab, replace = false, providerId?: string | null) {
    // A device credential has exactly one screen. A link, an alert or a deep
    // link aimed anywhere else goes to the panel instead of to a view the
    // server refuses with 403 — which the Quota Tracker used to draw on every
    // card in place of the quota.
    if (accessMode === 'device' && !isTabAllowed(accessMode, tab)) tab = DEVICE_MODE_TAB
    activeTab = tab
    selectedMedia = null
    if (tab === 'connections') {
      selectedProviderId = providerId || null
      const path = providerId ? providerPath(providerId) : TAB_ROUTES.connections
      if (typeof window !== 'undefined' && window.location.pathname !== path) {
        const snapshot = { tab, providerId: providerId ?? null }
        if (replace) {
          window.history.replaceState(snapshot, '', path)
        } else {
          window.history.pushState(snapshot, '', path)
        }
      }
      return
    }
    selectedProviderId = null
    const path = TAB_ROUTES[tab]
    if (typeof window !== 'undefined' && window.location.pathname !== path) {
      const snapshot = { tab }
      if (replace) {
        window.history.replaceState(snapshot, '', path)
      } else {
        window.history.pushState(snapshot, '', path)
      }
    }
  }

  function navigateMediaProvider(kind: string, providerId: string, replace = false) {
    const path = mediaProviderPath(kind, providerId)
    activeTab = pathToTab(path)
    selectedMedia = { kind, providerId }
    selectedProviderId = null
    if (typeof window !== 'undefined' && window.location.pathname !== path) {
      const snapshot = { tab: activeTab, mediaKind: kind, mediaProviderId: providerId }
      if (replace) {
        window.history.replaceState(snapshot, '', path)
      } else {
        window.history.pushState(snapshot, '', path)
      }
    }
  }

  async function loadData() {
    try {
      // The list and the reason it is empty travel together. Assigning the
      // error inside the callback let two overlapping loadData calls pair one
      // read's failure with another read's (successful, empty) list.
      const [connsRes, nodesRes, combosRes, keysRes, settingsRes] = await Promise.all([
        api.getConnections().catch(() => []),
        api.getProviderNodes().catch(() => []),
        api.getCombos().catch(() => []),
        api.getApiKeys()
          .then((keys) => ({ keys, error: null }))
          .catch((err) => ({
            keys: [] as APIKey[],
            error: err instanceof Error ? err.message : String(err),
          })),
        api.getSettings().catch(() => ({})),
      ])
      connections = connsRes
      providerNodes = nodesRes
      combos = combosRes
      apiKeys = keysRes.keys
      apiKeysError = keysRes.error
      settings = settingsRes
      // Every cost surface reads the display currency from the store, so it is
      // pushed in wherever the settings land.
      setDisplayCurrency(settingsRes.displayCurrency)
    } finally {
      settingsLoaded = true
      isLoading = false
    }
  }

  async function checkAuth() {
    try {
      const authStatus = await api.checkRequireLogin()
      requireLogin = !!authStatus.requireLogin
      // Only the server-verified session is a login. The stored device token is
      // a separate, read-only credential: the server enforces what it may reach.
      sessionAuthenticated = !!authStatus.authenticated
      deviceToken = getStoredDeviceToken()
      if (requireLogin && !isAuthenticatedState) {
        sessionStorage.removeItem('nox9go_auth')
        localStorage.removeItem('nox9go_auth')
      }
    } catch {
      requireLogin = false
    } finally {
      isAuthChecking = false
    }
  }

  onMount(() => {
    const unsubscribeUnauthorized = onUnauthorized(() => {
      sessionAuthenticated = false
      requireLogin = true
      if (activeTab !== 'login') {
        navigate('login', true)
      }
    })

    checkAuth().then(() => {
      if (requireLogin && !isAuthenticatedState) {
        if (activeTab !== 'login') {
          navigate('login', true)
        }
      } else {
        if (activeTab === 'login') {
          // The landing screen follows the credential, not the token: an
          // operator session lands on the dashboard even when a device token is
          // also stored in the browser, and only a device credential lands on
          // the panel.
          navigate(accessMode === 'device' ? DEVICE_MODE_TAB : 'endpoint', true)
        }
        loadData()
        startDashboardStatusPolling()
      }
    })

    const rawPath = window.location.pathname.replace(/\/+$/, '') || '/'
    if (isAuthenticatedState && (rawPath === '/' || rawPath === '/dashboard')) {
      window.history.replaceState({ tab: activeTab }, '', TAB_ROUTES[activeTab])
    }

    function handlePopState() {
      activeTab = pathToTab(window.location.pathname)
      selectedProviderId = parseProviderId(window.location.pathname)
      selectedMedia = parseMediaProvider(window.location.pathname)
    }
    window.addEventListener('popstate', handlePopState)

    const interval = setInterval(async () => {
      if (typeof document !== 'undefined' && document.hidden) return
      if (requireLogin && !isAuthenticatedState) return
      try {
        const [connsRes, nodesRes] = await Promise.all([
          api.getConnections().catch(() => null),
          api.getProviderNodes().catch(() => null)
        ])
        if (connsRes) connections = connsRes
        if (nodesRes) providerNodes = nodesRes
      } catch {
        // silent refresh error
      }
    }, 10000)

    return () => {
      clearInterval(interval)
      stopDashboardStatusPolling()
      window.removeEventListener('popstate', handlePopState)
      unsubscribeUnauthorized()
    }
  })

  let activeConnectionsCount = $derived(connections.filter((c) => c.isActive === 1).length)
  let selectedMediaCatalogItem = $derived.by(() => {
    if (!selectedMedia) return null
    return PROVIDER_CATALOG.find((p) => p.id === selectedMedia!.providerId) || null
  })
  let selectedProviderMeta = $derived.by(() => {
    if (selectedMedia && selectedMediaCatalogItem) {
      return {
        id: selectedMedia.providerId,
        name: selectedMediaCatalogItem.name || selectedMedia.providerId,
        icon: getIconPath(selectedMedia.providerId)
      }
    }
    if (activeTab !== 'connections' || !selectedProviderId) return null
    const node = providerNodes.find((n) => n.id === selectedProviderId)
    const cat = PROVIDER_CATALOG.find((p) => p.id === selectedProviderId)
    return {
      id: selectedProviderId,
      name: node?.name || cat?.name || selectedProviderId,
      icon: getIconPath(selectedProviderId, node?.apiType)
    }
  })
  const pageMeta: Record<ActiveTab, { title: string; description: string }> = {
    login: { title: 'Login', description: 'Authenticate to access NOX9GO' },
    endpoint: { title: 'Endpoint & Key', description: 'API endpoint and key configuration' },
    connections: { title: 'Providers & Endpoints', description: 'Manage your AI provider connections' },
    combos: { title: 'Combo & Routing', description: 'Model combos and failover strategies' },
    'combo-flow': { title: 'Combo flow', description: 'Router → combo → members, live' },
    // The two moved tabs are sections of the Usage page, so the TopBar keeps
    // the Usage title and the section's own header below it names the section.
    'usage-cache': { title: 'Usage & Analytics', description: 'Monitor your API usage, token consumption, and request logs' },
    'usage-compression': { title: 'Usage & Analytics', description: 'Monitor your API usage, token consumption, and request logs' },
    analytics: { title: 'Usage & Analytics', description: 'Monitor your API usage, token consumption, and request logs' },
    quota: { title: 'Quota Tracker', description: 'Track and manage your API quota limits' },
    'token-saver': { title: 'Token Saver', description: 'Compress prompts and outputs to save tokens' },
    'cli-tools': { title: 'CLI Tools', description: 'Configure CLI tools and API keys' },
    'media-embedding': { title: 'Embedding Models', description: 'Vector embeddings and semantic retrieval' },
    'media-image': { title: 'Text to Image', description: 'Image generation and transformation models' },
    'media-tts': { title: 'Text to Speech', description: 'Voice synthesis and audio generation models' },
    'media-stt': { title: 'Speech to Text', description: 'Audio transcription and speech recognition models' },
    'media-systemone': { title: 'System One', description: 'Structured state evaluation models' },
    'media-web': { title: 'Web Fetch & Search', description: 'Configure web search and scrape tools' },
    'proxy-pools': { title: 'Proxy Pools', description: 'Manage your proxy pool configurations' },
    skills: { title: 'Agent Skills', description: 'Copy a link and paste to your AI to use NOX9GO — no install needed' },
    'console-log': { title: 'Console Log', description: 'Live server console output' },
    terminal: { title: 'Console Log', description: 'Live server console output' },
    settings: { title: 'Settings', description: 'Manage your preferences and configuration' },
    security: {
      title: 'Security',
      description: 'Encrypt provider credentials at rest, and scan prompts for personal data and injection attempts before they leave the gateway',
    },
    plans: { title: 'Plans', description: 'Per-key quota plans and policy resolution' },
  }

  function handleOpenNewCombo() {
    navigate('combos')
    isCreateComboOpen = true
  }
  let isUpdateModalOpen = $state(false)
  let systemUpdateInfo = $state<SystemVersionInfo | null>(null)
  let systemVersion = $state('')
  let sidebarCollapsed = $state(false)
</script>

{#if isOAuthCallback}
  <OAuthCallbackView />
{:else if isAuthChecking}
  <div class="min-h-screen flex items-center justify-center bg-bg p-4">
    <div class="text-center">
      <div class="inline-block animate-spin rounded-full h-8 w-8 border-b-2 border-primary"></div>
      <p class="text-text-muted mt-4">Loading...</p>
    </div>
  </div>
{:else if (requireLogin && !isAuthenticatedState) || activeTab === 'login'}
  <LoginView
    onSuccess={() => {
      sessionAuthenticated = true
      loadData()
      if (activeTab === 'login') {
        navigate('endpoint')
      }
    }}
  />
{:else}
  <div class="flex h-screen w-full overflow-hidden bg-bg text-text-main font-body transition-colors duration-300">
    <Toasts />
    <!-- Mobile sidebar drawer backdrop -->
    {#if isMobileMenuOpen}
      <div
        class="fixed inset-0 z-40 bg-black/50 backdrop-blur-sm lg:hidden"
        onclick={() => (isMobileMenuOpen = false)}
        onkeydown={(e) => e.key === 'Escape' && (isMobileMenuOpen = false)}
        role="button"
        tabindex="-1"
        aria-label="Close menu backdrop"
      ></div>
    {/if}

    <!-- Left Sidebar: a device credential gets the panel only, so it gets no
         navigation at all. Every entry there would land on a refused read. -->
    {#if accessMode !== 'device'}
      <div
        class="fixed inset-y-0 left-0 z-50 lg:static transition-transform duration-300 transform lg:transform-none {isMobileMenuOpen
          ? 'translate-x-0'
          : '-translate-x-full lg:translate-x-0 pointer-events-none lg:pointer-events-auto'}"
      >
        <Sidebar
          bind:activeTab
          navigate={(tab, replace) => {
            navigate(tab, replace, null)
          }}
          activeConnections={activeConnectionsCount}
          totalConnections={connections.length}
          onClose={() => (isMobileMenuOpen = false)}
          bind:showUpdateModal={isUpdateModalOpen}
          bind:updateInfo={systemUpdateInfo}
          bind:version={systemVersion}
          bind:collapsed={sidebarCollapsed}
          hiddenNav={hiddenNav}
          navOrder={navOrder}
        />
      </div>
    {/if}

    <!-- Global Update Modal & Disconnected Overlay outside of transform containers -->
    <UpdateModal
      bind:isOpen={isUpdateModalOpen}
      updateInfo={systemUpdateInfo}
      currentVersion={systemVersion}
    />

    <!-- Main Viewport (TopBar + Scrollable Canvas) -->
    <div class="flex-1 flex flex-col min-w-0 h-full relative isolate">
      <!-- Faint grid background (upstream landing-grid) -->
      <div class="landing-grid absolute inset-0 pointer-events-none -z-10" aria-hidden="true"></div>

      <TopBar
        {activeTab}
        pageTitle={pageMeta[activeTab]?.title}
        pageDescription={pageMeta[activeTab]?.description}
        selectedProvider={selectedProviderMeta}
        onBackToProviders={() => navigate('connections', false, null)}
        onMenuClick={() => (isMobileMenuOpen = !isMobileMenuOpen)}
        onAlertsClick={() => navigate('connections', false, null)}
        onLogout={() => {
          sessionAuthenticated = false
          navigate('login')
        }}
        updateInfo={systemUpdateInfo}
        onUpdateClick={() => (isUpdateModalOpen = true)}
      />

      <main class="flex-1 overflow-y-auto custom-scrollbar p-6 lg:p-10">
        <div class="max-w-7xl mx-auto">
          {#if accessMode === 'device'}
            <div
              class="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-[14px] border border-amber-500/40 bg-amber-500/10 p-3"
            >
              <p class="text-xs text-amber-700 dark:text-amber-300">
                Read-only device mode — this browser is paired as a phone, so it reads the panel and nothing else.
              </p>
              <button
                type="button"
                onclick={() => navigate('login')}
                class="rounded-[10px] border border-amber-500/50 px-3 py-1.5 font-code text-xs text-amber-700 hover:bg-amber-500/10 dark:text-amber-300"
              >
                Sign in with the dashboard password
              </button>
            </div>
          {/if}
          {#if isLoading}
            <div class="flex flex-col items-center justify-center h-[70vh] gap-3 text-text-muted">
              <Loader2 class="w-7 h-7 animate-spin text-brand-500" />
              <span class="font-code text-xs">Connecting to NOX9GO Localhost Gateway (:20130)...</span>
            </div>
          {:else}
            {#if activeTab === 'panel'}
              <PanelView />
            {:else if activeTab === 'endpoint'}
              <EndpointView {apiKeys} {apiKeysError} {settings} onRefresh={loadData} navigate={(tab) => navigate(tab)} />
            {:else if activeTab === 'connections'}
              <ConnectionsView
                {connections}
                {providerNodes}
                onRefresh={loadData}
                bind:selectedProviderId
                onSelectProvider={(id) => navigate('connections', false, id)}
                onBackToOverview={() => navigate('connections', false, null)}
              />
            {:else if activeTab === 'combos'}
              <CombosView {combos} {connections} {providerNodes} onRefresh={loadData} bind:isCreatingOpen={isCreateComboOpen} />
            {:else if activeTab === 'combo-flow'}
              <ComboFlowView />
            {:else if activeTab === 'analytics' || activeTab === 'usage-cache' || activeTab === 'usage-compression'}
              <!-- Cache and Compression Analytics are Usage sections (#200);
                   AnalyticsView renders all four sections under one header. -->
              <AnalyticsView {connections} {providerNodes} tab={activeTab} onNavigate={(next) => navigate(next)} />
            {:else if activeTab === 'quota'}
              <QuotaTrackerView {connections} onRefresh={loadData} />
            {:else if activeTab === 'token-saver'}
              <TokenSaverView {settings} onRefresh={loadData} />
            {:else if activeTab === 'cli-tools'}
              <CliToolsView {apiKeys} onRefresh={loadData} />
            {:else if activeTab === 'media-embedding'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <MediaProviderDetail
                  provider={selectedMediaCatalogItem}
                  kind="embedding"
                  {connections}
                  {apiKeys}
                  {settings}
                  onBack={() => {
                    selectedMedia = null
                    navigate('media-embedding')
                  }}
                  onRefresh={loadData}
                />
              {:else}
                <MediaKindView
                  kind="embedding"
                  {connections}
                  {apiKeys}
                  {settings}
                  {combos}
                  onRefresh={loadData}
                  onSelectProvider={(k, id) => navigateMediaProvider(k, id)}
                />
              {/if}
            {:else if activeTab === 'media-image'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <MediaProviderDetail
                  provider={selectedMediaCatalogItem}
                  kind="image"
                  {connections}
                  {apiKeys}
                  {settings}
                  onBack={() => {
                    selectedMedia = null
                    navigate('media-image')
                  }}
                  onRefresh={loadData}
                />
              {:else}
                <MediaKindView
                  kind="image"
                  {connections}
                  {apiKeys}
                  {settings}
                  {combos}
                  onRefresh={loadData}
                  onSelectProvider={(k, id) => navigateMediaProvider(k, id)}
                />
              {/if}
            {:else if activeTab === 'media-tts'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <MediaProviderDetail
                  provider={selectedMediaCatalogItem}
                  kind="tts"
                  {connections}
                  {apiKeys}
                  {settings}
                  onBack={() => {
                    selectedMedia = null
                    navigate('media-tts')
                  }}
                  onRefresh={loadData}
                />
              {:else}
                <MediaKindView
                  kind="tts"
                  {connections}
                  {apiKeys}
                  {settings}
                  {combos}
                  onRefresh={loadData}
                  onSelectProvider={(k, id) => navigateMediaProvider(k, id)}
                />
              {/if}
            {:else if activeTab === 'media-stt'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <MediaProviderDetail
                  provider={selectedMediaCatalogItem}
                  kind="stt"
                  {connections}
                  {apiKeys}
                  {settings}
                  onBack={() => {
                    selectedMedia = null
                    navigate('media-stt')
                  }}
                  onRefresh={loadData}
                />
              {:else}
                <MediaKindView
                  kind="stt"
                  {connections}
                  {apiKeys}
                  {settings}
                  {combos}
                  onRefresh={loadData}
                  onSelectProvider={(k, id) => navigateMediaProvider(k, id)}
                />
              {/if}
            {:else if activeTab === 'media-video'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <MediaProviderDetail
                  provider={selectedMediaCatalogItem}
                  kind="video"
                  {connections}
                  {apiKeys}
                  {settings}
                  onBack={() => {
                    selectedMedia = null
                    navigate('media-video')
                  }}
                  onRefresh={loadData}
                />
              {:else}
                <MediaKindView
                  kind="video"
                  {connections}
                  {apiKeys}
                  {settings}
                  {combos}
                  onRefresh={loadData}
                  onSelectProvider={(k, id) => navigateMediaProvider(k, id)}
                />
              {/if}
            {:else if activeTab === 'media-systemone'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <MediaProviderDetail
                  provider={selectedMediaCatalogItem}
                  kind={selectedMedia.kind as any}
                  {connections}
                  {apiKeys}
                  {settings}
                  onBack={() => {
                    selectedMedia = null
                    navigate('media-systemone')
                  }}
                  onRefresh={loadData}
                />
              {:else}
                <MediaKindView
                  kind="systemone"
                  {connections}
                  {apiKeys}
                  {settings}
                  {combos}
                  onRefresh={loadData}
                  onSelectProvider={(k, id) => navigateMediaProvider(k, id)}
                />
              {/if}
            {:else if activeTab === 'media-web'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <MediaProviderDetail
                  provider={selectedMediaCatalogItem}
                  kind={selectedMedia.kind as any}
                  {connections}
                  {apiKeys}
                  {settings}
                  onBack={() => {
                    selectedMedia = null
                    navigate('media-web')
                  }}
                  onRefresh={loadData}
                />
              {:else}
                <MediaWebView
                  {connections}
                  {combos}
                  onRefresh={loadData}
                  onSelectProvider={(kind, id) => navigateMediaProvider(kind, id)}
                />
              {/if}
            {:else if activeTab === 'channels'}
              <ChannelsView />
            {:else if activeTab === 'development'}
              <DevelopmentView />
            {:else if activeTab === 'proxy-pools'}
              <ProxyPoolsView />
            {:else if activeTab === 'skills'}
              <SkillsView />
            {:else if activeTab === 'console-log' || activeTab === 'terminal'}
              <TerminalView />
            {:else if activeTab === 'settings'}
              <ProfileSettingsView {settings} onRefresh={loadData} />
            {:else if activeTab === 'security'}
              <SecurityPanel />
            {:else if activeTab === 'plans'}
              <PlansView />
            {/if}
          {/if}
        </div>
      </main>
    </div>
  </div>
{/if}
