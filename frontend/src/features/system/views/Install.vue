<template>
  <div class="page-view install-page">
    <PageHeader :title="t('install.title')" :description="t('install.subtitle')">
      <template #actions>
        <Button variant="default" :disabled="loading || statusLoading" @click="handleRefreshAll" class="w-full sm:w-auto">
          <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': loading || statusLoading }" />
          {{ t('install.refreshStatus') }}
        </Button>
        <Button variant="secondary" :disabled="!steamcmdReady" @click="goToWorkshop" class="w-full sm:w-auto">
          {{ t('install.goToWorkshop') }}
        </Button>
      </template>
    </PageHeader>

    <section class="status-strip grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4 mb-6">
      <div class="surface-panel status-tile p-5 text-foreground flex flex-col">
        <span class="text-sm text-muted-foreground mb-1">{{ t('install.installedServers') }}</span>
        <strong class="text-2xl font-semibold mb-1">{{ installedGameCount }}</strong>
        <small class="text-xs text-muted-foreground">{{ t('install.totalOptions', { n: gameCards.length }) }}</small>
      </div>
      <div class="surface-panel status-tile p-5 text-foreground flex flex-col">
        <span class="text-sm text-muted-foreground mb-1">{{ t('install.currentTask') }}</span>
        <strong class="text-2xl font-semibold mb-1">{{ activeInstallCount }}</strong>
        <small class="text-xs text-muted-foreground">{{ activeInstallCount > 0 ? t('install.taskRunning') : t('install.taskIdle') }}</small>
      </div>
      <div class="surface-panel status-tile p-5 text-foreground flex flex-col">
        <span class="text-sm text-muted-foreground mb-1">{{ t('install.workshopLabel') }}</span>
        <strong class="text-2xl font-semibold mb-1" :class="steamcmdReady ? 'text-green-500' : 'text-amber-500'">{{ steamcmdReady ? t('install.wsAvailable') : steamcmdStatusLabel }}</strong>
        <small class="text-xs text-muted-foreground">{{ workshopStateText }}</small>
      </div>
      <div class="surface-panel status-tile p-5 text-foreground flex flex-col">
        <span class="text-sm text-muted-foreground mb-1">WebSocket</span>
        <strong class="text-2xl font-semibold mb-1" :class="wsConnected ? 'text-green-500' : 'text-muted-foreground'">{{ wsConnected ? t('install.wsOnline') : t('install.wsOffline') }}</strong>
        <small class="text-xs text-muted-foreground">{{ wsConnected ? t('install.wsOnlineDesc') : t('install.wsOfflineDesc') }}</small>
      </div>
    </section>

    <section class="content-layout grid grid-cols-1 xl:grid-cols-[1fr_340px] gap-6 items-start">
      <div class="main-column flex flex-col gap-6">
        <section class="surface-panel catalog-panel p-6 text-foreground">
          <div class="section-head mb-6">
            <div class="eyebrow text-[11px] tracking-widest uppercase text-muted-foreground font-bold mb-2">SERVER TARGETS</div>
            <h2 class="text-xl font-bold mb-2">{{ t('install.serverTargets') }}</h2>
            <p class="text-sm text-muted-foreground">{{ t('install.serverTargetsDesc') }}</p>
          </div>

          <div class="mb-4 flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive/10 p-3 text-sm font-semibold text-destructive dark:text-red-400">
            <AlertCircle class="mt-0.5 h-4 w-4 shrink-0" />
            <span>{{ t('install.guideMutualDesc') }}</span>
          </div>

          <div class="install-list grid grid-cols-1 md:grid-cols-2 gap-4">
            <article
              v-for="game in gameCards"
              :key="game.key"
              class="install-row flex flex-col rounded-lg border border-border bg-background/40 p-5 shadow-sm transition-colors"
              :class="[game.tone, { 'border-primary/50 shadow-md ring-1 ring-primary/20': game.recommended, 'ring-2 ring-primary/40': installing[game.key] || updating[game.key] || repairing[game.key], 'border-border': !game.recommended }]"
            >
              <div class="install-row__main flex-1 flex flex-col">
                <div class="install-row__head flex items-start justify-between mb-4 gap-3">
                  <div class="install-row__identity flex items-center gap-3">
                    <div class="game-icon flex items-center justify-center w-12 h-12 rounded-md bg-muted/50 border border-border shrink-0">
                      <component :is="game.icon" class="w-6 h-6 text-foreground" />
                    </div>
                    <div class="install-row__title flex flex-col">
                      <div class="install-row__title-line flex items-center gap-2">
                        <h3 class="font-bold text-base m-0">{{ game.title }}</h3>
                        <Badge v-if="game.dotnet" variant="secondary" class="text-[10px] py-0 px-1.5 font-mono">.NET {{ game.dotnet }}</Badge>
                      </div>
                      <p class="text-sm text-muted-foreground m-0 mt-0.5">{{ game.subtitle }}</p>
                    </div>
                  </div>
                </div>

                <div class="tag-row flex flex-wrap gap-2 mb-4">
                  <Badge variant="secondary" class="font-normal">{{ game.category }}</Badge>
                  <Badge v-if="game.recommended" variant="default" class="font-normal bg-primary/10 text-primary hover:bg-primary/20 border-primary/20">{{ t('install.recommended') }}</Badge>
                  <Badge :variant="game.info.installed ? 'default' : 'outline'" :class="game.info.installed ? 'bg-green-500/10 text-green-600 dark:text-green-400 hover:bg-green-500/20 border-green-500/20' : ''">
                    {{ game.info.installed ? '已安装' : '待安装' }}
                  </Badge>
                </div>

                <p class="game-summary text-sm text-muted-foreground leading-relaxed mb-4 flex-1">{{ game.description }}</p>

                <div class="tag-row flex flex-wrap gap-2 mb-4">
                  <Badge v-for="highlight in game.highlights" :key="highlight" variant="outline" class="font-normal text-xs text-muted-foreground">{{ highlight }}</Badge>
                </div>

                <div v-if="game.key === 'vanilla'" class="selector-strip bg-background/60 border border-border rounded-md p-3 mb-4">
                  <div class="selector-strip__head mb-2 flex justify-between items-center text-xs">
                    <span class="text-muted-foreground">{{ t('install.vanillaVersion') }}</span>
                    <strong class="text-foreground">{{ selectedVanillaVersionLabel }}</strong>
                  </div>
                  <select
                    v-model="selectedVanillaVersionCode"
                    class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-50"
                    :disabled="!vanillaVersionOptions.length || game.info.installed || installing.vanilla || updating.vanilla"
                  >
                    <option
                      v-for="version in vanillaVersionOptions"
                      :key="version.code"
                      :value="version.code"
                    >
                      {{ version.version }}{{ version.recommended ? ' · ' + t(vanillaCatalogNote ? 'install.recommended' : 'install.recommendedLatest') : '' }}
                    </option>
                  </select>
                  <p v-if="vanillaCatalogNote" class="mt-2 text-xs text-muted-foreground">{{ vanillaCatalogNote }}</p>
                </div>

                <div v-else-if="game.key === 'tmodloader'" class="selector-strip bg-background/60 border border-border rounded-md p-3 mb-4">
                  <div class="selector-strip__head mb-2 flex justify-between items-center text-xs">
                    <span class="text-muted-foreground">{{ t('install.tmodVersion') }}</span>
                    <strong class="text-foreground">{{ selectedTModLoaderVersionLabel }}</strong>
                  </div>
                  <select
                    v-model="selectedTModLoaderVersionCode"
                    class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-50"
                    :disabled="game.info.installed || installing.tmodloader || updating.tmodloader"
                  >
                    <option
                      v-for="version in tmodloaderVersionOptions"
                      :key="version.code"
                      :value="version.code"
                    >
                      {{ version.version }}{{ version.recommended ? ' · ' + t('install.recommendedStable') : version.prerelease ? ' · ' + t('install.prerelease') : '' }}{{ version.terrariaVersion ? ` · Terraria ${version.terrariaVersion}` : '' }}
                    </option>
                  </select>
                </div>

                <div class="note p-3 rounded-xl text-xs mb-4 flex items-start gap-2" :class="getCardNoteClass(game.key)">
                  <AlertCircle class="w-4 h-4 shrink-0 mt-0.5 opacity-70" />
                  <span class="leading-relaxed">{{ getCardNote(game) }}</span>
                </div>

                <div class="meta-strip grid grid-cols-2 sm:grid-cols-3 gap-2 mb-4">
                  <div class="meta-chip bg-background/60 border border-border rounded-xl p-2.5 flex flex-col gap-1">
                    <span class="text-[10px] text-muted-foreground uppercase tracking-wider">{{ t('install.metaVersion') }}</span>
                    <strong class="text-xs truncate" :title="getVersionText(game)">{{ getVersionText(game) }}</strong>
                  </div>
                  <div class="meta-chip bg-background/60 border border-border rounded-xl p-2.5 flex flex-col gap-1">
                    <span class="text-[10px] text-muted-foreground uppercase tracking-wider">{{ t('install.metaRuntime') }}</span>
                    <strong class="text-xs truncate">{{ getRuntimeText(game) }}</strong>
                  </div>
                  <div class="meta-chip bg-background/60 border border-border rounded-xl p-2.5 flex flex-col gap-1">
                    <span class="text-[10px] text-muted-foreground uppercase tracking-wider">{{ t('install.metaGameCompat') }}</span>
                    <strong class="text-xs truncate">{{ getTerrariaText(game) }}</strong>
                  </div>
                  <div class="meta-chip bg-background/60 border border-border rounded-xl p-2.5 flex flex-col gap-1">
                    <span class="text-[10px] text-muted-foreground uppercase tracking-wider">{{ t('install.metaPublished') }}</span>
                    <strong class="text-xs truncate">{{ getPublishedAtText(game) }}</strong>
                  </div>
                  <div class="meta-chip bg-background/60 border border-border rounded-xl p-2.5 flex flex-col gap-1">
                    <span class="text-[10px] text-muted-foreground uppercase tracking-wider">{{ t('install.metaSize') }}</span>
                    <strong class="text-xs truncate">{{ game.info.size || '-' }}</strong>
                  </div>
                  <div class="meta-chip bg-background/60 border border-border rounded-xl p-2.5 flex flex-col gap-1">
                    <span class="text-[10px] text-muted-foreground uppercase tracking-wider">{{ t('install.metaDir') }}</span>
                    <strong class="text-xs truncate" :title="game.info.path || '-'">{{ formatPath(game.info.path) }}</strong>
                  </div>
                </div>

                <div v-if="(installing[game.key] || updating[game.key] || repairing[game.key]) && progress[game.key]" class="progress-box bg-background/60 border border-border rounded-xl p-3 mb-4">
                  <div class="progress-box__head flex justify-between text-xs mb-2">
                    <span class="text-muted-foreground">{{ getProgressTitle(game.key) }}</span>
                    <strong class="text-foreground">{{ progress[game.key]?.percent || 0 }}%</strong>
                  </div>
                  
                  <div class="h-1.5 w-full bg-muted overflow-hidden rounded-full">
                    <div 
                      class="h-full transition-all duration-300"
                      :class="{
                        'bg-primary': progress[game.key]?.status !== 'exception' && progress[game.key]?.status !== 'success',
                        'bg-destructive': progress[game.key]?.status === 'exception',
                        'bg-green-500': progress[game.key]?.status === 'success'
                      }"
                      :style="{ width: `${progress[game.key]?.percent || 0}%` }"
                    ></div>
                  </div>
                  
                  <p class="mt-2 whitespace-pre-wrap break-words text-xs text-muted-foreground">{{ progress[game.key]?.message }}</p>
                  <p v-if="isTShockRuntimeInstallStage(game.key)" class="mt-1 text-xs text-muted-foreground">{{ t('install.runtimeStageNote') }}</p>
                </div>
              </div>

              <div class="install-row__actions mt-auto pt-4 border-t border-border">
                <div class="action-group flex flex-col gap-2">
                  <template v-if="!game.info.installed">
                    <Button
                      variant="default"
                      class="w-full"
                      :disabled="isInstallDisabled(game.key) || updating[game.key] || repairing[game.key] || installing[game.key]"
                      @click="hasRuntimeRepairIssue(game.key) ? handleRepairRuntime(game.key, true) : handleInstall(game.key, game.title)"
                    >
                      <Loader2 v-if="installing[game.key] || repairing[game.key]" class="w-4 h-4 mr-2 animate-spin" />
                      {{ getInstallButtonText(game.key, game.title) }}
                    </Button>
                    <Button
                      v-if="getTShockLeftoverUninstallType(game.key)"
                      variant="destructive"
                      class="w-full mt-1 bg-destructive/10 text-destructive border-destructive/20 hover:bg-destructive/20"
                      :disabled="updating[game.key] || installing[game.key] || repairing[game.key] || isActionLocked(game.key) || uninstalling[game.key]"
                      @click="handleUninstall(game.key, getUninstallName(game))"
                    >
                      <Loader2 v-if="uninstalling[game.key]" class="w-4 h-4 mr-2 animate-spin" />
                      {{ t('install.uninstallGame', { name: getUninstallName(game) }) }}
                    </Button>
                  </template>
                  <template v-else>
                    <Button
                      v-if="hasRuntimeRepairIssue(game.key)"
                      variant="default"
                      class="w-full"
                      :disabled="isActionLocked(game.key) && !repairing[game.key]"
                      @click="handleRepairRuntime(game.key, false)"
                    >
                      <Loader2 v-if="repairing[game.key]" class="w-4 h-4 mr-2 animate-spin" />
                      {{ t('install.repairDotnet') }}
                    </Button>
                    <Button
                      v-if="game.info.updateAvailable"
                      variant="default"
                      class="w-full"
                      :disabled="isActionLocked(game.key) || updating[game.key]"
                      @click="handleUpdate(game.key, game.title, game.info)"
                    >
                      <Loader2 v-if="updating[game.key]" class="w-4 h-4 mr-2 animate-spin" />
                      {{ getUpdateButtonText(game.info) }}
                    </Button>
                    <Button
                      v-else
                      variant="secondary"
                      class="w-full opacity-70"
                      disabled
                    >
                      {{ t('install.alreadyLatest') }}
                    </Button>
                    <Button
                      variant="destructive"
                      class="w-full mt-1 bg-destructive/10 text-destructive border-destructive/20 hover:bg-destructive/20"
                      :disabled="updating[game.key] || installing[game.key] || repairing[game.key] || isActionLocked(game.key) || uninstalling[game.key]"
                      @click="handleUninstall(game.key, game.title)"
                    >
                      <Loader2 v-if="uninstalling[game.key]" class="w-4 h-4 mr-2 animate-spin" />
                      {{ t('install.uninstallGame', { name: game.title }) }}
                    </Button>
                  </template>
                </div>
                <div class="footer-row flex justify-between items-center mt-4 text-xs">
                  <span class="text-muted-foreground">{{ game.footerLabel }}</span>
                  <button class="text-primary hover:text-primary/80 transition-colors focus:outline-none" @click="handleRefreshAll">{{ t('install.updateStatus') }}</button>
                </div>
              </div>
            </article>
          </div>
        </section>

        <section class="surface-panel workflow-panel p-6 text-foreground">
          <div class="eyebrow text-[11px] tracking-widest uppercase text-muted-foreground font-bold mb-2">INSTALL WORKFLOW</div>
          <h2 class="text-xl font-bold mb-6">{{ t('install.workflowTitle') }}</h2>
          <div class="guide-grid grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div class="guide-item bg-background/50 border border-border rounded-2xl p-5 flex gap-4">
              <div class="flex items-center justify-center w-10 h-10 rounded-xl bg-primary/10 text-primary shrink-0 font-bold">01</div>
              <div><h3 class="font-medium text-base mb-1">{{ t('install.guideVanillaTitle') }}</h3><p class="text-sm text-muted-foreground leading-relaxed">{{ t('install.guideVanillaDesc') }}</p></div>
            </div>
            <div class="guide-item bg-background/50 border border-border rounded-2xl p-5 flex gap-4">
              <div class="flex items-center justify-center w-10 h-10 rounded-xl bg-primary/10 text-primary shrink-0 font-bold">02</div>
              <div><h3 class="font-medium text-base mb-1">{{ t('install.guideModTitle') }}</h3><p class="text-sm text-muted-foreground leading-relaxed">{{ t('install.guideModDesc') }}</p></div>
            </div>
            <div class="guide-item bg-background/50 border border-border rounded-2xl p-5 flex gap-4">
              <div class="flex items-center justify-center w-10 h-10 rounded-xl bg-primary/10 text-primary shrink-0 font-bold">03</div>
              <div><h3 class="font-medium text-base mb-1">{{ t('install.guidePluginTitle') }}</h3><p class="text-sm text-muted-foreground leading-relaxed">{{ t('install.guidePluginDesc') }}</p></div>
            </div>
            <div class="guide-item bg-background/50 border border-border rounded-2xl p-5 flex gap-4">
              <div class="flex items-center justify-center w-10 h-10 rounded-xl bg-primary/10 text-primary shrink-0 font-bold">04</div>
              <div><h3 class="font-medium text-base mb-1">{{ t('install.guideMutualTitle') }}</h3><p class="text-sm text-muted-foreground leading-relaxed">{{ t('install.guideMutualDesc') }}</p></div>
            </div>
          </div>
        </section>
      </div>
      <aside class="side-column sticky top-6 flex flex-col gap-6">
        <section ref="steamcmdCardRef" class="surface-panel side-card p-6 text-foreground">
          <div class="side-head flex gap-4 items-center mb-6">
            <div class="side-icon flex items-center justify-center w-12 h-12 rounded-xl bg-primary/10 text-primary shrink-0"><Download class="w-6 h-6" /></div>
            <div>
              <div class="eyebrow text-[11px] tracking-widest uppercase text-muted-foreground font-bold mb-1">WORKSHOP COMPONENTS</div>
              <h2 class="text-lg font-bold m-0">{{ t('install.steamcmdTitle') }}</h2>
            </div>
          </div>

          <div class="status-box bg-background/60 border border-border rounded-2xl p-4 mb-6">
            <span class="status-pill px-3 py-1 rounded-full text-xs font-medium border inline-block mb-3" :class="steamcmdReady ? 'bg-green-500/10 text-green-600 border-green-500/20' : 'bg-amber-500/10 text-amber-600 border-amber-500/20'">
              {{ steamcmdStatusLabel }}
            </span>
            <p v-if="statusKnown || !statusError" class="text-sm text-muted-foreground leading-relaxed">{{ workshopStateText }}</p>
            <p v-if="statusError" :role="statusRetrying ? 'status' : 'alert'" class="mt-2 text-sm text-amber-600 dark:text-amber-400">
              {{ t(statusRetrying ? 'install.steamcmdStatusRetrying' : 'install.steamcmdStatusRetryLimit') }}
            </p>
          </div>

          <div v-if="statusKnown" class="check-list flex flex-col gap-4 mb-6">
            <div class="check-item flex gap-3" :class="steamcmdStatus.depsInstalled ? 'opacity-100' : 'opacity-70'">
              <CheckCircle2 v-if="steamcmdStatus.depsInstalled" class="w-5 h-5 text-green-500 shrink-0 mt-0.5" />
              <Circle v-else class="w-5 h-5 text-muted-foreground shrink-0 mt-0.5" />
              <div>
                <strong class="text-sm font-medium block mb-1">{{ t('install.deps32bit') }}</strong>
                <p class="text-xs text-muted-foreground leading-relaxed">{{ steamcmdStatus.depsInstalled ? t('install.depsInstalled') : t('install.depsMissing') }}</p>
              </div>
            </div>
            <div class="check-item flex gap-3" :class="steamcmdStatus.installed ? 'opacity-100' : 'opacity-70'">
              <CheckCircle2 v-if="steamcmdStatus.installed" class="w-5 h-5 text-green-500 shrink-0 mt-0.5" />
              <Circle v-else class="w-5 h-5 text-muted-foreground shrink-0 mt-0.5" />
              <div>
                <strong class="text-sm font-medium block mb-1">{{ t('install.steamcmdProgram') }}</strong>
                <p class="text-xs text-muted-foreground leading-relaxed">{{ steamcmdStatus.installed ? t('install.steamcmdInstalledDesc') : steamcmdStatus.detail || t('install.steamcmdNotInstalledDesc') }}</p>
              </div>
            </div>
            <div class="check-item flex gap-3" :class="steamcmdReady ? 'opacity-100' : 'opacity-70'">
              <CheckCircle2 v-if="steamcmdReady" class="w-5 h-5 text-green-500 shrink-0 mt-0.5" />
              <Circle v-else class="w-5 h-5 text-muted-foreground shrink-0 mt-0.5" />
              <div>
                <strong class="text-sm font-medium block mb-1">{{ t('install.workshopAbility') }}</strong>
                <p class="text-xs text-muted-foreground leading-relaxed">{{ steamcmdReady ? t('install.workshopReadyDesc') : t('install.workshopNotReadyDesc') }}</p>
              </div>
            </div>
          </div>

          <div v-if="statusKnown" class="side-meta grid grid-cols-2 gap-3 mb-6">
            <div class="bg-background/60 border border-border rounded-xl p-3">
              <span class="block text-[10px] text-muted-foreground uppercase tracking-wider mb-1">{{ t('install.metaSystem') }}</span>
              <strong class="block text-sm truncate">{{ steamcmdStatus.os }}</strong>
            </div>
            <div class="bg-background/60 border border-border rounded-xl p-3">
              <span class="block text-[10px] text-muted-foreground uppercase tracking-wider mb-1">SteamCMD</span>
              <strong class="block text-sm truncate">{{ steamcmdStatus.installed ? t('install.installedLabel') : t('install.notInstalledLabel') }}</strong>
            </div>
            <div class="bg-background/60 border border-border rounded-xl p-3">
              <span class="block text-[10px] text-muted-foreground uppercase tracking-wider mb-1">{{ t('install.metaDeps32') }}</span>
              <strong class="block text-sm truncate">{{ steamcmdStatus.depsInstalled ? t('install.installedLabel') : t('install.missingLabel') }}</strong>
            </div>
            <div class="bg-background/60 border border-border rounded-xl p-3">
              <span class="block text-[10px] text-muted-foreground uppercase tracking-wider mb-1">{{ t('install.metaDownloadedMods') }}</span>
              <strong class="block text-sm truncate">{{ steamcmdStatus.downloadedMods }}</strong>
            </div>
          </div>

          <div v-if="statusKnown && steamcmdStatus.path" class="path-box bg-background/60 border border-border rounded-xl p-4 mb-6 text-xs font-mono break-all text-muted-foreground leading-relaxed" :title="steamcmdStatus.path">
            {{ steamcmdStatus.path }}
          </div>
          
          <div v-if="installingSteamCMD" role="status" class="mb-4 rounded-lg border border-border bg-background/60 p-3 text-sm">
            <div class="flex items-start justify-between gap-2">
              <span>{{ setup?.stepName || t('install.preparing') }}</span>
              <span v-if="setup?.total" class="shrink-0 font-mono text-muted-foreground">{{ setup.step }}/{{ setup.total }}</span>
            </div>
          </div>

          <p v-if="setupError" role="alert" class="mb-4 whitespace-pre-wrap break-words rounded-lg border border-destructive/30 bg-destructive/10 p-3 text-sm text-destructive">{{ setupError }}</p>

          <div v-if="statusKnown && !steamcmdStatus.depsInstalled && steamcmdStatus.depsCommands.length > 0" class="command-box bg-background/60 border border-border rounded-xl p-4 mb-6">
            <details class="text-xs text-muted-foreground">
              <summary class="cursor-pointer select-none hover:text-foreground">{{ t('install.missingDeps') }} · {{ t('install.viewCommands') }}</summary>
              <pre class="mt-2 m-0 font-mono whitespace-pre-wrap break-all leading-relaxed">{{ steamcmdStatus.depsCommands.join('\n') }}</pre>
            </details>
          </div>

          <div class="side-actions space-y-2">
            <Button
              v-if="statusError"
              variant="secondary"
              class="w-full py-5"
              :disabled="statusLoading"
              @click="loadSteamCMDStatus"
            >{{ t('install.refreshComponents') }}</Button>
            <Button
              v-if="statusKnown && !steamcmdReady"
              variant="default"
              class="w-full py-5"
              :disabled="!canStartSteamCMDSetup"
              @click="startSteamCMDSetup"
            >
              <Loader2 v-if="installingSteamCMD" class="w-5 h-5 mr-2 animate-spin" />
              {{ installingSteamCMD ? t('install.installingSteamcmd') : t(dependenciesOnlySetup ? 'install.installSteamcmdDeps' : 'install.installSteamcmd') }}
            </Button>
            <Button v-else-if="steamcmdReady" variant="default" class="w-full py-5" @click="goToWorkshop">{{ t('install.goToWorkshop') }}</Button>
            <Button v-else-if="!statusError" variant="secondary" class="w-full py-5" :disabled="statusLoading" @click="loadSteamCMDStatus">{{ t('install.refreshComponents') }}</Button>
          </div>
        </section>

        <section class="surface-panel side-card p-6 text-foreground">
          <div class="eyebrow text-[11px] tracking-widest uppercase text-muted-foreground font-bold mb-2">RULES AND NOTES</div>
          <h2 class="text-lg font-bold mb-4">{{ t('install.rulesTitle') }}</h2>
          <div class="tips flex flex-col gap-4 text-sm">
            <div class="pb-4 border-b border-border">
              <strong class="block font-medium mb-1">{{ t('install.ruleVanillaTitle') }}</strong>
              <p class="text-xs text-muted-foreground leading-relaxed">{{ t('install.ruleVanillaDesc') }}</p>
            </div>
            <div class="pb-4 border-b border-border">
              <strong class="block font-medium mb-1">{{ t('install.ruleModTitle') }}</strong>
              <p class="text-xs text-muted-foreground leading-relaxed">{{ t('install.ruleModDesc') }}</p>
            </div>
            <div>
              <strong class="block font-medium mb-1">{{ t('install.rulePluginTitle') }}</strong>
              <p class="text-xs text-muted-foreground leading-relaxed">{{ t('install.rulePluginDesc') }}</p>
            </div>
          </div>
        </section>
      </aside>
    </section>

    <!-- Dialogs -->
    <Dialog v-model="installDialog.visible" :title="t('install.confirmInstall')" class="sm:max-w-[425px]">
      <div class="space-y-4">
        <p class="text-sm text-foreground leading-relaxed">{{ t('install.confirmInstallMsg', { name: installDialog.installTargetLabel }) }}</p>
      </div>
      <template #footer>
        <Button variant="outline" @click="installDialog.visible = false">{{ t('common.cancel') }}</Button>
        <Button variant="default" @click="confirmInstall">{{ t('common.confirm') }}</Button>
      </template>
    </Dialog>

    <Dialog v-model="repairDialog.visible" :title="repairDialog.continueInstall ? t('install.confirmRepairContinue') : t('install.confirmRepairOnly')" class="sm:max-w-[500px]">
      <div class="space-y-4 text-sm">
        <p class="text-foreground leading-relaxed">
          {{ repairDialog.continueInstall 
            ? `检测到当前服务器的 .NET 环境异常，TShock 无法继续安装。是否先自动修复 .NET ${repairDialog.runtimeVersion} 环境，修复完成后继续安装？` 
            : `检测到当前服务器的 .NET 环境异常。是否立即自动修复 .NET ${repairDialog.runtimeVersion} 环境？` }}
        </p>
        <div class="p-4 bg-muted/50 rounded-xl border border-border">
          <p class="text-xs text-muted-foreground leading-relaxed font-mono">
            {{ repairDialog.message }}
          </p>
        </div>
        <p class="text-xs text-muted-foreground leading-relaxed">{{ t('install.repairNote') }}</p>
      </div>
      <template #footer>
        <Button variant="outline" @click="repairDialog.visible = false">{{ t('common.cancel') }}</Button>
        <Button variant="default" @click="confirmRepair">{{ repairDialog.continueInstall ? t('install.repairAndContinue') : t('install.repairNow') }}</Button>
      </template>
    </Dialog>

    <Dialog v-model="updateDialog.visible" :title="`确认更新 ${updateDialog.gameName}`" class="sm:max-w-[500px]">
      <div class="space-y-5 text-sm">
        <div class="grid grid-cols-2 gap-4">
          <div class="bg-muted/50 p-4 rounded-xl border border-border">
            <div class="text-xs text-muted-foreground mb-1 font-medium">{{ t('install.currentVersionLabel') }}</div>
            <div class="font-bold truncate" :title="updateDialog.currentVersion">{{ updateDialog.currentVersion }}</div>
          </div>
          <div class="bg-primary/5 p-4 rounded-xl border border-primary/20">
            <div class="text-xs text-primary mb-1 font-medium">{{ t('install.targetVersionLabel') }}</div>
            <div class="font-bold text-primary truncate" :title="updateDialog.nextVersion">{{ updateDialog.nextVersion }}</div>
          </div>
        </div>
        <p class="text-xs text-muted-foreground leading-relaxed">{{ t('install.updateNote') }}</p>
        <label class="flex items-start gap-4 p-4 border border-border rounded-xl cursor-pointer hover:bg-muted/30 transition-colors">
          <input type="checkbox" v-model="updateDialog.createBackup" class="mt-1 w-4 h-4 rounded border-border text-primary focus:ring-primary/20" />
          <div class="flex-1">
            <div class="font-medium text-sm mb-1">{{ t('install.createBackup') }}</div>
            <div class="text-xs text-muted-foreground">{{ t('install.backupDesc') }}</div>
          </div>
        </label>
      </div>
      <template #footer>
        <Button variant="outline" @click="updateDialog.visible = false">{{ t('common.cancel') }}</Button>
        <Button variant="default" :disabled="updateDialog.type === 'vanilla' && !updateDialog.versionCode" @click="confirmUpdate">{{ t('install.startUpdate') }}</Button>
      </template>
    </Dialog>

    <Dialog v-model="uninstallSimpleDialog.visible" :title="t('install.confirmUninstall')" class="sm:max-w-[425px]">
      <div class="space-y-4">
        <div class="flex items-start gap-3 p-4 bg-destructive/10 border border-destructive/20 text-destructive rounded-xl">
          <AlertCircle class="w-5 h-5 shrink-0 mt-0.5" />
          <div class="text-sm font-medium leading-relaxed">
            确定要卸载 <span class="font-bold">{{ uninstallSimpleDialog.gameName }}</span> 服务器吗？卸载后相关房间将无法启动。
          </div>
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="uninstallSimpleDialog.visible = false">{{ t('common.cancel') }}</Button>
        <Button variant="destructive" @click="confirmUninstallSimple">{{ t('install.confirmUninstallBtn') }}</Button>
      </template>
    </Dialog>

    <Dialog v-model="uninstallTShockDialog.visible" :title="`确认卸载 ${uninstallTShockDialog.gameName}`" class="sm:max-w-[500px]">
      <div class="space-y-5">
        <p class="font-semibold text-sm mb-2">{{ t('install.selectUninstallMode') }}</p>
        <label class="flex items-start gap-4 p-4 border rounded-xl cursor-pointer transition-colors" :class="uninstallTShockDialog.mode === 'full' ? 'border-destructive bg-destructive/5' : 'border-border hover:bg-muted/30'">
          <input type="radio" value="full" v-model="uninstallTShockDialog.mode" class="mt-1 w-4 h-4 text-destructive focus:ring-destructive/20" />
          <div class="flex-1">
            <div class="font-bold text-sm text-destructive mb-1">{{ t('install.fullUninstall') }}</div>
            <div class="text-xs text-muted-foreground">{{ t('install.fullUninstallDesc') }}</div>
          </div>
        </label>
        <label class="flex items-start gap-4 p-4 border rounded-xl cursor-pointer transition-colors" :class="uninstallTShockDialog.mode === 'keep-data' ? 'border-primary bg-primary/5' : 'border-border hover:bg-muted/30'">
          <input type="radio" value="keep-data" v-model="uninstallTShockDialog.mode" class="mt-1 w-4 h-4 text-primary focus:ring-primary/20" />
          <div class="flex-1">
            <div class="font-bold text-sm flex items-center gap-2 mb-2">
              <span>{{ t('install.keepDataUninstall') }}</span>
              <Badge variant="secondary" class="bg-primary/10 text-primary border-primary/20 font-normal py-0">{{ t('install.recommended') }}</Badge>
            </div>
            <div class="text-xs text-muted-foreground space-y-2">
              <div class="flex items-center gap-2 text-green-600 dark:text-green-500"><CheckCircle2 class="w-4 h-4" /> 保留：插件、配置文件、数据库</div>
              <div class="flex items-center gap-2 text-destructive"><XCircle class="w-4 h-4" /> 删除：程序文件、版本标记</div>
            </div>
          </div>
        </label>
      </div>
      <template #footer>
        <Button variant="outline" @click="uninstallTShockDialog.visible = false">{{ t('common.cancel') }}</Button>
        <Button variant="destructive" @click="confirmUninstallTShock">{{ t('install.confirmUninstallBtn') }}</Button>
      </template>
    </Dialog>

    <Dialog v-model="pluginModeDialog.visible" :title="t('install.pluginModeTitle')" class="sm:max-w-[425px]">
      <div class="space-y-4">
        <div class="flex items-start gap-3 p-4 bg-green-500/10 border border-green-500/20 text-green-600 dark:text-green-500 rounded-xl">
          <CheckCircle2 class="w-5 h-5 shrink-0 mt-0.5" />
          <div class="text-sm font-medium leading-relaxed">
            检测到你安装的是 TShock 插件服版本。
          </div>
        </div>
        <p class="text-sm text-muted-foreground leading-relaxed">
          {{ t('install.pluginModeDesc') }}
        </p>
      </div>
      <template #footer>
        <Button variant="default" @click="confirmPluginMode">{{ t('install.enterPluginPanel') }}</Button>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { message } from '@/components/ui/toast'
