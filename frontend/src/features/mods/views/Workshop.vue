<template>
  <div class="page-view">
    <PageHeader :title="t('workshop.title')" :description="t('workshop.subtitle')">
      <template #actions>
        <div class="hidden sm:flex items-center gap-2">
          <span class="text-sm font-medium text-muted-foreground">EN</span>
          <Switch v-model="langSwitch" @change="handleLangChange" />
          <span class="text-sm font-medium">中文</span>
        </div>
      </template>
    </PageHeader>

    <section class="surface-panel p-6">
      <div class="flex flex-col gap-4">
        <!-- 搜索和过滤 -->
        <div class="flex flex-col sm:flex-row gap-3">
          <div class="relative w-full sm:max-w-[300px]">
            <Search class="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <input 
              v-model="searchKeyword" 
              @keyup.enter="handleSearch" 
              type="text" 
              :placeholder="t('workshop.searchPlaceholder')" 
              class="flex h-9 w-full rounded-md border border-input bg-transparent px-9 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring" 
            />
          </div>
          <select 
            v-model="selectedType" 
            @change="handleSearch" 
            class="flex h-9 w-full sm:w-[160px] items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm shadow-sm ring-offset-background focus:outline-none focus:ring-1 focus:ring-ring"
          >
            <option value="all">{{ t('workshop.filterAll') }}</option>
            <option value="server">{{ t('workshop.filterServerOnly') }}</option>
            <option value="both">{{ t('workshop.filterBothOnly') }}</option>
          </select>
          <select 
            v-model="sortBy" 
            @change="handleSearch" 
            class="flex h-9 w-full sm:w-[160px] items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm shadow-sm ring-offset-background focus:outline-none focus:ring-1 focus:ring-ring"
          >
            <option value="trend_days">{{ t('workshop.sortTrend') }}</option>
            <option value="total_subscriptions">{{ t('workshop.sortSubscriptions') }}</option>
            <option value="playtime_stats">{{ t('workshop.sortPlaytime') }}</option>
          </select>
        </div>

        <!-- 按工坊 ID 安装（不依赖 Steam Web API Key） -->
        <div class="flex flex-col gap-2">
          <label for="workshop-id-input" class="text-sm font-medium">{{ t('workshop.installByIdLabel') }}</label>
          <div class="flex flex-col sm:flex-row gap-3">
            <input
              id="workshop-id-input"
              v-model="workshopIdInput"
              @keyup.enter="handleInstallByWorkshopId"
              type="text"
              inputmode="url"
              autocomplete="off"
              :placeholder="t('workshop.installByIdPlaceholder')"
              class="flex h-9 w-full sm:max-w-[420px] rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
            />
            <Button variant="outline" :disabled="workshopBlocked" @click="handleInstallByWorkshopId">
              <Download class="mr-2 h-4 w-4" />
              {{ t('workshop.installByIdButton') }}
            </Button>
          </div>
          <p v-if="workshopIdError" role="alert" class="text-sm text-destructive">{{ workshopIdError }}</p>
          <p v-else-if="directInstallStatusText" role="status" class="text-sm text-muted-foreground whitespace-pre-wrap break-words">{{ directInstallStatusText }}</p>
        </div>

        <!-- 模组类型说明 -->
        <div 
          v-if="modTypeFilter !== 'all' && showFilterInfo"
          class="mt-3 relative w-full rounded-lg border p-4 [&>svg~*]:pl-7 [&>svg+div]:translate-y-[-3px] [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-4 [&>svg]:text-foreground bg-primary/10 text-primary-foreground border-primary/20 dark:bg-primary/10 dark:text-primary dark:border-primary/20"
        >
          <Info class="h-4 w-4" />
          <h5 class="mb-1 font-medium leading-none tracking-tight">{{ t('workshop.tip') }}</h5>
          <div class="text-sm [&_p]:leading-relaxed">{{ getModTypeFilterMessage() }}</div>
          <button @click="showFilterInfo = false" class="absolute top-4 right-4 text-primary hover:text-primary/80">
            <X class="h-4 w-4" />
          </button>
        </div>
        
        <!-- 加载提示 -->
        <div 
          v-if="loading"
          class="relative w-full rounded-lg border p-4 [&>svg~*]:pl-7 [&>svg+div]:translate-y-[-3px] [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-4 [&>svg]:text-foreground bg-primary/10 text-primary-foreground border-primary/20 dark:bg-primary/10 dark:text-primary dark:border-primary/20"
        >
          <Loader2 class="h-4 w-4 animate-spin" />
          <div class="text-sm [&_p]:leading-relaxed">
            {{ t('workshop.loadingFromSteam') }}
            <span class="text-xs opacity-70 ml-1">{{ t('workshop.loadingFromSteamNote') }}</span>
          </div>
        </div>
        
        <div 
          v-if="workshopBlocked && workshopRequirementMessage"
          class="relative w-full rounded-lg border p-4 [&>svg~*]:pl-7 [&>svg+div]:translate-y-[-3px] [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-4 [&>svg]:text-foreground bg-amber-50/50 text-amber-800 border-amber-200 dark:bg-amber-900/20 dark:text-amber-300 dark:border-amber-800/30"
        >
          <AlertTriangle class="h-4 w-4 text-amber-500" />
          <h5 class="mb-1 font-medium leading-none tracking-tight">{{ t('workshop.warning') }}</h5>
          <div class="text-sm [&_p]:leading-relaxed">{{ workshopRequirementMessage }}</div>
        </div>

        <!-- 未配置 Steam Web API Key：在线搜索是可选功能，显示常驻说明（不是故障），不弹 toast -->
        <div
          v-if="!workshopBlocked && apiKeyNotice === 'missing'"
          role="status"
          class="relative w-full rounded-lg border p-4 [&>svg~*]:pl-7 [&>svg+div]:translate-y-[-3px] [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-4 [&>svg]:text-foreground bg-primary/10 text-primary-foreground border-primary/20 dark:bg-primary/10 dark:text-primary dark:border-primary/20"
        >
          <Info class="h-4 w-4" />
          <h5 class="mb-2 font-medium leading-snug tracking-tight">{{ t('workshop.apiKeyMissingTitle') }}</h5>
          <div class="text-sm space-y-2 [&_p]:leading-relaxed">
            <p>{{ t('workshop.apiKeyMissingAbout') }}</p>
            <ol class="list-decimal pl-4 space-y-1">
              <li>
                {{ t('workshop.apiKeyStepGet') }}
                <a :href="STEAM_API_KEY_DOC_URL" target="_blank" rel="noopener noreferrer" class="underline break-all">{{ STEAM_API_KEY_DOC_URL }}</a>
              </li>
              <li class="break-words">{{ t('workshop.apiKeyStepSet') }}</li>
              <li>{{ t('workshop.apiKeyStepRestart') }}</li>
            </ol>
            <p>{{ t('workshop.apiKeyMissingInstallById') }}</p>
          </div>
        </div>

        <!-- Steam 拒绝了已配置的 Steam Web API Key：常驻警告，不弹 toast -->
        <div
          v-if="!workshopBlocked && apiKeyNotice === 'invalid'"
          role="alert"
          class="relative w-full rounded-lg border p-4 [&>svg~*]:pl-7 [&>svg+div]:translate-y-[-3px] [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-4 [&>svg]:text-foreground bg-amber-50/50 text-amber-800 border-amber-200 dark:bg-amber-900/20 dark:text-amber-300 dark:border-amber-800/30"
        >
          <AlertTriangle class="h-4 w-4 text-amber-500" />
          <h5 class="mb-2 font-medium leading-snug tracking-tight">{{ t('workshop.apiKeyInvalidTitle') }}</h5>
          <div class="text-sm space-y-2 [&_p]:leading-relaxed">
            <ol class="list-decimal pl-4 space-y-1">
              <li>
                {{ t('workshop.apiKeyStepGet') }}
                <a :href="STEAM_API_KEY_DOC_URL" target="_blank" rel="noopener noreferrer" class="underline break-all">{{ STEAM_API_KEY_DOC_URL }}</a>
              </li>
              <li class="break-words">{{ t('workshop.apiKeyStepSet') }}</li>
              <li>{{ t('workshop.apiKeyStepRestart') }}</li>
            </ol>
            <p>{{ t('workshop.apiKeyInstallByIdHint') }}</p>
          </div>
        </div>

        <!-- Steam 暂时不可用时后端返回的缓存结果：明确标出，避免被当成最新结果 -->
        <div
          v-if="!workshopBlocked && !loading && staleResult"
          role="status"
          class="relative w-full rounded-lg border p-4 [&>svg~*]:pl-7 [&>svg+div]:translate-y-[-3px] [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-4 [&>svg]:text-foreground bg-amber-50/50 text-amber-800 border-amber-200 dark:bg-amber-900/20 dark:text-amber-300 dark:border-amber-800/30"
        >
          <AlertTriangle class="h-4 w-4 text-amber-500" />
          <div class="text-sm [&_p]:leading-relaxed">{{ staleResult.cachedAt ? t('workshop.staleResults', { time: formatCachedAt(staleResult.cachedAt) }) : t('workshop.staleResultsUnknownTime') }}</div>
        </div>
      </div>
    </section>
    
    <div v-if="statusError" class="surface-panel flex flex-wrap items-center justify-between gap-3 p-4 mb-6">
      <p :role="statusRetrying ? 'status' : 'alert'" class="text-sm text-amber-600 dark:text-amber-400">
        {{ t(statusRetrying ? 'install.steamcmdStatusRetrying' : 'install.steamcmdStatusRetryLimit') }}
      </p>
      <Button variant="outline" :disabled="statusLoading" @click="loadSteamCMDStatus">
        <RefreshCw class="mr-2 h-4 w-4" />
        {{ t('workshop.recheck') }}
      </Button>
    </div>

    <div v-if="workshopBlocked" class="surface-panel p-6 mb-6 border-red-500/20">
      <div class="text-center py-12">
        <AlertTriangle class="mx-auto h-12 w-12 text-amber-500 mb-4" />
        <h2 class="text-xl font-bold mb-2">{{ t('workshop.workshopUnavailable') }}</h2>
        <p class="text-muted-foreground mb-6">{{ t('workshop.workshopUnavailableDesc') }}</p>
        <p v-if="installingSteamCMD" role="status" class="mb-4 text-sm text-muted-foreground">
          {{ setup?.stepName || t('install.preparing') }}
          <span v-if="setup?.total" class="ml-1 font-mono">{{ setup.step }}/{{ setup.total }}</span>
        </p>
        <p v-if="setupError" role="alert" class="mb-4 whitespace-pre-wrap break-words text-sm text-destructive">{{ setupError }}</p>
        <div class="flex flex-wrap justify-center gap-3">
          <Button @click="handleGoInstallPage">
            <Wrench class="mr-2 h-4 w-4" />
            {{ t('workshop.goToInstall') }}
          </Button>
          <Button v-if="statusKnown" variant="outline" :disabled="!canStartSteamCMDSetup" @click="startSteamCMDSetup">
            <Loader2 v-if="installingSteamCMD" class="mr-2 h-4 w-4 animate-spin" />
            <Download v-else class="mr-2 h-4 w-4" />
            {{ installingSteamCMD ? t('install.installingSteamcmd') : t(dependenciesOnlySetup ? 'install.installSteamcmdDeps' : 'install.installSteamcmd') }}
          </Button>
          <Button v-if="!statusError" variant="outline" :disabled="statusLoading" @click="loadSteamCMDStatus">
            <RefreshCw class="mr-2 h-4 w-4" />
            {{ t('workshop.recheck') }}
          </Button>
        </div>
      </div>
    </div>
    
    <!-- 模组列表 -->
    <div v-else-if="loading" class="text-center py-20">
      <div class="py-20 flex justify-center"><Loader2 class="h-8 w-8 animate-spin text-primary" /></div>
      <p class="mt-4 text-muted-foreground">{{ t('workshop.loadingPlease') }}</p>
    </div>
    
    <div v-else-if="mods.length === 0" class="py-20 text-center">
      <p class="text-muted-foreground mb-4">{{ paginationVisible ? t('workshop.noModsOnPage') : t('workshop.noModData') }}</p>
      <Button v-if="!paginationVisible" @click="handleSearch">
        <RefreshCw class="mr-2 h-4 w-4" />
        {{ t('workshop.retrySearch') }}
      </Button>
    </div>
    
    <!-- 模组卡片列表 -->
    <div v-else>
      <!-- 桌面端网格 -->
      <div class="hidden md:grid md:grid-cols-2 lg:grid-cols-3 gap-4 sm:gap-6">
        <Card
          v-for="mod in mods"
          :key="mod.publishedfileid || mod.id"
          class="bg-card/40 backdrop-blur-md shadow-sm hover:bg-card transition-colors overflow-hidden flex flex-col"
        >
          <CardContent class="p-4 flex-1 flex flex-col">
            <div class="space-y-3 flex-1 flex flex-col">
              <!-- 模组图片 -->
              <div class="aspect-video bg-muted rounded-lg overflow-hidden shrink-0">
                <img
                  :src="getPreviewUrl(mod)"
                  :alt="mod.title"
                  class="w-full h-full object-cover"
                  :class="{ 'object-contain p-12': !mod.preview_url && !mod.previewUrl }"
                  @error="handleImageError"
                />
              </div>
              <!-- 模组信息 -->
              <div class="space-y-2 flex-1">
                <h4 class="font-semibold text-base line-clamp-2" :title="mod.title">
                  {{ mod.title }}
                </h4>
                <div class="flex flex-wrap gap-2 mb-3">
                  <!-- 模组类型标签 -->
                  <Badge v-if="mod.mod_type === 'server'" class="bg-cyan-500/10 text-cyan-500 border-cyan-500/20">{{ t('workshop.serverOnly') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'both'" class="bg-[#99CCCC]/15 text-[#6699AA] border-[#99CCCC]/25">{{ t('workshop.bothSides') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'client' && mod.mod_side_guessed === true" :title="t('workshop.clientOnlyGuessedHint')" class="border-dashed bg-orange-500/5 text-orange-500 border-orange-500/40">{{ t('workshop.clientOnlyGuessed') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'client'" class="bg-orange-500/10 text-orange-500 border-orange-500/20">{{ t('workshop.clientOnly') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'nosync'" variant="outline">{{ t('workshop.noSync') }}</Badge>
                  <Badge v-else variant="secondary">{{ t('workshop.unknown') }}</Badge>
                  
                  <Badge variant="outline" class="text-primary border-primary/20">{{ mod.tmodloader_version }}</Badge>
                  
                  <Badge variant="outline" class="text-muted-foreground bg-muted/30">
                    <Eye class="w-3 h-3 mr-1 inline" /> {{ formatNumber(mod.views) }} {{ t('workshop.views') }}
                  </Badge>
                </div>
                <div class="flex items-center gap-2 text-xs text-muted-foreground">
                  <span class="inline-flex items-center gap-1">
                    <ThumbsUp class="w-3 h-3" />
                    {{ mod.votes_up || mod.votesUp || 0 }}
                  </span>
                  <span class="inline-flex items-center gap-1">
                    <ThumbsDown class="w-3 h-3" />
                    {{ mod.votes_down || mod.votesDown || 0 }}
                  </span>
                  <span class="text-muted-foreground">{{ t('workshop.score') }}: {{ formatScore(mod.score || 0) }}%</span>
                </div>
                <p class="text-sm text-muted-foreground line-clamp-3 mt-2">
                  {{ mod.description || t('workshop.noDescription') }}
                </p>
              </div>
              <!-- 操作按钮 -->
              <div class="flex flex-col gap-2 pt-4 border-t mt-auto shrink-0">
                <Button
                  :variant="getButtonVariant(mod)"
                  class="w-full"
                  :disabled="isButtonDisabled(mod)"
                  :loading="downloadingMods.has(String(mod.publishedfileid || mod.id))"
                  @click="handleDownloadMod(mod)"
                >
                  <CheckCircle v-if="installedMods.has(String(mod.publishedfileid || mod.id))" class="w-4 h-4 mr-2" />
                  <Download v-else-if="!downloadingMods.has(String(mod.publishedfileid || mod.id))" class="w-4 h-4 mr-2" />
                  {{ getButtonText(mod) }}
                </Button>
                
                <div
                  v-if="getDownloadState(mod)"
                  class="rounded-lg border border-primary/20 bg-primary/10 px-3 py-2 dark:border-primary/20 dark:bg-primary/10"
                >
                  <div class="mb-1 flex items-start justify-between gap-2 text-xs text-primary-foreground dark:text-primary">
                    <span class="pr-2 whitespace-pre-wrap break-words leading-5">{{ getDownloadState(mod)?.message }}</span>
                    <span class="font-mono">{{ getProgressLabel(getDownloadState(mod)) }}</span>
                  </div>
                  
                  <div v-if="isIndeterminateState(getDownloadState(mod))" class="workshop-indeterminate-bar">
                    <div class="workshop-indeterminate-bar__inner"></div>
                  </div>
                  <div v-else class="h-1.5 w-full bg-primary/15 dark:bg-primary/20 rounded-full overflow-hidden">
                    <div 
                      class="h-full rounded-full transition-all duration-300"
                      :class="getDownloadState(mod)?.status === 'failed' ? 'bg-red-500' : 'bg-primary'"
                      :style="{ width: `${getDownloadState(mod)?.progress || 0}%` }"
                    ></div>
                  </div>
                </div>
                
                <Button variant="outline" class="w-full" @click="handleOpenInSteam(mod)">
                  <Globe class="w-4 h-4 mr-2" /> {{ t('workshop.viewInSteam') }}
                </Button>
              </div>
            </div>
          </CardContent>
        </Card>
      </div>
      
      <!-- 移动端卡片 -->
      <div class="md:hidden space-y-4">
        <Card
          v-for="mod in mods"
          :key="mod.publishedfileid || mod.id"
          class="bg-card/40 backdrop-blur-md shadow-sm"
        >
          <CardContent class="p-3">
            <div class="space-y-3">
              <!-- 模组图片（移动端更小） -->
              <div class="aspect-video bg-muted rounded-lg overflow-hidden">
                <img
                  :src="getPreviewUrl(mod)"
                  :alt="mod.title"
                  class="w-full h-full object-cover"
                  :class="{ 'object-contain p-12': !mod.preview_url && !mod.previewUrl }"
                  @error="handleImageError"
                />
              </div>
              <!-- 模组信息 -->
              <div class="space-y-2">
                <h4 class="font-semibold text-base line-clamp-2" :title="mod.title">
                  {{ mod.title }}
                </h4>
                <div class="flex flex-wrap gap-2 mb-3">
                  <!-- 模组类型标签（与桌面端相同：默认的“全部”筛选也会列出仅客户端模组） -->
                  <Badge v-if="mod.mod_type === 'server'" class="bg-cyan-500/10 text-cyan-500 border-cyan-500/20 text-xs">{{ t('workshop.serverOnly') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'both'" class="bg-[#99CCCC]/15 text-[#6699AA] border-[#99CCCC]/25 text-xs">{{ t('workshop.bothSides') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'client' && mod.mod_side_guessed === true" :title="t('workshop.clientOnlyGuessedHint')" class="border-dashed bg-orange-500/5 text-orange-500 border-orange-500/40 text-xs">{{ t('workshop.clientOnlyGuessed') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'client'" class="bg-orange-500/10 text-orange-500 border-orange-500/20 text-xs">{{ t('workshop.clientOnly') }}</Badge>
                  <Badge v-else-if="mod.mod_type === 'nosync'" variant="outline" class="text-xs">{{ t('workshop.noSync') }}</Badge>
                  <Badge v-else variant="secondary" class="text-xs">{{ t('workshop.unknown') }}</Badge>
                  <Badge variant="outline" class="text-primary border-primary/20 text-xs">{{ mod.tmodloader_version }}</Badge>
                  <Badge variant="outline" class="text-xs">{{ mod.version }}</Badge>
                  <span class="text-xs text-muted-foreground">
                    <span class="inline-flex items-center gap-1">
                      <ThumbsUp class="w-3 h-3" />
                      {{ mod.votes_up || mod.votesUp || 0 }}
                    </span>
                    <span class="mx-1 text-muted-foreground/60">/</span>
                    <span class="inline-flex items-center gap-1">
                      <ThumbsDown class="w-3 h-3" />
                      {{ mod.votes_down || mod.votesDown || 0 }}
                    </span>
                  </span>
                </div>
                <p class="text-sm text-muted-foreground line-clamp-2">
                  {{ mod.description || t('workshop.noDescription') }}
                </p>
              </div>
              <!-- 操作按钮 -->
              <div class="flex flex-col gap-2 pt-2 border-t">
                <Button
                  :variant="getButtonVariant(mod)"
                  class="w-full"
                  :disabled="isButtonDisabled(mod)"
                  :loading="downloadingMods.has(String(mod.publishedfileid || mod.id))"
                  @click="handleDownloadMod(mod)"
                >
                  <CheckCircle v-if="installedMods.has(String(mod.publishedfileid || mod.id))" class="w-4 h-4 mr-2" />
                  <Download v-else-if="!downloadingMods.has(String(mod.publishedfileid || mod.id))" class="w-4 h-4 mr-2" />
                  {{ getButtonText(mod) }}
                </Button>
                
                <div
                  v-if="getDownloadState(mod)"
                  class="rounded-lg border border-primary/20 bg-primary/10 px-3 py-2 dark:border-primary/20 dark:bg-primary/10"
                >
                  <div class="mb-1 flex items-start justify-between gap-2 text-xs text-primary-foreground dark:text-primary">
                    <span class="pr-2 whitespace-pre-wrap break-words leading-5">{{ getDownloadState(mod)?.message }}</span>
                    <span class="font-mono">{{ getProgressLabel(getDownloadState(mod)) }}</span>
                  </div>
                  <div v-if="isIndeterminateState(getDownloadState(mod))" class="workshop-indeterminate-bar">
                    <div class="workshop-indeterminate-bar__inner"></div>
                  </div>
                  <div v-else class="h-1.5 w-full bg-primary/15 dark:bg-primary/20 rounded-full overflow-hidden">
                    <div 
                      class="h-full rounded-full transition-all duration-300"
                      :class="getDownloadState(mod)?.status === 'failed' ? 'bg-red-500' : 'bg-primary'"
                      :style="{ width: `${getDownloadState(mod)?.progress || 0}%` }"
                    ></div>
                  </div>
                </div>
                
                <Button variant="outline" class="w-full" @click="handleOpenInSteam(mod)">
                  <Globe class="w-4 h-4 mr-2" /> {{ t('workshop.viewInSteamMobile') }}
                </Button>
              </div>
            </div>
          </CardContent>
        </Card>
      </div>
    </div>
    
    <!-- 分页 -->
    <div v-if="paginationVisible" class="surface-panel p-6 mb-6">
      <div class="flex flex-col sm:flex-row items-center justify-between gap-4">
        <div class="text-sm text-muted-foreground">
          {{ t('workshop.totalMods', { n: totalMods }) }}
        </div>
        <div class="flex items-center justify-center mt-0 space-x-2">
          <Button variant="outline" size="sm" :disabled="currentPage <= 1" @click="handlePageChange(currentPage - 1)">{{ t('workshop.prevPage') }}</Button>
          <span class="text-sm text-muted-foreground">{{ t('workshop.pageInfo', { current: currentPage, total: Math.ceil(totalMods / pageSize) }) }}</span>
          <Button variant="outline" size="sm" :disabled="currentPage >= Math.ceil(totalMods / pageSize)" @click="handlePageChange(currentPage + 1)">{{ t('workshop.nextPage') }}</Button>
        </div>
      </div>
      <!-- 分页提示 -->
      <div class="mt-4 relative w-full rounded-lg border p-4 [&>svg~*]:pl-7 [&>svg+div]:translate-y-[-3px] [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-4 [&>svg]:text-foreground bg-primary/10 text-primary-foreground border-primary/20 dark:bg-primary/10 dark:text-primary dark:border-primary/20">
        <Info class="h-4 w-4" />
        <div class="text-sm [&_p]:leading-relaxed">{{ t('workshop.pageSizeNote') }}</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { ref, watch, onUnmounted, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Search, Loader2, RefreshCw, AlertTriangle, Wrench, Download, CheckCircle, Globe, Info, X, Eye, ThumbsUp, ThumbsDown } from 'lucide-vue-next'

import Card from '@/components/ui/card/Card.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Switch from '@/components/ui/switch/Switch.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'



import { queryMods, getDownloadingMods } from '@/api/workshop'
import { downloadMod, getModsLibrary } from '@/api/modConfig'
import { useSteamCMDSetup } from '@/shared/composables/useSteamCMDSetup'
import {
  classifyWorkshopSearchError,
  createLatestRequestTracker,
  filterWorkshopModsByType,
  parseWorkshopIdInput,
  resolveDirectInstallStatus,
  showWorkshopPagination,
  STEAM_API_KEY_DOC_URL,
  workshopFailureToast,
  workshopStaleResult,
  type SteamApiKeyNotice,
  type WorkshopStaleResult
} from '@/features/mods/workshopSearch'

interface ModDownloadState {
  id: string
  pluginName: string
  status: 'downloading' | 'installing' | 'completed' | 'failed' | string
  progress: number
  message: string
  startTime?: string
}

const { t, locale } = useI18n()
const router = useRouter()

const lang = ref('zh')
const langSwitch = ref(true)
const handleLangChange = (checked: boolean) => {
  lang.value = checked ? 'zh' : 'en'
}
const searchKeyword = ref('')
const sortBy = ref('trend_days')
const selectedType = ref('all')
const modTypeFilter = ref('all')
const currentPage = ref(1)
const pageSize = ref(10)
const totalMods = ref(0)
const loading = ref(false)
const mods = ref<any[]>([])
const paginationVisible = computed(() => showWorkshopPagination(loading.value, totalMods.value))
const downloadingMods = ref(new Set<string>())
const installedMods = ref(new Set<string>())
const downloadStates = ref<Record<string, ModDownloadState>>({})
const showFilterInfo = ref(true)
const apiKeyNotice = ref<SteamApiKeyNotice | null>(null)
// Set when the shown results are cached ones served while Steam is unreachable.
const staleResult = ref<WorkshopStaleResult | null>(null)
const searchRequests = createLatestRequestTracker()
const workshopIdInput = ref('')
const workshopIdError = ref('')
const directInstallId = ref('')
const shownFailedMessages = new Map<string, string>()
let installedModsRequestInFlight = false
let downloadingModsRequestInFlight = false

const { steamcmdStatus, statusLoading, statusKnown, statusError, statusRetrying, steamcmdReady, setup, setupError,
  installingSteamCMD, canStartSteamCMDSetup, dependenciesOnlySetup, loadSteamCMDStatus, startSteamCMDSetup } = useSteamCMDSetup()
const workshopBlocked = computed(() => !steamcmdReady.value)

const workshopRequirementMessage = computed(() => {
  if (!statusKnown.value || installingSteamCMD.value) return ''
  if (!steamcmdStatus.value.depsInstalled) {
    return t('workshop.missingDepsMsg')
  }
  if (!steamcmdStatus.value.installed) {
    return steamcmdStatus.value.detail || t('workshop.noSteamcmdMsg')
  }
  return ''
})

const getModId = (mod: any) => String(mod.publishedfileid || mod.id)

const handleGoInstallPage = () => {
  router.push('/install?focus=steamcmd')
}

const loadMods = async () => {
  // Every search replaces the one still in flight: only the latest request
  // may set the results, the error UI or the loading state.
  const request = searchRequests.begin()
  if (workshopBlocked.value) {
    mods.value = []
    totalMods.value = 0
    staleResult.value = null
    loading.value = false
    return
  }

  loading.value = true
  try {
    const res = await queryMods({
      page: currentPage.value,
      pageSize: pageSize.value,
      searchText: searchKeyword.value,
      sortBy: sortBy.value,
      signal: request.signal
    })
    if (!request.isLatest()) return
    if (res.data) {
      const allMods = filterWorkshopModsByType<any>(res.data.items || res.data, selectedType.value)
      mods.value = allMods
      totalMods.value = res.data.total || allMods.length
      modTypeFilter.value = selectedType.value
    }
    staleResult.value = workshopStaleResult(res.data)
    apiKeyNotice.value = null
  } catch (error: unknown) {
    if (!request.isLatest()) return
    const failure = classifyWorkshopSearchError(error, {
      fallback: t('workshop.loadModsFailed'),
      network: t('workshop.networkError')
    })
    apiKeyNotice.value = failure.keyNotice
    if (failure.toastMessage) {
      message.error(failure.toastMessage)
    }
    mods.value = []
    totalMods.value = 0
    staleResult.value = null
  } finally {
    if (request.isLatest()) {
      loading.value = false
    }
  }
}

const loadInstalledMods = async () => {
  if (workshopBlocked.value || installedModsRequestInFlight) {
    installedMods.value = new Set()
    return
  }

  installedModsRequestInFlight = true
  try {
    const res = await getModsLibrary()
    if (res.data) {
      installedMods.value = new Set(res.data.map((m: any) => String(m.workshopId || m.id)))
    }
  } catch (error) {
    console.error('加载已安装模组失败:', error)
  } finally {
    installedModsRequestInFlight = false
  }
}

const loadDownloadingMods = async () => {
  if (workshopBlocked.value || downloadingModsRequestInFlight) {
    downloadingMods.value = new Set()
    downloadStates.value = {}
    stopRefreshTimer()
    return
  }

  downloadingModsRequestInFlight = true
  try {
    const res = await getDownloadingMods()
    if (res.data) {
      const items = Array.isArray(res.data.items) ? res.data.items : []
      const nextStates: Record<string, ModDownloadState> = {}
      const activeDownloading = new Set<string>()

      for (const item of items) {
        if (!item?.id) continue
        nextStates[item.id] = {
          id: item.id,
          pluginName: item.pluginName || '',
          status: item.status || 'downloading',
          progress: Number(item.progress || 0),
          message: item.message || t('workshop.downloading'),
          startTime: item.startTime
        }

        if (item.status === 'downloading' || item.status === 'installing') {
          activeDownloading.add(item.id)
        }

        if (item.status === 'failed') {
          const failedMessage = item.message || t('workshop.modDownloadFailed')
          if (shownFailedMessages.get(item.id) !== failedMessage) {
            shownFailedMessages.set(item.id, failedMessage)
            message.error(failedMessage)
          }
        }
      }

      downloadStates.value = nextStates
      downloadingMods.value = activeDownloading
      if (activeDownloading.size > 0) {
        startRefreshTimer()
      } else {
        stopRefreshTimer()
      }
    }
  } catch (error) {
    console.error('加载下载状态失败:', error)
  } finally {
    downloadingModsRequestInFlight = false
  }
}

const handleSearch = () => {
  if (workshopBlocked.value) return
  currentPage.value = 1
  loadMods()
}

const handlePageChange = (page: number) => {
  if (workshopBlocked.value) return
  currentPage.value = page
  loadMods()
}

const handleDownloadMod = async (mod: any) => {
  if (workshopBlocked.value) {
    message.warning(workshopRequirementMessage.value || t('workshop.installComponents'))
    return
  }
  const modId = String(mod.publishedfileid || mod.id)
  if (installedMods.value.has(modId)) {
    message.info(t('workshop.modAlreadyInstalled'))
    return
  }
  if (downloadingMods.value.has(modId)) {
    message.info(t('workshop.modDownloading'))
    return
  }
  if (mod.mod_type === 'unknown') {
    if (await confirmDialog({ description: t('workshop.confirmUnknownMod', { title: mod.title }) })) {
      await performDownload(mod, modId)
    }
    return
  }
  // tModLoader does not load client-side mods on a dedicated server, so say so
  // before such a mod is put into the server's mod library. The backend sets
  // mod_side_guessed when the side was inferred from topic tags ("UI", "Cosmetic")
  // instead of declared by the mod; that is only stated as a possibility.
  if (mod.mod_type === 'client') {
    const confirmKey = mod.mod_side_guessed === true ? 'workshop.confirmGuessedClientOnlyMod' : 'workshop.confirmClientOnlyMod'
    if (await confirmDialog({ description: t(confirmKey, { title: mod.title }) })) {
      await performDownload(mod, modId)
    }
    return
  }
  if (await confirmDialog({ description: t('workshop.confirmDownload', { title: mod.title }) })) {
    await performDownload(mod, modId)
  }
}

const performDownload = async (mod: any, modId: string) => {
  try {
    downloadingMods.value.add(modId)
    downloadStates.value = {
      ...downloadStates.value,
      [modId]: {
        id: modId,
        pluginName: mod.title,
        status: 'downloading',
        progress: 0,
        message: t('workshop.prepareDownload')
      }
    }
    ensureRefreshTimer()
    await downloadMod({
      workshopId: modId,
      title: mod.title,
      previewUrl: mod.preview_url || mod.previewUrl,
      description: mod.description,
      author: mod.author
    })
    message.success(t('workshop.downloadStarted'))
    await loadDownloadingMods()
    await loadInstalledMods()
    return true
  } catch (error: unknown) {
    // downloadMod suppresses the interceptor toast, so this is the only one.
    const toastMessage = workshopFailureToast(error, {
      fallback: t('workshop.downloadFailed'),
      network: t('workshop.networkError')
    })
    if (toastMessage) {
      message.error(toastMessage)
    }
    downloadingMods.value.delete(modId)
    return false
  }
}

// 按工坊 ID 安装：复用 POST /api/mods（SteamCMD 匿名下载，不需要 Steam Web API Key）
const handleInstallByWorkshopId = async () => {
  const id = parseWorkshopIdInput(workshopIdInput.value)
  if (!id) {
    workshopIdError.value = t('workshop.installByIdInvalid')
    return
  }
  workshopIdError.value = ''
  if (workshopBlocked.value) {
    message.warning(workshopRequirementMessage.value || t('workshop.installComponents'))
    return
  }
  if (installedMods.value.has(id)) {
    message.info(t('workshop.modAlreadyInstalled'))
    return
  }
  if (downloadingMods.value.has(id)) {
    message.info(t('workshop.modDownloading'))
    return
  }
  if (!(await confirmDialog({ description: t('workshop.confirmInstallById', { id }) }))) {
    return
  }
  const submitted = workshopIdInput.value
  directInstallId.value = id
  const started = await performDownload({ publishedfileid: id, title: id }, id)
  // 失败时保留输入，方便直接重试；用户在请求期间输入了新内容时也不清空。
  if (started && workshopIdInput.value === submitted) {
    workshopIdInput.value = ''
  }
}

const handleOpenInSteam = (mod: any) => {
  const modId = mod.publishedfileid || mod.id
  const url = `https://steamcommunity.com/sharedfiles/filedetails/?id=${modId}`
  window.open(url, '_blank')
}

const previewFallback = '/terraria-logo.png'

const getPreviewUrl = (mod: any) => mod.preview_url || mod.previewUrl || previewFallback

const handleImageError = (e: Event) => {
  const target = e.target as HTMLImageElement
  if (target.dataset.fallback === 'true') return
  target.dataset.fallback = 'true'
  target.classList.add('object-contain', 'p-12')
  target.src = previewFallback
}

const formatNumber = (num: number) => {
  if (!num) return '0'
  if (num >= 1000000) return (num / 1000000).toFixed(1) + 'M'
  if (num >= 1000) return (num / 1000).toFixed(1) + 'K'
  return num.toString()
}

const formatScore = (score: number) => {
  return Math.round(score * 100)
}

const formatCachedAt = (date: Date) => date.toLocaleString(locale.value, { hour12: false })

const getModTypeFilterMessage = () => {
  const messages = {
    server: t('workshop.filterServerMsg'),
    both: t('workshop.filterBothMsg')
  }
  return messages[modTypeFilter.value as keyof typeof messages] || ''
}

const getButtonVariant = (mod: any) => {
  const modId = getModId(mod)
  if (installedMods.value.has(modId)) return 'outline'
  if (downloadingMods.value.has(modId)) return 'default'
  return 'default'
}

const getButtonText = (mod: any) => {
  const modId = getModId(mod)
  if (installedMods.value.has(modId)) return t('workshop.installed')
  if (downloadingMods.value.has(modId)) {
    const state = downloadStates.value[modId]
    if (isIndeterminateState(state)) {
      return t('workshop.processing')
    }
    if (state?.progress > 0) {
      return `${state.progress}% 下载中`
    }
    return t('workshop.downloadingBtn')
  }
  return t('workshop.downloadMod')
}

const isButtonDisabled = (mod: any) => {
  const modId = getModId(mod)
  return installedMods.value.has(modId)
}

const getDownloadState = (mod: any) => {
  const modId = getModId(mod)
  const state = downloadStates.value[modId]
  if (!state) return null
  if (state.status === 'completed' && installedMods.value.has(modId)) {
    return null
  }
  return state
}

const isIndeterminateState = (state?: ModDownloadState | null) => {
  if (!state) return false
  if (state.status === 'failed' || state.status === 'completed') return false

  const message = state.message || ''
  const hasRealPercent = /\d{1,3}%/.test(message)
  return !hasRealPercent && state.progress <= 10
}

const getProgressLabel = (state?: ModDownloadState | null) => {
  if (!state) return '0%'
  if (isIndeterminateState(state)) return t('workshop.processingLabel')
  return `${state.progress ?? 0}%`
}

const directInstallStatusText = computed(() => {
  const status = resolveDirectInstallStatus(directInstallId.value, installedMods.value, downloadStates.value)
  if (status.kind === 'installed') {
    return t('workshop.installByIdDone', { id: status.id })
  }
  if (status.kind === 'progress') {
    return `${status.id}: ${status.state.message} (${getProgressLabel(status.state)})`
  }
  return ''
})

let refreshTimer: any = null
const startRefreshTimer = () => {
  if (refreshTimer) {
    return
  }
  refreshTimer = setInterval(() => {
    if (document.hidden) {
      return
    }

    void loadDownloadingMods()
    void loadInstalledMods()
  }, 1500) 
}

const stopRefreshTimer = () => {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
}

const ensureRefreshTimer = () => {
  if (!workshopBlocked.value && downloadingMods.value.size > 0) {
    startRefreshTimer()
  }
}

watch(steamcmdReady, async (ready) => {
  if (!ready) {
    stopRefreshTimer()
    return
  }
  await Promise.all([loadMods(), loadInstalledMods(), loadDownloadingMods()])
  ensureRefreshTimer()
})

onUnmounted(() => {
  stopRefreshTimer()
  searchRequests.cancel()
})
</script>

<style scoped>
.workshop-indeterminate-bar {
  position: relative;
  height: 6px;
  overflow: hidden;
  border-radius: 9999px;
  background: rgba(153, 204, 255, 0.2);
  margin-top: 4px;
}

.workshop-indeterminate-bar__inner {
  position: absolute;
  inset: 0 auto 0 -35%;
  width: 35%;
  border-radius: 9999px;
  background: linear-gradient(90deg, rgba(153, 204, 255, 0.15) 0%, rgba(153, 204, 255, 0.9) 55%, rgba(153, 204, 255, 0.5) 100%);
  animation: workshop-indeterminate-slide 1.2s ease-in-out infinite;
}

@keyframes workshop-indeterminate-slide {
  0% {
    left: -35%;
  }
  100% {
    left: 100%;
  }
}
</style>
