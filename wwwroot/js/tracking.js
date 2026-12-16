const categories = [
  {key:'books', label:'Books', singular:'book', route:'/api/books', page:'/livros'},
  {key:'movies', label:'Movies', singular:'movie', route:'/api/movies', page:'/filmes'},
  {key:'games', label:'Games', singular:'game', route:'/api/games', page:'/jogos'},
  {key:'animes', label:'Anime', singular:'anime', route:'/api/animes', page:'/animes'}
];
const esc = value => String(value ?? '').replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
const statusLabel = {waitlist:'Waitlist',in_progress:'In progress',completed:'Completed',dropped:'Dropped'};
let tracked = [];
let catalogs = {};
let activeTab = 'waitlist';
let randomItem = null;

async function api(url, options={}) {
  const response = await fetch(url, {
    ...options,
    credentials:'same-origin',
    headers:{...(options.body ? {'Content-Type':'application/json'} : {}), ...(options.headers || {})},
    cache:'no-store'
  });
  if (response.status === 401 && url !== '/api/admin/login') {
    const error = new Error('Please sign in to view your lists.');
    error.status = 401;
    throw error;
  }
  if (!response.ok) {
    let message = `Error ${response.status}`;
    try { const body = await response.json(); message = body.detail || body.message || body.title || message; } catch {}
    const error = new Error(message);
    error.status = response.status;
    throw error;
  }
  if (response.status === 204) return null;
  return response.json();
}
function showMessage(text='', kind='') {
  const node = document.getElementById('tracking-message');
  node.textContent = text;
  node.className = `form-message ${kind}`.trim();
}
function imageFor(item) {
  const url = String(item.cover || item.poster || '').trim();
  return /^(https:\/\/|\/api\/)/i.test(url) ? esc(url) : '';
}
function mediaById(category, id) {
  return (catalogs[category] || []).find(item => String(item.id) === String(id));
}
function coverMarkup(item) {
  const url = imageFor(item);
  return url ? `<img src="${url}" alt="" loading="lazy">` : '<div class="tracking-no-art">No cover</div>';
}
function trackedCard(category, entry, tab) {
  const media = mediaById(category.key, entry.mediaId) || {title:entry.title, poster:entry.image};
  const item = {...media, title:entry.title || media.title, poster:media.poster || entry.image};
  const current = entry.progressCurrent ?? '';
  const inferredTotal = category.key === 'animes' ? Number.parseInt(media.episodes, 10) || '' : '';
  const total = entry.progressTotal ?? inferredTotal;
  const percentage = total ? Math.min(100, Math.round((Number(current || 0) / Number(total)) * 100)) : 0;
  const progressMarkup = tab === 'in_progress'
    ? `<form class="tracking-progress" data-progress-form data-category="${category.key}" data-id="${esc(entry.mediaId)}">
        <label>Progress <span><input name="current" type="number" min="0" ${total ? `max="${Number(total)}"` : ''} value="${esc(current)}" placeholder="0" aria-label="Current ${category.singular} progress"> / <input name="total" type="number" min="1" value="${esc(total)}" placeholder="total" aria-label="Total ${category.singular} progress"></span></label>
        <div class="tracking-meter" role="progressbar" aria-valuenow="${percentage}" aria-valuemin="0" aria-valuemax="100"><span style="width:${percentage}%"></span></div>
        <button class="button ghost" type="submit">save progress</button>
      </form>`
    : '';
  return `<article class="tracking-card ${randomItem?.category === category.key && randomItem?.mediaId === entry.mediaId ? 'picked' : ''}">
      <a class="tracking-cover" href="${category.page}" aria-label="Open ${esc(category.label)} catalog">${coverMarkup(item)}</a>
      <div class="tracking-card-body"><small class="tracking-status">${statusLabel[entry.status] || ''}</small><h3>${esc(entry.title)}</h3>
        ${progressMarkup}
        <div class="tracking-actions">
          ${tab === 'waitlist' ? `<button class="button ghost" type="button" data-start data-category="${category.key}" data-id="${esc(entry.mediaId)}">start</button>` : ''}
          ${tab === 'in_progress' ? `<button class="button ghost" type="button" data-waitlist data-category="${category.key}" data-id="${esc(entry.mediaId)}">waitlist</button><button class="button ghost" type="button" data-complete data-category="${category.key}" data-id="${esc(entry.mediaId)}">complete</button>` : ''}
          <button class="button ghost" type="button" data-drop data-category="${category.key}" data-id="${esc(entry.mediaId)}">drop</button>
        </div>
      </div>
    </article>`;
}
function renderColumn(category) {
  const items = tracked.filter(item => item.category === category.key && item.status === activeTab);
  const cards = items.length ? items.map(item => trackedCard(category, item, activeTab)).join('') : '<p class="tracking-empty">Nothing here yet.</p>';
  let picker = '';
  if (activeTab === 'waitlist') {
    const available = (catalogs[category.key] || []).filter(media => {
      const entry = tracked.find(item => item.category === category.key && item.mediaId === String(media.id));
      return !entry || ['completed', 'dropped'].includes(entry.status);
    });
    picker = `<form class="tracking-add" data-add-form data-category="${category.key}">
        <label class="sr-only" for="add-${category.key}">Choose a ${category.singular} from your catalog</label>
        <select id="add-${category.key}" name="mediaId" ${available.length ? '' : 'disabled'}>
          <option value="">${available.length ? `Add ${category.singular}…` : 'All catalog items are tracked'}</option>
          ${available.map(item => {
            const entry = tracked.find(trackedItem => trackedItem.category === category.key && trackedItem.mediaId === String(item.id));
            return `<option value="${esc(item.id)}">${esc(item.title)}${entry ? ' · return to waitlist' : ''}</option>`;
          }).join('')}
        </select><button class="button ghost" type="submit" ${available.length ? '' : 'disabled'}>add</button>
      </form><button class="button primary tracking-random" type="button" data-random="${category.key}">pick random ${category.singular}</button>
      ${randomItem?.category === category.key ? `<div class="random-result"><strong>Your pick</strong>${trackedCard(category, randomItem, 'waitlist')}</div>` : ''}`;
  }
  return `<section class="tracking-column"><header><h2>${category.label}</h2><span>${items.length}</span></header>${picker}<div class="tracking-list">${cards}</div></section>`;
}
function render() {
  document.querySelectorAll('.tracking-tabs button').forEach(button => button.classList.toggle('active', button.dataset.tab === activeTab));
  document.getElementById('tracking-columns').innerHTML = categories.map(renderColumn).join('');
}
async function refresh() {
  const result = await Promise.all([
    api('/api/tracking'),
    ...categories.map(category => api(category.route))
  ]);
  tracked = result[0];
  catalogs = Object.fromEntries(categories.map((category, index) => [category.key, result[index + 1]]));
  render();
}