import { Download, RefreshCw, Rocket, Zap, Plug, CheckCircle2, Circle, AlertCircle, XCircle, Loader2 } from 'lucide-vue-next'

import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'

import { getGameInfo, installGame, repairGameRuntime, uninstallGame, updateGame } from '@/api/install'
import { useServerMode } from '@/shared/composables/useServerMode'
import { useSteamCMDSetup } from '@/shared/composables/useSteamCMDSetup'
import { buildAuthenticatedWebSocketUrl } from '@/shared/lib/websocket'

type GameType = 'vanilla' | 'tmodloader' | 'tshock5' | 'tshock6'
interface VersionOption { code: string; version: string; downloadUrl: string; recommended: boolean; terrariaVersion?: string; publishedAt?: string; prerelease?: boolean }
interface RuntimeHealthState { healthy: boolean; needsRepair: boolean; issueType: string; message: string; runtimeVersion: string; detectedDotnet?: string; detectedRoot?: string; runtimes?: string; repairSuggestion?: string }
interface GameInstallInfo {
  installed: boolean; version: string; size: string; path: string; name?: string; downloadUrl?: string; requiresNet?: string; releaseVersion?: string;
  terrariaVersion?: string; publishedAt?: string; prerelease?: boolean; installedVersion?: string; latestVersion?: string; updateAvailable?: boolean;
  updateSupported?: boolean; updateChannel?: string; runtimeHealth?: RuntimeHealthState; installationState?: string; detectionMessage?: string; detectedVersion?: string; availableVersions?: VersionOption[];
  recommendedVersion?: string; recommendedVersionCode?: string; versionCatalogSource?: 'official' | 'cached' | 'fallback'
}
interface ActiveGameTask { gameType: GameType; action: 'install' | 'update' | 'repair'; progress: number; message: string; startedAt?: string; updatedAt?: string }
interface GameInfoState { vanilla: GameInstallInfo; tmodloader: GameInstallInfo; tshock5: GameInstallInfo; tshock6: GameInstallInfo }
interface ProgressState { percent: number; status: string; message: string; action?: 'install' | 'update' | 'repair' }
interface GameInstallInfoResponse extends Partial<GameInfoState> { activeTasks?: Partial<Record<GameType, ActiveGameTask>> }

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const steamcmdCardRef = ref()
const { switchMode } = useServerMode()

