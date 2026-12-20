<template>
  <AppLayout>
    <div class="quality-theme quality-workspace" data-testid="quality-workspace">
      <header class="quality-page-title">
        <div>
        <h2><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 7v10.9M14 6.1V17M16 7V3a1 1 0 0 1 1.7-.7 2.5 2.5 0 0 0 2.2.7 1 1 0 0 1 1.1 1.1 2.5 2.5 0 0 0 .7 2.2A1 1 0 0 1 21 8h-4M16.5 7.5a5 5 0 0 0-7 0l-2 2a5 5 0 0 0 7 7l2-2a5 5 0 0 0 0-7M8 17v4a1 1 0 0 1-1.7.7 2.5 2.5 0 0 0-2.2-.7A1 1 0 0 1 3 20a2.5 2.5 0 0 0-.7-2.2A1 1 0 0 1 3 16h4" /></svg>{{ q('pageTitle') }}</h2>
          <p>{{ q('overviewHint') }}</p>
        </div>
        <div class="quality-actions">
          <button type="button" class="quality-button ghost" :disabled="busy || listLoading || stateLoading" :title="q('refresh')" @click="refreshPage">
            <Icon name="refresh" size="sm" :class="{ 'quality-spin': listLoading }" aria-hidden="true" />{{ q('refreshList') }}
          </button>
          <button type="button" class="quality-button primary" :disabled="busy || !accounts.length" :aria-expanded="editorOpen" aria-controls="quality-editor" data-testid="quality-editor-toggle" @click="editorOpen ? closeEditor() : openEditor()">
            <Icon :name="editorOpen ? 'x' : 'cog'" size="sm" aria-hidden="true" />{{ q(editorOpen ? 'collapse' : 'configure') }}
          </button>
        </div>
      </header>
      <p v-if="listError" role="alert" class="quality-notice bad">{{ listError }}</p>
      <p v-if="loadError && !editorOpen" role="alert" class="quality-notice bad">{{ loadError }}</p>
      <div v-show="editorOpen" id="quality-editor" ref="editor">
        <div class="quality-navigation quality-card">
        <div class="quality-tabs" role="tablist" :aria-label="q('title')">
          <button v-for="test in tests" :id="`quality-tab-${test}`" :key="test" type="button" role="tab" :disabled="busy" :aria-selected="form.test === test" :aria-controls="`quality-panel-${test}`" :tabindex="form.test === test ? 0 : -1" @click="selectTest(test)" @keydown="navigateTests($event, test)">{{ q(test) }}</button>
        </div>
        </div>
      <section :id="`quality-panel-${form.test}`" role="tabpanel" :aria-labelledby="`quality-tab-${form.test}`">
        <div class="quality-intro">
          <p v-if="form.test === 'candy'">{{ q('candyIntro') }} <b class="quality-mono">21</b> {{ q('candyIntroEnd') }}</p>
          <p v-else>{{ q(`${form.test}Intro`) }}</p>
          <details v-if="prompt" class="quality-prompt"><summary><Icon name="chevronRight" size="xs" class="quality-chevron" aria-hidden="true" />{{ q('prompt') }}</summary><pre>{{ prompt }}</pre></details>
        </div>

        <p v-if="loadError" role="alert" class="quality-notice bad">{{ loadError }}</p>
        <div v-if="state?.quality_pause?.paused" class="quality-notice bad quality-pause-notice">
          <div><strong><Icon name="ban" size="sm" aria-hidden="true" />{{ q('paused') }}</strong><p>{{ q('recoveryHint', { test: state.quality_pause.test ? q(state.quality_pause.test) : '—', model: state.quality_pause.model ?? '—' }) }} · #{{ state.quality_pause.run_id }}</p></div>
          <button type="button" class="quality-button ghost" :disabled="busy" @click="resume">{{ q('resume') }}</button>
        </div>

        <div class="quality-run-toolbar">
          <div class="quality-legend" :aria-label="q('resultLegend')"><span v-for="status in legendStatuses" :key="status"><AccountQualityVerdict :test="form.test" :status="status" compact /><span>{{ q(qualityStatus(form.test, status).label) }}</span></span></div>
          <div class="quality-actions"><button type="button" class="quality-button primary" :disabled="busy || !state || active || stateLoading" data-testid="quality-run" @click="runTests(false)"><Icon name="play" size="xs" aria-hidden="true" />{{ q('run') }}</button><button type="button" class="quality-button" :disabled="busy || !state || stateLoading || !selected.size" data-testid="quality-run-batch" @click="runTests(true)"><Icon name="play" size="xs" aria-hidden="true" />{{ q('runBatch', { count: selected.size }) }}</button></div>
        </div>
        <p class="quality-rate-scope">{{ form.test === 'candy' ? q('rateScope', { model: form.model || '—', effort: form.effort }) : q('quotaShort') }}</p>
        <form ref="settingsForm" class="quality-card quality-config" data-testid="quality-settings-form" @submit.prevent="saveConfiguration(false)">
          <div class="quality-section-head">
            <div class="quality-heading"><Icon name="cog" size="sm" aria-hidden="true" /><h3>{{ q('settingsTitle') }}</h3><span class="quality-save-note" :class="{ dirty }" role="status" data-testid="quality-save-status"><span aria-hidden="true"></span>{{ q(dirty ? 'unsaved' : 'saved') }}</span></div>
            <button type="submit" class="quality-button primary" :disabled="busy || stateLoading || !state" data-testid="quality-save-config"><Icon name="check" size="sm" aria-hidden="true" />{{ q(busy ? 'saving' : 'saveConfiguration') }}</button>
          </div>
          <fieldset class="quality-config-body" :disabled="busy || stateLoading || !state">
            <div class="quality-config-target">
              <label><span>{{ q('current') }}</span><select :value="currentID ?? ''" :aria-label="q('current')" @change="changeEditor(Number(($event.target as HTMLSelectElement).value))"><option v-if="!accounts.some(account => account.id === currentID) && state" :value="state.account_id">{{ state.name }}</option><option v-for="account in accounts" :key="account.id" :value="account.id">{{ account.name }}</option></select></label>
              <span class="quality-tag">{{ state?.platform ?? '—' }} · {{ state?.type ?? '—' }}</span>
              <span v-if="editingPlan" class="quality-muted quality-mono">{{ q('configuration') }} #{{ editingPlan }}</span>
            </div>
            <div class="quality-options">
              <label class="quality-toggle"><input v-model="planEnabled" type="checkbox" data-testid="quality-schedule-enabled" /><span>{{ q('enableSchedule') }}</span></label>
              <label><input v-model="form.stop_on_failure" type="checkbox" />{{ q(state?.quarantine_policy?.enabled && form.test !== 'siwc' ? 'actOnFailure' : 'stopOnFailure') }}</label>
            </div>
            <div class="quality-fields">
              <label class="quality-field quality-model-field"><span>{{ q('model') }}</span><input v-model.trim="form.model" list="quality-models" required maxlength="200" :placeholder="q('modelPlaceholder')" /><datalist id="quality-models"><option v-for="model in models" :key="model.id" :value="model.id">{{ model.display_name }}</option></datalist></label>
              <label class="quality-field"><span>{{ q('effort') }}</span><select v-model="form.effort" :disabled="form.test === 'fingerprint' || form.test === 'siwc'"><option value="none">{{ q('defaultEffort') }}</option><option v-for="effort in efforts" :key="effort" :value="effort">{{ effort }}</option></select></label>
              <label class="quality-field"><span>{{ q('runsShort') }}</span><input :value="usesQuarantine ? 1 : form.runs" type="number" min="1" max="10" required :disabled="usesQuarantine" @input="form.runs = Number(($event.target as HTMLInputElement).value)" /></label>
              <label class="quality-field"><span>{{ q('interval') }}</span><input v-model.number="interval" type="number" min="5" max="10080" required data-testid="quality-interval" /></label>
              <label class="quality-field"><span>{{ q('timeoutShort') }}</span><input v-model.number="form.timeout_seconds" type="number" min="30" max="1800" required /></label>
              <label v-if="form.stop_on_failure && form.test !== 'pelican' && !usesQuarantine" class="quality-field"><span>{{ q('confirmationsShort') }}</span><input v-model.number="form.failure_threshold" type="number" min="1" max="5" required /></label>
            </div>
            <details class="quality-advanced">
              <summary><Icon name="chevronRight" size="xs" class="quality-chevron" aria-hidden="true" />{{ q('advancedSettings') }}</summary>
              <div class="quality-advanced-body">
                <div class="quality-fields quality-advanced-fields">
                  <label class="quality-field"><span>{{ q('context') }}</span><select v-model="form.context_mode" :disabled="form.test === 'siwc'"><option value="auto">{{ q('auto') }}</option><option value="minimal">{{ q('minimalContext') }}</option><option value="codex">{{ q('codexContext') }}</option></select></label>
                  <label v-if="form.test === 'pelican'" class="quality-field"><span>{{ q('variant') }}</span><select v-model="form.variant"><option value="original">{{ q('original') }}</option><option value="all-in-one">{{ q('allInOne') }}</option></select></label>
                  <template v-if="form.test === 'fingerprint'"><label class="quality-field"><span>{{ q('sampleConcurrency') }}</span><input v-model.number="form.sample_concurrency" type="number" min="1" max="3" required /></label><label class="quality-field"><span>{{ q('confidence') }}</span><input v-model.number="form.fingerprint_confidence" type="number" min="0.5" max="1" step="0.01" required /></label></template>
                </div>
                <p>{{ q('compatibility') }}</p><p>{{ q('heuristic') }}</p>
              </div>
            </details>
            <p v-if="form.test === 'siwc'" class="quality-notice warn">{{ q('siwcHint') }} <strong v-if="state && !state.siwc_bound">{{ q('unbound') }}</strong></p>
          </fieldset>
          <div class="quality-config-footer">
            <p>{{ q('saveHintShort') }}</p>
            <button type="button" class="quality-button ghost" :disabled="busy || stateLoading || !state || !selected.size" data-testid="quality-save-batch" @click="saveConfiguration(true)"><Icon name="copy" size="xs" aria-hidden="true" />{{ q('saveBatchConfigurations') }}</button>
          </div>
        </form>

        <form class="quality-card quality-quarantine-config" data-testid="quality-quarantine-form" @submit.prevent="savePolicy">
          <div class="quality-section-head"><div class="quality-heading"><Icon name="shield" size="sm" aria-hidden="true" /><h3>{{ q('quarantineTitle') }}</h3><span class="quality-save-note" :class="{ dirty: policyDirty }" role="status">{{ q(policyDirty ? 'unsaved' : 'saved') }}</span></div><div class="quality-actions"><button v-if="state?.quarantine_policy && state.quarantine_policy.revision !== policyForm.revision" type="button" class="quality-button ghost" :disabled="busy" @click="reloadPolicy">{{ q('reloadPolicy') }}</button><button type="submit" class="quality-button" :disabled="busy || !state || stateLoading" data-testid="quality-save-policy">{{ q('saveAccountPolicy') }}</button></div></div>
          <fieldset class="quality-quarantine-body" :disabled="busy || !state || stateLoading">
            <label class="quality-toggle"><input v-model="policyForm.enabled" type="checkbox" data-testid="quality-quarantine-enabled" /><span>{{ q('quarantineEnable') }}</span></label>
            <p class="quality-muted">{{ q('quarantineScope') }}</p>
            <div v-if="policyForm.enabled || state?.quarantine_policy?.phase !== 'normal' && state?.quarantine_policy?.enabled" class="quality-quarantine-groups">
              <label class="quality-field"><span>{{ q('normalGroup') }}</span><select v-model.number="policyForm.normal_group_id" :required="policyForm.enabled" :disabled="policyGroupsLocked" data-testid="quality-normal-group"><option :value="null" disabled>{{ q('selectGroup') }}</option><option v-for="group in normalGroupOptions" :key="group.id" :value="group.id">{{ group.name }}</option><option v-if="policyForm.normal_group_id && !normalGroupOptions.some(group => group.id === policyForm.normal_group_id)" :value="policyForm.normal_group_id" disabled>#{{ policyForm.normal_group_id }} · {{ q('groupUnavailable') }}</option></select></label>
              <Icon name="arrowRight" size="sm" class="quality-quarantine-arrow" aria-hidden="true" />
              <label class="quality-field"><span>{{ q('quarantineGroup') }}</span><select v-model.number="policyForm.quarantine_group_id" :required="policyForm.enabled" :disabled="policyGroupsLocked" data-testid="quality-quarantine-group"><option :value="null" disabled>{{ q('selectGroup') }}</option><option v-for="group in quarantineGroupOptions" :key="group.id" :value="group.id">{{ group.name }}</option><option v-if="policyForm.quarantine_group_id && !policyGroups.some(group => group.id === policyForm.quarantine_group_id)" :value="policyForm.quarantine_group_id" disabled>#{{ policyForm.quarantine_group_id }} · {{ q('groupUnavailable') }}</option></select></label>
            </div>
            <p v-if="groupsError" class="quality-detail-error" role="alert">{{ groupsError }}</p>
            <div v-if="policyForm.enabled || state?.quarantine_policy?.phase !== 'normal' && state?.quarantine_policy?.enabled" class="quality-quarantine-flow"><span>{{ q('firstFailure') }}</span><Icon name="arrowRight" size="xs" aria-hidden="true" /><strong>{{ q('quarantineAndRetest') }}</strong><span>{{ q('fivePassRecover') }}</span><span>{{ q('fiveFailStop') }}</span></div>
            <p v-if="policyForm.enabled" class="quality-muted">{{ q('quarantineMembershipHint') }}</p>
            <div v-if="state?.quarantine_policy && state.quarantine_policy.phase !== 'normal'" class="quality-quarantine-progress" role="status">
              <strong>{{ q(`quarantinePhase_${state.quarantine_policy.phase}`) }}</strong><span>{{ q('quarantineStreaks', { passed: state.quarantine_policy.success_streak, failed: state.quarantine_policy.failure_streak }) }}</span><span v-if="state.quarantine_policy.next_run_at && state.quarantine_policy.enabled">{{ q('nextRun') }} {{ formatTime(state.quarantine_policy.next_run_at) }}</span><span v-if="!state.quarantine_policy.enabled">{{ q('quarantineDisabled') }}</span><p v-if="state.quarantine_policy.message">{{ state.quarantine_policy.message }}</p><button type="button" class="quality-button ghost small" :disabled="busy" @click="restoreQuarantine">{{ q('restoreGroups') }}</button>
            </div>
          </fieldset>
        </form>

        <details class="quality-saved-configs">
          <summary><Icon name="chevronRight" size="xs" class="quality-chevron" aria-hidden="true" />{{ q('savedConfigurations') }} <span class="quality-count">{{ state?.plans.length ?? 0 }}</span></summary>
          <div class="quality-saved-body quality-card">
            <div class="quality-section-head"><p>{{ q('savedConfigurationsHint') }}</p><button type="button" class="quality-button ghost small" :disabled="busy || !state || stateLoading" data-testid="quality-new-config" @click="newConfiguration"><Icon name="plus" size="xs" aria-hidden="true" />{{ q('newConfiguration') }}</button></div>
            <div v-for="plan in state?.plans ?? []" :key="plan.id" class="quality-plan-row"><div><span class="quality-muted quality-mono">#{{ plan.id }}</span> {{ q(plan.spec.test) }} <span class="quality-mono">{{ plan.spec.model }}</span><span v-if="editingPlan === plan.id" class="quality-tag">{{ q('currentConfiguration') }}</span><p><span class="quality-schedule-dot" :class="{ enabled: plan.enabled }"></span>{{ q(plan.enabled ? 'scheduleEnabled' : 'scheduleDisabled') }} · {{ plan.interval_minutes }} min<span v-if="plan.enabled"> · {{ q('nextRun') }} {{ formatTime(plan.next_run_at) }}</span></p></div><div class="quality-actions"><button type="button" class="quality-button ghost small" :disabled="busy" @click="editPlan(plan)">{{ q('editPlan') }}</button><button type="button" class="quality-icon-button" :disabled="busy" :aria-label="q('deletePlan')" :title="q('deletePlan')" @click="deletePlan(plan.id)"><Icon name="trash" size="sm" aria-hidden="true" /></button></div></div>
            <p v-if="!state?.plans.length" class="quality-empty compact">{{ q('noConfigurations') }}</p>
          </div>
        </details>

      </section>
      </div>
        <section v-if="batchReport.length" class="quality-notice" aria-live="polite"><ul><li v-for="line in batchReport" :key="line">{{ line }}</li></ul></section>


      <section class="quality-card quality-accounts" data-testid="quality-account-list" :aria-label="q('overview')">
        <div class="quality-section-head quality-list-toolbar">
          <div class="quality-filters">
            <button v-for="item in filters" :key="item.key" type="button" :aria-pressed="filter === item.key" @click="filter = item.key">
              {{ q(item.key) }} <span class="quality-mono">{{ item.count }}</span>
            </button>
          </div>
          <label class="quality-search"><Icon name="search" size="sm" aria-hidden="true" />
            <input id="quality-search" v-model="search" type="search" :aria-label="q('searchAccounts')" :placeholder="q('searchAccounts')" />
          </label>
        </div>
        <div v-if="selected.size" class="quality-selection quality-actions">
          <strong>{{ q('selected', { count: selected.size }) }}</strong>
          <button type="button" class="quality-button small primary" :disabled="busy" @click="openEditor([...selected][0])">{{ q('batchEdit') }}</button>
          <button type="button" class="quality-button ghost small" :disabled="busy" @click="cancelSelected">{{ q('cancelSelected') }}</button>
          <button type="button" class="quality-text-button" @click="selected = new Set()">{{ q('deselect') }}</button>
        </div>
        <div class="quality-list-head quality-account-grid">
          <input type="checkbox" :checked="allPageSelected" :indeterminate="!allPageSelected && accountRows.some(row => selected.has(row.id))" :disabled="!accountRows.length" :aria-label="q('selectFiltered')" @change="togglePage" />
          <span>{{ q('accountName') }}</span>
          <span v-for="test in tests" :key="test">{{ q(test) }}</span>
          <span>{{ q('action') }}</span>
        </div>
        <p v-if="listLoading && !accounts.length" class="quality-empty">{{ t('common.loading') }}</p>
        <template v-else>
          <article v-for="row in accountRows" :key="row.id" :class="['quality-account', { open: expandedID === row.id }]">
            <div class="quality-account-grid quality-account-row">
              <input type="checkbox" :aria-label="row.name" :checked="selected.has(row.id)" :data-testid="`quality-select-${row.id}`" @change="toggleSelected(row.id)" />
              <div class="quality-credential">
                <button type="button" class="quality-account-toggle" :disabled="busy" :aria-expanded="expandedID === row.id" :aria-controls="`quality-history-${row.id}`" :data-testid="`quality-account-${row.id}`" :title="row.name" @click="toggleAccount(row)">
                  <Icon name="chevronRight" size="xs" class="quality-chevron" aria-hidden="true" /><span>{{ row.name }}</span>
                </button>
                <div class="quality-credential-tags">
                  <span class="quality-mono">#{{ row.id }}</span><span>{{ row.platform }} · {{ row.type }}</span>
                  <Icon v-if="row.scheduled" name="clock" size="xs" :title="q('scheduleEnabled')" />
                  <span v-if="row.phase && row.phase !== 'normal'" class="quality-tag paused">{{ q(`quarantinePhase_${row.phase}`) }}</span>
                  <span v-if="row.paused" class="quality-tag paused">{{ q('pausedShort') }}</span>
                </div>
              </div>
              <button v-for="cell in row.cells" :key="cell.test" type="button" class="quality-cell" :disabled="busy"
                :aria-expanded="expandedID === row.id && form.test === cell.test"
                :aria-label="[row.name, q(cell.test), cell.latest?.status === 'review' ? q('pendingReview') : cell.latest ? q(qualityStatus(cell.test, cell.latest.status).label) : q('notTested')].join(' · ')"
                :title="cell.latest?.model" @click="toggleAccount(row, cell.test)">
                <span class="quality-cell-label">{{ q(cell.test) }}</span>
                <template v-if="cell.latest">
                  <span v-if="cell.latest.status === 'review'" class="quality-verdict warn"><Icon name="clock" size="xs" aria-hidden="true" />{{ q('pendingReview') }}</span>
                  <AccountQualityVerdict v-else :test="cell.test" :status="cell.latest.status" />
                  <time class="quality-mono" :datetime="cell.latest.created_at">{{ formatTime(cell.latest.created_at) }}</time>
                </template>
                <span v-else class="quality-none">{{ q('untested') }}</span>
              </button>
              <div class="quality-row-tools">
                <button v-if="row.running" type="button" class="quality-button small danger" :disabled="busy" @click="cancelAccount(row.id)">{{ q('stop') }}</button>
                <button v-else-if="row.paused" type="button" class="quality-button small primary" :disabled="busy || stateLoading" :title="q('retestHint')" :data-testid="`quality-retest-${row.id}`" @click="retest(row.id)">
                  <Icon name="refresh" size="xs" aria-hidden="true" />{{ q('retest') }}
                </button>
                <button type="button" class="quality-button small ghost" :disabled="busy" :data-testid="`quality-configure-${row.id}`" @click="openEditor(row.id)">
                  <Icon name="cog" size="xs" aria-hidden="true" />{{ q('configure') }}
                </button>
              </div>
            </div>
            <div v-if="expandedID === row.id" :id="`quality-history-${row.id}`" class="quality-history-panel">
              <div class="quality-history-heading">
                <div class="quality-actions">
                  <strong>{{ q('history') }}</strong>
                  <button v-for="test in tests" :key="test" type="button" class="quality-button small" :aria-pressed="test === form.test" :disabled="busy" @click="selectTest(test)">{{ q(test) }}</button>
                </div>
                <div class="quality-actions">
                  <button type="button" class="quality-button small primary" :disabled="busy || row.running || !state || stateLoading" @click="runAccount(row.id)"><Icon name="play" size="xs" aria-hidden="true" />{{ q('test') }} · {{ q(form.test) }}</button>
                  <button type="button" class="quality-text-button" :disabled="busy || !filteredRuns.length" @click="clearHistory">{{ q('clear') }}</button>
                </div>
              </div>
              <div v-if="filteredRuns.length" class="quality-trend">
                <strong v-if="form.test === 'candy' && rate.percent !== null" class="quality-mono">{{ q('correctRate') }} {{ rate.percent }}% · {{ rate.correct }}/{{ rate.total }}</strong>
                <div class="quality-marks"><button v-for="run in filteredRuns.slice(0, 20).reverse()" :key="run.id" type="button" class="quality-mark-hit" :disabled="busy" :aria-label="`${formatTime(run.created_at)} ${run.spec.model} ${q(qualityStatus(form.test, qualityRunStatus(run)).label)}`" @click="openDetails(run)"><AccountQualityVerdict :test="form.test" :status="qualityRunStatus(run)" :reviewed="run.result.reviewed" compact :dim="run.spec.model !== form.model || run.spec.effort !== requestSpec().effort" /></button><span v-if="!filteredRuns.length" class="quality-none">—</span></div>
                <span class="quality-muted">{{ q('historyHint') }}</span>
              </div>
                <p v-if="row.id === currentID && stateLoading" class="quality-empty compact">{{ t('common.loading') }}</p>
                <div v-else-if="filteredRuns.length" class="quality-history-grid">
                  <article v-for="run in filteredRuns" :key="run.id" class="quality-history-card" :data-testid="`quality-history-run-${run.id}`">
                    <button type="button" class="quality-history-card-head" :aria-expanded="expandedRun === run.id" @click="expandedRun = expandedRun === run.id ? null : run.id">
                      <Icon name="chevronRight" size="xs" class="quality-chevron" aria-hidden="true" /><AccountQualityVerdict :test="form.test" :status="qualityRunStatus(run)" :reviewed="run.result.reviewed" /><span><Icon name="calendar" size="xs" aria-hidden="true" /><time class="quality-mono">{{ formatTime(run.created_at) }}</time></span><span class="quality-record-model"><Icon name="sparkles" size="xs" aria-hidden="true" /><span class="quality-mono">{{ run.spec.model }}<span v-if="run.spec.effort !== 'none'"> ({{ run.spec.effort }})</span></span></span><span class="quality-record-source">{{ q(run.quarantine_cycle ? 'quarantineRetest' : run.plan_revision ? 'scheduled' : 'manual') }}</span></button>
                    <template v-if="expandedRun === run.id">
                    <div class="quality-history-card-body"><div><AccountQualityVerdict :test="form.test" :status="qualityRunStatus(run)" :reviewed="run.result.reviewed" /><span v-if="run.result.action" class="quality-tag">{{ q(run.result.action) }}</span><span v-if="run.paused_account" class="quality-tag paused">{{ q('pausedAtRun') }}</span><span v-if="run.result.status === 'review'" class="quality-review-note">{{ q('review') }}</span><AccountQualityMetrics v-if="run.result.results?.length" :results="run.result.results" /><p v-if="run.result.message" class="quality-result-message">{{ run.result.message }}</p></div><button type="button" class="quality-button ghost small" :disabled="busy" @click="openDetails(run)"><Icon name="eye" size="xs" aria-hidden="true" />{{ q('details') }}</button></div>
                    <AccountQualityDrawing v-if="form.test === 'pelican' && run.state === 'completed' && (run.result.status === 'review' || run.result.reviewed)" :html="drawings.get(run.id)" :title="q('preview')" @visible="loadDrawing(run)">
                      <button type="button" class="quality-drawing-button" :aria-label="q('openDrawing')" @click="openDetails(run)"></button>
                    </AccountQualityDrawing>
                    </template>
                  </article>
                </div>
                <p v-else class="quality-empty compact">{{ q('noHistory') }}</p>
            </div>
          </article>
          <p v-if="!accountRows.length && !listError" class="quality-empty">{{ q(accounts.length ? 'noMatch' : 'emptyAccounts') }}
            <button v-if="accounts.length" type="button" class="quality-text-button" @click="search = ''; filter = 'all'">{{ q('resetFilter') }}</button>
          </p>
        </template>
      </section>
        <details v-if="metadata" class="quality-footnote"><summary>{{ q('testNotes') }}</summary><p>{{ q('quota') }}</p><p>{{ q('heuristic') }}</p><p class="quality-mono">{{ metadata.detector_revision }}</p><pre>{{ metadata.fingerprint_license }}</pre></details>
      <AccountQualityDetails :run="detail" @close="detail = null" @reviewed="reviewed" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, watch, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import AccountQualityDrawing from '@/components/admin/account/AccountQualityDrawing.vue'
