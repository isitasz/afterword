(() => {
  const key = 'afterword.appearance';
  const personal = document.getElementById('personal-theme');
  const modern = document.getElementById('modern-theme');
  let theme = 'oldweb';
  let button;

  function applyTheme(value) {
    theme = value === 'modern' ? 'modern' : 'oldweb';
    document.documentElement.dataset.theme = theme;
    if (personal) personal.media = theme === 'modern' ? 'not all' : 'all';
    if (modern) modern.media = theme === 'modern' ? 'all' : 'not all';
    if (button) {
      button.textContent = 'appearance · ' + theme;
      button.setAttribute('aria-pressed', String(theme === 'modern'));
      button.setAttribute('aria-label', 'Appearance: ' + theme + '. Switch to ' + (theme === 'modern' ? 'oldweb' : 'modern'));
    }
  }

  try { applyTheme(localStorage.getItem(key)); } catch { applyTheme('oldweb'); }

  document.addEventListener('DOMContentLoaded', () => {
    button = document.createElement('button');
    button.type = 'button';
    button.className = 'theme-switch';
    const target = document.querySelector('.home-actions') || document.querySelector('.site-header nav');
    if (target) target.append(button);
    else {
      button.classList.add('theme-switch--floating');
      document.body.append(button);
    }
    applyTheme(theme);
    button.addEventListener('click', () => {
      applyTheme(theme === 'modern' ? 'oldweb' : 'modern');
      try { localStorage.setItem(key, theme); } catch {}
    });
  });

  window.addEventListener('storage', event => {
    if (event.key === key) applyTheme(event.newValue);
  });
})();