const installDialog = reactive({ visible: false, type: 'vanilla' as GameType, gameName: '', installTargetLabel: '', versionCode: '' })
const repairDialog = reactive({ visible: false, type: 'vanilla' as GameType, continueInstall: false, runtimeVersion: '', message: '' })
const updateDialog = reactive({ visible: false, type: 'vanilla' as GameType, gameName: '', currentVersion: '', nextVersion: '', versionCode: '', createBackup: true })
const uninstallSimpleDialog = reactive({ visible: false, type: 'vanilla' as GameType, gameName: '' })
const uninstallTShockDialog = reactive({ visible: false, type: 'vanilla' as GameType, requestType: '', gameName: '', mode: 'full' })
const pluginModeDialog = reactive({ visible: false })

const { steamcmdStatus, statusLoading, statusKnown, statusError, statusRetrying, steamcmdReady, setup, setupError,
  installingSteamCMD, canStartSteamCMDSetup, dependenciesOnlySetup, loadSteamCMDStatus, startSteamCMDSetup } = useSteamCMDSetup()
const gameInfo = ref<GameInfoState>({
  vanilla: { installed: false, version: '-', size: '-', path: '' },
  tmodloader: { installed: false, version: '-', size: '-', path: '' },
  tshock5: { installed: false, version: '5.2.4', size: '~24 MB', path: '' },
  tshock6: { installed: false, version: '6.1.0', size: '~25 MB', path: '' }
})
const loading = ref(false)
const installing = ref<Record<GameType, boolean>>({ vanilla: false, tmodloader: false, tshock5: false, tshock6: false })
const updating = ref<Record<GameType, boolean>>({ vanilla: false, tmodloader: false, tshock5: false, tshock6: false })
const repairing = ref<Record<GameType, boolean>>({ vanilla: false, tmodloader: false, tshock5: false, tshock6: false })
const uninstalling = ref<Record<GameType, boolean>>({ vanilla: false, tmodloader: false, tshock5: false, tshock6: false })
const progress = ref<Record<GameType, ProgressState | null>>({ vanilla: null, tmodloader: null, tshock5: null, tshock6: null })
const vanillaVersionOverride = ref('')
const selectedTModLoaderVersionCode = ref('')
let gameInfoRequestSeq = 0
let installTaskStateMutationSeq = 0

