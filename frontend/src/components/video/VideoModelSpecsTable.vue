<template>
 <section class="vm" data-testid="video-model-specs">
  <div class="vm-card vm-head">
   <div class="vm-title"><div><h2>{{ t('videoSpecs.title') }}</h2><p>{{ t(admin?'videoSpecs.adminIntro':'videoSpecs.userIntro') }}</p></div><div class="vm-actions"><button type="button" class="vm-ic" :disabled="loading||saving" :title="t('common.refresh')" :aria-label="t('common.refresh')" @click="refresh" v-html="ICON.refresh" /></div></div>
   <div :class="admin?'vm-toolbar':'vm-filters'">
    <select :value="groupId" :disabled="loading||saving" class="vm-select" data-testid="video-catalog-group" @change="changeGroup"><option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}{{ group.status!=='active'?' · '+t('videoSpecs.inactive'):'' }}</option></select>
    <template v-if="admin">
     <span v-if="selected" class="vm-chip vm-chip-p">{{ t('videoSpecs.multiplier',{value:selected.rate_multiplier}) }}</span>
     <div v-if="selected" class="vm-actions">
     <button type="button" class="vm-btn vm-btn-sec" :disabled="!canEdit||sorting||!searchedModels.length||!!catalog?.video_catalog" @click="openSheet">{{ t('videoSpecs.sheet') }}</button>
     <button type="button" class="vm-btn vm-btn-sec" :disabled="loading||saving||stale||!searchedModels.length||!!catalog?.video_catalog" @click="preview=true">{{ t('videoSpecs.previewButton') }}</button><button type="button" class="vm-btn vm-btn-sec" :disabled="!canEdit||sorting||!catalog?.models.length||!!catalog?.video_catalog" @click="startSort" v-html="ICON.sort+t('videoSpecs.sort')" /><button type="button" class="vm-btn vm-btn-sec" :disabled="!canEdit||sorting" @click="openRepair" v-html="ICON.wrench+t('videoSpecs.repairSpec')" /><button type="button" class="vm-btn vm-btn-primary" :disabled="!canEdit||sorting" @click="openNewPrice()" v-html="ICON.plus+t('videoSpecs.addPrice')" /></div>
    </template>
    <template v-else>
     <label class="vm-search"><span v-html="ICON.search" /><input v-model="search" :placeholder="t('videoSpecs.searchHint')"></label>
     <div class="vm-seg"><button type="button" :class="{on:!resolution}" @click="resolution=''">{{ t('videoSpecs.allResolutions') }}</button><button v-for="value in resolutions" :key="value" type="button" :class="{on:resolution===value}" @click="resolution=value">{{ resolutionLabel(value) }}</button></div>
     <div class="vm-seg"><button v-for="[value,key] in materials" :key="value" type="button" :class="{on:material===value}" @click="material=value">{{ t('videoSpecs.'+key) }}</button></div>
    </template>
   </div>
   <p v-if="selected?.presentation_invalid" role="alert" class="vm-hint">{{ t('videoSpecs.officialBad') }}</p>
   <p v-if="error" role="alert" class="vm-hint text-red-600 dark:text-red-400">{{ error }}</p>
   <p v-if="notice" role="status" class="vm-hint">{{ notice }}</p>
   <p v-if="loading" class="vm-hint" role="status">{{ t('common.loading') }}</p>
   <p v-else-if="catalog?.video_catalog" class="vm-hint">{{ t('videoSpecs.unavailable') }}</p>
   <p v-else-if="admin&&selected&&!selected.enabled&&!selected.missing_price_checked" class="vm-hint">{{ t('videoSpecs.notEnabled') }}</p>
   <p v-else-if="!catalog||!catalog.models.length" class="vm-hint">{{ t('videoSpecs.empty') }}</p>
   <p v-else-if="!admin&&!userHasRows" class="vm-hint">{{ t('videoSpecs.noMatch') }}</p>
  </div>
  <VideoSuccessSettings v-if="admin" :group-id="groupId" :matches="selected?.stats_matches" :refresh-catalog="refreshStatsCatalog" />
    <div v-if="sorting" class="vm-card space-y-3 p-4">
      <p class="text-sm text-gray-500">{{ t('videoSpecs.sortHint') }}</p>
      <VueDraggable v-model="sortDraft" handle=".video-sort-handle" :disabled="saving" class="space-y-2">
        <div v-for="(id, index) in sortDraft" :key="id" class="flex min-w-0 items-center gap-3 rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-dark-600 dark:bg-dark-800">
          <button type="button" class="video-sort-handle cursor-grab px-2 text-gray-500" :aria-label="t('videoSpecs.drag')">⠿</button>
          <span class="text-xs tabular-nums text-gray-500">{{ index + 1 }}</span>
          <div class="vm-name"><span :class="'vm-mono vm-mono-'+familyIndex(id)">{{ monogram(id) }}</span><div class="vm-name-text"><div class="vm-name-main"><b>{{ splitModelName(id).main }}</b></div><div v-if="splitModelName(id).sub" class="vm-name-sub">{{ splitModelName(id).sub }}</div></div></div>
          <button type="button" class="btn btn-secondary" :disabled="!index || saving" @click="move(index,-1)" :aria-label="t('videoSpecs.up')">↑</button>
          <button type="button" class="btn btn-secondary" :disabled="index === sortDraft.length - 1 || saving" @click="move(index,1)" :aria-label="t('videoSpecs.down')">↓</button>
        </div>
      </VueDraggable>
      <div class="flex justify-end gap-2">
        <button class="btn btn-secondary" :disabled="saving" @click="sorting=false">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" :disabled="saving" @click="savePresentation({order:sortDraft})">{{ t('videoSpecs.saveOrder') }}</button>
      </div>
    </div>


  <template v-if="!sorting">
   <template v-if="admin&&selected">
    <div class="flex flex-wrap gap-3 text-sm">
     <span>{{ t('videoSpecs.statModels') }} {{ selected.models.length }} · {{ t('videoSpecs.statModelsSub',{count:stats.combinations}) }}</span>
     <span>{{ t('videoSpecs.statLines') }} {{ stats.lines }}</span>
     <button v-if="officialCounts.unavailable" class="vm-btn vm-btn-sec" @click="chooseCheck('unavailable')">{{ t('videoSpecs.unavailableCount',{count:officialCounts.unavailable}) }}</button>
     <button v-if="checkFilter||onlyLow||search||resolution||material" class="vm-btn vm-btn-sec" @click="clearFilters">{{ t('videoSpecs.clearFilters') }}</button>
    </div>
    <div v-if="!selected.video_catalog" class="vm-stats">
     <button v-for="check in checks" :key="check.id" type="button" class="vm-card vm-stat" :data-check="check.id" :disabled="check.count==null || (check.id==='paused'&&!check.count)" @click="chooseCheck(check.id)">
      <span class="vm-stat-l">{{ t('videoSpecs.'+check.label) }}</span>
      <span class="vm-stat-n" :style="{color:check.color}">{{ check.count??'—' }}</span>
      <span class="vm-stat-s">{{ check.hint }}</span>
     </button>
     <div class="vm-card vm-limit"><div class="vm-limit-txt"><div class="vm-stat-l"><i style="background:linear-gradient(135deg,var(--ok),var(--warn))" />{{ t('videoSpecs.lineTitle') }}</div><p>{{ t('videoSpecs.lineDesc',{factor:(1+(lineValid?Number(lineDraft):selected.price_warning_margin_percent)/100).toFixed(2)}) }}</p></div><div class="vm-limit-row"><span class="vm-limit-in"><input v-model="lineDraft" type="number" min="0" max="1000" step="1" inputmode="numeric" :aria-label="t('videoSpecs.lineTitle')" :aria-invalid="!lineValid"><span>%</span></span><button type="button" class="vm-btn vm-btn-primary vm-btn-sm" :disabled="!lineValid||Number(lineDraft)===selected.price_warning_margin_percent||!canEdit" @click="saveLine">{{ t('common.save') }}</button></div><p v-if="!lineValid" class="vm-hint text-red-600 dark:text-red-400" role="alert">{{ t('videoSpecs.lineInvalid') }}</p></div>
    </div>
    <div ref="mainCard" class="vm-card">
     <div class="vm-ch"><div class="vm-seg" role="tablist"><button v-if="!selected.video_catalog" type="button" role="tab" :class="{on:activeTab==='sale'}" :aria-selected="activeTab==='sale'" @click="chooseCheck('sale')">{{ t('videoSpecs.tabOnSale') }} <span class="vm-count">{{ selected.models.length }}</span></button><button type="button" role="tab" :class="{on:activeTab==='pending'}" :aria-selected="activeTab==='pending'" @click="chooseCheck('pending')">{{ t('videoSpecs.tabPending') }} <span :class="['vm-count',{'vm-count-bad':pendingCount>0}]">{{ pendingCount }}</span></button>
       <button v-if="pausedCount" class="vm-paused-tab" type="button" role="tab" :aria-selected="activeTab==='paused'" :class="{on:activeTab==='paused'}" @click="chooseCheck('paused')">{{ t('videoSpecs.paused') }} {{ pausedCount }}</button></div>
      <div v-if="activeTab==='sale'&&!selected.video_catalog" class="vm-filters"><label class="vm-search"><span v-html="ICON.search" /><input v-model="search" :placeholder="t('videoSpecs.adminSearch')"></label><select v-for="field in categoryFields" :key="field" v-model="category[field]" class="vm-select" :aria-label="t('videoSpecs.'+field)"><option value="">{{ t('videoSpecs.'+field) }}</option><option v-for="name in categories(field)" :key="name" :value="name">{{ name }}</option></select><select v-model="resolution" class="vm-select"><option value="">{{ t('videoSpecs.allResolutions') }}</option><option v-for="value in resolutions" :key="value" :value="value">{{ resolutionLabel(value) }}</option></select><select v-model="material" class="vm-select"><option v-for="[value,key] in materials" :key="value" :value="value">{{ t('videoSpecs.'+key) }}</option></select><button type="button" class="vm-toggle" :class="{on:onlyLow}" :aria-pressed="onlyLow" @click="onlyLow=!onlyLow">{{ t('videoSpecs.onlyLow') }}</button></div>
     </div>
     <div v-if="activeTab==='paused'" class="p-3">
      <div v-for="{id,spec,current,model} in pausedSpecs" :key="JSON.stringify([id,spec])" class="flex flex-wrap items-center gap-2 py-2">
       <b class="break-all">{{ id }}</b><span>{{ specLabel(spec,t) }}</span>
       <button v-if="model" type="button" class="vm-btn vm-btn-sec" :disabled="!canEdit" @click="openManage(model)">{{ t('videoSpecs.manage') }}</button>
       <span v-if="!current && !selected.presentation?.[id]?.paused" class="vm-hint">{{ t('videoSpecs.orphanSpec') }}</span>
       <button type="button" class="vm-btn vm-btn-sec" :disabled="!canEdit" @click="askSale(id,'resume',spec)">{{ t('videoSpecs.resume') }}</button>
      </div>
      <div v-for="id in paused" :key="id" class="flex flex-wrap items-center gap-2 py-2">
       <b class="break-all">{{ id }}</b>
       <span v-if="!selected.price_cards.some(c=>cardModels(c).includes(id))" class="vm-hint">{{ t('videoSpecs.missingPaused') }}</span>
       <button v-for="action in (['resume','delist'] as const)" :key="action" type="button" class="vm-btn vm-btn-sec" :disabled="!canEdit" @click="askSale(id,action)">{{ t('videoSpecs.'+action) }}</button>
      </div>
     </div>
     <VideoSpecsAdminTable :presentation="selected.presentation" :invalid="selected.presentation_invalid" :official-filter="checkFilter" @sale="askSale" v-else-if="activeTab==='sale'&&!selected.video_catalog" :models="searchedModels" :has-models="!!catalog?.models.length" :costs="selected.model_costs" :filter="displayFilter" :line="selected.price_warning_margin_percent" :cost-unavailable="!!selected.cost_unavailable" :only-low="onlyLow" :can-edit="canEdit" :reset-key="resetKey" @manage="openManage" />
     <VideoSpecsPendingTable v-else :issues="filteredIssues" @sale="askSale" :cards="selected.price_cards" :can-edit="canEdit" :card-lines="cardLines" @price="openPrice" @remove="askRemove" @new="openNewPrice" @spec="openSpecs" @repair="openRepair" @clear="clearPending" />
    </div>
   </template>
   <VideoSpecsUserTable v-else-if="!admin&&!catalog?.video_catalog&&userHasRows" :models="searchedModels" :filter="displayFilter" :reset-key="resetKey" />
  </template>
  <VideoSpecSheet v-if="sheet&&selected" :group="selected" :models="sheetModels" :locked="!canEdit" :save-error="error"
    @dirty="sheetDirty=$event" @close="closeSheet" @presentation="savePresentation" @prices="saveSheetPrices" />
  <BaseDialog v-if="preview&&selected" :show="true" :title="t('videoSpecs.preview')" width="extra-wide" @close="preview=false">
   <div class="vm"><VideoSpecsUserTable :models="previewModels" :filter="displayFilter" :reset-key="resetKey"/></div>
  </BaseDialog>
  <BaseDialog :show="!!dialog" :title="manageId?t('videoSpecs.manageTitle',{model:splitModelName(manageId).main}):t(dialog==='price'?(newPrice?'videoSpecs.addPrice':'videoSpecs.editPrice'):'videoSpecs.editSpec')" :width="manageId?'extra-wide':'wide'" :show-close-button="!saving" @close="closeDialog">
   <div class="vm">
    <template v-if="manageId">
     <div class="vm-name"><span :class="'vm-mono vm-mono-'+familyIndex(manageId)">{{ monogram(manageId) }}</span><div class="vm-name-text"><div class="vm-name-main"><b>{{ splitModelName(manageId).main }}</b><button type="button" class="vm-ic-sm" :title="t('videoSpecs.copyName')" :aria-label="t('videoSpecs.copyName')" @click="copyToClipboard(manageId)" v-html="ICON.copy" /></div><div v-if="splitModelName(manageId).sub" class="vm-name-sub">{{ splitModelName(manageId).sub }}</div></div></div>
     <div class="vm-tabs" role="tablist"><button v-for="[tab,key] in manageTabs" :key="tab" type="button" role="tab" :class="{on:dialog===tab}" :aria-selected="dialog===tab" @click="switchTab(tab)">{{ t('videoSpecs.'+key) }}</button></div>
    </template>
    <template v-if="dialog==='price'">
     <p v-if="manageId&&!priceDraft" class="vm-hint">{{ t('videoSpecs.invalidCardHint') }}</p>
           <form v-if="priceDraft" id="video-price-form" @submit.prevent="savePrice">
        <fieldset :disabled="saving" class="space-y-4">
        <p class="text-sm text-gray-500">{{ t('videoSpecs.priceHint', {value:selected?.rate_multiplier}) }}</p>
        <label v-if="newPrice" class="block text-sm">{{ t('videoSpecs.model') }}
          <input v-model.trim="newModelID" required maxlength="100" class="input mt-1" :placeholder="'video-example'" />
        </label>
        <label v-if="priceModel && originalPrice && originalPrice.models.length>1 && !originalPrice.models.some(m=>m.endsWith('*'))" class="block text-sm">
          {{ t('videoSpecs.scope') }}
          <select v-model="priceScope" class="input mt-1" @change="applyScope">
            <option value="model">{{ t('videoSpecs.oneModel',{model:priceModel}) }}</option>
            <option value="card">{{ t('videoSpecs.wholeCard') }}</option>
          </select>
        </label>
        <p v-if="originalPrice" class="break-all text-xs text-gray-500">{{ t('videoSpecs.affected') }}: {{ priceDraft?.models.join(' · ') }}</p>
        <p v-if="sharedVideoRule" class="vm-hint">{{ t('videoSpecs.otherModelRule') }}</p>
        <PricingEntryCard v-if="priceDraft" :entry="priceDraft" :platform="originalPrice?.platform || 'openai'" customer-video-pricing enable-video-rules video-only @update="priceDraft=$event" />
        <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
        </fieldset>
      </form>

    </template>
    <template v-else-if="dialog==='official' && managedModel">
      <form id="video-official-form" @submit.prevent="saveOfficial">
        <VideoOfficialComparisonEditor :paused-keys="pausedOfficialKeys" :model="managedModel" :drafts="officialDraft" :disabled="saving" @change="editOfficial" />
        <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
      </form>
    </template>
    <template v-else-if="dialog==='spec'">      <form id="video-spec-form" @submit.prevent="saveSpec">
        <fieldset :disabled="saving" class="space-y-4">
        <p class="text-sm text-gray-500">{{ t('videoSpecs.specHint') }}</p>
        <p v-if="repairLoading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
        <p v-else-if="!sources.length" class="text-sm text-gray-500">{{ t('videoSpecs.noAccounts') }}</p>
        <label v-else class="block text-sm">{{ t('videoSpecs.account') }}
          <select :value="sourceIndex" class="input mt-1" @change="selectSource">
            <option v-for="(source,index) in sources" :key="source.account_id+'-'+(source.base_model||index)" :value="index">{{ source.name }} (#{{ source.account_id }}) · {{ source.base_model || source.status }}</option>
          </select>
        </label>
        <div v-if="repairMode" class="flex gap-2">
          <button type="button" class="btn btn-secondary" :disabled="repairLoading||repairPage<=1" @click="getRepairAccounts(repairPage-1)">{{ t('myVideos.previous') }}</button>
          <button type="button" class="btn btn-secondary" :disabled="repairLoading||!repairMore" @click="getRepairAccounts(repairPage+1)">{{ t('myVideos.next') }}</button>
        </div>
        <template v-if="source">
          <p v-if="source.group_ids?.length" class="text-xs text-gray-500">{{ t('videoSpecs.group') }}: {{ source.group_ids.map(id=>source.groups?.find(g=>g.id===id)?.name||'#'+id).join(' · ') }}</p>
          <p v-if="!source.videos_configured" class="text-sm text-gray-500">{{ t('videoSpecs.enableFirst') }}</p>
          <p v-else-if="!source.has_settings_object || !source.has_valid_route" class="text-sm text-gray-500">{{ t('videoSpecs.setupFirst') }}</p>
          <template v-else>
            <p v-if="source.spec_state!=='valid'" class="text-sm text-gray-500">{{ t('videoSpecs.invalidSpec') }} {{ t(source.spec_issue==='reference_upstream_limits'?'videoSpecs.invalidDuration':source.spec_issue==='reference_limits'?'videoSpecs.invalidReference':'videoSpecs.invalidOutput') }}</p>
            <label class="block text-sm">{{ t('videoSpecs.scope') }}
              <select  :value="target" data-testid="video-spec-target" class="input mt-1" @change="changeTarget">
                <option value="override">{{ t('videoSpecs.modelSpec') }}</option>
                <option value="defaults">{{ t('videoSpecs.defaultSpec') }}</option>
              </select>
            </label>
            <template v-if="target==='override'">
              <label class="block text-sm">{{ t('videoSpecs.baseModel') }}
                <input  :value="baseModel" data-testid="video-spec-base" :readonly="!repairMode && !!source.base_model" list="video-base-model-options" class="input mt-1" maxlength="100" required @change="changeBaseModel" />
                <datalist id="video-base-model-options"><option v-for="name in source.base_models || []" :key="name" :value="name" /></datalist>
              </label>
              <VideoRelayOverrideEditor :key="source.account_id+':'+baseModel" v-model="overrideSpecDraft" :defaults="sourceDefaults" spec-only />
            </template>
            <template v-else>
              <p class="text-xs text-gray-500">{{ t('videoSpecs.defaultHint') }}</p>
              <label class="block text-sm">{{ t('videoSpecs.resolution') }}
                <input :value="defaultSpecDraft.resolutions?.join(', ')" class="input mt-1" required @change="changeResolutions" />
              </label>
              <div class="grid gap-2 sm:grid-cols-3">
                <label v-for="key in secondsKeys" :key="key" class="text-sm">{{ t('admin.videoRelay.'+key) }}
                  <input v-model.number="defaultSpecDraft[key]" class="input mt-1" type="number" min="1" :max="OPENAI_VIDEO_MAX_SECONDS" required />
                </label>
              </div>
              <label class="block text-sm">{{ t('videoSpecs.referenceFormat') }}
                <select v-model="defaultSpecDraft.reference_format" class="input mt-1">
                  <option value="arrays">arrays</option>
                  <option value="frame_and_references">frame_and_references</option>
                </select>
              </label>
              <VideoRelayReferenceSettings :model-value="defaultSpecDraft" />
              <VideoRelayAdvancedSettings :key="source.account_id" :model-value="defaultSpecDraft" spec-only />
            </template>
          </template>
        </template>
        <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
        </fieldset>
      </form>
</template>
    <template v-else-if="dialog==='success' && managedModel">
     <VideoSuccessEditor v-model="successDraft" :model="managedModel" :saving="saving" :mismatch="supplyChanged" @save="saveSuccess" />
     <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
    </template>
    <template v-else-if="dialog==='note'">
     <textarea v-model="noteDraft" :disabled="saving" maxlength="600" rows="4" class="input mt-2 text-sm font-normal" :placeholder="t('videoSpecs.noteExample')" />
     <p class="mt-1 text-xs font-normal text-gray-500">{{ t('videoSpecs.noteHint') }} · {{ [...noteDraft].length }}/300</p>
     <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
    </template>
    <template v-else-if="dialog==='lines'">
     <VideoSpecsLinesPanel :lines="costLines" :cost-unavailable="!!selected?.cost_unavailable" />
     <form v-if="costLines.length" id="video-cost-form" @submit.prevent="saveCost">
      <fieldset :disabled="saving" class="space-y-3">
       <select :value="costIndex" class="vm-select" @change="changeCost">
        <option v-for="(line,i) in costLines" :key="line.account_id" :value="i">{{ line.account_name }} · {{ line.base_model }}</option>
       </select>
       <p v-for="line in routeDetails" :key="line" class="vm-hint">{{ line }}</p>
       <template v-if="costEditable">
        <p class="vm-hint">{{ t(costLine?.cost_explicit?'videoSpecs.costOverride':'videoSpecs.costInherited') }} · {{ costSource?.groups?.map(g=>g.name).join(' · ')||costSource?.group_ids?.join(' · ') }}</p>
        <VideoPriceRulesField v-model="costDraft" cost reset-unit-price />
       </template>
       <p v-else class="vm-hint">{{ t('videoSpecs.costReadOnly') }}</p>
      </fieldset>
      <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
     </form>
    </template>
    <p v-if="dialog==='price'||dialog==='spec'||dialog==='lines'" class="vm-hint">{{ t('videoSpecs.specSwitch') }}</p>
    <div v-if="changesPreview.length" class="space-y-1 break-all rounded-lg border p-3 text-xs">
     <b>{{ t('videoSpecs.sheetReview') }} · {{ selected?.name }}</b>
     <p v-for="(change,i) in changesPreview" :key="i">{{ change }}</p>
    </div>
   </div>
   <template #footer>
    <div class="vm" style="width:100%;flex-direction:row;justify-content:flex-end;gap:8px">
    <template v-if="dialog==='price'"><button class="btn btn-secondary" :disabled="saving" @click="closeDialog">{{ t('common.cancel') }}</button><button v-if="priceDraft" class="btn btn-primary" type="submit" form="video-price-form" :disabled="saving">{{ t('common.save') }}</button></template>
    <template v-else-if="dialog==='official'"><button class="btn btn-secondary" :disabled="saving" @click="closeDialog">{{ t('common.cancel') }}</button><button class="btn btn-primary" type="submit" form="video-official-form" :disabled="saving||!officialValid||!Object.keys(officialChanges).length">{{ t('common.save') }}</button></template>
    <template v-else-if="dialog==='spec'"><button class="btn btn-secondary" :disabled="saving" @click="closeDialog">{{ t('common.cancel') }}</button><button class="btn btn-primary" type="submit" form="video-spec-form" :disabled="saving||repairLoading||!source?.videos_configured||!source.has_settings_object||!source.has_valid_route">{{ t('common.save') }}</button></template>
    <template v-else-if="dialog==='success'"><button class="btn btn-secondary" :disabled="saving" @click="closeDialog">{{ t('common.cancel') }}</button><button class="btn btn-primary" type="submit" form="video-success-form" :disabled="saving||!tabChanged()">{{ t('common.save') }}</button></template>
    <template v-else-if="dialog==='note'"><button class="vm-btn vm-btn-sec" :disabled="saving" @click="closeDialog">{{ t('common.cancel') }}</button><button class="vm-btn vm-btn-primary" :disabled="saving||[...noteDraft].length>300" @click="savePresentation({notes:{[manageId]:noteDraft}},true)">{{ t('common.save') }}</button></template>
    <button v-else-if="dialog==='lines'&&costEditable" form="video-cost-form" type="submit" class="btn btn-primary" :disabled="!canEdit||!costDraft.length||!tabChanged()">{{ t('videoSpecs.saveCost') }}</button>
    <button v-else class="vm-btn vm-btn-sec" @click="closeDialog">{{ t('common.close') }}</button>
    </div>
   </template>
  </BaseDialog>
  <ConfirmDialog :show="!!impactMessage" :title="t('videoSpecs.impactModels')" :message="impactMessage" :confirm-text="t('videoSpecs.confirmImpact')" :cancel-text="t('videoSpecs.backToEdit')" @confirm="finishImpact(true)" @cancel="finishImpact(false)"/>
  <ConfirmDialog :show="!!saleDraft" :danger="saleDraft?.action==='delist'" :title="saleDraft?t('videoSpecs.'+saleDraft.action):''" :message="saleConfirmation" :confirm-text="saleDraft?t('videoSpecs.'+saleDraft.action):''" @confirm="saveSale" @cancel="saleDraft=null" />
  <ConfirmDialog :show="!!removeDraft" danger :title="t('videoSpecs.deleteTitle')" :message="removeDraft?t(removeDraft.card.models.length===1?'videoSpecs.deleteMessage':'videoSpecs.deleteMessagePartial',{group:selected?.name,model:removeDraft.model}):''" :confirm-text="t('videoSpecs.deleteConfirm')" @confirm="removePrice" @cancel="removeDraft=null" />
 </section>
</template>
<script setup lang="ts">
import { computed, provide, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { VueDraggable } from 'vue-draggable-plus'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import VideoSpecSheet from './VideoSpecSheet.vue'
import VideoPriceRulesField from '@/components/admin/channel/VideoPriceRulesField.vue'
import type {VideoRelayPriceRule} from '@/types/videoRelay'
import VideoSuccessEditor from './VideoSuccessEditor.vue'
import VideoSpecsUserTable from './VideoSpecsUserTable.vue'
import VideoSpecsAdminTable from './VideoSpecsAdminTable.vue'
import VideoSpecsPendingTable from './VideoSpecsPendingTable.vue'
import VideoSpecsLinesPanel from './VideoSpecsLinesPanel.vue'
import {useVideoImpact} from './videoImpact'
import VideoOfficialComparisonEditor from './VideoOfficialComparisonEditor.vue'
import { updateVideoPriceWarning } from '@/api/admin/settings'
import { specLabel,specTargets, ICON, familyIndex, monogram, splitModelName, resolutionLabel, resolutionOrder, buildUserRows, costLevel, type PendingIssue } from './videoSpecDisplay'
import '@/styles/video-specs.css'
import PricingEntryCard from '@/components/admin/channel/PricingEntryCard.vue'
import { createDefaultTimePricingForm, toNullableNumber, type PricingFormEntry } from '@/components/admin/channel/types'
import VideoRelayOverrideEditor from '@/components/account/VideoRelayOverrideEditor.vue'
import VideoRelayReferenceSettings from '@/components/account/VideoRelayReferenceSettings.vue'
import VideoRelayAdvancedSettings from '@/components/account/VideoRelayAdvancedSettings.vue'
import { normalizeVideoResolution, OPENAI_VIDEO_MAX_SECONDS, type OpenAIVideoSettings, type VideoRelayModelOverride, type VideoRelaySpecFields } from '@/components/account/openAIVideoSettings'
import type { ChannelModelPricing, PricingInterval } from '@/api/admin/channels'
import { videoModelsAPI, type AdminVideoCatalogGroup, type VideoCatalogGroup, type VideoCatalogModel, type VideoGroupRef, type VideoPresentationPatch, type VideoSuccessRecord, type VideoSettingsSource, type VideoSpecPause,type VideoSettingsSave } from '@/api/videoModels'
import { adminQuotes,refreshOfficial,draftFor,officialDraftChanges, validOfficialDraft, type OfficialDraft } from './videoOfficialComparison'
import { useClipboard } from '@/composables/useClipboard'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { getAuthToken } from '@/api/auth'
import VideoSuccessSettings from './VideoSuccessSettings.vue'

const props=defineProps<{admin?:boolean}>()
const {t}=useI18n()
const {copyToClipboard}=useClipboard()
const authStore=useAuthStore()
const appStore=useAppStore()
let identity=captureCanvasIdentity(authStore)
const groups=ref<VideoGroupRef[]>([])
const userGroups=ref<VideoCatalogGroup[]>([])
const selected=ref<AdminVideoCatalogGroup|null>(null)
const groupId=ref<number>()
const loading=ref(false), saving=ref(false), stale=ref(false)
const error=ref(''), notice=ref(''), dialogError=ref('')
const search=ref(''), resolution=ref(''), material=ref('')
let controller:AbortController|undefined
let mounted=true
const catalog=computed(()=>props.admin?selected.value:userGroups.value.find(g=>g.id===groupId.value))
const canEdit=computed(()=>props.admin && !selected.value?.presentation_invalid && !!selected.value && !loading.value && !stale.value && !saving.value)
const resolutions=computed(()=>[...new Set(catalog.value?.models.flatMap(m=>m.video.combinations.map(c=>c.resolution))||[])].sort(resolutionOrder))
const materials=[['','allMaterials'],['images','matImages'],['videos','matVideos'],['audios','matAudios']] as const
const displayFilter=computed(()=>({resolution:resolution.value,material:material.value}))
const category=ref({family:'',variant:''})
const categoryFields=['family','variant'] as const
function categories(field:typeof categoryFields[number]){
 return [...new Set(selected.value?.models.map(m=>selected.value?.presentation?.[m.id]?.[field]).filter(Boolean))].sort()
}
const searchedModels=computed(()=>(catalog.value?.models||[]).filter(m=>{
 if(categoryFields.some(k=>category.value[k]&&selected.value?.presentation?.[m.id]?.[k]!==category.value[k]))return false
 const lines=props.admin?selected.value?.model_costs[m.id]?.lines:[]
 return !search.value||(m.id+' '+(m.video.presentation?.note||'')+' '+(lines||[]).map(l=>l.account_name+' '+l.base_model).join(' ')).toLowerCase().includes(search.value.toLowerCase())
}))
const previewModels=computed(()=>selected.value?.show_counts_to_users ? searchedModels.value : searchedModels.value.map(model=>({
 ...model,
 video:{...model.video, combinations:model.video.combinations.map(combination=>{
  if(!combination.upstream_success)return combination
  const success={...combination.upstream_success}
  delete success.successes
  delete success.requests
  return {...combination,upstream_success:success}
 })}
})))
const userHasRows=computed(()=>searchedModels.value.some(m=>buildUserRows(m.video.combinations,displayFilter.value).length))
const resetKey=ref(0),onlyLow=ref(false),activeTab=ref<'sale'|'pending'|'paused'>('sale')
const mainCard=ref<HTMLElement|null>(null)
const checkFilter=ref('')
function clearFilters(){
 category.value={family:'',variant:''}
 onlyLow.value=false;search.value='';resolution.value='';material.value='';checkFilter.value=''
}
function chooseCheck(id:string){
 clearFilters()
 checkFilter.value=['supply','config','missing','unavailable'].includes(id)?id:''
 onlyLow.value=id==='profit'
 activeTab.value=id==='paused'?'paused':['supply','config','pending'].includes(id)?'pending':'sale'
 mainCard.value?.scrollIntoView?.({block:'nearest'})
}
const lineDraft=ref<string|number>(50)
const lineValid=computed(()=>lineDraft.value!==''&&Number.isInteger(Number(lineDraft.value))&&Number(lineDraft.value)>=0&&Number(lineDraft.value)<=1000)
const stats=computed(()=>{
 const g=selected.value
 const levels=(g?.models||[]).flatMap(m=>m.video.combinations.map((c,i)=>costLevel(g?.model_costs[m.id]?.combinations[i]??[],c.price,g?.price_warning_margin_percent??50,!!g?.cost_unavailable).level))
 return {combinations:levels.length,lines:new Set(Object.values(g?.model_costs||{}).flatMap(c=>c.lines.map(l=>l.account_id))).size,low:levels.filter(l=>l==='lo'||l==='neg').length,unknown:levels.filter(l=>l==='unk').length}
})
function maintenanceModels(g?:AdminVideoCatalogGroup|null){return [...(g?.models??[]),...(g?.paused_models??[])]}
const pendingNotes=computed(()=>stale.value||catalog.value?.video_catalog?[]:Object.entries(selected.value?.presentation||{}).filter(([id,info])=>!info.paused&&!info.paused_specs?.length&&!!info.note&&!selected.value?.models.some(m=>m.id===id)))
// Use a single timer for the next visible expiry. Browsing never refreshes the feed.
const successTime=ref(Date.now())
provide('videoSuccessTime',successTime)
watch([catalog,stale,()=>catalog.value?.models.flatMap(m=>m.video.combinations.map(c=>c.upstream_success?.expires_at))],(_,__,cleanup)=>{
 const expiries=catalog.value?.models.flatMap(m=>m.video.combinations.map(c=>Date.parse(c.upstream_success?.expires_at??'')))??[]
 let timer:number|undefined
 function advance(){
  successTime.value=stale.value?Infinity:Date.now()
  const next=expiries.reduce((min,n)=>n>successTime.value?Math.min(min,n):min,Infinity)
  if(Number.isFinite(next))timer=window.setTimeout(advance,Math.min(next-successTime.value,2147483647))
 }
 advance()
 cleanup(()=>window.clearTimeout(timer))
},{immediate:true})
const successDraft=ref<VideoSuccessRecord[]>([])
const noteId=ref(''),noteDraft=ref('')
const officialDraft=ref<Record<string,OfficialDraft>>({})
const sorting=ref(false),sortDraft=ref<string[]>([])
type ManageTab='success'|'price'|'official'|'spec'|'note'|'lines'
const dialog=ref<ManageTab|''>('')
const manageId=ref(''),tabSnapshot=ref('')
const sheet=ref(false),sheetDirty=ref(false),preview=ref(false)
const sheetModels=ref<VideoCatalogModel[]>([])
function openSheet(){
 if(!canEdit.value||!canLeave())return
 resetDrafts();error.value=''
 sheetModels.value=searchedModels.value.slice()
 sheet.value=true
}
function closeSheet(){if(canLeave())resetDrafts()}
const dirty=computed(()=>sheetDirty.value||sorting.value || (!!dialog.value && (!manageId.value || tabChanged())))
function canLeave(){return !saving.value&&(!dirty.value||window.confirm(t('videoSpecs.discard')))}
defineExpose({canLeave})
function identityCurrent(){return identity.isCurrent(getAuthToken())}
function clearCatalog(key:string){
  controller?.abort();controller=undefined
  ++repairEpoch;repairLoading.value=false
  groups.value=[];userGroups.value=[];selected.value=null;groupId.value=undefined
  resetDrafts();loading.value=false;saving.value=false;stale.value=true;notice.value='';error.value=t(key)
}
function checkIdentity(){if(!identityCurrent())clearCatalog('videoSpecs.identityChanged')}
function isPermissionError(e:unknown){const status=(e as {status?:number}|null)?.status;return status===401||status===403}
function resetDrafts(){sheet.value=false;sheetDirty.value=false;sheetModels.value=[];preview.value=false;costDraft.value=[];noteDraft.value='';successDraft.value=[];priceDraft.value=null;originalPrice.value=null;defaultSpecDraft.value={};overrideSpecDraft.value={};finishImpact(false);saleDraft.value=null;manageId.value='';removeDraft.value=null;noteId.value='';officialDraft.value={};sorting.value=false;dialog.value='';dialogError.value='';sources.value=[]}
function validGroupId(id:unknown):id is number{return typeof id==='number'&&Number.isSafeInteger(id)&&id>0}
function groupPreferenceKey(accountId:number){return 'admin-video-model-group:'+accountId}
async function loadAdminCatalog(group:number|undefined,req:AbortController,guard:ReturnType<typeof captureCanvasIdentity>,includeStats?:boolean){
  const checkCurrent=()=>{
    if(!mounted||req.signal.aborted||identity!==guard||!guard.isCurrent(getAuthToken()))throw new Error('stale')
  }
  const request=(id?:number)=>{
    checkCurrent()
    const options={signal:req.signal,sessionGuard:guard.isCurrent}
    return includeStats?videoModelsAPI.admin(id,options,true):videoModelsAPI.admin(id,options)
  }
  if(group!==undefined)return request(group)
  const key=groupPreferenceKey(guard.accountId)
  let remembered:number|undefined
  try{const id=Number(localStorage.getItem(key));if(validGroupId(id))remembered=id}catch{/* Browser preference storage is optional. */}
  const preferred=async(id:number)=>{
    try{return await request(id)}catch(e){
      checkCurrent()
      const error=e as {status?:number;reason?:string}|null
      if(error?.status!==404||error?.reason!=='GROUP_NOT_FOUND')throw e
      return null
    }
  }
  if(remembered!==undefined){
    const data=await preferred(remembered)
    if(data)return data
    checkCurrent()
    try{localStorage.removeItem(key)}catch{/* Browser preference storage is optional. */}
  }
  checkCurrent()
  const settings=appStore.cachedPublicSettings??await appStore.fetchPublicSettings()
  const configured=settings?.quick_import_image_group_id
  if(validGroupId(configured)&&configured!==remembered){
    const data=await preferred(configured)
    if(data)return data
  }
  return request()
}
async function load(group?:number, confirmation?:{groupTime?:string;account?:number;revision?:string;costRevision?:string;base?:string}, statsRefresh?:{includeStats:boolean}){
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return false}
  const guard=identity
  controller?.abort();const req=new AbortController();controller=req
  const previousLine=lineDraft.value
  loading.value=true;error.value=''
  try{
    if(props.admin){
      const data=await loadAdminCatalog(group,req,guard,statsRefresh?.includeStats)
      if(!mounted||req.signal.aborted||identity!==guard)return false
      if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return false}
      groups.value=data.groups;selected.value=data.selected;groupId.value=data.selected?.id
      if(!statsRefresh||lineDraft.value===previousLine)lineDraft.value=data.selected?.price_warning_margin_percent??50
      if(!statsRefresh)++resetKey.value
      if(confirmation&&data.selected?.video_catalog)throw new Error('unavailable')
      if(confirmation?.groupTime&&data.selected?.updated_at!==confirmation.groupTime)throw new Error('stale')
      if(confirmation?.costRevision){
       const lines=Object.values(data.selected?.model_costs??{}).flatMap(cost=>cost.lines)
       if(!lines.some(l=>l.account_id===confirmation.account&&l.base_model===confirmation.base&&l.expected_cost_revision===confirmation.costRevision))throw new Error('stale')
      }else if(confirmation?.account){
        const matches=[...(maintenanceModels(data.selected).flatMap(m=>m.source?.accounts||[])||[]),...(data.selected?.issues.flatMap(i=>i.sources)||[])].filter(a=>a.account_id===confirmation.account)
        if(!matches.some(a=>a.expected_revision===confirmation.revision))throw new Error('stale')
      }
    }else{
      const data=await videoModelsAPI.user({signal:req.signal,sessionGuard:guard.isCurrent})
      if(!mounted||req.signal.aborted||identity!==guard)return false
      if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return false}
      groups.value=data.groups;userGroups.value=data.groups
      groupId.value=data.groups.some(g=>g.id===groupId.value)?groupId.value:data.groups[0]?.id
    }
    stale.value=false
    if(props.admin&&!statsRefresh){const g=selected.value;checkFilter.value='';activeTab.value=g?.video_catalog||!g?.enabled&&!g?.missing_price_checked||!g?.models.length&&pendingIssues.value.length?'pending':!g?.models.length&&pausedCount.value?'paused':'sale'}
    return true
  }catch(e){
    if(!req.signal.aborted&&mounted){
      if(!guard.isCurrent(getAuthToken()))clearCatalog('videoSpecs.identityChanged')
      else if(isPermissionError(e))clearCatalog('videoSpecs.forbidden')
      else {stale.value=true;error.value=t(confirmation?'videoSpecs.savedUnconfirmed':'videoSpecs.loadFailed')}
    }
    return false
  }finally{if(controller===req){loading.value=false;controller=undefined}}
}
async function refreshStatsCatalog(expectedGroup:number|undefined,includeStats:boolean){
  if(expectedGroup===undefined||expectedGroup!==groupId.value||loading.value||saving.value
    ||dialog.value||sheet.value||sorting.value||preview.value||saleDraft.value||removeDraft.value
    ||impactMessage.value||!selected.value||!lineValid.value
    ||Number(lineDraft.value)!==selected.value.price_warning_margin_percent)return false
  return await load(expectedGroup,undefined,{includeStats})
    &&selected.value?.id===expectedGroup&&!selected.value.video_catalog
}
function refresh(){if(!canLeave())return;resetDrafts();notice.value='';if(!identityCurrent())identity=captureCanvasIdentity(authStore);void load(groupId.value)}
async function changeGroup(event:Event){
  const el=event.target as HTMLSelectElement
  const next=Number(el.value)
  if(!canLeave()){el.value=String(groupId.value);return}
  resetDrafts();clearFilters();notice.value='';++resetKey.value
  if(props.admin){
    const guard=identity
    if(await load(next)&&mounted&&identity===guard&&guard.isCurrent(getAuthToken())&&groupId.value===next){
      try{localStorage.setItem(groupPreferenceKey(guard.accountId),String(next))}catch{/* Browser preference storage is optional. */}
    }
  }else groupId.value=next
}
function onBeforeUnload(event:BeforeUnloadEvent){if(dirty.value||saving.value){event.preventDefault();event.returnValue=''}}
watch(()=>[authStore.user?.id,authStore.logoutVersion,authStore.isLoggingOut,authStore.isAuthenticated,authStore.token],checkIdentity)
onMounted(()=>{window.addEventListener('beforeunload',onBeforeUnload);window.addEventListener('storage',checkIdentity);void load()})
onUnmounted(()=>{mounted=false;controller?.abort();window.removeEventListener('beforeunload',onBeforeUnload);window.removeEventListener('storage',checkIdentity)})

