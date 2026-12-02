<template>
  <div class="page-view pb-8">
    <PageHeader :title="t('pluginServer.cfgTitle')" :description="t('pluginServer.cfgDesc')">
      <template #actions>
        <Badge :variant="statusToneVariant">{{ setupStepLabel }}</Badge>
        <Badge variant="outline">TShock <span class="font-mono ml-1">{{ versionLabel }}</span></Badge>
        <Badge variant="outline">{{ t('pluginServer.cfgConfigFile') }} <span class="font-mono ml-1">{{ bootstrapStatus?.configExists ? t('pluginServer.cfgGenerated') : t('pluginServer.cfgNotGenerated') }}</span></Badge>
        <Badge variant="outline">SSC <span class="font-mono ml-1">{{ sscExists ? t('pluginServer.cfgDetected') : t('pluginServer.cfgNotDetected') }}</span></Badge>
        <Badge variant="outline">{{ t('pluginServer.cfgDatabase') }} <span class="font-mono ml-1">{{ bootstrapStatus?.dbExists ? t('pluginServer.cfgGenerated') : t('pluginServer.cfgNotGenerated') }}</span></Badge>
      </template>
    </PageHeader>

    <!-- TShock 6.x Warning -->
    <div v-if="normalizedTShockVersion === '6'" class="bg-amber-500/10 border border-amber-500/20 text-amber-600 dark:text-amber-400 p-4 rounded-lg flex gap-3">
      <AlertTriangle class="w-5 h-5 shrink-0" />
      <div>
        <h3 class="font-medium text-sm">{{ t('pluginServer.tshock6Warning') }}</h3>
        <p class="text-sm opacity-90 mt-1">{{ t('pluginServer.tshock6WarningDesc') }}</p>
      </div>
    </div>

    <!-- Setup Guide / Quick Actions Grid -->
    <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
      <Card class="bg-card/40 backdrop-blur-md border-primary/20">
        <CardContent class="p-5">
          <div class="text-xs font-semibold uppercase text-muted-foreground mb-1">{{ t('pluginServer.cfgWhatToChange') }}</div>
          <h2 class="text-lg font-bold flex items-center gap-2 mb-2">
            <Server class="w-5 h-5 text-primary" />
            {{ t('pluginServer.cfgStartAndWorld') }}
          </h2>
          <p class="text-xs text-muted-foreground">{{ t('pluginServer.cfgStartAndWorldDesc') }}</p>
        </CardContent>
      </Card>

      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <div class="text-xs font-semibold uppercase text-muted-foreground mb-1">{{ t('pluginServer.cfgAlsoHandles') }}</div>
          <h2 class="text-lg font-bold flex items-center gap-2 mb-2">
            <Settings2 class="w-5 h-5 text-muted-foreground" />
            {{ t('pluginServer.cfgTshockCoreSSC') }}
          </h2>
          <p class="text-xs text-muted-foreground">{{ t('pluginServer.cfgCoreSSCDesc') }}</p>
        </CardContent>
      </Card>

      <Card class="bg-card/40 backdrop-blur-md border-primary/20">
        <CardContent class="p-5 flex flex-col h-full">
          <div class="text-xs font-semibold uppercase text-muted-foreground mb-1">{{ t('pluginServer.cfgIfPluginBehavior') }}</div>
          <h2 class="text-lg font-bold flex items-center gap-2 mb-2">
            <FileCode class="w-5 h-5 text-primary" />
            {{ t('pluginServer.cfgGoPluginConfig') }}
          </h2>
          <p class="text-xs text-muted-foreground mb-4">{{ t('pluginServer.cfgPluginConfigDesc') }}</p>
          <div class="mt-auto">
            <Button variant="secondary" size="sm" class="w-full text-primary hover:text-primary-foreground/80" @click="router.push('/plugin-config')">
              {{ t('pluginServer.cfgOpenPluginConfig') }}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>

    <!-- Task Panel -->
    <div class="bg-card/40 backdrop-blur-md rounded-lg border border-border p-6 shadow-sm">
      <div class="flex flex-col sm:flex-row sm:items-start justify-between gap-4 mb-6">
        <div>
          <div class="text-xs font-bold tracking-widest uppercase text-muted-foreground mb-1">Current Task</div>
          <h2 class="text-xl font-bold text-foreground">{{ currentTask.title }}</h2>
          <p class="text-sm text-muted-foreground mt-1">{{ currentTask.description }}</p>
        </div>
        <Button variant="outline" :loading="statusLoading" @click="refreshBootstrapStatus(true)" class="shrink-0">
          <RefreshCw class="w-4 h-4 mr-2" />
          {{ t('pluginServer.cfgRecheck') }}
        </Button>
      </div>

      <div>
        <template v-if="currentTask.kind === 'binding'">
          <div class="bg-primary/10 border border-primary/20 rounded-xl p-6">
            <div class="mb-4">
              <span class="text-xs font-semibold text-primary uppercase tracking-wider">Setup Token</span>
              <h3 class="text-lg font-bold text-primary-foreground dark:text-primary mt-1">{{ t('pluginServer.cfgBindingTitle') }}</h3>
              <p class="text-sm text-primary-foreground/80 dark:text-primary/80 mt-1">{{ t('pluginServer.cfgBindingDesc') }}</p>
            </div>

            <div class="flex flex-col sm:flex-row gap-3 mb-6">
              <input 
                :value="bootstrapStatus?.setupToken || ''" 
                readonly 
                class="flex h-10 w-full sm:max-w-md rounded-md border border-primary/30 bg-primary/5 px-3 py-2 text-sm font-mono text-primary dark:text-primary focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-primary" 
              />
              <Button variant="default" class="bg-primary text-primary-foreground hover:bg-primary/90 shrink-0" @click="copySetupToken">
                <Copy class="w-4 h-4 mr-2" />
                {{ t('pluginServer.cfgCopyToken') }}
              </Button>
              <Button variant="outline" class="border-primary/30 bg-primary/5 text-primary-foreground dark:text-primary focus-visible:ring-primary" @click="handleTaskAction('go-users')">
                <Database class="w-4 h-4 mr-2" />
                {{ t('pluginServer.cfgGoUsersDetail') }}
              </Button>
            </div>

            <div class="space-y-3">
              <div class="flex gap-3 text-sm text-primary-foreground/90 dark:text-primary/90 bg-primary/5 border-primary/10nded-lg border border-primary/10">
                <strong class="shrink-0 text-primary dark:text-primary">{{ t('pluginServer.cfgStep1') }}</strong>
                <span>{{ t('pluginServer.cfgStep1Desc') }}</span>
              </div>
              <div class="flex gap-3 text-sm text-primary-foreground/90 dark:text-primary/90 bg-primary/5 border-primary/10nded-lg border border-primary/10">
                <strong class="shrink-0 text-primary dark:text-primary">{{ t('pluginServer.cfgStep2') }}</strong>
                <span>{{ t('pluginServer.cfgStep2Desc') }} <code class="font-mono bg-primary/20 px-1 rounded">{{ bootstrapStatus?.setupToken || '/setup ...' }}</code></span>
              </div>
              <div class="flex gap-3 text-sm text-primary-foreground/90 dark:text-primary/90 bg-primary/5 border-primary/10nded-lg border border-primary/10">
                <strong class="shrink-0 text-primary dark:text-primary">{{ t('pluginServer.cfgStep3') }}</strong>
                <span>{{ t('pluginServer.cfgStep3Desc') }}</span>
              </div>
            </div>
          </div>
        </template>

        <template v-else>
          <div class="bg-muted/30 border border-border rounded-xl p-6 flex flex-col items-center justify-center text-center">
            <p v-if="currentTask.hint" class="text-sm text-muted-foreground mb-6 max-w-lg">{{ currentTask.hint }}</p>
            <div class="flex flex-wrap justify-center gap-3">
              <Button
                v-if="currentTask.primaryAction"
                variant="default"
                size="lg"
                :loading="currentTask.primaryAction === 'refresh' ? statusLoading : false"
                @click="handleTaskAction(currentTask.primaryAction)"
                class="min-w-[150px]"
              >
                <Rocket v-if="currentTask.primaryIcon === 'rocket'" class="w-5 h-5 mr-2" />
                <Edit v-else-if="currentTask.primaryIcon === 'edit'" class="w-5 h-5 mr-2" />
                <Code v-else-if="currentTask.primaryIcon === 'code'" class="w-5 h-5 mr-2" />
                <RefreshCw v-else-if="currentTask.primaryIcon === 'reload'" class="w-5 h-5 mr-2" />
                <FileCode v-else-if="currentTask.primaryIcon === 'api'" class="w-5 h-5 mr-2" />
                <Database v-else-if="currentTask.primaryIcon === 'database'" class="w-5 h-5 mr-2" />
                <Settings v-else-if="currentTask.primaryIcon === 'setting'" class="w-5 h-5 mr-2" />
                {{ currentTask.primaryLabel }}
              </Button>

              <Button
                v-if="currentTask.secondaryAction"
                variant="outline"
                size="lg"
                @click="handleTaskAction(currentTask.secondaryAction)"
                class="min-w-[150px]"
              >
                <RefreshCw v-if="currentTask.secondaryIcon === 'reload'" class="w-5 h-5 mr-2" />
                <FileCode v-else-if="currentTask.secondaryIcon === 'api'" class="w-5 h-5 mr-2" />
                <Database v-else-if="currentTask.secondaryIcon === 'database'" class="w-5 h-5 mr-2" />
                <Code v-else-if="currentTask.secondaryIcon === 'code'" class="w-5 h-5 mr-2" />
                {{ currentTask.secondaryLabel }}
              </Button>
            </div>
          </div>
        </template>
      </div>
    </div>

    <!-- Progress Strip -->
      <div class="bg-card/40 backdrop-blur-md rounded-lg border border-border p-4 shadow-sm flex flex-col sm:flex-row gap-4 overflow-x-auto">
      <div
        v-for="(step, index) in progressSteps"
        :key="step.key"
        class="flex-1 flex items-center gap-3 p-3 rounded-lg transition-colors min-w-[200px]"
        :class="{
          'bg-emerald-500/10 border border-emerald-500/20': step.state === 'done',
          'bg-primary/10 border border-primary/20 ring-1 ring-primary/50': step.state === 'current',
          'opacity-50': step.state === 'wait'
        }"
      >
        <div class="shrink-0 flex items-center justify-center w-8 h-8 rounded-full"
          :class="{
            'bg-emerald-500 text-white': step.state === 'done',
            'bg-primary text-primary-foreground animate-pulse': step.state === 'current',
            'bg-muted text-muted-foreground': step.state === 'wait'
          }"
        >
          <Check v-if="step.state === 'done'" class="w-4 h-4" />
          <Clock v-else-if="step.state === 'current'" class="w-4 h-4" />
          <Minus v-else class="w-4 h-4" />
        </div>
        <div class="flex flex-col min-w-0">
          <strong class="text-sm font-semibold truncate"
            :class="{
              'text-emerald-700 dark:text-emerald-400': step.state === 'done',
              'text-primary dark:text-primary': step.state === 'current',
              'text-muted-foreground': step.state === 'wait'
            }"
          >{{ step.title }}</strong>
          <span class="text-xs truncate opacity-80"
            :class="{
              'text-emerald-700 dark:text-emerald-400': step.state === 'done',
              'text-primary dark:text-primary': step.state === 'current',
              'text-muted-foreground': step.state === 'wait'
            }"
          >{{ step.note }}</span>
        </div>
        <ChevronRight v-if="index !== progressSteps.length - 1" class="w-4 h-4 text-muted-foreground opacity-30 hidden sm:block ml-auto" />
      </div>
    </div>

    <!-- Status Details details/summary -->
    <details class="bg-card/40 backdrop-blur-md rounded-lg border border-border shadow-sm group [&_summary::-webkit-details-marker]:hidden">
      <summary class="flex items-center justify-between p-4 cursor-pointer select-none">
        <span class="font-medium text-sm">{{ t('pluginServer.cfgViewStatusGuide') }}</span>
        <ChevronDown class="w-5 h-5 text-muted-foreground transition-transform group-open:-rotate-180" />
      </summary>
      <div class="p-6 border-t border-border space-y-6 bg-muted/5 rounded-b-xl">
        <div class="grid grid-cols-2 md:grid-cols-3 gap-4">
          <div class="bg-background border border-border rounded-lg p-3">
            <span class="text-xs text-muted-foreground block mb-1">{{ t('pluginServer.cfgCurrentStage') }}</span>
            <strong class="text-sm">{{ bootstrapStatus?.setupStep || 'unknown' }}</strong>
          </div>
          <div class="bg-background border border-border rounded-lg p-3">
            <span class="text-xs text-muted-foreground block mb-1">{{ t('pluginServer.cfgTshockVersion') }}</span>
            <strong class="text-sm">{{ bootstrapStatus?.tshockVersion || t('pluginServer.cfgUnknown') }}</strong>
          </div>
          <div class="bg-background border border-border rounded-lg p-3">
            <span class="text-xs text-muted-foreground block mb-1">{{ t('pluginServer.cfgStorageType') }}</span>
            <strong class="text-sm">{{ bootstrapStatus?.storageType || 'sqlite' }}</strong>
          </div>
          <div class="bg-background border border-border rounded-lg p-3">
            <span class="text-xs text-muted-foreground block mb-1">{{ t('pluginServer.cfgDbPath') }}</span>
            <strong class="text-xs font-mono truncate block" :title="bootstrapStatus?.dbPath">{{ bootstrapStatus?.dbPath || '--' }}</strong>
          </div>
          <div class="bg-background border border-border rounded-lg p-3">
            <span class="text-xs text-muted-foreground block mb-1">{{ t('pluginServer.cfgConfigFile') }}</span>
            <strong class="text-sm">{{ bootstrapStatus?.configExists ? t('pluginServer.cfgGenerated') : t('pluginServer.cfgNotGenerated') }}</strong>
          </div>
          <div class="bg-background border border-border rounded-lg p-3">
            <span class="text-xs text-muted-foreground block mb-1">{{ t('pluginServer.cfgSchemaStatus') }}</span>
            <strong class="text-sm">{{ bootstrapStatus?.schemaReady ? t('pluginServer.cfgSchemaReady') : t('pluginServer.cfgSchemaNotReady') }}</strong>
          </div>
        </div>

        <div>
          <h3 class="text-sm font-bold mb-2">{{ t('pluginServer.cfgSystemHint') }}</h3>
          <p class="text-sm text-muted-foreground bg-background p-3 rounded-lg border border-border">{{ bootstrapStatus?.hint || t('pluginServer.cfgNoHint') }}</p>
        </div>

        <div>
          <h3 class="text-sm font-bold mb-3">{{ t('pluginServer.cfgCommonFailures') }}</h3>
          <div class="grid grid-cols-1 md:grid-cols-2 gap-3">
            <div class="bg-red-500/5 border border-red-500/10 p-3 rounded-lg">
              <strong class="text-sm text-red-600 dark:text-red-400 block mb-1">{{ t('pluginServer.cfgRuntimeNotInstalled') }}</strong>
              <span class="text-xs text-muted-foreground">{{ t('pluginServer.cfgRuntimeDesc') }}</span>
            </div>
            <div class="bg-amber-500/5 border border-amber-500/10 p-3 rounded-lg">
              <strong class="text-sm text-amber-600 dark:text-amber-400 block mb-1">{{ t('pluginServer.cfgInstalledNotStarted') }}</strong>
              <span class="text-xs text-muted-foreground">{{ t('pluginServer.cfgInstalledDesc') }}</span>
            </div>
            <div class="bg-primary/5 border border-primary/10 p-3 rounded-lg">
              <strong class="text-sm text-primary-foreground dark:text-primary block mb-1">{{ t('pluginServer.cfgDbNotInit') }}</strong>
              <span class="text-xs text-muted-foreground">{{ t('pluginServer.cfgDbInitDesc') }}</span>
            </div>
            <div class="bg-purple-500/5 border border-purple-500/10 p-3 rounded-lg">
              <strong class="text-sm text-purple-600 dark:text-purple-400 block mb-1">{{ t('pluginServer.cfgAdminNotBound') }}</strong>
              <span class="text-xs text-muted-foreground">{{ t('pluginServer.cfgAdminBindDesc') }}</span>
            </div>
          </div>
        </div>
      </div>
    </details>

    <!-- Editor Section -->
    <template v-if="isEditorAvailable">
      <div class="bg-card/40 backdrop-blur-md rounded-lg border border-border p-6 shadow-sm mt-8">
        <div class="mb-6">
          <h2 class="text-xl font-bold text-foreground">{{ t('pluginServer.cfgEditorTitle') }}</h2>
          <p class="text-sm text-muted-foreground mt-1">{{ t('pluginServer.cfgEditorDesc') }}</p>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-3 gap-4 mb-8">
          <div class="bg-background border border-border p-4 rounded-lg">
            <span class="text-xs font-semibold uppercase text-muted-foreground mb-1 block">{{ t('pluginServer.cfgStartWorld') }}</span>
            <strong class="text-sm block mb-2">{{ t('pluginServer.cfgStartWorldSub') }}</strong>
            <p class="text-xs text-muted-foreground">{{ t('pluginServer.cfgStartWorldDesc') }}</p>
          </div>
          <div class="bg-background border border-border p-4 rounded-lg ring-1 ring-primary/20">
            <span class="text-xs font-semibold uppercase text-primary mb-1 block">{{ t('pluginServer.cfgMainConfig') }}</span>
            <strong class="text-sm block mb-2">config.json</strong>
            <p class="text-xs text-muted-foreground">{{ t('pluginServer.cfgMainConfigDesc') }}</p>
          </div>
          <div class="bg-background border border-border p-4 rounded-lg">
            <span class="text-xs font-semibold uppercase text-muted-foreground mb-1 block">{{ t('pluginServer.cfgSSCLabel') }}</span>
            <strong class="text-sm block mb-2">sscconfig.json</strong>
            <p class="text-xs text-muted-foreground">{{ t('pluginServer.cfgSSCDesc') }}</p>
          </div>
        </div>

        <!-- Mode Switcher & Editor Header -->
        <div ref="editorSectionRef" class="flex flex-col sm:flex-row sm:items-center justify-between gap-4 mb-6 pb-6 border-b border-border">
          <div>
            <div class="text-xs font-bold tracking-widest uppercase text-muted-foreground mb-1">{{ editMode === 'visual' ? 'Core Config' : 'Advanced Mode' }}</div>
            <h2 class="text-lg font-bold text-foreground">{{ editMode === 'visual' ? t('pluginServer.cfgVisualEditTitle') : t('pluginServer.cfgJsonEditTitle') }}</h2>
            <p class="text-sm text-muted-foreground mt-1">
              {{ editMode === 'visual' ? t('pluginServer.cfgVisualEditDesc') : t('pluginServer.cfgJsonEditDesc') }}
            </p>
          </div>
          <div class="flex items-center bg-muted p-1 rounded-lg">
            <button 
              @click="editMode = 'visual'" 
              class="px-4 py-2 text-sm font-medium rounded-md transition-colors"
              :class="editMode === 'visual' ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'"
            >
              {{ t('pluginServer.cfgVisualEdit') }}
            </button>
            <button 
              @click="editMode = 'json'" 
              class="px-4 py-2 text-sm font-medium rounded-md transition-colors"
              :class="editMode === 'json' ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'"
            >
              {{ t('pluginServer.cfgJsonEdit') }}
            </button>
          </div>
        </div>

        <!-- Visual Editor -->
        <ConfigAdvanced
          v-if="editMode === 'visual' && canUseVisualEditor"
          :initial-config="configData"
          @save="handleVisualSave"
          @reload="handleReload"
        />

        <div v-if="editMode === 'visual' && !canUseVisualEditor" class="bg-amber-500/10 border border-amber-500/20 p-6 rounded-xl text-center">
          <AlertTriangle class="w-10 h-10 text-amber-500 mx-auto mb-3" />
          <h3 class="text-lg font-medium text-amber-700 dark:text-amber-400 mb-2">{{ t('pluginServer.cfgNotRecommendVisual') }}</h3>
          <p class="text-sm text-amber-600/80 dark:text-amber-400/80 mb-4 max-w-md mx-auto">{{ t('pluginServer.cfgNotRecommendDesc') }}</p>
          <Button variant="outline" class="border-amber-500/30 text-amber-600 hover:bg-amber-500/20" @click="editMode = 'json'">
            {{ t('pluginServer.cfgSwitchToJson') }}
          </Button>
        </div>

        <!-- JSON Editor -->
        <div v-if="editMode === 'json'" class="space-y-4">
          <div class="flex justify-between items-center mb-2">
            <h3 class="text-sm font-semibold">{{ t('pluginServer.cfgConfigJsonSource') }}</h3>
            <div class="flex gap-2">
              <Button variant="outline" size="sm" @click="formatJson" class="h-8">
                <Code class="w-3.5 h-3.5 mr-1.5" /> {{ t('pluginServer.cfgFormat') }}
              </Button>
              <Button variant="outline" size="sm" @click="validateJson" class="h-8">
                <Check class="w-3.5 h-3.5 mr-1.5" /> {{ t('pluginServer.cfgValidate') }}
              </Button>
              <Button variant="outline" size="sm" @click="loadConfig" class="h-8">
                <RefreshCw class="w-3.5 h-3.5 mr-1.5" /> {{ t('pluginServer.cfgReload') }}
              </Button>
            </div>
          </div>
          
          <textarea
            v-model="configJson"
            :style="{ height: editorHeight }"
            class="w-full bg-[#0d1117] text-[#c9d1d9] border border-border rounded-lg p-4 font-mono text-sm leading-relaxed focus:outline-none focus:ring-1 focus:ring-primary resize-y"
            spellcheck="false"
          ></textarea>

          <div class="flex items-center gap-3 pt-2">
            <Button variant="default" :loading="saving" @click="handleSave">{{ t('pluginServer.cfgSaveConfig') }}</Button>
            <Button variant="outline" @click="loadConfig">{{ t('pluginServer.cfgCancelBtn') }}</Button>
          </div>

          <div class="bg-amber-500/10 border border-amber-500/20 p-4 rounded-lg mt-4">
            <strong class="text-sm text-amber-700 dark:text-amber-400 block mb-1">{{ t('pluginServer.cfgAdvancedHint') }}</strong>
            <p class="text-xs text-amber-600/80 dark:text-amber-400/80">{{ t('pluginServer.cfgAdvancedHintDesc') }}</p>
          </div>
        </div>

        <div class="h-px bg-border my-10"></div>

        <!-- SSC JSON Editor -->
        <div class="space-y-4">
          <div class="flex justify-between items-center mb-2">
            <div>
              <h3 class="text-sm font-semibold">{{ t('pluginServer.cfgSSCJsonTitle') }}</h3>
              <p class="text-xs text-muted-foreground mt-0.5">{{ t('pluginServer.cfgSSCJsonDesc') }}</p>
            </div>
            <div class="flex gap-2">
              <Button variant="outline" size="sm" :loading="sscLoading" @click="loadSSC(true)" class="h-8">
                <RefreshCw class="w-3.5 h-3.5 mr-1.5" /> {{ t('pluginServer.cfgReload') }}
              </Button>
              <Button variant="outline" size="sm" :disabled="!sscExists" @click="validateSSC" class="h-8">
                <Check class="w-3.5 h-3.5 mr-1.5" /> {{ t('pluginServer.cfgValidate') }}
              </Button>
            </div>
          </div>

          <div v-if="sscExists">
            <textarea
              v-model="sscJson"
              :style="{ height: editorHeight }"
              class="w-full bg-[#0d1117] text-[#c9d1d9] border border-border rounded-lg p-4 font-mono text-sm leading-relaxed focus:outline-none focus:ring-1 focus:ring-primary resize-y"
              spellcheck="false"
            ></textarea>

            <div class="flex items-center gap-3 pt-4">
              <Button variant="default" :loading="sscSaving" :disabled="!sscDirty" @click="saveSSC">{{ t('pluginServer.cfgSaveSSC') }}</Button>
              <Button variant="outline" @click="loadSSC(false)">{{ t('pluginServer.cfgCancelBtn') }}</Button>
            </div>

            <div class="bg-amber-500/10 border border-amber-500/20 p-4 rounded-lg mt-4">
              <strong class="text-sm text-amber-700 dark:text-amber-400 block mb-1">{{ t('pluginServer.cfgSSCCoreHint') }}</strong>
              <p class="text-xs text-amber-600/80 dark:text-amber-400/80">{{ t('pluginServer.cfgSSCCoreHintDesc') }}</p>
            </div>
          </div>
          
          <div v-else class="bg-muted/20 border border-border border-dashed p-8 rounded-lg flex flex-col items-center justify-center text-center">
            <FileCode class="w-10 h-10 text-muted-foreground opacity-50 mb-3" />
            <h4 class="text-sm font-medium text-foreground">{{ t('pluginServer.cfgNoSSC') }}</h4>
            <p class="text-xs text-muted-foreground mt-1 max-w-sm">{{ t('pluginServer.cfgNoSSCDesc') }}</p>
          </div>
        </div>

      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
  RefreshCw,
  Code,
  Check,
  Rocket,
  Edit,
  Settings,
  FileCode,
  Database,
  Copy,
  Clock,
  Minus,
  AlertTriangle,
  Server,
  Settings2,
  Info,
  ChevronRight,
  ChevronDown,
  Trash2
} from 'lucide-vue-next'
import {
  getPluginServerBootstrapStatus,
  getPluginServerConfig,
  restartPluginServer,
  savePluginServerConfig,
  type PluginServerBootstrapStatus
} from '@/api/pluginServer'
import { getPluginConfigContent, savePluginConfig } from '@/api/pluginConfig'
import ConfigAdvanced from './ConfigAdvanced.vue'