const gameCards = computed(() => [
  { key: 'vanilla' as GameType, title: 'Terraria 原版', subtitle: '官方纯净服务器', description: '最稳的开服方案，不依赖模组和插件，适合原版生存、联机和地图玩法。', category: 'Pure Server', highlights: ['官方服务端', '结构简单', '维护成本低'], installHint: '适合先把基础服务跑起来，再逐步加房间和地图。', footerLabel: '适合纯净开服', tone: 'tone-ocean', icon: Rocket, info: gameInfo.value.vanilla },
  { key: 'tmodloader' as GameType, title: 'tModLoader', subtitle: '模组服务器核心', description: '模组服入口，适合创意工坊和社区 MOD 生态，后续可直接配合下载模组页面使用。', category: 'Modded', highlights: ['支持 MOD', '适合创意工坊', '扩展性强'], installHint: '安装完后建议继续准备 SteamCMD。', footerLabel: '模组服推荐基础', tone: 'tone-violet', icon: Plug, info: gameInfo.value.tmodloader },
  { key: 'tshock5' as GameType, title: 'TShock 5', subtitle: '稳定版插件服', description: '旧线稳定版本，适合兼容现有插件、老地图和更保守的开服方案。', category: 'Plugin Server', highlights: ['稳定版', '兼容优先', '.NET 6'], installHint: '如果你追求成熟兼容，优先考虑这一版。', footerLabel: '稳定优先', tone: 'tone-steel', icon: Zap, info: gameInfo.value.tshock5, dotnet: '6.0' },
  { key: 'tshock6' as GameType, title: 'TShock 6', subtitle: '最新正式版插件服', description: '始终跟随官方最新正式版，适合新 Terraria 版本和较新的插件生态。', category: 'Plugin Server', highlights: ['最新正式版', '新插件优先', '.NET 9'], installHint: '如果你要使用新的插件能力和新版本特性，这版更合适。', footerLabel: '新版优先', tone: 'tone-emerald', icon: Zap, info: gameInfo.value.tshock6, recommended: true, dotnet: '9.0' }
])
const installedGameCount = computed(() => gameCards.value.filter((item) => item.info.installed).length)
const activeInstallCount = computed(() => [...Object.values(installing.value), ...Object.values(updating.value), ...Object.values(repairing.value)].filter(Boolean).length)
const steamcmdStatusLabel = computed(() => {
  if (!statusKnown.value) return t(statusError.value ? 'install.steamcmdStatusUnknown' : 'install.preparing')
  if (installingSteamCMD.value) return t('install.installingSteamcmd')
  return t(steamcmdReady.value ? 'install.steamcmdReady' : 'install.steamcmdNotReady')
})
const workshopStateText = computed(() => {
  if (!statusKnown.value) return t('install.steamcmdChecking')
  if (installingSteamCMD.value) return t(dependenciesOnlySetup.value ? 'install.steamcmdDepsSetupDesc' : 'install.steamcmdSetupDesc')
  if (steamcmdReady.value) return t('install.workshopAllReady')
  if (!steamcmdStatus.value.depsInstalled) return t('install.workshopMissingDeps')
  return steamcmdStatus.value.detail || t('install.workshopNoSteamcmd')
})