import AccountQualityDetails from '@/components/admin/account/AccountQualityDetails.vue'
import AccountQualityVerdict from '@/components/admin/account/AccountQualityVerdict.vue'
import AccountQualityMetrics from '@/components/admin/account/AccountQualityMetrics.vue'
import { qualityPassRate, qualityRunStatus, qualityStatus } from '@/utils/accountQualityStatus'
import '@/styles/account-quality.css'
import { accountsAPI } from '@/api/admin/accounts'
import { groupsAPI } from '@/api/admin/groups'
import { accountQualityAPI, type QualityOverviewRow, type QualityPolicyInput, type QualityMetadata, type QualityPlan, type QualityRequest, type QualityRun, type QualityState, type QualityTest } from '@/api/admin/accountQuality'
import type { ClaudeModel, AdminGroup } from '@/types'
import { useAppStore } from '@/stores/app'

const { t } = useI18n()
const app = useAppStore()
const route = useRoute()
const router = useRouter()
const q = (key: string, args: Record<string, string | number> = {}) => t(`admin.accountQuality.${key}`, args)
const tests: QualityTest[] = ['candy', 'fingerprint', 'pelican', 'siwc']
const efforts = ['minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra']
const defaultSpec = (test: QualityTest, model = ''): QualityRequest => ({ test, model, effort: 'none', variant: 'original', context_mode: 'auto', runs: 1, failure_threshold: 2, stop_on_failure: true, timeout_seconds: test === 'pelican' || test === 'candy' ? 600 : test === 'siwc' ? 60 : 300, sample_concurrency: 1, fingerprint_confidence: 0.8, retest_paused: false })
function newSpec(test: QualityTest): QualityRequest {
  const candidates = models.value.filter(model => !['siwc', 'fingerprint'].includes(test) || !/[()]/.test(model.id))
  const model = candidates.find(item => item.id === 'gpt-6.1-sol') ?? candidates[0]
  const spec = defaultSpec(test, model?.id)
  if (state.value?.platform === 'openai' && (test === 'candy' || test === 'pelican')) spec.effort = 'low'
  return spec
}
const form = reactive<QualityRequest>(defaultSpec('candy'))
const settingsForm = ref<HTMLFormElement>()
const accounts = ref<QualityOverviewRow[]>([])
const models = ref<ClaudeModel[]>([])
const selected = ref(new Set<number>())
const currentID = ref<number | null>(null)
const expandedID = ref<number | null>(null)
const editor = ref<HTMLElement>()
const editorOpen = ref(false)
const expandedRun = ref<number | null>(null)
const listError = ref('')
const filterKeys = ['attention', 'pendingReview', 'running', 'untested'] as const
const filter = ref<'all' | typeof filterKeys[number]>('all')
const state = ref<QualityState | null>(null)
const metadata = ref<QualityMetadata | null>(null)
const detail = ref<QualityRun | null>(null)
// Request drawing content only after a specific run is expanded.
const drawings = reactive(new Map<number, string>())
const drawingLoads = new Set<number>()
async function loadDrawing(run: QualityRun) {
  if (drawings.has(run.id) || drawingLoads.has(run.id)) return
  drawingLoads.add(run.id)
  try {
    const value = await accountQualityAPI.detail(run.account_id, run.id)
    if (!disposed && currentID.value === run.account_id) drawings.set(run.id, value.result.results?.find(item => item.html)?.html ?? '')
  } catch { /* Details provides an explicit retry with feedback. */ }
  finally { drawingLoads.delete(run.id) }
}
const listLoading = ref(false)
const stateLoading = ref(false)
const busy = ref(false)
const loadError = ref('')
const search = ref('')
const interval = ref(360)
const planEnabled = ref(false)
const editingPlan = ref<number | null>(null)
const savedSignature = ref('')
type EditorDraft = { spec: QualityRequest; interval: number; enabled: boolean; planID: number | null; savedSignature: string }
const drafts = new Map<string, EditorDraft>()
const defaultPolicy = (): QualityPolicyInput => ({ enabled: false, normal_group_id: null, quarantine_group_id: null, revision: 0 })
const policyForm = reactive<QualityPolicyInput>(defaultPolicy())
const savedPolicySignature = ref(JSON.stringify(defaultPolicy()))
const policyDrafts = new Map<number, { form: QualityPolicyInput; signature: string }>()
const groups = ref<AdminGroup[]>([])
const groupsError = ref('')
const policyGroups = computed(() => groups.value.filter(group => group.status === 'active' && group.platform === state.value?.platform))
const normalGroupOptions = computed(() => policyGroups.value.filter(group => state.value?.group_ids?.includes(group.id) || group.id === state.value?.quarantine_policy?.normal_group_id))
const quarantineGroupOptions = computed(() => policyGroups.value.filter(group => group.id !== policyForm.normal_group_id && (!state.value?.group_ids?.includes(group.id) || group.id === state.value?.quarantine_policy?.quarantine_group_id)))
const policyGroupsLocked = computed(() => !!state.value?.quarantine_policy && state.value.quarantine_policy.phase !== 'normal')
const policyDirty = computed(() => JSON.stringify(policyForm) !== savedPolicySignature.value)
const usesQuarantine = computed(() => !!state.value?.quarantine_policy?.enabled && form.stop_on_failure && ['candy', 'fingerprint'].includes(form.test))
const batchReport = ref<string[]>([])
let disposed = false
let stateVersion = 0
let listVersion = 0
let detailVersion = 0
let editorReady = false
let timer: ReturnType<typeof setTimeout> | undefined
const filteredRuns = computed(() => state.value?.runs.filter(run => run.spec.test === form.test) ?? [])
const active = computed(() => state.value?.runs.some(run => run.state === 'queued' || run.state === 'running') ?? false)
const prompt = computed(() => form.test === 'candy' ? metadata.value?.candy_prompt : form.test === 'pelican' ? metadata.value?.variants.find(v => v.id === form.variant)?.prompt : '')
const formatTime = (time: string) => {
  const date = new Date(time)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(date.getMonth() + 1)}/${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}