import Card from '@/components/ui/card/Card.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'
import { parseRoomIdQuery } from '../utils/roomScope'

const router = useRouter()
const route = useRoute()
const { t } = useI18n()

const roomId = computed<number | undefined>(() => parseRoomIdQuery(route.query.roomId))

const statusLoading = ref(false)
const saving = ref(false)
const sscLoading = ref(false)
const sscSaving = ref(false)
const bootstrapStatus = ref<PluginServerBootstrapStatus | null>(null)
const configJson = ref('')
const sscJson = ref('')
const sscOriginal = ref('')
const sscExists = ref(false)
const editMode = ref<'visual' | 'json'>('visual')
const editorSectionRef = ref<HTMLElement | null>(null)
const viewportWidth = ref(typeof window === 'undefined' ? 1280 : window.innerWidth)
const viewportHeight = ref(typeof window === 'undefined' ? 900 : window.innerHeight)
let pollingTimer: ReturnType<typeof setTimeout> | null = null
let resizeTimer: ReturnType<typeof setTimeout> | null = null

const isMobile = computed(() => viewportWidth.value < 640)

const editorHeight = computed(() => {
  if (viewportWidth.value < 640) {
    return Math.min(500, viewportHeight.value * 0.5) + 'px'
  }
  return Math.min(800, viewportHeight.value * 0.6) + 'px'
})