const vanillaVersionOptions = computed(() => gameInfo.value.vanilla.availableVersions || [])
const selectedVanillaVersionCode = computed({
  get: () => {
    const options = vanillaVersionOptions.value
    const override = options.find(option => option.code === vanillaVersionOverride.value)
    const recommended = options.find(option => option.code === gameInfo.value.vanilla.recommendedVersionCode)
    return (override || recommended || options.find(option => option.recommended) || options[0])?.code || ''
  },
  set: (code: string) => { vanillaVersionOverride.value = code }
})
const vanillaCatalogNote = computed(() => {
  if (gameInfo.value.vanilla.versionCatalogSource === 'cached') return t('install.vanillaCatalogCached')
  if (gameInfo.value.vanilla.versionCatalogSource === 'fallback') return t('install.vanillaCatalogFallback')
  return ''
})
const tmodloaderVersionOptions = computed(() => gameInfo.value.tmodloader.availableVersions || [])
const selectedVanillaVersionLabel = computed(() => {
  const selected = vanillaVersionOptions.value.find((item) => item.code === selectedVanillaVersionCode.value)
  return selected?.version || gameInfo.value.vanilla.recommendedVersion || gameInfo.value.vanilla.latestVersion || t('install.latestVersionFallback')
})
const selectedTModLoaderVersionLabel = computed(() => {
  const selected = tmodloaderVersionOptions.value.find((item) => item.code === selectedTModLoaderVersionCode.value)
  return selected?.version || gameInfo.value.tmodloader.recommendedVersion || gameInfo.value.tmodloader.latestVersion || gameInfo.value.tmodloader.version || '-'
})
const selectedTModLoaderVersion = computed(() => tmodloaderVersionOptions.value.find((item) => item.code === selectedTModLoaderVersionCode.value))