function cardFor(m:VideoCatalogModel){return selected.value?.price_cards[m.source?.price_card_index??-1]}
function cardModels(card:ChannelModelPricing){return Array.isArray(card.models)?card.models.filter(m=>typeof m==='string'&&!!m.trim()):[]}
function editableCard(card:ChannelModelPricing){return card.billing_mode==='video'&&Array.isArray(card.models)&&card.models.length>0&&cardModels(card).length===card.models.length}
function rawPrice(value:number|null|undefined){return value==null?t('videoSpecs.notSet'):'¥'+value}
function cardLines(card:ChannelModelPricing){
  if(card.video_rules?.length)return card.video_rules.map(r=>[r.resolution||t('common.all'),r.min_seconds+'–'+r.max_seconds+' s',t(r.has_reference_video?'videoSpecs.withVideo':'videoSpecs.withoutVideo'),rawPrice(r.price),t(r.unit==='per_second'?'modelPlaza.video.perOutputSecond':'modelPlaza.video.perItem'),...(r.reference_billing_mode==='reference_seconds'?[t('modelPlaza.video.referenceAdditional',{price:r.reference_price??'—'})]:[])].join(' · '))
  return [t('videoSpecs.defaultPrice')+': '+rawPrice(card.per_request_price)+' · '+t('modelPlaza.video.perOutputSecond'),...(card.intervals||[]).map(r=>r.tier_label+' · '+rawPrice(r.per_request_price)+' · '+(r.per_request_price==null||r.per_request_price<=0?t('videoSpecs.fallbackPrice'):t('modelPlaza.video.perOutputSecond')))]
}
function startSort(){if(!canLeave())return;resetDrafts();search.value='';resolution.value='';material.value='';sortDraft.value=catalog.value?.models.map(m=>m.id)||[];sorting.value=true}
function move(index:number,dir:number){const next=index+dir;if(next<0||next>=sortDraft.value.length)return;const rows=[...sortDraft.value];[rows[index],rows[next]]=[rows[next],rows[index]];sortDraft.value=rows}
function clearPending(id:string){if(!stale.value&&!catalog.value?.video_catalog&&canLeave())void savePresentation({notes:{[id]:''}})}
async function savePresentation(patch:VideoPresentationPatch,modal=false){
  const g=selected.value;if(!g||!canEdit.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  saving.value=true;error.value='';notice.value=''
  try{
    const result=await videoModelsAPI.saveGroup(g.id,{expected_updated_at:g.updated_at,video_presentation_patch:patch},{sessionGuard:guard.isCurrent})
    if(!mounted||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    g.updated_at=result.updated_at;g.presentation=result.video_presentation??null
    for(const m of maintenanceModels(g)){
      if(patch.success && Object.prototype.hasOwnProperty.call(patch.success,m.id))for(const c of m.video.combinations)if(c.upstream_success?.source!=='feed')delete c.upstream_success
      const presentation=g.presentation?.[m.id]
      if(patch.official_comparisons?.[m.id])refreshOfficial(m,presentation?.official_comparisons)
      if(patch.slot_notes?.[m.id]){
       for(const c of m.video.combinations)delete c.notes
       for(const slot of m.official_slots??[]){
        const c=m.video.combinations[slot.combination_index],note=presentation?.slot_notes?.[slot.key]
        if(c&&note)(c.notes??={})[slot.seconds??0]=note
       }
      }
      m.video.presentation=presentation?{note:presentation.note,rank:presentation.rank,family:presentation.family,variant:presentation.variant}:undefined
    }
    g.models.sort((a,b)=>(a.video.presentation?.rank||Number.MAX_SAFE_INTEGER)-(b.video.presentation?.rank||Number.MAX_SAFE_INTEGER)||(a.id<b.id?-1:a.id>b.id?1:0))
    if(sheet.value){resetDrafts();clearFilters()}
    noteId.value='';sorting.value=false
    if(modal){dialog.value='';manageId.value=''}
    notice.value=t(patch.success?'videoSpecs.statsSaved':'videoSpecs.saved')
  }catch(e){handleSaveError(e,guard,modal)}finally{if(identity===guard)saving.value=false}
}

const clone=<T,>(v:T):T=>JSON.parse(JSON.stringify(v)) as T
const newPrice=ref(false),newModelID=ref(''),priceModel=ref(''),priceScope=ref<'model'|'card'>('card')
const originalPrice=ref<ChannelModelPricing|null>(null),priceDraft=ref<PricingFormEntry|null>(null)
function form(card?:ChannelModelPricing):PricingFormEntry{return {
  models:card?cardModels(card).slice():[],billing_mode:'video',input_price:null,output_price:null,cache_write_price:null,cache_read_price:null,
  image_input_price:null,image_output_price:null,per_request_price:card?.per_request_price??null,intervals:(card?.intervals||[]).map(row=>({...row})),
  time_pricing:createDefaultTimePricingForm(),...(card?.video_rules!=null?{video_rules:clone(card.video_rules)}:!card?{video_rules:[{resolution:'',min_seconds:5,max_seconds:15,unit:'per_second',price:null,has_reference_video:false}]}:{})
}}
function openNewPrice(model=''){if(!canLeave())return;resetDrafts();newPrice.value=true;newModelID.value=model;originalPrice.value=null;priceDraft.value=form();priceModel.value='';dialog.value='price'}
function openPrice(card:ChannelModelPricing,model?:string){
  if(!editableCard(card)){error.value=t('videoSpecs.invalidCardHint');return}
  if(!canLeave())return;resetDrafts();initPrice(card,model)
}
function initPrice(card:ChannelModelPricing,model?:string){
 newPrice.value=false;originalPrice.value=clone(card);priceDraft.value=form(card);priceModel.value=model?card.models.find(m=>m.trim().toLowerCase()===model.trim().toLowerCase())||'':''
  priceScope.value=priceModel.value&&card.models.length>1&&!card.models.some(m=>m.endsWith('*'))?'model':'card'
  applyScope();dialog.value='price'
}
function applyScope(){if(priceDraft.value&&originalPrice.value)priceDraft.value.models=priceScope.value==='model'?[priceModel.value]:originalPrice.value.models.slice()}
function stripMetadata<T extends object>(object:T):T{
  const value=clone(object) as T & Record<string,unknown>
  for(const key of ['id','channel_id','pricing_id','created_at','updated_at'])delete value[key]
  return value
}
async function saveSheetPrices(cards:ChannelModelPricing[]){
 const g=selected.value,guard=identity
 if(!g||!canEdit.value||!sheet.value||!cards.length)return
 if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
 saving.value=true;error.value='';notice.value=''
 try{
  const result=await videoModelsAPI.saveGroup(g.id,{expected_updated_at:g.updated_at,model_pricing_patch:{upsert:cards.map(c=>stripMetadata(c))}},{sessionGuard:guard.isCurrent})
  if(!mounted||identity!==guard||selected.value!==g)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  resetDrafts();clearFilters()
  if(await load(g.id,{groupTime:result.updated_at}))notice.value=t('videoSpecs.saved')
 }catch(e){handleSaveError(e,guard,false)}finally{if(identity===guard)saving.value=false}
}
async function savePrice(){
  const g=selected.value,draft=priceDraft.value;if(!g||!draft||!canEdit.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  if(newPrice.value&&(!newModelID.value||newModelID.value.includes('*')||[...newModelID.value].length>100)){dialogError.value=t('videoSpecs.invalidModel');return}
  const card=stripMetadata(originalPrice.value||{
    platform:'openai',models:[],billing_mode:'video',input_price:null,output_price:null,cache_write_price:null,cache_read_price:null,image_input_price:null,image_output_price:null,per_request_price:null,intervals:[],time_pricing:null
  } as ChannelModelPricing)
  if(draft.video_rules?.length===0){
   dialogError.value=t('videoSpecs.lastRule')
   return
  }
  card.models=newPrice.value?[newModelID.value]:draft.models
  card.per_request_price=draft.video_rules!=null?null:toNullableNumber(draft.per_request_price)
  if(draft.video_rules!=null){card.video_rules=draft.video_rules.map(r=>({...r,price:toNullableNumber(r.price)}));card.intervals=[]}
  else{delete card.video_rules;card.intervals=draft.intervals.map(row=>stripMetadata({...row,per_request_price:toNullableNumber(row.per_request_price)}) as PricingInterval)}
  saving.value=true;dialogError.value=''
  try{
    const result=await videoModelsAPI.saveGroup(g.id,{expected_updated_at:g.updated_at,model_pricing_patch:{...(newPrice.value?{create_only:true as const}:{}),upsert:[card]}},{sessionGuard:guard.isCurrent})
    if(!mounted||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    dialog.value='';notice.value=t('videoSpecs.saved');await load(g.id,{groupTime:result.updated_at})
  }catch(e){handleSaveError(e,guard,true)}finally{if(identity===guard)saving.value=false}
}
const sources=ref<VideoSettingsSource[]>([]),sourceIndex=ref(0)
const source=computed(()=>sources.value[sourceIndex.value])
const sourceDefaults=computed<VideoRelaySpecFields>(()=>({resolutions:[],min_seconds:0,max_seconds:0,default_seconds:0,...source.value?.defaults}))
const target=ref<'override'|'defaults'>('override'),baseModel=ref('')
const defaultSpecDraft=ref<Partial<OpenAIVideoSettings>>({})
const overrideSpecDraft=ref<VideoRelayModelOverride>({})
const repairMode=ref(false),repairPage=ref(1),repairMore=ref(false),repairLoading=ref(false)
let repairEpoch=0
const secondsKeys=['min_seconds','default_seconds','max_seconds'] as const
function openSpecs(list:VideoSettingsSource[]){
  if(!canLeave())return;resetDrafts();initSpecs(list)
}
function initSpecs(list:VideoSettingsSource[]){
 repairMode.value=false;sources.value=list;sourceIndex.value=0;initSource();dialog.value='spec'
}
function openRepair(){
  const map=new Map<number,VideoSettingsSource>()
  for(const m of selected.value?.models||[])for(const a of m.source?.accounts||[])if(!map.has(a.account_id))map.set(a.account_id,{...a,base_model:undefined})
  if(map.size){openSpecs([...map.values()]);return}
  if(!canLeave())return;resetDrafts();repairMode.value=true;dialog.value='spec';void getRepairAccounts(1)
}
async function getRepairAccounts(page:number){
  const g=selected.value;if(!g||repairLoading.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  if(sources.value.length&&!window.confirm(t('videoSpecs.discard')))return
  const req=++repairEpoch;repairLoading.value=true;dialogError.value=''
  try{
    const data=await videoModelsAPI.repairAccounts(g.id,page,{sessionGuard:guard.isCurrent})
    if(!mounted||req!==repairEpoch||dialog.value!=='spec'||selected.value?.id!==g.id||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    sources.value=data.accounts;repairPage.value=page;repairMore.value=data.has_more;sourceIndex.value=0;initSource()
  }catch(e){if(req===repairEpoch)handleSaveError(e,guard,true,false)}finally{if(req===repairEpoch)repairLoading.value=false}
}
function initSource(){target.value=source.value?.base_model?'override':'defaults';baseModel.value=source.value?.base_model||'';resetSpecDraft()}
function selectSource(event:Event){const el=event.target as HTMLSelectElement;if(!window.confirm(t('videoSpecs.discard'))){el.value=String(sourceIndex.value);return}
  sourceIndex.value=Number(el.value);initSource()}
function changeTarget(event:Event){const el=event.target as HTMLSelectElement;if(!window.confirm(t('videoSpecs.discard'))){el.value=target.value;return}
  target.value=el.value as 'override'|'defaults';resetSpecDraft()}
function changeBaseModel(event:Event){const el=event.target as HTMLInputElement;if(!window.confirm(t('videoSpecs.discard'))){el.value=baseModel.value;return}
  baseModel.value=el.value.trim();resetSpecDraft()}
function resetSpecDraft(){
  defaultSpecDraft.value={};overrideSpecDraft.value={}
  if(!source.value)return
  if(target.value==='defaults')defaultSpecDraft.value=clone({...source.value.defaults,reference_format:source.value.defaults.reference_format||'arrays'})
  else overrideSpecDraft.value=clone(source.value.overrides?.[baseModel.value]||{})
  const draft=target.value==='defaults'?defaultSpecDraft.value:overrideSpecDraft.value
  if(draft.reference_limits && !Array.isArray(draft.reference_limits.reference_resolutions)) draft.reference_limits.reference_resolutions=[]
}
function changeResolutions(event:Event){const el=event.target as HTMLInputElement;const values=el.value.split(/[,，\s]+/).filter(Boolean).map(normalizeVideoResolution);el.setCustomValidity(values.length&&values.every(Boolean)?'':t('admin.videoRelay.invalidResolution'));if(values.length&&values.every(Boolean))defaultSpecDraft.value.resolutions=values as string[]}
const {impactMessage,finishImpact,askImpact}=useVideoImpact()
async function saveSpec(){
  const g=selected.value,a=source.value;if(!g||!a||!canEdit.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  const common={group_id:g.id,expected_revision:a.expected_revision,expected_group_ids:a.group_ids}
  const patch:VideoSettingsSave=target.value==='override'
    ? {...common,target:'override',base_model:baseModel.value,spec:clone(overrideSpecDraft.value)}
    : {...common,target:'defaults',spec:clone(defaultSpecDraft.value)}
  if(specRange.value.removed.length)patch.spec.models_by_seconds=specRange.value.effective.models_by_seconds
  saving.value=true;dialogError.value=''
  try{
    const members=maintenanceModels(g).filter(m=>m.source?.accounts.some(item=>item.account_id===a.account_id)).map(m=>m.id)
    const ids=a.group_ids?.length?a.group_ids:[g.id]
    const labels=ids.map(id=>a.groups?.find(group=>group.id===id)?.name??(g.id===id?g.name:String(id)))
    if(!await askImpact([...members,...(a.base_models??[]),baseModel.value],labels))return
    if(!mounted||identity!==guard||!identityCurrent()||source.value!==a||dialog.value!=='spec')return
    const result=await videoModelsAPI.saveSpec(a.account_id,patch,{sessionGuard:guard.isCurrent})
    if(!mounted||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    dialog.value='';notice.value=t('videoSpecs.saved');await load(g.id,{account:a.account_id,revision:result.expected_revision})
  }catch(e){handleSaveError(e,guard,true)}finally{if(identity===guard)saving.value=false}
}
function closeDialog(){if(!canLeave())return;manageId.value='';dialog.value='';dialogError.value='';++repairEpoch;repairLoading.value=false}
const allManageTabs=[['price','tabPrice'],['official','tabOfficial'],['spec','tabSpec'],['note','tabNote'],['success','tabSuccess'],['lines','tabLines']] as const
const managedModel=computed(()=>maintenanceModels(selected.value).find(m=>m.id===manageId.value))
const manageTabs=computed(()=>allManageTabs.filter(([tab])=>tab==='success'?!!managedModel.value?.supply:tab!=='official'||!!managedModel.value?.official_slots?.length))
const savedSuccess=computed(()=>selected.value?.presentation?.[manageId.value]?.success)
const supplyChanged=computed(()=>!!savedSuccess.value && savedSuccess.value.supply!==managedModel.value?.supply)
function saveSuccess(){
 const supply=managedModel.value?.supply
 if(!supply)return
 return savePresentation({success:{[manageId.value]:successDraft.value.length?{supply,manual:successDraft.value.map(row=>{const record={...row};delete record.real_only;return record})}:null}},true)
}
const pausedOfficialKeys=computed(()=>new Set((selected.value?.before_pause?.[manageId.value]??[]).flatMap(c=>specTargets(c).map(s=>[s.resolution,s.min_seconds,s.max_seconds,s.with_video,c.price.unit,c.price.reference_billing_mode??''].join('/')))))
const savedOfficial=computed(()=>selected.value?.presentation?.[manageId.value]?.official_comparisons)
const officialValid=computed(()=>Object.entries(officialDraft.value).every(([key,draft])=>validOfficialDraft(draft,key)))
const officialChanges=computed(()=>officialDraftChanges(officialDraft.value,savedOfficial.value))
function editOfficial(key:string,draft:OfficialDraft){officialDraft.value[key]=draft}
function saveOfficial(){
 if(!officialValid.value||!Object.keys(officialChanges.value).length)return
 return savePresentation({official_comparisons:{[manageId.value]:officialChanges.value}},true)
}
const sharedVideoRule=computed(()=>{
 const card=originalPrice.value
 return card&&card.models.length>1&&card.video_rules?.some(r=>r.has_reference_video)&&selected.value?.models.some(m=>m.id!==manageId.value&&card.models.includes(m.id)&&m.video.combinations.some(c=>c.references.min_videos>0))
})
const costIndex=ref(0),costDraft=ref<VideoRelayPriceRule[]>([])
const costLines=computed(()=>selected.value?.model_costs[manageId.value]?.lines??[])
const costLine=computed(()=>costLines.value[costIndex.value])
const costSource=computed(()=>managedModel.value?.source?.accounts.find(a=>a.account_id===costLine.value?.account_id&&a.base_model===costLine.value?.base_model))
const costEditable=computed(()=>costLine.value?.expected_cost_revision&&costSource.value?.spec_state==='valid'&&costSource.value.base_models?.includes(costLine.value.base_model)&&costSource.value.group_ids?.includes(selected.value!.id))
const routeDetails=computed(()=>{
 const a=costSource.value,base=a?.base_model
 if(!a||!base)return []
 return routeSegments(base,{...a.defaults,...a.overrides[base]})
})
function routeSegments(base:string,spec:Partial<VideoRelaySpecFields>){
 const {allowed_seconds:seconds,min_seconds:lo,max_seconds:hi,models_by_seconds:mapping={}}=spec
 const result:string[]=[]
 function add(start:number,end:number,model?:string){
  result.push((start===end?start:start+'–'+end)+'s · '+base+' → '+(model||base+' ('+t('videoSpecs.useBase')+')'))
 }
 if(seconds?.length)for(const s of seconds)add(s,s,mapping[String(s)])
 else if(lo&&hi){
  let first=lo
  for(const s of Object.keys(mapping).map(Number).sort((a,b)=>a-b)){
   if(s<lo||s>hi)continue
   if(s>first)add(first,s-1)
   add(s,s,mapping[String(s)]);first=s+1
  }
  if(first<=hi)add(first,hi)
 }
 return result
}
function initCost(index:number){
 costIndex.value=index;costDraft.value=clone(costLine.value?.cost_rules??[])
 tabSnapshot.value=currentSnapshot();dialogError.value=''
}
function changeCost(event:Event){
 const el=event.target as HTMLSelectElement
 if(!canLeave()){el.value=String(costIndex.value);return}
 initCost(Number(el.value))
}
async function saveCost(){
 const g=selected.value,a=costSource.value,line=costLine.value,guard=identity
 if(!g||!canEdit.value||!costEditable.value||!a||!line?.expected_cost_revision||!costDraft.value.length||!tabChanged())return
 if(!identityCurrent())return clearCatalog('videoSpecs.identityChanged')
 const patch:VideoSettingsSave={target:'cost_override',group_id:g.id,expected_revision:a.expected_revision,expected_group_ids:a.group_ids,expected_cost_revision:line.expected_cost_revision,base_model:line.base_model,cost_rules:clone(costDraft.value)}
 saving.value=true;dialogError.value=''
 try{
  const models=maintenanceModels(g).filter(m=>m.source?.accounts.some(x=>x.account_id===a.account_id&&x.base_model===line.base_model)).map(m=>m.id)
  if(!await askImpact([line.account_name,line.base_model,...models],(a.group_ids??[]).map(id=>a.groups?.find(x=>x.id===id)?.name??String(id))))return
  if(!mounted||identity!==guard||!identityCurrent()||costSource.value!==a||dialog.value!=='lines')return
  const result=await videoModelsAPI.saveSpec(a.account_id,patch,{sessionGuard:guard.isCurrent})
  if(!mounted||identity!==guard)return
  if(!identityCurrent())return clearCatalog('videoSpecs.identityChanged')
  dialog.value=''
  if(!result.expected_cost_revision){stale.value=true;error.value=t('videoSpecs.savedUnconfirmed');return}
  if(await load(g.id,{account:a.account_id,costRevision:result.expected_cost_revision,base:line.base_model}))notice.value=t('videoSpecs.saved')
 }catch(e){handleSaveError(e,guard,true)}finally{if(identity===guard)saving.value=false}
}
const specRange=computed(()=>{
 const draft=target.value==='defaults'?defaultSpecDraft.value:overrideSpecDraft.value
 const effective={...(target.value==='defaults'?{}:sourceDefaults.value),...draft}
 const keys=Object.keys(effective.models_by_seconds??{})
 const removed=keys.filter(key=>effective.allowed_seconds?.length?!effective.allowed_seconds.includes(Number(key)):Number(key)<Number(effective.min_seconds)||Number(key)>Number(effective.max_seconds))
 if(removed.length){
  const mapping={...effective.models_by_seconds}
  for(const key of removed)delete mapping[key]
  effective.models_by_seconds=mapping
 }
 return {removed,effective}
})
function ruleSummary(rule:VideoRelayPriceRule){
 return [rule.resolution||t('common.all'),rule.min_seconds+'–'+rule.max_seconds+'s',t(rule.has_reference_video?'videoSpecs.withVideo':'videoSpecs.withoutVideo'),rawPrice(rule.price),t(rule.unit==='per_second'?'videoSpecs.unitSecond':'videoSpecs.unitItem'),rule.reference_billing_mode?t('videoSpecs.refPlus',{amount:rawPrice(rule.reference_price)}):''].filter(Boolean).join(' · ')
}
const changesPreview=computed(()=>{
 const out:string[]=[]
 function diff(name:string,before:unknown,after:unknown){
  if(JSON.stringify(before)===JSON.stringify(after))return
  const show=(v:unknown)=>v===undefined||v===null||v===''?'—':typeof v==='object'?JSON.stringify(v):String(v)
  out.push(name+' · '+show(before)+' → '+show(after))
 }
 const g=selected.value
 if(dialog.value==='lines'||dialog.value==='price'){
  const price=dialog.value==='price'
  const old=(price?originalPrice.value?.video_rules:costLine.value?.cost_rules)??[]
  const next=price?priceDraft.value?.video_rules??[]:costDraft.value
  if(price&&newPrice.value&&newModelID.value){
   const hit=g?.price_cards.flatMap(cardModels).find(id=>id.endsWith('*')&&newModelID.value.toLowerCase().startsWith(id.slice(0,-1).toLowerCase()))
   if(hit)out.push(t('videoSpecs.wildcard',{model:hit}))
  }
  const before=old.map(ruleSummary),after=next.map(ruleSummary)
  for(const r of old)if(!after.includes(ruleSummary(r))){
   diff(t('videoSpecs.removed'),ruleSummary(r),undefined)
   for(const fallback of next.filter(f=>!f.resolution&&r.resolution&&f.has_reference_video===r.has_reference_video&&f.min_seconds<=r.max_seconds&&f.max_seconds>=r.min_seconds)){
    out.push(t('videoSpecs.fallback')+' · '+ruleSummary(fallback))
   }
  }
  for(const r of after)if(!before.includes(r))diff(t('videoSpecs.added'),undefined,r)
  if(out.length){
   const ids=price?priceDraft.value?.models??[]:[manageId.value]
   for(const id of ids){
    const info=g?.presentation?.[id]
    const changedKeys=new Set([...Object.keys(info?.official_comparisons??{}),...Object.keys(info?.slot_notes??{})])
    for(const key of changedKeys){
     const [res,lo,hi,withVideo]=key.split('/')
     if(old.some(r=>!after.includes(ruleSummary(r))&&(!r.resolution||r.resolution===res)&&r.min_seconds<=Number(hi)&&r.max_seconds>=Number(lo)&&r.has_reference_video===(withVideo==='true'))){
      const fields=[info?.slot_notes?.[key]?t('videoSpecs.slotNote'):'',info?.official_comparisons?.[key]?t('videoSpecs.tabOfficial'):''].filter(Boolean)
      out.push(id+' · '+fields.join(' / ')+' · '+key+' · '+t('videoSpecs.verifyTier'))
     }
    }
    const lines=g?.model_costs[id]?.lines??[]
    for(const line of lines){
     const other=price?line.cost_rules:g?.price_cards.find(c=>c.models.includes(id))?.video_rules
     out.push([id,line.account_name,line.base_model,t(price?'videoSpecs.colCost':'videoSpecs.colPrice'),other?.map(ruleSummary).join(' / ')||'—',t('videoSpecs.routeLimits'),line.reference_upstream_limits?JSON.stringify(line.reference_upstream_limits):'—'].join(' · '))
    }
    if(!lines.length)out.push(id+' · '+t('videoSpecs.unverified'))
   }
   out.push(t('videoSpecs.switchRisk'))
  }
 }else if(dialog.value==='spec'&&source.value){
  const old=target.value==='defaults'?source.value.defaults:source.value.overrides[baseModel.value]
  const next=target.value==='defaults'?defaultSpecDraft.value:overrideSpecDraft.value
  for(const key of new Set([...Object.keys(old??{}),...Object.keys(next)])){
   diff(key,(old as Record<string,unknown>)?.[key],(next as Record<string,unknown>)[key])
  }
  if(specRange.value.removed.length)out.push(t('videoSpecs.removedMappings',{seconds:specRange.value.removed.join(', ')}))
  if(out.length){
   const a=source.value
   const bases=target.value==='defaults'?[...new Set([...(a.base_models??[]),...Object.keys(a.overrides),a.base_model??''])].filter(Boolean):[baseModel.value]
   for(const base of bases){
    const previous=routeSegments(base,{...a.defaults,...a.overrides[base]})
    const future=routeSegments(base,{...specRange.value.effective,...(target.value==='defaults'?a.overrides[base]:{})})
    for(const line of previous)if(!future.includes(line))out.push(t('videoSpecs.beforeSwitch')+' · '+line)
    for(const line of future)if(!previous.includes(line))out.push(t('videoSpecs.afterSwitch')+' · '+line)
   }
   out.push(t('videoSpecs.switchRisk'))
  }
 }else if(dialog.value==='official'){
  for(const [key,change] of Object.entries(officialChanges.value))diff(key,savedOfficial.value?.[key],change)
 }else if(dialog.value==='note')diff(t('videoSpecs.tabNote'),managedModel.value?.video.presentation?.note??'',noteDraft.value)
 return out
})
function currentSnapshot(){
 if(dialog.value==='lines')return JSON.stringify(costDraft.value)
 if(dialog.value==='price')return JSON.stringify([priceDraft.value,priceScope.value])
 if(dialog.value==='official')return JSON.stringify(officialDraft.value)
 if(dialog.value==='spec')return JSON.stringify([sourceIndex.value,target.value,baseModel.value,defaultSpecDraft.value,overrideSpecDraft.value])
 if(dialog.value==='success')return JSON.stringify(successDraft.value)
 if(dialog.value==='note')return noteDraft.value
 return ''
}
function tabChanged(){return currentSnapshot()!==tabSnapshot.value}
function initTab(tab:ManageTab){
 const model=managedModel.value;if(!model)return
 dialogError.value=''
 if(tab==='price'){
  const card=cardFor(model)
  priceDraft.value=null
  if(card&&editableCard(card))initPrice(card,model.id)
  else dialog.value='price'
 }else if(tab==='official'){
  officialDraft.value=Object.fromEntries([...new Set([...(model.official_slots??[]).map(s=>s.key),...Object.keys(savedOfficial.value??{})])].map(key=>{
   const saved=savedOfficial.value?.[key]
   return [key,draftFor(saved)]
  }))
  dialog.value='official'
 }else if(tab==='spec')initSpecs(model.source?.accounts||[])
 else if(tab==='success'){
  dialog.value='success'
  successDraft.value=supplyChanged.value?[]:clone(savedSuccess.value?.manual??[])
 }
 else if(tab==='note'){dialog.value='note';noteId.value=model.id;noteDraft.value=model.video.presentation?.note||''}
 else {dialog.value='lines';initCost(0)}
 tabSnapshot.value=currentSnapshot()
}
function openManage(model:VideoCatalogModel,tab:ManageTab='price'){if(!canEdit.value||!canLeave())return;resetDrafts();manageId.value=model.id;initTab(manageTabs.value.some(([key])=>key===tab)?tab:'price')}
function switchTab(tab:ManageTab){
 if(saving.value||dialog.value===tab)return
 if(tabChanged()&&!window.confirm(t('videoSpecs.discard')))return
 initTab(tab)
}
const pendingIssues=computed<PendingIssue[]>(()=>{
 const g=selected.value;if(!g)return []
 const invalid=new Set(g.price_cards.map((c,i)=>!editableCard(c)?i:-1).filter(i=>i>=0))
 const item=(kind:PendingIssue['kind'],model:string,index:number):PendingIssue=>({kind,model,price_card_index:index,lines:[],sources:[]})
 const out:PendingIssue[]=[]
 if(g.video_catalog||!g.enabled&&!g.missing_price_checked){
  g.price_cards.forEach((c,i)=>{if(invalid.has(i))out.push(item('invalid','',i));else cardModels(c).forEach(m=>out.push(item(g.video_catalog?'unchecked':'disabled',m,i)))})
 }else{
  out.push(...g.issues.filter(i=>!invalid.has(i.price_card_index)))
  g.price_cards.forEach((c,i)=>{if(invalid.has(i))out.push(item('invalid','',i));else cardModels(c).filter(m=>m.includes('*')).forEach(m=>out.push(item('unverifiable',m,i)))})
 }
 if(!g.video_catalog)for(const [id,info] of pendingNotes.value)out.push({...item('stale_note',id,-1),note:info.note})
 return out.filter(issue=>!g.presentation?.[issue.model]?.paused)
})
const paused=computed(()=>Object.entries(selected.value?.presentation??{}).filter(([,p])=>p.paused).map(([id])=>id))
function intersects(rows:VideoCatalogModel['video']['combinations']|undefined,spec:VideoSpecPause){
 return rows?.some(c=>specTargets(c).some(s=>s.resolution===spec.resolution&&s.with_video===spec.with_video&&s.max_seconds>=spec.min_seconds&&s.min_seconds<=spec.max_seconds))
}
const pausedSpecs=computed(()=>Object.entries(selected.value?.presentation??{}).flatMap(([id,p])=>
 (p.paused_specs??[]).map(spec=>({id,spec,model:maintenanceModels(selected.value).find(m=>m.id===id),current:intersects(selected.value?.before_pause?.[id],spec)}))))
const pausedCount=computed(()=>paused.value.length+pausedSpecs.value.length)
const filteredIssues=computed(()=>pendingIssues.value.filter(i=>checkFilter.value==='supply'?i.kind==='no_route':checkFilter.value!=='config'||i.kind!=='no_route'))
function countIssues(kind?:'supply'|'config'){
 return new Set(pendingIssues.value.filter(i=>!['disabled','unchecked'].includes(i.kind)&&(!kind||(kind==='supply')===(i.kind==='no_route'))).map(i=>i.model?'m:'+i.model:'c:'+i.price_card_index)).size
}
const pendingCount=computed(()=>countIssues())
const officialCounts=computed(()=>{
 const g=selected.value
 let missing=0,unavailable=0,denied=false
 for(const model of g?.models??[]){
  const seen=new Set<string>()
  const lookup=adminQuotes(model,g?.presentation?.[model.id]?.official_comparisons,g?.presentation_invalid)
  if(!model.official_slots){denied=true;continue}
  for(const slot of model.official_slots){
   const q=lookup(slot.combination_index,slot.seconds??0)
   if(seen.has(slot.key))continue
   if(!q.offer){missing++;seen.add(slot.key)}
   else if(q.offer.unavailable){unavailable++;seen.add(slot.key)}
  }
 }
 return {missing,unavailable,denied}
})
const checks=computed(()=>{
 const g=selected.value,s=stats.value
 const ok=!!g&&!g.video_catalog&&(g.enabled||g.missing_price_checked)&&!stale.value
 const costs=ok&&!g.cost_unavailable
 const hint=!ok?'':!s.combinations?t('videoSpecs.noCombinations'):!costs?t('videoSpecs.costUnavailable'):s.unknown?t('videoSpecs.statLowUnknown',{count:s.unknown}):t(s.low?'videoSpecs.statLowSub':'videoSpecs.statLowNone')
 const warn=(n:number)=>n?'var(--bad)':'var(--tx2)'
 return [
 {id:'profit',label:'statLow',count:costs?s.low:null,color:!costs||!s.combinations?'var(--tx2)':s.low?'var(--warn)':s.unknown?'var(--tx2)':'var(--ok)',hint},
 {id:'missing',label:'statOfficial',count:ok&&!officialCounts.value.denied?officialCounts.value.missing:null,color:'var(--tx2)',hint:officialCounts.value.denied?t('videoSpecs.officialDenied'):''},
 {id:'supply',label:'statSupply',count:ok?countIssues('supply'):null,color:warn(countIssues('supply')),hint:t('videoSpecs.supplyHint')},
 {id:'config',label:'statConfig',count:ok?countIssues('config'):null,color:warn(countIssues('config')),hint:''},
 {id:'paused',label:'statPaused',count:g&&!g.presentation_invalid&&!stale.value?pausedCount.value:null,color:'var(--tx2)',hint:''},
 ]
})
type SaleAction='pause'|'resume'|'delist'
const saleDraft=ref<{model:string;action:SaleAction;spec?:VideoSpecPause}|null>(null)
const saleConfirmation = computed(() => {
 const draft = saleDraft.value
 if (!draft) return ''
 const params = { model: draft.model, group: selected.value?.name }
 if(draft.spec)return [params.group,draft.model,specLabel(draft.spec,t),t('videoSpecs.pauseOnly')].join(' · ')
 switch (draft.action) {
  case 'pause': return t('videoSpecs.confirm_pause',params)
  case 'resume': return t('videoSpecs.confirm_resume',params)
  case 'delist': return t('videoSpecs.confirm_delist',params)
 }
 return ''
})
function askSale(model:string,action:SaleAction,spec?:VideoSpecPause){
 if(!canEdit.value||!canLeave())return
 resetDrafts();saleDraft.value={model,action,...(spec?{spec}:{})}
}
async function saveSale(){
 const draft=saleDraft.value,g=selected.value,guard=identity
 saleDraft.value=null
 if(!draft||!g||!canEdit.value)return
 if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
 saving.value=true;error.value='';notice.value=''
 try{
  const result=await videoModelsAPI.saveGroup(g.id,{expected_updated_at:g.updated_at,video_sale_patch:draft},{sessionGuard:guard.isCurrent})
  if(!mounted||identity!==guard||selected.value!==g)return
  if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
  clearFilters()
  if(await load(g.id,{groupTime:result.updated_at})){
   notice.value=t('videoSpecs.saved')
   if(draft.action==='pause')activeTab.value='paused'
   else if(draft.action==='resume' && (draft.spec?!intersects(selected.value?.models.find(m=>m.id===draft.model)?.video.combinations,draft.spec):!selected.value?.models.some(m=>m.id===draft.model)))notice.value=t('videoSpecs.specResumed')
  }
 }catch(e){
  handleSaveError(e,guard,false)
  const reason=(e as {reason?:string})?.reason
  if(identity===guard&&selected.value===g&&reason?.startsWith('VIDEO_SALE_'))error.value=t('videoSpecs.saleFailed',{model:draft.model,action:t('videoSpecs.'+draft.action),cause:t('videoSpecs.'+reason)})
 }finally{if(identity===guard)saving.value=false}
}
const removeDraft=ref<{card:ChannelModelPricing;model:string}|null>(null)
function askRemove(card:ChannelModelPricing,model:string){if(!canEdit.value||!canLeave())return;resetDrafts();removeDraft.value={card,model}}
async function removePrice(){
 const draft=removeDraft.value;removeDraft.value=null
 const g=selected.value;if(!g||!draft||!canEdit.value)return
 if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
 const guard=identity;saving.value=true;error.value=''
 try{
  const result=await videoModelsAPI.saveGroup(g.id,{expected_updated_at:g.updated_at,model_pricing_patch:{remove:[{platform:draft.card.platform||'openai',models:[draft.model]}]}},{sessionGuard:guard.isCurrent})
  if(!mounted||identity!==guard)return
  if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
  notice.value=t('videoSpecs.deleted');await load(g.id,{groupTime:result.updated_at})
 }catch(e){handleSaveError(e,guard,false)}finally{if(identity===guard)saving.value=false}
}
async function saveLine(){
 const g=selected.value;if(!g||!canEdit.value||!lineValid.value)return
 if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
 const guard=identity;saving.value=true;error.value='';notice.value=''
 try{
  const result=await updateVideoPriceWarning(Number(lineDraft.value),{sessionGuard:guard.isCurrent})
  if(!mounted||identity!==guard)return
  if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
  g.price_warning_margin_percent=result.margin_percent;lineDraft.value=result.margin_percent;notice.value=t('videoSpecs.lineSaved')
 }catch(e){handleSaveError(e,guard,false)}finally{if(identity===guard)saving.value=false}
}

function handleSaveError(e:unknown,guard:ReturnType<typeof captureCanvasIdentity>,modal:boolean,write=true){
 if(identity!==guard)return
 if(!guard.isCurrent(getAuthToken()))return clearCatalog('videoSpecs.identityChanged')
 if(isPermissionError(e))return clearCatalog('videoSpecs.forbidden')
 const status=(e as {status?:number}|null)?.status
 if(write&&status===0)stale.value=true
 const text=write&&status===0?t('videoSpecs.saveInterrupted'):status===409?t('videoSpecs.conflict')+' '+message(e):message(e)
 if(modal)dialogError.value=text
 else error.value=text
}
function message(e:unknown){return (e as {message?:string}|null)?.message||t('videoSpecs.saveFailed')}
</script>