const handleResize = () => {
  if (resizeTimer) clearTimeout(resizeTimer)
  resizeTimer = setTimeout(() => {
    viewportWidth.value = window.innerWidth
    viewportHeight.value = window.innerHeight
  }, 150)
}

const normalizedTShockVersion = computed(() => {
  const raw = String(bootstrapStatus.value?.tshockVersion || '').trim().replace(/^v/i, '')
  const major = raw.split('.')[0]
  return ['4', '5', '6'].includes(major) ? major : 'unknown'
})

const setupStepLabel = computed(() => {
  const step = bootstrapStatus.value?.setupStep
  switch (step) {
    case 'needs-config': return t('pluginServer.cfgStepNeedsConfig')
    case 'install-required': return t('pluginServer.cfgStepInstallRequired')
    case 'runtime-required': return t('pluginServer.cfgStepRuntimeRequired')
    case 'config-error': return t('pluginServer.cfgStepConfigError')
    case 'unsupported-storage': return t('pluginServer.cfgStepUnsupported')
    case 'start-required': return t('pluginServer.cfgStepStartRequired')
    case 'creating-database': return t('pluginServer.cfgStepCreatingDatabase')
    case 'schema-initializing': return t('pluginServer.cfgStepSchemaInitializing')
    case 'awaiting-admin-binding': return t('pluginServer.cfgStepAwaitingAdmin')
    case 'ready': return t('pluginServer.cfgStepReady')
    default: return t('pluginServer.cfgStepDetecting')
  }
})