const markInstallTaskStateMutation = () => {
  installTaskStateMutationSeq += 1
}

const setTaskDisplayState = (
  gameType: GameType,
  flags: { installing?: boolean; updating?: boolean; repairing?: boolean },
  nextProgress: ProgressState | null
) => {
  markInstallTaskStateMutation()
  installing.value[gameType] = !!flags.installing
  updating.value[gameType] = !!flags.updating
  repairing.value[gameType] = !!flags.repairing
  progress.value[gameType] = nextProgress
}

const clearTaskDisplayState = (gameType: GameType) => {
  setTaskDisplayState(gameType, { installing: false, updating: false, repairing: false }, null)
}

const hasAnyActiveGameTask = (tasks?: Partial<Record<GameType, ActiveGameTask>>) => {
  return (['vanilla', 'tmodloader', 'tshock5', 'tshock6'] as GameType[]).some((type) => !!tasks?.[type])
}

const syncActiveTasks = (tasks?: Partial<Record<GameType, ActiveGameTask>>) => {
  (['vanilla', 'tmodloader', 'tshock5', 'tshock6'] as GameType[]).forEach((type) => {
    const task = tasks?.[type]
    installing.value[type] = task?.action === 'install'
    updating.value[type] = task?.action === 'update'
    repairing.value[type] = task?.action === 'repair'
    progress.value[type] = task ? { percent: task.progress || 0, status: 'active', message: task.message || t('install.taskRunningMsg'), action: task.action } : null
  })
}

const loadGameInfo = async () => {
  const requestSeq = ++gameInfoRequestSeq
  const mutationSeqAtStart = installTaskStateMutationSeq
  loading.value = true
  try {
    const res = await getGameInfo()
    if (res.data) {
      const data = res.data as GameInstallInfoResponse
      if (requestSeq !== gameInfoRequestSeq) return
      gameInfo.value = {
        vanilla: { ...gameInfo.value.vanilla, ...(data.vanilla || {}) },
        tmodloader: { ...gameInfo.value.tmodloader, ...(data.tmodloader || {}) },
        tshock5: { ...gameInfo.value.tshock5, ...(data.tshock5 || {}) },
        tshock6: { ...gameInfo.value.tshock6, ...(data.tshock6 || {}) }
      }
      if (mutationSeqAtStart === installTaskStateMutationSeq || hasAnyActiveGameTask(data.activeTasks)) {
        syncActiveTasks(data.activeTasks)
      }
      
      const tOptions = gameInfo.value.tmodloader.availableVersions || []
      if (!tOptions.some(i => i.code === selectedTModLoaderVersionCode.value)) {
        const recommendedTmodCode = gameInfo.value.tmodloader.recommendedVersionCode || tOptions.find(i => i.recommended)?.code
        if (recommendedTmodCode) selectedTModLoaderVersionCode.value = recommendedTmodCode
      }
    }
  } catch (error: any) {
    if (requestSeq === gameInfoRequestSeq) {
      message.error(error.message || t('install.loadGameFailed'))
    }
  } finally {
    if (requestSeq === gameInfoRequestSeq) {
      loading.value = false
    }
  }
}

const handleRefreshAll = async () => { await Promise.all([loadGameInfo(), loadSteamCMDStatus()]) }
const goToWorkshop = () => { router.push('/workshop') }

const handleInstall = (type: GameType, gameName: string) => {
  installDialog.type = type; installDialog.gameName = gameName
  installDialog.installTargetLabel = type === 'vanilla' ? `${gameName} ${selectedVanillaVersionLabel.value}` : type === 'tmodloader' ? `${gameName} ${selectedTModLoaderVersionLabel.value}` : gameName
  installDialog.versionCode = type === 'vanilla' ? selectedVanillaVersionCode.value : type === 'tmodloader' ? selectedTModLoaderVersionCode.value : ''
  installDialog.visible = true
}

const confirmInstall = async () => {
  const { type, versionCode } = installDialog; installDialog.visible = false
  setTaskDisplayState(type, { installing: true, updating: false, repairing: false }, { percent: 0, status: 'active', message: t('install.startDownload'), action: 'install' })
  try {
    const res: any = await installGame(type, versionCode || undefined)
    if (res.success) message.success(t('install.startInstall'))
    else { message.error(res.message || t('install.installFailed')); clearTaskDisplayState(type) }
  } catch (error: any) { message.error(error.message || t('install.installFailed')); clearTaskDisplayState(type) }
}

const handleRepairRuntime = (type: GameType, continueInstall: boolean) => {
  repairDialog.type = type; repairDialog.continueInstall = continueInstall
  repairDialog.runtimeVersion = gameInfo.value[type].runtimeHealth?.runtimeVersion || (type === 'tshock6' ? '9.0' : '6.0')
  repairDialog.message = gameInfo.value[type].runtimeHealth?.message || t('install.dotnetMixIssue')
  repairDialog.visible = true
}

