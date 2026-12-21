const mediaTypes = {
  books: {label:'📖 written works', singular:'written work', route:'/api/books', fields:[
    {name:'title',label:'Title',type:'text',required:true},
    {name:'manga',label:'Type',type:'work-toggle'},
    {name:'rating',label:'Rating (0 to 5)',type:'number',min:0,max:5,step:.5,required:true},
    {name:'physical',label:'Physical copy',type:'checkbox'},
    {name:'dateRead',label:'Date',type:'date'},
    {name:'review',label:'Review',type:'textarea'}]},
  games: {label:'🎮 games', singular:'game', route:'/api/games', fields:[
    {name:'title',label:'Title',type:'text',required:true},
    {name:'releaseYear',label:'Release year (optional)',type:'number',min:1950,max:2100,placeholder:'e.g. 2004'},
    {name:'hours',label:'Hours played',type:'text',placeholder:'e.g. 12.5'},
    {name:'rating',label:'Rating (0 to 5)',type:'number',min:0,max:5,step:.5,required:true},
    {name:'owned',label:'Owned?',type:'checkbox'},
    {name:'datePlayed',label:'Date',type:'date'},
    {name:'review',label:'Review',type:'textarea'}]},
  movies: {label:'🎬 movies', singular:'movie', route:'/api/movies', fields:[
    {name:'title',label:'Title',type:'text',required:true},
    {name:'rating',label:'Rating (0 to 5)',type:'number',min:0,max:5,step:.5,required:true},
    {name:'cinema',label:'At the cinema?',type:'checkbox'},
    {name:'dateWatched',label:'Date',type:'date'},
    {name:'review',label:'Review',type:'textarea'}]},
  animes: {label:'🎐 anime', singular:'anime', route:'/api/animes', fields:[
    {name:'title',label:'Title',type:'text',required:true},
    {name:'animeType',label:'Dubbed or subbed?',type:'select',options:[['Dubbed','Dubbed'],['Subbed','Subbed']]},
    {name:'rating',label:'Rating (0 to 5)',type:'number',min:0,max:5,step:.5,required:true},
    {name:'manga',label:'Read the manga?',type:'checkbox'},
    {name:'dateWatched',label:'Date',type:'date'},
    {name:'review',label:'Review',type:'textarea'}]}
};
const labels = {GoogleBooksApiKey:'Google Books API key',TmdbApiKey:'TMDB API key',IgdbClientId:'IGDB client ID',IgdbClientSecret:'IGDB client secret'};
const escapeHtml = value => String(value ?? '').replace(/[&<>"']/g,ch=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
const message = (id,text='',kind='') => { const element=document.getElementById(id); if(element){element.textContent=text;element.className=`form-message ${kind}`.trim();} };
let activeSection='books';
let editing=null;
const trackingCategories=[
  {key:'books',label:'Written works'},
  {key:'movies',label:'Movies'},
  {key:'games',label:'Games'},
  {key:'animes',label:'Anime'}
];
let adminTrackingTab='waitlist';
let trackingMetadataRefreshTimers=[];
let catalogMetadataRefreshTimers=[];
let lastWorkIsManga=false;
try{lastWorkIsManga=localStorage.getItem('afterword.workType')==='manga';}catch{}
function bindWorkType(form){
  const toggle=form.elements.namedItem('manga');
  if(!toggle)return;
  toggle.checked=lastWorkIsManga;
  toggle.addEventListener('change',()=>{
    lastWorkIsManga=toggle.checked;
    try{localStorage.setItem('afterword.workType',lastWorkIsManga?'manga':'book');}catch{}
  });
}
function restoreWorkType(form){
  const toggle=form.elements.namedItem('manga');
  if(toggle)toggle.checked=lastWorkIsManga;
}

async function api(url, options={}) {
  const method=(options.method||'GET').toUpperCase();
  const headers={...(options.body?{'Content-Type':'application/json'}:{}),...(options.headers||{})};
  if(method==='GET'){headers.Pragma='no-cache';headers['Cache-Control']='no-cache';}
  const response=await fetch(url,{...options,cache:method==='GET'?'no-store':options.cache,credentials:'same-origin',headers});
  if(response.status===401&&url!=='/api/admin/login'){showLogin();throw new Error('Your session expired. Please sign in again.');}
  if(!response.ok){let detail=`Error ${response.status}`;try{const body=await response.json();detail=body.detail||body.message||body.title||detail;}catch{}throw new Error(detail);}
  if(response.status===204)return null;
  const contentType=response.headers.get('content-type')||'';
  return contentType.includes('application/json')?response.json():null;
}
function showLogin(){document.getElementById('dashboard').classList.add('hidden');document.getElementById('login-view').classList.remove('hidden');}
function showDashboard(){document.getElementById('login-view').classList.add('hidden');document.getElementById('dashboard').classList.remove('hidden');}

document.getElementById('login-form').addEventListener('submit',async event=>{
  event.preventDefault();const loginForm=event.currentTarget;message('login-message','Signing in...');
  const form=new FormData(loginForm);
  try{await api('/api/admin/login',{method:'POST',body:JSON.stringify({username:form.get('username'),password:form.get('password')})});loginForm.reset();showDashboard();renderNav();await showSection('books');}
  catch(error){message('login-message',error.message,'error');}
});
document.getElementById('logout').addEventListener('click',async()=>{try{await api('/api/admin/logout',{method:'POST'});}catch{}showLogin();});

function renderNav(){
  const nav=document.getElementById('admin-nav');
  nav.innerHTML=[...Object.entries(mediaTypes).map(([key,type])=>`<button type="button" data-section="${key}">${type.label}</button>`),'<button type="button" data-section="tracking">tracking</button>','<button type="button" data-section="settings">⚙️ settings</button>'].join('');
  nav.addEventListener('click',event=>{const button=event.target.closest('[data-section]');if(button)showSection(button.dataset.section);});
}
async function showSection(section){
  activeSection=section;editing=null;message('admin-message');
  document.querySelectorAll('#admin-nav button').forEach(button=>button.classList.toggle('active',button.dataset.section===section));
  if(section==='settings'){await renderSettings();return;}
  if(section==='tracking'){await renderTrackingSection();return;}
  await renderMediaSection(section);
}
async function renderTrackingSection(){
  adminTrackingTab='waitlist';
  document.getElementById('admin-content').innerHTML=`<div class="tracking-admin-grid"><section class="admin-panel"><h2>add to waitlist</h2><p class="settings-note">Enter a title. The server will look for a cover and a few details when a source is available.</p><form id="tracking-add-form" class="form-stack"><label class="field"><span>category</span><select name="category" required>${trackingCategories.map(category=>`<option value="${category.key}">${category.label}</option>`).join('')}</select></label><label class="field"><span>title</span><input name="title" type="text" maxlength="300" required></label><div id="tracking-work-type" class="field"><span>type</span><label class="work-toggle"><input name="manga" type="checkbox" aria-label="Manga"><span>book</span><span>manga</span></label></div><button id="tracking-add-button" class="button primary" type="submit">add to waitlist</button><div id="tracking-add-message" class="form-message" role="status"></div></form></section><section class="admin-panel tracking-admin-list-panel"><h2>my tracking list</h2><button id="tracking-refresh-metadata" class="button ghost" type="button">refresh written works, movie, and game details</button><div id="tracking-refresh-message" class="form-message" role="status"></div><nav class="tracking-admin-tabs" aria-label="Tracking lists"><button class="active" type="button" data-admin-tracking-tab="waitlist">waitlist</button><button type="button" data-admin-tracking-tab="in_progress">in progress</button><button type="button" data-admin-tracking-tab="currently">currently</button></nav><div id="tracking-admin-list" aria-live="polite"><p class="settings-note">Loading...</p></div></section></div>`;
  const trackingForm=document.getElementById('tracking-add-form');
  const syncWorkType=()=>{
    const visible=trackingForm.elements.category.value==='books';
    document.getElementById('tracking-work-type').hidden=!visible;
  };
  trackingForm.elements.category.addEventListener('change',syncWorkType);
  bindWorkType(trackingForm);
  syncWorkType();
  trackingForm.addEventListener('submit',addTrackingItem);
  document.querySelector('.tracking-admin-tabs').addEventListener('click',event=>{
    const button=event.target.closest('[data-admin-tracking-tab]');
    if(!button)return;
    adminTrackingTab=button.dataset.adminTrackingTab;
    document.querySelectorAll('[data-admin-tracking-tab]').forEach(tab=>tab.classList.toggle('active',tab===button));
    refreshTrackingAdminList();
  });
  document.getElementById('tracking-admin-list').addEventListener('click',handleTrackingAdminAction);
  document.getElementById('tracking-admin-list').addEventListener('submit',saveTrackingProgress);
  document.getElementById('tracking-refresh-metadata').addEventListener('click',refreshTrackingMetadata);
  await refreshTrackingAdminList();
}
async function addTrackingItem(event){
  event.preventDefault();
  const form=event.currentTarget,values=new FormData(form),button=document.getElementById('tracking-add-button');
  const category=String(values.get('category')||''),title=String(values.get('title')||'').trim();
  if(!title)return;
  button.disabled=true;message('tracking-add-message','Adding to waitlist...');
  try{
    await api(`/api/tracking/${category}`,{method:'POST',body:JSON.stringify({title,manga:category==='books'&&values.get('manga')!==null})});
    form.reset();
    form.elements.category.value=category;
    restoreWorkType(form);
    message('tracking-add-message','Added to waitlist. Details will appear shortly.','success');
    await refreshTrackingAdminList();
    scheduleTrackingMetadataRefresh();
  }catch(error){message('tracking-add-message',error.message,'error');}
  finally{button.disabled=false;}
}
function scheduleTrackingMetadataRefresh(){
  for(const timer of trackingMetadataRefreshTimers)clearTimeout(timer);
  trackingMetadataRefreshTimers=[4000,12000,25000].map(delay=>setTimeout(()=>refreshTrackingAdminList(),delay));
}
async function refreshTrackingAdminList(){
  const list=document.getElementById('tracking-admin-list');
  if(!list)return;
  try{
    const items=await api('/api/tracking');
    const visible=items.filter(item=>item.status===adminTrackingTab);
    const visibleCategories=['in_progress','currently'].includes(adminTrackingTab)?trackingCategories.filter(category=>category.key!=='movies'):trackingCategories;
    list.innerHTML=`<div class="tracking-admin-columns">${visibleCategories.map(category=>{
      const categoryItems=visible.filter(item=>item.category===category.key);
      const cards=categoryItems.length?categoryItems.map(item=>{
        const image=/^(https:\/\/|\/api\/)/i.test(item.image||'')?`<img src="${escapeHtml(item.image)}" alt="" loading="lazy">`:'<span class="tracking-admin-no-image">·</span>';
        const action=(status,label)=>`<button class="button ghost" type="button" data-tracking-status="${status}" data-category="${category.key}" data-id="${escapeHtml(item.mediaId)}">${label}</button>`;
        const controls=adminTrackingTab==='waitlist'
          ? category.key==='movies'?'':`${action('currently','currently')}${action('in_progress','in progress')}`
          : adminTrackingTab==='currently'
            ? `${action('waitlist','waitlist')}${action('in_progress','in progress')}`
            : `${action('currently','currently')}${action('waitlist','waitlist')}`;
        const progress=['in_progress','currently'].includes(adminTrackingTab)&&['books','animes'].includes(category.key)
          ? `<form class="tracking-admin-progress" data-tracking-progress-form data-status="${item.status}" data-category="${category.key}" data-id="${escapeHtml(item.mediaId)}"><label><span>${category.key==='books'?(item.manga?'chapters read':'pages read'):'episodes watched'}</span><input name="current" type="number" min="0" value="${item.progressCurrent??0}" aria-label="${category.key==='books'?(item.manga?'Chapters read':'Pages read'):'Episodes watched'}" required></label><label><span>total</span><input name="total" type="number" min="1" value="${item.progressTotal??''}" aria-label="Total ${category.key==='books'?(item.manga?'chapters':'pages'):'episodes'}"></label><button class="button ghost" type="submit">save progress</button></form>`
          : '';
        return `<article class="tracking-admin-item">${image}<div class="tracking-admin-item-copy"><strong>${escapeHtml(item.title)}</strong>${item.manga&&category.key==='books'?'<small>manga</small>':''}${item.detail?`<small>${escapeHtml(item.detail)}</small>`:''}</div><div class="tracking-admin-item-actions">${controls}<button class="button danger" type="button" data-tracking-delete data-category="${category.key}" data-id="${escapeHtml(item.mediaId)}" data-title="${escapeHtml(item.title)}">delete</button></div>${progress}</article>`;
      }).join(''):'<p class="tracking-empty">Nothing here yet.</p>';
      return `<section class="tracking-admin-group"><header><h3>${category.label}</h3><span>${categoryItems.length}</span></header>${cards}</section>`;
    }).join('')}</div>`;
  }catch(error){list.innerHTML=`<p class="form-message error">${escapeHtml(error.message)}</p>`;}
}
async function handleTrackingAdminAction(event){
  const button=event.target.closest('button');
  if(!button)return;
  const category=button.dataset.category,id=button.dataset.id;
  try{
    if(button.hasAttribute('data-tracking-status')){
      const item=(await api('/api/tracking')).find(entry=>entry.category===category&&entry.mediaId===id);
      const status=button.dataset.trackingStatus;
      await api(`/api/tracking/${category}/${encodeURIComponent(id)}`,{method:'PUT',body:JSON.stringify({status,progressCurrent:item?.progressCurrent??null,progressTotal:item?.progressTotal??null})});
      await refreshTrackingAdminList();
      message('admin-message',`Moved to ${status==='in_progress'?'in progress':status}.`,'success');
    }else if(button.hasAttribute('data-tracking-delete')){
      const title=button.dataset.title||'this item';
      if(!confirm(`Remove “${title}” from tracking? You can add it to the catalog separately when you are ready to write a review.`))return;
      await api(`/api/tracking/${category}/${encodeURIComponent(id)}`,{method:'DELETE'});
      await refreshTrackingAdminList();
      message('admin-message','Removed from tracking.','success');
    }
  }catch(error){message('admin-message',error.message,'error');}
}
async function refreshTrackingMetadata(event){
  const button=event.currentTarget;
  button.disabled=true;
  message('tracking-refresh-message','Refreshing details for written works, movies, and games...');
  try{
    const result=await api('/api/tracking/refresh-metadata',{method:'POST'});
    await refreshTrackingAdminList();
    const parts=[`${result.updated} refreshed`,`${result.skipped} skipped`];
    if(result.failed)parts.push(`${result.failed} failed`);
    message('tracking-refresh-message',`${parts.join(', ')}. A static snapshot is scheduled after 1 minute without changes.`,'success');
  }catch(error){message('tracking-refresh-message',error.message,'error');}
  finally{button.disabled=false;}
}
async function saveTrackingProgress(event){
  const form=event.target;
  if(!form.matches('[data-tracking-progress-form]'))return;
  event.preventDefault();
  const values=new FormData(form);
  const current=Number(values.get('current'));
  const total=String(values.get('total')||'').trim()===''?null:Number(values.get('total'));
  try{
    await api(`/api/tracking/${form.dataset.category}/${encodeURIComponent(form.dataset.id)}`,{method:'PUT',body:JSON.stringify({status:form.dataset.status,progressCurrent:current,progressTotal:total})});
    await refreshTrackingAdminList();
    message('admin-message','Progress saved.','success');
  }catch(error){message('admin-message',error.message,'error');}
}
function fieldMarkup(field){
  if(field.type==='work-toggle')return `<div class="field"><span>${field.label}</span><label class="work-toggle"><input name="${field.name}" type="checkbox" aria-label="Manga"><span>book</span><span>manga</span></label></div>`;
  if(field.type==='checkbox')return `<label class="check-field"><input name="${field.name}" type="checkbox"> ${field.label}</label>`;
  let control='';
  if(field.type==='textarea')control=`<textarea name="${field.name}" placeholder="Write your review..."></textarea>`;
  else if(field.type==='select')control=`<select name="${field.name}">${field.options.map(([value,label])=>`<option value="${escapeHtml(value)}">${escapeHtml(label)}</option>`).join('')}</select>`;
  else control=`<input name="${field.name}" type="${field.type}" ${field.required?'required':''} ${field.min!==undefined?`min="${field.min}"`:''} ${field.max!==undefined?`max="${field.max}"`:''} ${field.step!==undefined?`step="${field.step}"`:''} placeholder="${escapeHtml(field.placeholder||'')}">`;
  return `<label class="field"><span>${field.label}</span>${control}</label>`;
}
async function renderMediaSection(section){
  const type=mediaTypes[section];
  document.getElementById('admin-content').innerHTML=`<div class="admin-grid"><section class="admin-panel"><h2 id="form-title">Add ${type.singular}</h2><form id="media-form" class="form-stack">${type.fields.map(fieldMarkup).join('')}<div class="admin-form-actions"><button class="button primary" type="submit" id="save-media">search and add</button><button class="button ghost hidden" type="button" id="cancel-edit">cancel edit</button></div><div id="media-form-message" class="form-message" role="status"></div></form></section><section class="admin-panel"><h2>Items in catalog</h2><div id="item-list" class="item-list"><p class="settings-note">Loading...</p></div></section></div>`;
  document.getElementById('media-form').addEventListener('submit',saveMedia);
  if(section==='books')bindWorkType(document.getElementById('media-form'));
  document.getElementById('cancel-edit').addEventListener('click',resetMediaForm);
  await loadMediaList(section);
}
async function loadMediaList(section){
  const type=mediaTypes[section], list=document.getElementById('item-list');
  try{
    const items=await api(type.route);
    const favoriteCount=new Set(items.filter(item=>item.favorite).map(item=>String(item.id||item.title||'').toLowerCase())).size;
    const favoritesNote=`<p class="settings-note">${favoriteCount}/5 favorites selected. Choose up to five titles; repeat entries share one favorite.</p>`;
    if(!items.length){list.innerHTML=`${favoritesNote}<p class="settings-note">No items yet.</p>`;return;}
    list.innerHTML=favoritesNote+items.map((item,index)=>{
      const thumb=item.cover||item.poster||'';
      const safeThumb=/^(https:\/\/|\/api\/)/i.test(thumb)?escapeHtml(thumb):'';
      const date=item.dateRead||item.datePlayed||item.dateWatched||'No date';
      const refreshButton=section==='books'&&!item.cover?`<button type="button" class="button ghost" data-refresh-cover="${index}">find cover</button>`:section==='games'?`<button type="button" class="button ghost" data-refresh-game="${index}">refresh IGDB</button>`:'';
      const isFavorite=Boolean(item.favorite);
      const favoriteButton=`<button type="button" class="button ghost favorite-toggle ${isFavorite?'active':''}" data-favorite="${index}" aria-label="${isFavorite?'Remove from':'Add to'} favorites" aria-pressed="${isFavorite}" title="${isFavorite?'Remove from':'Add to'} favorites" ${!isFavorite&&favoriteCount>=5?'disabled':''}>${isFavorite?'★':'☆'}</button>`;
      return `<article class="admin-item"><img class="admin-thumb" src="${safeThumb}" alt="" loading="lazy"><div><strong title="${escapeHtml(item.title)}">${escapeHtml(item.title)}</strong><small>${escapeHtml(date)} · ${Number(item.rating||0).toFixed(1)} / 5</small></div><div class="item-buttons">${favoriteButton}${refreshButton}<button type="button" class="button ghost" data-edit="${index}">edit</button><button type="button" class="button danger" data-delete="${index}">delete</button></div></article>`;
    }).join('');
    list.onclick=event=>{
      const edit=event.target.closest('[data-edit]');const remove=event.target.closest('[data-delete]');
      const refresh=event.target.closest('[data-refresh-cover]');
      const refreshGame=event.target.closest('[data-refresh-game]');
      const favorite=event.target.closest('[data-favorite]');
      if(edit)beginEdit(section,items[Number(edit.dataset.edit)]);
      if(remove)deleteMedia(section,items[Number(remove.dataset.delete)]);
      if(refresh)refreshBookCover(items[Number(refresh.dataset.refreshCover)]);
      if(refreshGame)refreshGameMetadata(items[Number(refreshGame.dataset.refreshGame)]);
      if(favorite)toggleFavorite(section,items[Number(favorite.dataset.favorite)]);
    };
  }catch(error){list.innerHTML=`<p class="form-message error">${escapeHtml(error.message)}</p>`;}
}
async function toggleFavorite(section,item){
  const favorite=!item.favorite;
  try{
    await api(`/api/favorites/${section}/${encodeURIComponent(item.id)}`,{method:'PUT',body:JSON.stringify({favorite})});
    message('admin-message',favorite?'Added to favorites.':'Removed from favorites.','success');
    await loadMediaList(section);
  }catch(error){message('admin-message',error.message,'error');}
}
function beginEdit(section,item){
  editing=item;
  const type=mediaTypes[section],form=document.getElementById('media-form');
  for(const field of type.fields){
    const control=form.elements.namedItem(field.name);let value=item[field.name];
    if(field.type==='checkbox'||field.type==='work-toggle')control.checked=Boolean(value);else control.value=value??'';
  }
  document.getElementById('form-title').textContent=`Edit ${type.singular}`;
  document.getElementById('save-media').textContent='save changes';
  document.getElementById('cancel-edit').classList.remove('hidden');
  document.getElementById('media-form').scrollIntoView({behavior:'smooth',block:'start'});
}
function resetMediaForm(){editing=null;const form=document.getElementById('media-form');form.reset();if(activeSection==='books')restoreWorkType(form);const type=mediaTypes[activeSection];document.getElementById('form-title').textContent=`Add ${type.singular}`;document.getElementById('save-media').textContent='search and add';document.getElementById('cancel-edit').classList.add('hidden');message('media-form-message');}
async function saveMedia(event){
  event.preventDefault();const form=event.currentTarget,type=mediaTypes[activeSection];
  const section=activeSection,isEditing=Boolean(editing),payload=editing?{...editing}:{};
  for(const field of type.fields){const control=form.elements.namedItem(field.name);if(field.type==='checkbox'||field.type==='work-toggle')payload[field.name]=control.checked;else if(field.name==='rating')payload[field.name]=Number(control.value);else payload[field.name]=control.value.trim();}
  const button=document.getElementById('save-media');button.disabled=true;message('media-form-message',isEditing?'Saving...':'Saving...');
  try{
    if(isEditing)await api(`${type.route}/${encodeURIComponent(editing.id)}`,{method:'PUT',body:JSON.stringify(payload)});
    else await api(type.route,{method:'POST',body:JSON.stringify(payload)});
    resetMediaForm();message('admin-message',isEditing?`${type.singular} saved successfully.`:`${type.singular} saved. Details will fill in shortly.`,'success');await loadMediaList(section);
    if(!isEditing)scheduleCatalogMetadataRefresh(section);
  }catch(error){message('media-form-message',error.message,'error');}
  finally{button.disabled=false;}
}
function scheduleCatalogMetadataRefresh(section){
  for(const timer of catalogMetadataRefreshTimers)clearTimeout(timer);
  catalogMetadataRefreshTimers=[4000,12000,25000].map(delay=>setTimeout(()=>{
    if(activeSection===section&&!editing)loadMediaList(section);
  },delay));
}
async function deleteMedia(section,item){
  const type=mediaTypes[section];if(!confirm(`Delete “${item.title}” permanently?`))return;
  try{await api(`${type.route}/${encodeURIComponent(item.id)}`,{method:'DELETE'});message('admin-message',`${type.singular} deleted.`,'success');await loadMediaList(section);}
  catch(error){message('admin-message',error.message,'error');}
}
async function refreshBookCover(item){
  message('admin-message',`Finding a cover for “${item.title}”...`);
  try{
    await api(`/api/books/${encodeURIComponent(item.id)}/cover/refresh`,{method:'POST',body:JSON.stringify({title:item.title})});
    message('admin-message','Cover saved to Neon.','success');
    await loadMediaList('books');
  }catch(error){message('admin-message',error.message,'error');}
}
async function refreshGameMetadata(item){
  message('admin-message',`Refreshing IGDB details for “${item.title}”...`);
  try{
    await api(`/api/games/${encodeURIComponent(item.id)}/metadata/refresh`,{method:'POST'});
    message('admin-message','IGDB cover and link updated.','success');
    await loadMediaList('games');
  }catch(error){message('admin-message',error.message,'error');}
}
async function renderSettings(){
  document.getElementById('admin-content').innerHTML=`<section class="admin-panel"><h2>API keys</h2><p class="settings-note">Keys are sent directly to the server and stored encrypted in Neon. Fields stay empty even when a key is already configured. Leave a field empty to keep its current value.</p><form id="settings-form" class="form-stack">${Object.entries(labels).map(([key,label])=>`<label class="field"><span>${label} <small class="key-state" id="state-${key}"></small></span><input name="${key}" type="password" autocomplete="new-password" placeholder="Paste a new key to replace the current one"></label>`).join('')}<div class="admin-form-actions"><button id="save-settings" class="button primary" type="submit">save keys</button></div><div id="settings-message" class="form-message" role="status"></div></form><p class="settings-note">The server needs the secret environment variable <code>APP_SETTINGS_ENCRYPTION_KEY</code> to encrypt keys in the database. It is separate from your API keys and must never be committed to GitHub.</p></section>`;
  try{
    const settings=await api('/api/admin/settings');
    for(const [key,label] of Object.entries(labels))document.getElementById(`state-${key}`).textContent=settings[`${key[0].toLowerCase()}${key.slice(1)}Configured`]? '· configured on server':'· not configured';
  }catch(error){message('settings-message',error.message,'error');}
  document.getElementById('settings-form').addEventListener('submit',async event=>{
    event.preventDefault();const settingsForm=event.currentTarget;const form=new FormData(settingsForm);const body={googleBooksApiKey:form.get('GoogleBooksApiKey'),tmdbApiKey:form.get('TmdbApiKey'),igdbClientId:form.get('IgdbClientId'),igdbClientSecret:form.get('IgdbClientSecret')};
    const button=document.getElementById('save-settings');button.disabled=true;message('settings-message','Saving encrypted keys...');
    try{const settings=await api('/api/admin/settings',{method:'PUT',body:JSON.stringify(body)});settingsForm.reset();for(const [key] of Object.entries(labels))document.getElementById(`state-${key}`).textContent=settings[`${key[0].toLowerCase()}${key.slice(1)}Configured`]? '· configured on server':'· not configured';message('settings-message','Settings saved.','success');}
    catch(error){message('settings-message',error.message,'error');}
    finally{button.disabled=false;}
  });
}

(async()=>{
  try{await api('/api/admin/session');showDashboard();renderNav();await showSection('books');}
  catch{showLogin();}
})();
