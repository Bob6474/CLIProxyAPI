package api

const dailyBudgetPageHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>每日预算</title>
<style>
:root { color-scheme: light dark; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; }
body { background: Canvas; color: CanvasText; margin: 0; }
main { margin: 0 auto; max-width: 1280px; padding: 24px; }
header { align-items: center; display: flex; gap: 12px; justify-content: space-between; margin-bottom: 20px; }
h1, h2 { margin: 0; }
h1 { font-size: 24px; }
h2 { font-size: 18px; }
section { margin-top: 28px; }
.actions { align-items: center; display: flex; flex-wrap: wrap; gap: 8px; }
button, input { border: 1px solid color-mix(in srgb, CanvasText 25%, Canvas); border-radius: 6px; box-sizing: border-box; font: inherit; padding: 8px 10px; }
button { cursor: pointer; }
button:disabled { cursor: default; opacity: .6; }
input { background: Canvas; color: CanvasText; max-width: 100%; }
input[type="text"], input[type="search"] { min-width: 140px; width: 100%; }
#status { color: color-mix(in srgb, CanvasText 65%, Canvas); margin: 12px 0; min-height: 20px; }
#error { color: #b42318; margin: 12px 0; min-height: 20px; }
#restart { background: color-mix(in srgb, #f79009 18%, Canvas); border-radius: 6px; padding: 12px; }
.table-wrap { border: 1px solid color-mix(in srgb, CanvasText 18%, Canvas); border-radius: 6px; overflow: auto; }
table { border-collapse: collapse; min-width: 720px; width: 100%; }
th, td { border-bottom: 1px solid color-mix(in srgb, CanvasText 14%, Canvas); padding: 10px 12px; text-align: left; }
th { background: color-mix(in srgb, CanvasText 6%, Canvas); font-size: 13px; }
td { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 13px; }
.price-grid { display: grid; gap: 12px; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); margin-top: 12px; }
.price-grid label { display: grid; gap: 6px; }
.empty { color: color-mix(in srgb, CanvasText 65%, Canvas); padding: 24px 12px; text-align: center; }
.auth { align-items: end; display: flex; gap: 8px; margin: 20px 0; }
.auth label { display: grid; gap: 6px; }
.hint { color: color-mix(in srgb, CanvasText 65%, Canvas); font-size: 13px; }
.hidden { display: none; }
</style>
</head>
<body>
<main>
<header>
<h1>每日预算</h1>
<div class="actions"><a href="/management.html">返回管理中心</a><button id="refresh" type="button">刷新</button><button id="save" type="button" disabled>保存配置</button></div>
</header>
<p id="status">正在加载每日预算配置。</p>
<p id="error" role="alert"></p>
<p id="restart" class="hidden" role="status">配置已保存。首次启用每日预算需要重启服务后才会开始记账和执行限额。</p>
<div id="auth" class="auth hidden"><label>管理密钥<input id="management-key" type="password" autocomplete="current-password"></label><button id="connect" type="button">连接</button></div>

<section id="config" class="hidden">
<h2>默认价格</h2>
<p class="hint">单位为 USD / 百万 tokens。所有价格必须是非负十进制数；模型没有覆盖价格时使用默认价格。</p>
<div class="price-grid">
<label>输入<input id="default-input" type="text" inputmode="decimal"></label>
<label>缓存输入<input id="default-cached-input" type="text" inputmode="decimal"></label>
<label>输出<input id="default-output" type="text" inputmode="decimal"></label>
<label>推理<input id="default-reasoning" type="text" inputmode="decimal"></label>
</div>

<section>
<h2>凭证限额</h2>
<p class="hint">启用后会记录该凭证的支出。日限额留空表示仅记账、不限制每日支出。</p>
<div class="table-wrap"><table><thead><tr><th>凭证</th><th>当前状态</th><th>纳入每日预算</th><th>每日限额 (USD)</th></tr></thead><tbody id="credentials"></tbody></table><div id="credentials-empty" class="empty hidden">没有可配置的凭证。</div></div>
</section>

<section>
<div class="actions"><h2>模型价格覆盖</h2><button id="add-model" type="button">新增模型覆盖</button></div>
<p class="hint">覆盖必须完整填写四种价格，并以最终上游模型 ID 精确匹配。</p>
<datalist id="available-models"></datalist>
<div class="table-wrap"><table><thead><tr><th>模型 ID</th><th>输入</th><th>缓存输入</th><th>输出</th><th>推理</th><th></th></tr></thead><tbody id="overrides"></tbody></table><div id="overrides-empty" class="empty hidden">未配置模型价格覆盖。</div></div>
</section>
</section>