const legendStatuses = computed(() => form.test === 'candy' ? ['passed', 'wrong', 'error', 'skipped'] : form.test === 'fingerprint' ? ['passed', 'wrong', 'error'] : form.test === 'pelican' ? ['review', 'error', 'skipped'] : ['passed', 'restricted', 'limited', 'auth_error'])
const rate = computed(() => qualityPassRate(filteredRuns.value, form.model, requestSpec().effort))
const classified = computed(() => accounts.value.map(row => {
  const cells = tests.map(test => ({ test, latest: row.latest[test] }))
  const statuses = cells.map(cell => cell.latest?.status)
  const running = statuses.some(status => status === 'queued' || status === 'running')
  const attention = row.paused || row.phase !== 'normal' || statuses.some(status =>
    status && !['passed', 'review', 'queued', 'running', 'cancelled', 'skipped', 'unsupported'].includes(status))
  return { ...row, cells, running, attention, pendingReview: statuses.includes('review'), untested: !statuses.some(Boolean) }
}))
const filters = computed(() => [
  { key: 'all' as const, count: accounts.value.length },
  ...filterKeys.map(key => ({
    key, count: classified.value.filter(row => row[key]).length
  }))
])
const accountRows = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return classified.value.filter(row =>
    (filter.value === 'all' || row[filter.value]) &&
    (!needle || row.name.toLowerCase().includes(needle) || ('#' + row.id).includes(needle)))
})
const allPageSelected = computed(() => !!accountRows.value.length && accountRows.value.every(row => selected.value.has(row.id)))
watch([filter, search], () => { expandedID.value = null; expandedRun.value = null })
const errorMessage = (error: unknown) => {
  const responseError = error as { response?: { data?: { message?: string } }; message?: string }
  return responseError.response?.data?.message || responseError.message || q('actionError')
}
const requestSpec = (): QualityRequest => ({ ...form, effort: form.test === 'fingerprint' || form.test === 'siwc' ? 'none' : form.effort })
// The server derives recovery eligibility independently for each account.
const configurationPayload = () => ({ spec: { ...requestSpec(), retest_paused: false }, enabled: planEnabled.value, interval_minutes: interval.value })
const dirty = computed(() => JSON.stringify(configurationPayload()) !== savedSignature.value)
const draftKey = (id: number, test: QualityTest) => `${id}:${test}`
function rememberEditor() {
  if (!currentID.value || state.value?.account_id !== currentID.value) return
  drafts.set(draftKey(currentID.value, form.test), { spec: { ...form }, interval: interval.value, enabled: planEnabled.value, planID: editingPlan.value, savedSignature: savedSignature.value })
  policyDrafts.set(currentID.value, { form: { ...policyForm }, signature: savedPolicySignature.value })
}
function loadPolicy() {
  const draft = currentID.value ? policyDrafts.get(currentID.value) : undefined
  if (draft) { Object.assign(policyForm, draft.form); savedPolicySignature.value = draft.signature; return }
  const policy = state.value?.quarantine_policy
  Object.assign(policyForm, policy ? { enabled: policy.enabled, normal_group_id: policy.normal_group_id, quarantine_group_id: policy.quarantine_group_id, revision: policy.revision } : defaultPolicy())
  savedPolicySignature.value = JSON.stringify(policyForm)
}
function reloadPolicy() { if (currentID.value) policyDrafts.delete(currentID.value); loadPolicy() }
function applyPlan(plan: QualityPlan) {
  Object.assign(form, defaultSpec(plan.spec.test), plan.spec, { retest_paused: false })
  editingPlan.value = plan.id; interval.value = plan.interval_minutes; planEnabled.value = plan.enabled
  savedSignature.value = JSON.stringify(configurationPayload())
}
function loadEditor() {
  const id = currentID.value
  if (!id || state.value?.account_id !== id) return
  const draft = drafts.get(draftKey(id, form.test))
  if (draft) {
    Object.assign(form, draft.spec); interval.value = draft.interval; planEnabled.value = draft.enabled; editingPlan.value = draft.planID; savedSignature.value = draft.savedSignature
    return
  }
  const matching = state.value.plans.filter(plan => plan.spec.test === form.test).slice().reverse()
  const plan = matching.find(value => value.enabled) ?? matching[0]
  if (plan) applyPlan(plan)
  else {
    Object.assign(form, newSpec(form.test))
    interval.value = 360; planEnabled.value = false; editingPlan.value = null; savedSignature.value = ''
  }
}
function selectTest(test: QualityTest) {
  if (test === form.test || busy.value) return
  expandedRun.value = null
  rememberEditor(); Object.assign(form, newSpec(test)); loadEditor()
}
function navigateTests(event: KeyboardEvent, test: QualityTest) {
  let index = tests.indexOf(test)
  if (event.key === 'ArrowRight') index = (index + 1) % tests.length
  else if (event.key === 'ArrowLeft') index = (index + tests.length - 1) % tests.length
  else if (event.key === 'Home') index = 0
  else if (event.key === 'End') index = tests.length - 1
  else return
  event.preventDefault(); selectTest(tests[index]!); document.getElementById(`quality-tab-${tests[index]}`)?.focus()
}
function closeEditor() {
  editorOpen.value = false
  const query = { ...route.query }
  delete query.account
  void router.replace({ query })
}
async function openEditor(id = currentID.value ?? accountRows.value[0]?.id ?? accounts.value[0]?.id) {
  if (!id || busy.value) return
  editorOpen.value = true
  void changeEditor(id)
  await nextTick()
  editor.value?.scrollIntoView?.({ block: 'nearest' })
}
async function changeEditor(id: number) {
  expandedID.value = null
  expandedRun.value = null
  void router.replace({ query: { ...route.query, account: String(id) } })
  await selectAccount(id)
}
async function toggleAccount(row: QualityOverviewRow, test?: QualityTest) {
  if (busy.value) return
  expandedRun.value = null
  if (expandedID.value === row.id && (!test || test === form.test)) {
    expandedID.value = null
    return
  }
  if (editorOpen.value) closeEditor()
  expandedID.value = row.id
  const latest = tests.reduce((best, item) => (row.latest[item]?.id ?? 0) > (row.latest[best]?.id ?? 0) ? item : best, tests[0]!)
  selectTest(test ?? latest)
  await selectAccount(row.id)
}
async function refreshPage() {
  await Promise.all([loadAccounts(), (editorOpen.value || expandedID.value) && refreshState()])
}
function toggleSelected(id: number) { const next = new Set(selected.value); if (next.has(id)) next.delete(id); else next.add(id); selected.value = next }
function togglePage() {
  const next = new Set(selected.value)
  for (const row of accountRows.value) {
    if (allPageSelected.value) next.delete(row.id)
    else next.add(row.id)
  }
  selected.value = next
}
async function loadAccounts(quiet = false) {
  const version = ++listVersion
  if (!quiet) listLoading.value = true
  try {
    const rows: QualityOverviewRow[] = []
    let cursor = 0
    do {
      const data = await accountQualityAPI.overview(cursor)
      if (disposed || version !== listVersion) return
      rows.push(...data.items)
      if (data.next && data.next <= cursor) throw new Error(q('loadError'))
      cursor = data.next
    } while (cursor)
    accounts.value = rows
    const ids = new Set(rows.map(row => row.id))
    for (const id of selected.value) if (!ids.has(id)) selected.value.delete(id)
    if (currentID.value && !ids.has(currentID.value)) {
      stateVersion++
      stateLoading.value = false
      expandedID.value = currentID.value = null
      state.value = null
      if (editorOpen.value) closeEditor()
    }
    listError.value = ''
  } catch (error) {
    if (!disposed && version === listVersion) listError.value = q('loadError') + ' · ' + errorMessage(error)
  } finally {
    if (version === listVersion) listLoading.value = false
  }
}
async function selectAccount(id: number) {
  if (busy.value) return
  if (currentID.value === id) return refreshState(false)
  rememberEditor()
  drawings.clear()
  currentID.value = id; state.value = null; models.value = []; editingPlan.value = null; detail.value = null; detailVersion++; loadError.value = ''
  editorReady = false
  Object.assign(form, defaultSpec(form.test)); interval.value = 360; planEnabled.value = false; savedSignature.value = ''
  Object.assign(policyForm, defaultPolicy()); savedPolicySignature.value = JSON.stringify(policyForm)
  const modelPromise = accountsAPI.getAvailableModels(id).then(value => { if (!disposed && currentID.value === id) { models.value = value; if (!form.model) form.model = newSpec(form.test).model } }).catch(() => { /* Custom model IDs remain usable when discovery is unsupported. */ })
  await Promise.all([refreshState(false), modelPromise])
}
async function refreshState(quiet = true) {
  const id = currentID.value
  if (!id || disposed) return
  const version = ++stateVersion
  if (!quiet) stateLoading.value = true
  try { const value = await accountQualityAPI.state(id); if (!disposed && version === stateVersion && currentID.value === id) { state.value = value; loadError.value = ''; if (!editorReady) { loadEditor(); loadPolicy(); editorReady = true } else if (!policyDirty.value && value.quarantine_policy && value.quarantine_policy.revision !== policyForm.revision) { reloadPolicy() } } }
  catch (error) { if (!disposed && version === stateVersion && currentID.value === id) loadError.value = `${q('loadError')}: ${errorMessage(error)}` }
  finally { if (version === stateVersion) stateLoading.value = false }
}
async function act(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  try { await action() } catch (error) { app.showError(errorMessage(error)) }
  finally { await Promise.all([refreshState(), loadAccounts(true)]); busy.value = false }
}
async function forAccounts(ids: number[], action: (id: number) => Promise<unknown>, success: string) {
  // Bounded admin requests; the durable server queue controls model concurrency.
  batchReport.value = []
  let cursor = 0
  await Promise.all(Array.from({ length: Math.min(3, ids.length) }, async () => {
    while (cursor < ids.length && !disposed) { const id = ids[cursor++]!; try { await action(id); batchReport.value.push(`#${id} · ${success}`) } catch (error) { batchReport.value.push(`#${id} · ${errorMessage(error)}`) } }
  }))
}
async function runTests(batch: boolean) {
  if (busy.value || stateLoading.value || !state.value) return
  if (!settingsForm.value?.reportValidity()) return
  const ids = batch ? [...selected.value] : currentID.value ? [currentID.value] : []
  const spec = requestSpec()
  await act(async () => { await forAccounts(ids, async id => { await accountQualityAPI.run(id, spec) }, q('started')) })
}
async function retest(id: number) {
  await act(async () => {
    const target = await accountQualityAPI.state(id)
    const pause = target.quality_pause
    if (!pause?.paused || !pause.run_id) throw new Error(q('pauseChanged'))
    const prior = target.runs.find(run => run.id === pause.run_id)
      ?? await accountQualityAPI.detail(id, pause.run_id)
    if (prior.account_id !== id || prior.spec.test !== pause.test || prior.spec.model !== pause.model) {
      throw new Error(q('pauseChanged'))
    }
    await accountQualityAPI.run(id, { ...prior.spec, retest_paused: true })
    app.showSuccess(q('started'))
  })
}
async function runAccount(id: number) {
  if (busy.value || currentID.value !== id) return
  if (!settingsForm.value?.checkValidity()) {
    await openEditor(id)
    settingsForm.value?.reportValidity()
    return
  }
  await runTests(false)
}
async function cancelAccount(id: number) { await act(() => accountQualityAPI.cancel(id)) }
async function cancelSelected() { const ids = [...selected.value]; await act(() => forAccounts(ids, id => accountQualityAPI.cancel(id), q('cancelled'))) }
async function resume() { const id = currentID.value; if (id && window.confirm(q('resumeConfirm', { id }))) await act(async () => { await accountQualityAPI.resume(id); policyDrafts.delete(id); editorReady = false; app.showSuccess(q('resumed')) }) }
async function clearHistory() { const id = currentID.value; const test = form.test; if (id && window.confirm(q('clearConfirm'))) await act(() => accountQualityAPI.clear(id, test)) }
function editPlan(plan: QualityPlan) { rememberEditor(); applyPlan(plan) }
function newConfiguration() { editingPlan.value = null; planEnabled.value = false; savedSignature.value = '' }
async function saveConfiguration(batch: boolean) {
  if (busy.value || stateLoading.value || !state.value) return
  if (!settingsForm.value?.reportValidity()) return
  if (!Number.isInteger(interval.value) || interval.value < 5 || interval.value > 10080) { app.showError(q('invalidInterval')); return }
  const ids = batch ? [...selected.value] : currentID.value ? [currentID.value] : []
  const payload = configurationPayload()
  const accountID = currentID.value
  const selectedPlanID = editingPlan.value ?? undefined
  const save = async (id: number) => {
    let planID = selectedPlanID
    if (id !== accountID) {
      const target = await accountQualityAPI.state(id)
      const matching = target.plans.filter(plan => plan.spec.test === payload.spec.test)
      if (matching.length > 1) throw new Error(q('ambiguousConfigurations'))
      planID = matching[0]?.id
    }
    const saved = await accountQualityAPI.savePlan(id, payload, planID)
    if (!disposed && currentID.value === id && form.test === payload.spec.test) {
      editingPlan.value = saved.id; savedSignature.value = JSON.stringify(payload); rememberEditor()
    } else {
      // A later account switch must read the new persisted configuration, not a stale local draft.
      drafts.delete(draftKey(id, payload.spec.test))
    }
  }
  await act(async () => {
    if (batch) await forAccounts(ids, save, q('configurationSaved'))
    else if (accountID) { await save(accountID); app.showSuccess(q('configurationSaved')) }
  })
}
async function savePolicy() {
  const id = currentID.value
  if (!id || busy.value || !state.value) return
  if (policyForm.enabled && (!policyForm.normal_group_id || !policyForm.quarantine_group_id || policyForm.normal_group_id === policyForm.quarantine_group_id)) { app.showError(q('twoDifferentGroups')); return }
  const payload = { ...policyForm }
  await act(async () => {
    const saved = await accountQualityAPI.savePolicy(id, payload)
    if (currentID.value === id) {
      Object.assign(policyForm, { enabled: saved.enabled, normal_group_id: saved.normal_group_id, quarantine_group_id: saved.quarantine_group_id, revision: saved.revision })
      savedPolicySignature.value = JSON.stringify(policyForm)
      policyDrafts.set(id, { form: { ...policyForm }, signature: savedPolicySignature.value })
    }
    app.showSuccess(q('accountPolicySaved'))
  })
}
async function restoreQuarantine() {
  const id = currentID.value; const policy = state.value?.quarantine_policy
  if (!id || !policy || !window.confirm(q('restoreGroupsConfirm'))) return
  await act(async () => {
    await accountQualityAPI.restoreQuarantine(id, policy.revision)
    policyDrafts.delete(id); editorReady = false
    app.showSuccess(q('groupsRestored'))
  })
}
async function deletePlan(planID: number) {
  const id = currentID.value
  if (id) await act(async () => {
    await accountQualityAPI.deletePlan(id, planID)
    for (const [key, draft] of drafts) if (key.startsWith(`${id}:`) && draft.planID === planID) drafts.delete(key)
    if (state.value?.account_id === id) state.value.plans = state.value.plans.filter(plan => plan.id !== planID)
    if (editingPlan.value === planID) { editingPlan.value = null; loadEditor() }
  })
}
async function openDetails(run: QualityRun) {
  if (busy.value) return
  if (currentID.value !== run.account_id) await selectAccount(run.account_id)
  const version = ++detailVersion
  busy.value = true
  try {
    const value = await accountQualityAPI.detail(run.account_id, run.id)
    if (!disposed && version === detailVersion && currentID.value === run.account_id) detail.value = value
  } catch (error) { app.showError(errorMessage(error)) }
  finally { busy.value = false }
}
async function reviewed() { detail.value = null; await refreshPage() }
async function poll() {
  if (disposed) return
  if (document.visibilityState !== 'hidden' && !busy.value && !listLoading.value && !stateLoading.value) {
    await Promise.all([loadAccounts(true), (editorOpen.value || expandedID.value) && refreshState()])
  }
  if (!disposed) timer = setTimeout(poll, classified.value.some(row => row.running) ? 3000 : 15000)
}
function refreshOnReturn() {
  if (document.visibilityState === 'visible' && !busy.value && !listLoading.value && !stateLoading.value) void refreshPage()
}
onMounted(async () => {
  document.addEventListener('visibilitychange', refreshOnReturn)
  const id = Number(route.query.account)
  editorOpen.value = Number.isSafeInteger(id) && id > 0
  const initial = editorOpen.value ? selectAccount(id) : Promise.resolve()
  await Promise.all([initial, loadAccounts(), accountQualityAPI.metadata().then(value => { if (!disposed) metadata.value = value }).catch(() => {}), groupsAPI.getAll().then(value => { if (!disposed) groups.value = value }).catch(error => { if (!disposed) groupsError.value = `${q('groupsLoadError')}: ${errorMessage(error)}` })])
  if (!disposed) timer = setTimeout(poll, 3000)
})
onUnmounted(() => { document.removeEventListener('visibilitychange', refreshOnReturn); disposed = true; stateVersion++; listVersion++; detailVersion++; clearTimeout(timer) })
</script>