const statusToneVariant = computed(() => {
  const step = bootstrapStatus.value?.setupStep
  switch (step) {
    case 'ready': return 'success'
    case 'install-required':
    case 'runtime-required':
    case 'start-required':
    case 'creating-database':
    case 'schema-initializing':
    case 'awaiting-admin-binding':
    case 'needs-config': return 'warning'
    case 'config-error':
    case 'unsupported-storage': return 'destructive'
    default: return 'outline'
  }
})

const versionLabel = computed(() => {
  const v = bootstrapStatus.value?.tshockVersion
  return v ? v : t('pluginServer.cfgVersionDetecting')
})

const isEditorAvailable = computed(() => {
  const step = bootstrapStatus.value?.setupStep
  return step === 'ready' || step === 'awaiting-admin-binding' || step === 'needs-admin'
})

const canUseVisualEditor = computed(() => {
  return normalizedTShockVersion.value !== 'unknown' && bootstrapStatus.value?.storageType === 'sqlite'
})

const configData = computed(() => {
  try {
    return configJson.value ? JSON.parse(configJson.value) : {}
  } catch (e) {
    return {}
  }
})

const configItemCount = computed(() => {
  try {
    return configJson.value ? Object.keys(JSON.parse(configJson.value)).length : 0
  } catch (e) {
    return 0
  }
})

