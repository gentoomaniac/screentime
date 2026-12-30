// Keeps the grant form honest while it is being filled in: the end time follows the chosen span,
// and the warning that a counting unlock adds no time goes away when it is not counting. The
// server computes every end time; this only shows the one of the chosen span. The minute
// buttons of the Add minutes dialog fill in its field.
(() => {
  document.addEventListener('change', (event) => {
    const form = event.target.closest('[data-grant-form]');
    if (!form) {
      return;
    }
    const span = form.querySelector('input[name=span]:checked');
    form.querySelector('[data-end-text]').textContent = span.dataset.end;
    const usedUp = form.querySelector('[data-used-up]');
    if (usedUp) {
      usedUp.hidden = !form.querySelector('input[name=counts]').checked;
    }
  });

  document.addEventListener('click', (event) => {
    const preset = event.target.closest('[data-minutes]');
    if (!preset) {
      return;
    }
    const field = preset.closest('form').querySelector('input[name=minutes]');
    field.value = preset.dataset.minutes;
    field.focus();
  });
})();