const confirmRepair = async () => {
  const { type, continueInstall } = repairDialog; repairDialog.visible = false
  setTaskDisplayState(type, { installing: false, updating: false, repairing: true }, { percent: 0, status: 'active', message: t('install.prepareRepair'), action: 'repair' })
  try {
    const res: any = await repairGameRuntime(type, continueInstall)
    if (res.success) message.success(res.message || t('install.repairStarted'))
    else { message.error(res.message || t('install.repairFailed')); clearTaskDisplayState(type) }
  } catch (error: any) { message.error(error.message || t('install.repairFailed')); clearTaskDisplayState(type) }
}

const handleUpdate = (type: GameType, gameName: string, info: GameInstallInfo) => {
  updateDialog.type = type; updateDialog.gameName = gameName; updateDialog.currentVersion = info.installedVersion || t('install.unknownVersion')
  updateDialog.nextVersion = info.latestVersion || info.releaseVersion || info.version || t('install.latestVersionFallback')
  updateDialog.versionCode = type === 'vanilla' ? info.recommendedVersionCode || '' : ''
  updateDialog.createBackup = true; updateDialog.visible = true
}

const confirmUpdate = async () => {
  const { type, createBackup, versionCode } = updateDialog
  if (type === 'vanilla' && !versionCode) return
  updateDialog.visible = false
  setTaskDisplayState(type, { installing: false, updating: true, repairing: false }, { percent: 0, status: 'active', message: t('install.startUpdateMsg'), action: 'update' })
  try {
    const res: any = await updateGame(type, createBackup, versionCode || undefined)
    if (res.success) message.success(res.message || t('install.updateStarted'))
    else { message.error(res.message || t('install.updateFailed')); clearTaskDisplayState(type) }
  } catch (error: any) {
    message.error(error.message || t('install.updateFailed'))
    clearTaskDisplayState(type)
    if (type === 'vanilla') await loadGameInfo()
  }
}

const handleUninstall = (type: GameType, gameName: string) => {
  if (type === 'tshock5' || type === 'tshock6') {
    // Leftovers can sit beside the user's data, so their dialog starts on the
    // keep-data mode; it still clears the program files that block an install.
    const leftoverType = getTShockLeftoverUninstallType(type)
    uninstallTShockDialog.type = type; uninstallTShockDialog.requestType = leftoverType || type
    uninstallTShockDialog.gameName = gameName; uninstallTShockDialog.mode = leftoverType ? 'keep-data' : 'full'; uninstallTShockDialog.visible = true
  } else {
    uninstallSimpleDialog.type = type; uninstallSimpleDialog.gameName = gameName; uninstallSimpleDialog.visible = true
  }
}

const confirmUninstallSimple = async () => { uninstallSimpleDialog.visible = false; await performUninstall(uninstallSimpleDialog.type, 'full') }
const confirmUninstallTShock = async () => { uninstallTShockDialog.visible = false; await performUninstall(uninstallTShockDialog.type, uninstallTShockDialog.mode, uninstallTShockDialog.requestType) }

const performUninstall = async (type: GameType, mode: string, requestType: string = type) => {
  uninstalling.value[type] = true
  try {
    const res: any = await uninstallGame(requestType, mode)
    if (res.success) { message.success(res.message || t('install.uninstallSuccess')); gameInfo.value[type].installed = false; loadGameInfo() }
    else message.error(res.message || t('install.uninstallFailed'))
  } catch (error: any) { message.error(error.message || t('install.uninstallFailed')) } finally { uninstalling.value[type] = false }
}

const handlePluginModeAfterInstall = async (type: GameType) => {
  if (type !== 'tshock5' && type !== 'tshock6') return
  const switched = await switchMode('plugin-server', { silent: true })
  if (!switched) { message.warning(t('install.pluginSwitchFailed')); return }
  pluginModeDialog.visible = true
}

const confirmPluginMode = () => { pluginModeDialog.visible = false; router.push('/plugin-server') }

const getConflictText = (type: GameType) => {
  const info = gameInfo.value[type]
  if ((type === 'tshock5' || type === 'tshock6') && info.installationState === 'conflict' && info.detectionMessage) return info.detectionMessage
  if (type === 'tshock5' && gameInfo.value.tshock6.installed) return t('install.conflict5')
  if (type === 'tshock6' && gameInfo.value.tshock5.installed) return t('install.conflict6')
  return ''
}
const hasRuntimeRepairIssue = (type: GameType) => (type === 'tshock5' || type === 'tshock6') && !!gameInfo.value[type].runtimeHealth?.needsRepair
const isActionLocked = (type: GameType) => activeInstallCount.value > 0 && !installing.value[type] && !updating.value[type] && !repairing.value[type]
// TShock 5 and 6 share one directory, so a card that is not installed can still
// own files there: a verified TShock whose .NET runtime is missing, or a partial
// install. Removal is offered on the card the files belong to; files of unknown
// version go through the generic TShock uninstall. A directory that holds only
// data kept by a keep-data uninstall ('data-kept') or only the panel's own
// folders ('not-installed') is not a leftover and is never offered for removal.
const TSHOCK_LEFTOVER_STATES = ['runtime-missing', 'incomplete', 'unverified']
const getUninstalledTShockState = (type: GameType) =>
  (type === 'tshock5' || type === 'tshock6') && !gameInfo.value[type].installed ? gameInfo.value[type].installationState || '' : ''
const isTShockLeftover = (type: GameType) => TSHOCK_LEFTOVER_STATES.includes(getUninstalledTShockState(type))
const isTShockDataKept = (type: GameType) => getUninstalledTShockState(type) === 'data-kept'
// A verified TShock whose .NET runtime check timed out (dotnet did not answer
// in time) may well be fine: it is neither offered for removal nor for an
// install, which the backend refuses until the check answers.
const isTShockRuntimeCheckTimedOut = (type: GameType) => getUninstalledTShockState(type) === 'runtime-check-timeout'
const getTShockLeftoverUninstallType = (type: GameType) => {
  if (!isTShockLeftover(type)) return ''
  const detected = gameInfo.value[type].detectedVersion || 'unknown'
  if (`tshock${detected}` === type) return type
  return detected === 'unknown' ? 'tshock' : ''
}
const getUninstallName = (game: (typeof gameCards.value)[number]) => getTShockLeftoverUninstallType(game.key) === 'tshock' ? t('install.tshockLeftoverName') : game.title
const getCardNote = (game: (typeof gameCards.value)[number]) => {
  const conflict = getConflictText(game.key)
  if (conflict) return conflict
  if (installing.value[game.key] || updating.value[game.key] || repairing.value[game.key]) return progress.value[game.key]?.message || t('install.taskInProgress')
  if (hasRuntimeRepairIssue(game.key)) return game.info.runtimeHealth?.message || t('install.runtimeIssue')
  if (isActionLocked(game.key)) return t('install.waitForTask')
  // Leftovers of the other TShock major: the uninstall entry is on that card, so
  // this card says where it is instead of the generic "uninstall the leftovers".
  if (isTShockLeftover(game.key) && !getTShockLeftoverUninstallType(game.key)) {
    return t('install.tshockOtherMajorLeftover', { version: game.info.detectedVersion, name: game.title })
  }
  if ((isTShockLeftover(game.key) || isTShockDataKept(game.key)) && game.info.detectionMessage) return game.info.detectionMessage
  if (!game.info.installed && game.info.installationState === 'runtime-check-timeout' && game.info.detectionMessage) return game.info.detectionMessage
  if (game.key === 'vanilla' && !game.info.installed) {
    return selectedVanillaVersionCode.value ? t('install.vanillaInstallSelection', { version: selectedVanillaVersionLabel.value }) : game.installHint
  }
  if (game.key === 'tmodloader' && !game.info.installed) return `当前默认安装 ${selectedTModLoaderVersionLabel.value}。`
  if (!game.info.installed) return game.installHint
  if (game.key === 'vanilla' && !/^\d+(\.\d+){3}$/.test(game.info.installedVersion || '')) return t('install.vanillaInstalledVersionUnknown')
  if (game.info.updateAvailable) return game.info.installedVersion ? `当前版本 ${game.info.installedVersion}，可更新到 ${game.info.latestVersion || game.info.releaseVersion || game.info.version || '最新版'}。` : t('install.canOverlayUpdate')
  if (game.key === 'vanilla' && vanillaCatalogNote.value) return vanillaCatalogNote.value
  return t('install.upToDate')
}
const getCardNoteClass = (type: GameType) => {
  if (getConflictText(type)) return 'border border-destructive/30 bg-destructive/10 text-destructive dark:text-red-400 text-sm font-semibold'
  if (hasRuntimeRepairIssue(type) || isTShockLeftover(type) || isTShockRuntimeCheckTimedOut(type)) return 'bg-amber-500/10 text-amber-600 dark:text-amber-500'
  if (installing.value[type] || updating.value[type] || repairing.value[type] || isActionLocked(type) || (gameInfo.value[type].installed && gameInfo.value[type].updateAvailable)) return 'bg-primary/10 text-primary-foreground dark:text-primary'
  if (gameInfo.value[type].installed) return 'bg-green-500/10 text-green-600 dark:text-green-500'
  return 'bg-muted/50 text-muted-foreground'
}
const isInstallDisabled = (type: GameType) => Boolean(getConflictText(type) || isActionLocked(type) || (type === 'vanilla' && !selectedVanillaVersionCode.value) ||
  (isTShockRuntimeCheckTimedOut(type) && !hasRuntimeRepairIssue(type)))