const sscDirty = computed(() => {
  return sscJson.value !== sscOriginal.value
})

const currentTask = computed(() => {
  const step = bootstrapStatus.value?.setupStep
  
  if (step === 'needs-config') {
    return {
      title: t('pluginServer.cfgTaskConfigTitle'),
      description: t('pluginServer.cfgTaskConfigDesc'),
      hint: t('pluginServer.cfgTaskConfigHint'),
      primaryLabel: t('pluginServer.cfgTaskConfigBtn'),
      primaryAction: 'go-index',
      primaryIcon: 'rocket',
      kind: 'normal'
    }
  }

  if (step === 'install-required') {
    return {
      title: t('pluginServer.cfgTaskInstallTitle'),
      description: t('pluginServer.cfgTaskInstallDesc'),
      hint: t('pluginServer.cfgTaskInstallHint'),
      primaryLabel: t('pluginServer.cfgTaskInstallBtn'),
      primaryAction: 'go-install',
      primaryIcon: 'rocket',
      kind: 'normal'
    }
  }

  if (step === 'runtime-required') {
    return {
      title: t('pluginServer.cfgTaskRuntimeTitle'),
      description: t('pluginServer.cfgTaskRuntimeDesc'),
      hint: t('pluginServer.cfgTaskRuntimeHint'),
      primaryLabel: t('pluginServer.cfgTaskRuntimeBtn'),
      primaryAction: 'go-install',
      primaryIcon: 'rocket',
      secondaryLabel: t('pluginServer.cfgTaskInitBtn2'),
      secondaryAction: 'refresh',
      secondaryIcon: 'reload',
      kind: 'normal'
    }
  }

  if (step === 'config-error') {
    return {
      title: t('pluginServer.cfgTaskConfigErrorTitle'),
      description: t('pluginServer.cfgTaskConfigErrorDesc'),
      hint: t('pluginServer.cfgTaskConfigErrorHint'),
      primaryLabel: t('pluginServer.cfgTaskConfigErrorBtn'),
      primaryAction: 'go-console',
      primaryIcon: 'code',
      secondaryLabel: t('pluginServer.cfgTaskInitBtn2'),
      secondaryAction: 'refresh',
      secondaryIcon: 'reload',
      kind: 'normal'
    }
  }

  if (step === 'start-required') {
    return {
      title: t('pluginServer.cfgTaskStartTitle'),
      description: t('pluginServer.cfgTaskStartDesc'),
      hint: t('pluginServer.cfgTaskStartHint'),
      primaryLabel: t('pluginServer.cfgTaskStartBtn'),
      primaryAction: 'go-index',
      primaryIcon: 'rocket',
      kind: 'normal'
    }
  }

  if (step === 'creating-database' || step === 'schema-initializing') {
    return {
      title: t('pluginServer.cfgTaskDatabaseTitle'),
      description: t('pluginServer.cfgTaskDatabaseDesc'),
      hint: bootstrapStatus.value?.hint || t('pluginServer.cfgTaskDatabaseHint'),
      primaryLabel: t('pluginServer.cfgTaskDatabaseBtn'),
      primaryAction: 'refresh',
      primaryIcon: 'reload',
      kind: 'normal'
    }
  }

  if (step === 'unsupported-storage') {
    return {
      title: t('pluginServer.cfgTaskStorageTitle'),
      description: t('pluginServer.cfgTaskStorageDesc'),
      hint: t('pluginServer.cfgTaskStorageHint'),
      primaryLabel: t('pluginServer.cfgTaskStorageBtn'),
      primaryAction: 'go-console',
      primaryIcon: 'code',
      secondaryLabel: t('pluginServer.cfgTaskStorageBtn2'),
      secondaryAction: 'refresh',
      secondaryIcon: 'reload',
      kind: 'normal'
    }
  }

  if (step === 'needs-init') {
    return {
      title: t('pluginServer.cfgTaskInitTitle'),
      description: t('pluginServer.cfgTaskInitDesc'),
      hint: t('pluginServer.cfgTaskInitHint'),
      primaryLabel: t('pluginServer.cfgTaskInitBtn'),
      primaryAction: 'go-console',
      primaryIcon: 'code',
      secondaryLabel: t('pluginServer.cfgTaskInitBtn2'),
      secondaryAction: 'refresh',
      secondaryIcon: 'reload',
      kind: 'normal'
    }
  }

  if (step === 'needs-admin' || step === 'awaiting-admin-binding') {
    if (bootstrapStatus.value?.setupToken) {
      return {
        title: t('pluginServer.cfgTaskBindTitle'),
        description: t('pluginServer.cfgTaskBindDesc'),
        kind: 'binding'
      }
    } else {
      return {
        title: t('pluginServer.cfgTaskCreateTitle'),
        description: t('pluginServer.cfgTaskCreateDesc'),
        primaryLabel: t('pluginServer.cfgTaskCreateBtn'),
        primaryAction: 'go-users',
        primaryIcon: 'database',
        kind: 'normal'
      }
    }
  }

  if (step === 'ready') {
    return {
      title: t('pluginServer.cfgTaskReadyTitle'),
      description: t('pluginServer.cfgTaskReadyDesc'),
      primaryLabel: t('pluginServer.cfgTaskReadyBtn'),
      primaryAction: 'scroll-editor',
      primaryIcon: 'edit',
      secondaryLabel: t('pluginServer.cfgTaskReadyBtn2'),
      secondaryAction: 'go-users',
      secondaryIcon: 'database',
      kind: 'normal'
    }
  }

  return {
    title: t('pluginServer.cfgTaskLoadingTitle'),
    description: t('pluginServer.cfgTaskLoadingDesc'),
    kind: 'loading'
  }
})