async function save(category, id, status, current=null, total=null, preserveProgress=false) {
  const existing = tracked.find(item => item.category === category && item.mediaId === String(id));
  await api(`/api/tracking/${category}/${encodeURIComponent(id)}`, {
    method:'PUT', body:JSON.stringify({
      status,
      progressCurrent:preserveProgress ? existing?.progressCurrent ?? current : current,
      progressTotal:preserveProgress ? existing?.progressTotal ?? total : total
    })
  });
  if (randomItem?.category === category && randomItem?.mediaId === String(id)) randomItem = null;
  await refresh();
  showMessage('Tracking updated.', 'success');
}

document.querySelector('.tracking-tabs').addEventListener('click', event => {
  const button = event.target.closest('[data-tab]');
  if (!button) return;
  activeTab = button.dataset.tab;
  randomItem = null;
  render();
});

document.getElementById('tracking-columns').addEventListener('click', async event => {
  const button = event.target.closest('button');
  if (!button) return;
  const category = button.dataset.category;
  const id = button.dataset.id;
  try {
    if (button.dataset.random) {
      const pick = await api(`/api/tracking/random/${button.dataset.random}`);
      if (!pick) { randomItem = null; render(); showMessage(`No ${button.dataset.random} on your waitlist yet.`); return; }
      randomItem = pick;
      render();
    } else if (button.hasAttribute('data-start')) await save(category, id, 'in_progress', null, null, true);
    else if (button.hasAttribute('data-waitlist')) await save(category, id, 'waitlist', null, null, true);
    else if (button.hasAttribute('data-complete')) await save(category, id, 'completed', null, null, true);
    else if (button.hasAttribute('data-drop')) await save(category, id, 'dropped', null, null, true);
  } catch (error) { showMessage(error.message, 'error'); }
});

document.getElementById('tracking-columns').addEventListener('submit', async event => {
  const form = event.target;
  if (form.matches('[data-add-form]')) {
    event.preventDefault();
    const mediaId = new FormData(form).get('mediaId');
    if (!mediaId) return;
    try { await save(form.dataset.category, mediaId, 'waitlist'); }
    catch (error) { showMessage(error.message, 'error'); }
  } else if (form.matches('[data-progress-form]')) {
    event.preventDefault();
    const values = new FormData(form);
    const current = values.get('current') === '' ? null : Number(values.get('current'));
    const total = values.get('total') === '' ? null : Number(values.get('total'));
    try { await save(form.dataset.category, form.dataset.id, 'in_progress', current, total); }
    catch (error) { showMessage(error.message, 'error'); }
  }
});

async function showTracking() {
  const login = document.getElementById('tracking-login');
  const app = document.getElementById('tracking-app');
  try {
    const session = await api('/api/admin/session');
    if (!session.authenticated) throw new Error('Please sign in.');
  } catch (error) {
    if (error.status === 401) {
      app.classList.add('hidden');
      login.classList.remove('hidden');
      return;
    }
    login.classList.add('hidden');
    app.classList.remove('hidden');
    showMessage('The API did not respond. It may be starting after a period of inactivity; reload this page shortly.', 'error');
    return;
  }
  login.classList.add('hidden');
  app.classList.remove('hidden');
  try { await refresh(); }
  catch (error) { showMessage(error.message, 'error'); }
}

document.getElementById('tracking-login-form').addEventListener('submit', async event => {
  event.preventDefault();
  const form = new FormData(event.currentTarget);
  const message = document.getElementById('tracking-login-message');
  message.textContent = 'Signing in…';
  try {
    await api('/api/admin/login', {method:'POST', body:JSON.stringify({username:form.get('username'),password:form.get('password')})});
    event.currentTarget.reset();
    message.textContent = '';
    await showTracking();
  } catch (error) { message.textContent = error.message; message.className = 'form-message error'; }
});

showTracking();