const getInstallButtonText = (type: GameType, gameName: string) => getConflictText(type) ? t('install.uninstallConflict') : hasRuntimeRepairIssue(type) ? t('install.repairDotnetBtn') : isActionLocked(type) ? t('install.taskRunningBtn') : installing.value[type] ? t('install.installingBtn') : `安装 ${gameName}`
const getUpdateButtonText = (info: GameInstallInfo) => info.installedVersion ? `更新到 ${info.latestVersion || info.releaseVersion || info.version || '最新版'}` : t('install.overlayUpdate')
const getProgressTitle = (type: GameType) => progress.value[type]?.action === 'update' ? t('install.progressUpdate') : progress.value[type]?.action === 'repair' ? t('install.progressRepair') : t('install.progressInstall')
const isTShockRuntimeInstallStage = (type: GameType) => {
  const task = progress.value[type]
  return (type === 'tshock5' || type === 'tshock6') && task?.status === 'active' &&
    task.action === 'install' && task.percent >= 91 && task.percent < 94
}
const getRuntimeText = (game: (typeof gameCards.value)[number]) => game.key === 'vanilla' ? t('install.native') : game.info.requiresNet ? `.NET ${game.info.requiresNet}` : '-'
const getVersionText = (game: (typeof gameCards.value)[number]) => {
  if (game.key === 'vanilla') return game.info.installed ? game.info.installedVersion || '-' : selectedVanillaVersionCode.value ? selectedVanillaVersionLabel.value : '-'
  return game.info.releaseVersion || game.info.version || '-'
}
const getTerrariaText = (game: (typeof gameCards.value)[number]) => game.key === 'vanilla' ? getVersionText(game) : game.key === 'tmodloader' ? (selectedTModLoaderVersion.value?.terrariaVersion || game.info.terrariaVersion || '-') : (game.info.terrariaVersion || '-')
const getPublishedAtText = (game: (typeof gameCards.value)[number]) => {
  const dt = game.key === 'tmodloader' ? (selectedTModLoaderVersion.value?.publishedAt || game.info.publishedAt) : game.info.publishedAt
  if (!dt) return '-'
  const date = new Date(dt); return Number.isNaN(date.getTime()) ? dt : `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}
const formatPath = (path: string) => !path ? '-' : path.length <= 34 ? path : `${path.slice(0, 15)}...${path.slice(-14)}`

let ws: WebSocket | null = null
const wsConnected = ref(false)
let wsRetryCount = 0

const connectWebSocket = () => {
  if (wsRetryCount >= 3) return
  try {
    ws = new WebSocket(buildAuthenticatedWebSocketUrl('/api/ws'))
    ws.onopen = () => { wsConnected.value = true; wsRetryCount = 0 }
    ws.onmessage = (event) => {
      try {
        const data = JSON.parse(event.data)
        const gameType = data.gameType as GameType
        if (!gameType) return
        if (data.type === 'install_progress') { setTaskDisplayState(gameType, { installing: true, updating: false, repairing: false }, { percent: data.progress, status: 'active', message: data.message, action: 'install' }) }
        else if (data.type === 'install_complete') {
          setTaskDisplayState(gameType, { installing: true, updating: false, repairing: false }, { percent: 100, status: 'success', message: t('install.installComplete'), action: 'install' })
          setTimeout(async () => { clearTaskDisplayState(gameType); await loadGameInfo(); message.success(`${gameType} 安装成功`); await handlePluginModeAfterInstall(gameType) }, 1500)
        }
        else if (data.type === 'install_error') {
          setTaskDisplayState(gameType, { installing: true, updating: false, repairing: false }, { percent: progress.value[gameType]?.percent || 0, status: 'exception', message: data.message || t('install.installFailed'), action: 'install' })
          setTimeout(async () => { clearTaskDisplayState(gameType); await loadGameInfo(); message.error(data.message || t('install.installFailed')) }, 2000)
        }
        else if (data.type === 'update_progress') { setTaskDisplayState(gameType, { installing: false, updating: true, repairing: false }, { percent: data.progress, status: 'active', message: data.message, action: 'update' }) }
        else if (data.type === 'update_complete') {
          setTaskDisplayState(gameType, { installing: false, updating: true, repairing: false }, { percent: 100, status: 'success', message: t('install.updateComplete'), action: 'update' })
          setTimeout(async () => { clearTaskDisplayState(gameType); await loadGameInfo(); message.success(`${gameType} 更新成功`) }, 1500)
        }
        else if (data.type === 'update_error') {
          setTaskDisplayState(gameType, { installing: false, updating: true, repairing: false }, { percent: progress.value[gameType]?.percent || 0, status: 'exception', message: data.message || t('install.updateFailed'), action: 'update' })
          setTimeout(async () => { clearTaskDisplayState(gameType); await loadGameInfo(); message.error(data.message || t('install.updateFailed')) }, 2000)
        }
        else if (data.type === 'runtime_repair_progress') { setTaskDisplayState(gameType, { installing: false, updating: false, repairing: true }, { percent: data.progress, status: 'active', message: data.message, action: 'repair' }) }
        else if (data.type === 'runtime_repair_complete') {
          if (!data.continueInstall) {
            setTaskDisplayState(gameType, { installing: false, updating: false, repairing: true }, { percent: 100, status: 'success', message: data.message || t('install.repairComplete'), action: 'repair' })
            setTimeout(async () => { clearTaskDisplayState(gameType); await loadGameInfo(); message.success(data.message || t('install.repairSuccess')) }, 1500)
          } else message.success(data.message || t('install.repairContinueSuccess'))
        }
        else if (data.type === 'runtime_repair_error') {
          setTaskDisplayState(gameType, { installing: false, updating: false, repairing: true }, { percent: progress.value[gameType]?.percent || 0, status: 'exception', message: data.message || t('install.repairFailed'), action: 'repair' })
          setTimeout(async () => { clearTaskDisplayState(gameType); await loadGameInfo(); message.error(data.message || t('install.repairFailed')) }, 2000)
        }
      } catch (e) { console.error('WS Parse Error', e) }
    }
    ws.onclose = () => { wsConnected.value = false; if ((Object.values(installing.value).some(Boolean) || Object.values(updating.value).some(Boolean) || Object.values(repairing.value).some(Boolean)) && wsRetryCount < 3) { wsRetryCount++; setTimeout(connectWebSocket, 5000) } }
  } catch (e) { console.error('WS Error', e) }
}

onMounted(() => {
  loadGameInfo()
  connectWebSocket()
  if (route.query.focus === 'steamcmd') { nextTick(() => { steamcmdCardRef.value?.scrollIntoView?.({ behavior: 'smooth', block: 'center' }) }) }
})
onUnmounted(() => { if (ws) { ws.close(); ws = null } })
</script>