const progressSteps = computed(() => {
  const step = bootstrapStatus.value?.setupStep
  
  const steps = [
    { key: 'config', title: t('pluginServer.cfgProgressConfig'), note: t('pluginServer.cfgProgressConfigNote'), state: 'wait' },
    { key: 'init', title: t('pluginServer.cfgProgressInit'), note: t('pluginServer.cfgProgressInitNote'), state: 'wait' },
    { key: 'admin', title: t('pluginServer.cfgProgressAdmin'), note: t('pluginServer.cfgProgressAdminNote'), state: 'wait' },
    { key: 'ready', title: t('pluginServer.cfgProgressDone'), note: t('pluginServer.cfgProgressDoneNote'), state: 'wait' }
  ]

  if (!step || step === 'needs-config' || step === 'install-required' || step === 'config-error') {
    steps[0].state = 'current'
  } else if (step === 'runtime-required' || step === 'start-required' || step === 'creating-database' || step === 'schema-initializing' || step === 'needs-init' || step === 'unsupported-storage') {
    steps[0].state = 'done'
    steps[1].state = 'current'
  } else if (step === 'needs-admin' || step === 'awaiting-admin-binding') {
    steps[0].state = 'done'
    steps[1].state = 'done'
    steps[2].state = 'current'
  } else if (step === 'ready') {
    steps[0].state = 'done'
    steps[1].state = 'done'
    steps[2].state = 'done'
    steps[3].state = 'done'
  }

  return steps
})