<section>
<h2>当前生效概览</h2>
<p class="hint">此表仅展示当前启用模型最终采用的价格；保存配置后会自动刷新。</p>
<input id="filter" class="hidden" type="search" placeholder="筛选模型或凭证">
<div class="table-wrap"><table id="overview" class="hidden"><thead><tr><th>模型</th><th>凭证</th><th>每日限额 (USD)</th><th>输入</th><th>缓存输入</th><th>输出</th><th>推理</th><th>价格来源</th></tr></thead><tbody></tbody></table><div id="overview-empty" class="hidden empty">没有已启用模型的每日预算配置。</div></div>
</section>
</main>
<script>
(() => {
  const state = { key: '', config: null, models: [], dirty: false, saving: false };
  const status = document.getElementById('status');
  const error = document.getElementById('error');
  const auth = document.getElementById('auth');
  const keyInput = document.getElementById('management-key');
  const configSection = document.getElementById('config');
  const save = document.getElementById('save');
  const restart = document.getElementById('restart');
  const credentials = document.getElementById('credentials');
  const overrides = document.getElementById('overrides');
  const filter = document.getElementById('filter');
  const overview = document.getElementById('overview');
  const overviewBody = overview.querySelector('tbody');

  function savedKey() {
    try {
      const value = localStorage.getItem('managementKey');
      if (!value) return '';
      if (!value.startsWith('enc::v1::')) return JSON.parse(value);
      const encoded = value.slice(9);
      const bytes = Uint8Array.from(atob(encoded), c => c.charCodeAt(0));
      const seed = new TextEncoder().encode('cli-proxy-api-webui::secure-storage|' + window.location.host + '|' + navigator.userAgent);
      const decoded = new Uint8Array(bytes.length);
      for (let i = 0; i < bytes.length; i++) decoded[i] = bytes[i] ^ seed[i % seed.length];
      return JSON.parse(new TextDecoder().decode(decoded));
    } catch (_) { return ''; }
  }

  function display(value) { return value || '未设置'; }

  function setDirty(dirty) {
    state.dirty = dirty;
    save.disabled = !dirty || state.saving;
    if (dirty) status.textContent = '有未保存的配置修改。';
  }

  function request(path, options) {
    const headers = Object.assign({ Authorization: 'Bearer ' + state.key }, options && options.headers ? options.headers : {});
    return fetch(path, Object.assign({}, options || {}, { headers }));
  }

  function input(value) {
    const field = document.createElement('input');
    field.type = 'text';
    field.inputMode = 'decimal';
    field.value = value || '';
    return field;
  }

  function cell(row, node) {
    const value = document.createElement('td');
    value.appendChild(node);
    row.appendChild(value);
  }

  function renderCredentials() {
    credentials.replaceChildren();
    const entries = state.config.credentials || [];
    for (const credential of entries) {
      const row = document.createElement('tr');
      row.dataset.authIndex = credential.auth_index;
      const index = document.createElement('td');
      index.textContent = credential.auth_index;
      row.appendChild(index);
      const active = document.createElement('td');
      active.textContent = credential.active ? '可用' : '已禁用';
      row.appendChild(active);
      const enabled = document.createElement('input');
      enabled.type = 'checkbox';
      enabled.checked = Boolean(credential.enabled);
      cell(row, enabled);
      cell(row, input(credential.daily_limit_usd));
      credentials.appendChild(row);
    }
    document.getElementById('credentials-empty').classList.toggle('hidden', entries.length !== 0);
  }

  function addOverride(model) {
    const row = document.createElement('tr');
    row.className = 'model-row';
    const modelID = input(model && model.model_id);
    modelID.setAttribute('list', 'available-models');
    cell(row, modelID);
    cell(row, input(model && model.input));
    cell(row, input(model && model.cached_input));
    cell(row, input(model && model.output));
    cell(row, input(model && model.reasoning));
    const remove = document.createElement('button');
    remove.type = 'button';
    remove.textContent = '删除';
    remove.addEventListener('click', () => { row.remove(); updateOverrideEmpty(); setDirty(true); });
    cell(row, remove);
    overrides.appendChild(row);
    updateOverrideEmpty();
  }

  function updateOverrideEmpty() {
    document.getElementById('overrides-empty').classList.toggle('hidden', overrides.children.length !== 0);
  }

  function renderOverrides() {
    overrides.replaceChildren();
    for (const model of state.config.models || []) addOverride(model);
    updateOverrideEmpty();
    const dataList = document.getElementById('available-models');
    dataList.replaceChildren();
    for (const model of state.config.available_models || []) {
      const option = document.createElement('option');
      option.value = model.model_id;
      option.label = model.model_name || model.model_id;
      dataList.appendChild(option);
    }
  }

  function renderConfig() {
    const defaults = state.config.default || {};
    document.getElementById('default-input').value = defaults.input || '';
    document.getElementById('default-cached-input').value = defaults.cached_input || '';
    document.getElementById('default-output').value = defaults.output || '';
    document.getElementById('default-reasoning').value = defaults.reasoning || '';
    renderCredentials();
    renderOverrides();
    configSection.classList.remove('hidden');
    restart.classList.toggle('hidden', !state.config.restart_required);
  }

  function renderOverview() {
    const query = filter.value.trim().toLowerCase();
    const rows = state.models.filter(model => !query || [model.model_id, model.model_name, model.credential].some(value => String(value || '').toLowerCase().includes(query)));
    overviewBody.replaceChildren();
    for (const model of rows) {
      const row = document.createElement('tr');
      const values = [model.model_name ? model.model_id + ' (' + model.model_name + ')' : model.model_id, model.credential, display(model.daily_limit_usd), display(model.price.input), display(model.price.cached_input), display(model.price.output), display(model.price.reasoning), model.price.source === 'model' ? '模型覆盖' : '默认'];
      for (const value of values) { const item = document.createElement('td'); item.textContent = value; row.appendChild(item); }
      overviewBody.appendChild(row);
    }
    overview.classList.toggle('hidden', rows.length === 0);
    document.getElementById('overview-empty').classList.toggle('hidden', rows.length !== 0);
    filter.classList.toggle('hidden', state.models.length === 0);
  }

  async function load() {
    error.textContent = '';
    auth.classList.add('hidden');
    status.textContent = '正在加载每日预算配置。';
    try {
      const [configResponse, modelsResponse] = await Promise.all([request('/v0/management/daily-budget'), request('/v0/management/daily-budget-models')]);
      if (configResponse.status === 401 || modelsResponse.status === 401) { auth.classList.remove('hidden'); status.textContent = '请输入管理密钥。'; return; }
      if (!configResponse.ok) throw new Error('加载配置失败，状态码 ' + configResponse.status);
      if (!modelsResponse.ok) throw new Error('加载生效概览失败，状态码 ' + modelsResponse.status);
      state.config = await configResponse.json();
      const modelsData = await modelsResponse.json();
      state.models = Array.isArray(modelsData.models) ? modelsData.models : [];
      renderConfig();
      renderOverview();
      setDirty(false);
      status.textContent = '配置已加载。';
    } catch (err) { status.textContent = ''; error.textContent = err instanceof Error ? err.message : '加载失败。'; }
  }

  function currentRequest() {
    const modelOverrides = Array.from(overrides.querySelectorAll('.model-row')).map(row => {
      const fields = row.querySelectorAll('input');
      return { model_id: fields[0].value, input: fields[1].value, cached_input: fields[2].value, output: fields[3].value, reasoning: fields[4].value };
    });
    const credentialSettings = Array.from(credentials.querySelectorAll('tr')).map(row => {
      const fields = row.querySelectorAll('input');
      return { auth_index: row.dataset.authIndex, enabled: fields[0].checked, daily_limit_usd: fields[1].value };
    });
    return {
      revision: state.config.revision,
      credentials: credentialSettings,
      default: {
        input: document.getElementById('default-input').value,
        cached_input: document.getElementById('default-cached-input').value,
        output: document.getElementById('default-output').value,
        reasoning: document.getElementById('default-reasoning').value
      },
      models: modelOverrides
    };
  }

  async function saveConfig() {
    error.textContent = '';
    state.saving = true;
    save.disabled = true;
    status.textContent = '正在保存配置。';
    try {
      const response = await request('/v0/management/daily-budget', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(currentRequest()) });
      const data = await response.json().catch(() => ({}));
      if (response.status === 409) throw new Error('配置已被其他操作修改，请刷新后重新保存。');
      if (!response.ok) throw new Error(data.error || '保存失败，状态码 ' + response.status);
      state.config = data;
      restart.classList.toggle('hidden', !data.restart_required);
      await load();
      if (data.restart_required) restart.classList.remove('hidden');
      status.textContent = data.restart_required ? '配置已保存，需要重启服务后首次启用才会生效。' : '配置已保存，正在应用到后续请求。';
    } catch (err) { status.textContent = ''; error.textContent = err instanceof Error ? err.message : '保存失败。'; }
    finally { state.saving = false; save.disabled = !state.dirty; }
  }

  document.getElementById('refresh').addEventListener('click', load);
  document.getElementById('connect').addEventListener('click', () => { state.key = keyInput.value.trim(); load(); });
  document.getElementById('add-model').addEventListener('click', () => { addOverride(null); setDirty(true); });
  document.getElementById('config').addEventListener('input', () => setDirty(true));
  document.getElementById('config').addEventListener('change', () => setDirty(true));
  document.getElementById('save').addEventListener('click', saveConfig);
  filter.addEventListener('input', renderOverview);
  state.key = savedKey();
  load();
})();
</script>
</body>
</html>`
