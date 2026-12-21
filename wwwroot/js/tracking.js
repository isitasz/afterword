const categories = [
  {key:'books', label:'Written works', page:'/livros'},
  {key:'movies', label:'Movies', page:'/filmes'},
  {key:'games', label:'Games', page:'/jogos'},
  {key:'animes', label:'Anime', page:'/animes'}
];
const esc = value => String(value ?? '').replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
let tracked = [];
const trackingPage = document.getElementById('tracking-app').dataset.trackingPage;
const currentlyOnly = trackingPage === 'currently';
let activeTab = currentlyOnly ? 'currently' : 'waitlist';
let randomItem = null;
const expandedWaitlists = new Set();
const visibleWaitlistItems = 4;

function showMessage(text='', kind='') {
  const node = document.getElementById('tracking-message');
  node.textContent = text;
  node.className = `form-message ${kind}`.trim();
}
function imageFor(item) {
  const url = String(item.image || '').trim();
  return /^(https:\/\/|\/(api|catalog-data)\/)/i.test(url) ? esc(url) : '';
}
function coverMarkup(item) {
  const url = imageFor(item);
  return url ? `<img src="${url}" alt="" loading="lazy">` : '<div class="tracking-no-art">No cover</div>';
}
function trackedCard(category, entry) {
  const cardImage = entry.isCustom
    ? `<div class="tracking-cover">${coverMarkup(entry)}</div>`
    : `<a class="tracking-cover" href="${category.page}" aria-label="Open ${esc(category.label)} catalog">${coverMarkup(entry)}</a>`;
  const supportsProgress = ['books', 'animes'].includes(category.key);
  const current = supportsProgress ? entry.progressCurrent ?? '' : '';
  const total = supportsProgress ? entry.progressTotal ?? '' : '';
  const percentage = total ? Math.min(100, Math.round((Number(current || 0) / Number(total)) * 100)) : 0;
  const unit = category.key === 'books' ? (entry.manga ? 'chapters' : 'pages') : category.key === 'animes' ? 'episodes' : 'items';
  const progressText = total
    ? `${esc(current || 0)} / ${esc(total)} ${unit} · ${percentage}%`
    : current !== '' ? `${esc(current)} ${unit}` : 'Progress not recorded';
  const progressMarkup = supportsProgress && ['in_progress', 'currently'].includes(entry.status)
    ? `<div class="tracking-progress-readonly">${progressText}<div class="tracking-meter" role="progressbar" aria-valuenow="${percentage}" aria-valuemin="0" aria-valuemax="100"><span style="width:${percentage}%"></span></div></div>`
    : '';
  return `<article class="tracking-card ${randomItem?.category === category.key && randomItem?.mediaId === entry.mediaId ? 'picked' : ''}">
      ${cardImage}
      <div class="tracking-card-body"><small class="tracking-status">${activeTab === 'currently' ? 'currently' : activeTab === 'in_progress' ? 'in progress' : 'waitlist'}</small><h3>${esc(entry.title)}</h3>
        ${entry.detail ? `<small class="tracking-detail">${esc(entry.detail)}</small>` : ''}
        ${progressMarkup}
      </div>
    </article>`;
}
function renderColumn(category) {
  const items = tracked.filter(item => item.category === category.key && item.status === activeTab);
  const collapsed = activeTab === 'waitlist' && items.length > visibleWaitlistItems && !expandedWaitlists.has(category.key);
  const visibleItems = collapsed ? items.slice(0, visibleWaitlistItems) : items;
  const cards = items.length ? visibleItems.map(item => trackedCard(category, item)).join('') : '<p class="tracking-empty">Nothing here yet.</p>';
  const expandButton = activeTab === 'waitlist' && items.length > visibleWaitlistItems
    ? `<button class="tracking-expand" type="button" data-toggle-waitlist="${category.key}" aria-expanded="${!collapsed}">${collapsed ? `show ${items.length - visibleWaitlistItems} more` : 'show less'}</button>`
    : '';
  const picker = activeTab === 'waitlist'
    ? `<button class="button primary tracking-random" type="button" data-random="${category.key}">pick random ${category.label}</button>
      ${randomItem?.category === category.key ? `<div class="random-result"><strong>Your pick</strong>${trackedCard(category, randomItem)}</div>` : ''}`
    : '';
  return `<section class="tracking-column"><header><h2>${category.label}</h2><span>${items.length}</span></header>${picker}<div class="tracking-list">${cards}</div>${expandButton}</section>`;
}
function renderCurrentlyCategory(category) {
  const items = tracked.filter(item => item.category === category.key && item.status === 'currently');
  const cards = items.length ? items.map(item => {
    const image = item.isCustom
      ? `<div class="currently-cover">${coverMarkup(item)}</div>`
      : `<a class="currently-cover" href="${category.page}" aria-label="Open ${esc(category.label)} catalog">${coverMarkup(item)}</a>`;
    const supportsProgress = category.key === 'animes' || category.key === 'books';
    const total = Number(item.progressTotal || 0);
    const current = Number(item.progressCurrent || 0);
    const progress = supportsProgress && total > 0
      ? `<div class="currently-progress" role="progressbar" aria-valuenow="${Math.min(current, total)}" aria-valuemin="0" aria-valuemax="${total}" aria-label="${current} of ${total}"><span style="width:${Math.min(100, Math.round(current / total * 100))}%"></span></div>`
      : '';
    return `<article class="currently-item">${image}${progress}<small title="${esc(item.title)}">${esc(item.title)}</small></article>`;
  }).join('') : '<p class="tracking-empty">Nothing here yet.</p>';
  return `<section class="currently-category" aria-label="${esc(category.label)}"><span class="currently-category-marker" aria-hidden="true"></span><div class="currently-category-content"><div class="currently-items">${cards}</div></div></section>`;
}
function render() {
  document.querySelectorAll('.tracking-tabs button').forEach(button => button.classList.toggle('active', button.dataset.tab === activeTab));
  const columns = document.getElementById('tracking-columns');
  if (currentlyOnly) {
    const visibleCategories = ['animes', 'games', 'books'].map(key => categories.find(category => category.key === key));
    columns.className = 'tracking-columns currently-layout';
    columns.innerHTML = visibleCategories.map(renderCurrentlyCategory).join('');
    return;
  }
  const visibleCategories = activeTab === 'in_progress' ? categories.filter(category => category.key !== 'movies') : categories;
  columns.className = 'tracking-columns';
  columns.innerHTML = visibleCategories.map(renderColumn).join('');
}
async function refresh() {
  const localDevelopment = ['localhost', '127.0.0.1'].includes(window.location.hostname);
  const source = localDevelopment ? '/api/tracking' : '/catalog-data/tracking.json';
  const cacheKey = 'afterword.tracking.snapshot';
  let hasSavedCopy = false;
  try {
    const savedEntries = JSON.parse(localStorage.getItem(cacheKey) || 'null');
    if (Array.isArray(savedEntries)) {
      tracked = savedEntries;
      render();
      hasSavedCopy = true;
    }
  } catch {}

  try {
    const response = await fetch(source, {cache:'no-store'});
    if (!response.ok) throw new Error(`The server returned ${response.status}.`);
    const entries = await response.json();
    if (!Array.isArray(entries)) throw new Error('The tracking snapshot is invalid.');
    tracked = entries;
    render();
    try { localStorage.setItem(cacheKey, JSON.stringify(entries)); } catch {}
  } catch (error) {
    if (!hasSavedCopy) showMessage(`Could not load the tracking list. ${error.message}`, 'error');
    else showMessage('Showing the saved tracking list. Live updates are temporarily unavailable.');
  }
}

document.querySelector('.tracking-tabs')?.addEventListener('click', event => {
  const button = event.target.closest('[data-tab]');
  if (!button) return;
  activeTab = button.dataset.tab;
  randomItem = null;
  render();
});

document.getElementById('tracking-columns').addEventListener('click', async event => {
  const expandButton = event.target.closest('[data-toggle-waitlist]');
  if (expandButton) {
    const category = expandButton.dataset.toggleWaitlist;
    if (expandedWaitlists.has(category)) expandedWaitlists.delete(category);
    else expandedWaitlists.add(category);
    render();
    return;
  }
  const button = event.target.closest('[data-random]');
  if (!button) return;
  const options = tracked.filter(item => item.category === button.dataset.random && item.status === 'waitlist');
  randomItem = options.length ? options[Math.floor(Math.random() * options.length)] : null;
  render();
  if (!randomItem) showMessage(`No ${button.dataset.random} on your waitlist yet.`);
});

async function showTracking() {
  document.getElementById('tracking-app').classList.remove('hidden');
  try { await refresh(); }
  catch { showMessage('The api may be starting after a period of inactivity. Reload this page shortly.', 'error'); }
}

showTracking();