const refreshBootstrapStatus = async (showMsg = false) => {
  statusLoading.value = true
  try {
    const res = await getPluginServerBootstrapStatus(roomId.value)
    if (res.success && res.data) {
      bootstrapStatus.value = res.data
      if (showMsg) message.success(t('pluginServer.cfgRefreshSuccess'))
    } else {
      if (showMsg) message.error(res.error || t('pluginServer.cfgGetStatusFailed'))
    }
  } catch (error: any) {
    if (showMsg) message.error(error.message || t('pluginServer.cfgGetStatusFailed'))
  } finally {
    statusLoading.value = false
  }
}

const handleTaskAction = (action: string) => {
  switch (action) {
    case 'go-index':
      router.push('/plugin-server')
      break
    case 'go-console':
      router.push('/plugin-server/console')
      break
    case 'go-install':
      router.push('/install')
      break
    case 'go-users':
      router.push({ path: '/tshock-db', query: roomId.value ? { roomId: String(roomId.value) } : undefined })
      break
    case 'refresh':
      refreshBootstrapStatus(true)
      break
    case 'scroll-editor':
      if (editorSectionRef.value) {
        editorSectionRef.value.scrollIntoView({ behavior: 'smooth', block: 'start' })
      }
      break
  }
}

const copySetupToken = async () => {
  const token = bootstrapStatus.value?.setupToken?.trim()
  if (!token) return
  try {
    await navigator.clipboard.writeText(token)
    message.success(t('pluginServer.cfgTokenCopied'))
  } catch (e) {
    message.error(t('pluginServer.cfgCopyFailed'))
  }
}

