// The colour theme: "system" (the default), "light" or "dark". It is loaded without defer or async at
// the top of <body>, so the class is on <body> before anything is painted and nothing flashes.
// The choice is kept in this browser's localStorage and made in the Settings page.
(() => {
  const key = 'screentime-theme';
  const choices = ['system', 'light', 'dark'];
  const systemDark = window.matchMedia('(prefers-color-scheme: dark)');

  const stored = () => {
    try {
      const choice = localStorage.getItem(key);
      return choices.includes(choice) ? choice : 'system';
    } catch (err) {
      return 'system'; // storage can be blocked; the system theme is then the answer
    }
  };

  let choice = stored();
  const apply = () => {
    const mode = choice === 'system' ? (systemDark.matches ? 'dark' : 'light') : choice;
    document.body.classList.remove('light', 'dark');
    document.body.classList.add(mode);
    const color = getComputedStyle(document.body).getPropertyValue('--surface').trim();
    document.querySelectorAll('meta[name=theme-color]').forEach((meta) => meta.setAttribute('content', color));
  };

  apply();
  systemDark.addEventListener('change', apply);

  document.addEventListener('DOMContentLoaded', () => {
    apply(); // the meta tags exist now
    for (const radio of document.querySelectorAll('input[name=theme]')) {
      radio.checked = radio.value === choice;
      radio.addEventListener('change', () => {
        choice = radio.value;
        try {
          localStorage.setItem(key, choice);
        } catch (err) {
          // not remembered, but it still applies to this page
        }
        apply();
      });
    }
  });
})();
