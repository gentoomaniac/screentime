// Opens and closes the page's modal dialogs. A button with data-opens="<id>" opens the <dialog> with
// that id; a button with data-closes inside it closes it. The browser does the rest of what a modal
// needs: it traps the focus, closes on Escape and makes the page behind it inert.
(() => {
  // Where the focus goes when a dialog closes. A button in a menu is gone by then, so it is the
  // menu's button instead.
  const focusAfter = new WeakMap();

  document.addEventListener('click', (event) => {
    const opener = event.target.closest('[data-opens]');
    if (opener) {
      const dialog = document.getElementById(opener.dataset.opens);
      const menu = opener.closest('[data-menu]');
      focusAfter.set(dialog, menu ? menu.querySelector('[aria-haspopup]') : opener);
      dialog.showModal();
      return;
    }
    const dialog = event.target.closest('dialog');
    // A click on the backdrop lands on the dialog element itself, not on something inside it.
    if (dialog && (event.target === dialog || event.target.closest('[data-closes]'))) {
      dialog.close();
    }
  });

  // 'close' does not bubble, so it is caught on the way down.
  document.addEventListener('close', (event) => {
    const target = focusAfter.get(event.target);
    if (target) {
      target.focus();
    }
  }, true);
})();