const loadConfig = async () => {
  saving.value = true
  try {
    const res = await getPluginServerConfig()
    if (res.success) {
      configJson.value = JSON.stringify(res.data, null, 2)
    } else {
      message.error(res.error || t('pluginServer.cfgReadConfigFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.cfgNetReadFailed'))
  } finally {
    saving.value = false
  }
}

const loadSSC = async (showMsg = false) => {
  sscLoading.value = true
  try {
    const res = await getPluginConfigContent('sscconfig.json')
    if (res.success) {
      sscJson.value = res.data?.content || ''
      sscOriginal.value = sscJson.value
      sscExists.value = true
      if (showMsg) message.success(t('pluginServer.cfgSSCReloaded'))
    } else {
      sscExists.value = false
      if (showMsg) message.error(t('pluginServer.cfgSSCNotExist'))
    }
  } catch (error: any) {
    sscExists.value = false
    if (showMsg) message.error(t('pluginServer.cfgGetSSCFailed'))
  } finally {
    sscLoading.value = false
  }
}

const formatJson = () => {
  try {
    const parsed = JSON.parse(configJson.value)
    configJson.value = JSON.stringify(parsed, null, 2)
  } catch (error) {
    message.error(t('pluginServer.cfgJsonFormatError'))
  }
}

const validateJson = () => {
  try {
    JSON.parse(configJson.value)
    message.success(t('pluginServer.cfgJsonValid'))
  } catch (error: any) {
    message.error(t('pluginServer.cfgJsonInvalid', { msg: error.message }))
  }
}

const validateSSC = () => {
  try {
    JSON.parse(sscJson.value)
    message.success(t('pluginServer.cfgSSCJsonValid'))
  } catch (error: any) {
    message.error(t('pluginServer.cfgSSCJsonInvalid', { msg: error.message }))
  }
}

const handleSave = async () => {
  try {
    JSON.parse(configJson.value)
  } catch (error: any) {
    message.error(t('pluginServer.cfgJsonFixFirst', { msg: error.message }))
    return
  }

  saving.value = true
  try {
    const res = await savePluginServerConfig(JSON.parse(configJson.value))
    if (res.success) {
      message.success(t('pluginServer.cfgSaveSuccess'))
    } else {
      message.error(res.error || t('pluginServer.cfgSaveFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.cfgNetSaveFailed'))
  } finally {
    saving.value = false
  }
}

const handleVisualSave = async (newConfig: any) => {
  configJson.value = JSON.stringify(newConfig, null, 2)
  await handleSave()
}

const handleReload = async () => {
  try {
    if (await confirmDialog({ description: t('pluginServer.cfgReloadConfirm') })) {
      const res = await restartPluginServer()
      if (res.success) {
        message.success(t('pluginServer.cfgReloadSent'))
      } else {
         message.error(res.error || t('pluginServer.cfgReloadFailed'))
      }
    }
  } catch (error: any) {
    message.error(t('pluginServer.cfgReloadError'))
  }
}

const saveSSC = async () => {
  try {
    JSON.parse(sscJson.value)
  } catch (error: any) {
    message.error(t('pluginServer.cfgSSCJsonFixFirst', { msg: error.message }))
    return
  }

  sscSaving.value = true
  try {
    const res = await savePluginConfig('sscconfig.json', sscJson.value)
    if (res.success) {
      message.success(t('pluginServer.cfgSSCSaved'))
      sscOriginal.value = sscJson.value
    } else {
      message.error(res.error || t('pluginServer.cfgSSCSaveFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.cfgSSCNetFailed'))
  } finally {
    sscSaving.value = false
  }
}

const startPolling = () => {
  if (pollingTimer) clearInterval(pollingTimer)
  pollingTimer = setInterval(async () => {
    if (document.hidden) return
    const oldStep = bootstrapStatus.value?.setupStep
    if (oldStep !== 'ready') {
      const res = await getPluginServerBootstrapStatus(roomId.value)
      if (res.success && res.data) {
        bootstrapStatus.value = res.data
        if (oldStep !== 'ready' && res.data.setupStep === 'ready') {
          loadConfig()
          loadSSC()
        }
      }
    } else {
      if (pollingTimer) {
        clearInterval(pollingTimer)
        pollingTimer = null
      }
    }
  }, 5000)
}

onMounted(() => {
  window.addEventListener('resize', handleResize)
  refreshBootstrapStatus().then(() => {
    if (bootstrapStatus.value?.setupStep !== 'ready') {
      startPolling()
    }
  })
})

onUnmounted(() => {
  window.removeEventListener('resize', handleResize)
  if (resizeTimer) clearTimeout(resizeTimer)
  if (pollingTimer) clearInterval(pollingTimer)
})
</script>
