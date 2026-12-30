// Shows the snackbar that says what the last action did, for a few seconds. The server puts the
// message into the page; it is written again here so that screen readers announce it.
(() => {
  const snackbar = document.getElementById('snackbar');
  if (!snackbar) {
    return;
  }
  const message = snackbar.textContent;
  snackbar.textContent = '';
  setTimeout(() => {
    snackbar.textContent = message;
    snackbar.classList.add('active');
  }, 100);
  const hide = () => snackbar.classList.remove('active');
  snackbar.addEventListener('click', hide);
  setTimeout(hide, 7000);
})();
