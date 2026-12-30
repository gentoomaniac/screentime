// The weekly rules editor of the Rules tab. A row of day summaries (Mon 2 h ...) opens one day at a
// time; a day has its budget, All day or Selected windows, and rows of allowed and blocked windows
// with Add and Remove. "Copy Monday to..." changes the draft of other days; Save posts the whole
// week. The fields are the form's own, so the page posts as it is; this only shows them one day at a
// time and keeps the summaries and the unsaved-changes warning up to date. Needs rules-model.js.
(() => {
  const form = document.querySelector('[data-rules-form]');
  if (!form) {
    return;
  }
  const days = [...form.querySelectorAll('[data-day]')];
  const summaries = form.querySelector('[data-day-summaries]');
  const status = form.querySelector('[data-draft-status]');
  const resetDraft = form.querySelector('[data-reset-draft]');
  const copyDialog = document.getElementById('copy-day');
  const kinds = ['allowed', 'denied'];

  const rowsOf = (day, kind) => [...day.querySelectorAll(`[data-windows=${kind}] [data-window]`)];

  const readDay = (day) => {
    const readRows = (kind) => rowsOf(day, kind).map((row) => {
      const [start, end] = row.querySelectorAll('input');
      return { start: start.value, end: end.value };
    });
    return {
      budget: day.querySelector('input[name^=budget-]').value,
      mode: day.querySelector('input[name^=allowed-mode-]:checked')?.value ?? 'all',
      allowed: readRows('allowed'),
      denied: readRows('denied'),
    };
  };

  const addRow = (day, kind, window = { start: '', end: '' }) => {
    const row = day.querySelector(`template[data-new-window=${kind}]`).content.firstElementChild.cloneNode(true);
    const [start, end] = row.querySelectorAll('input');
    start.value = window.start;
    end.value = window.end;
    day.querySelector(`[data-windows=${kind}]`).append(row);
    return row;
  };

  // Under All day the allowed windows are out of sight, and disabled: a disabled field is not
  // posted and not validated, so a leftover row cannot block Save.
  const showWindows = (day) => {
    const allDay = readDay(day).mode === 'all';
    const windows = day.querySelector('[data-allowed-windows]');
    windows.hidden = allDay;
    for (const field of windows.querySelectorAll('input')) {
      field.disabled = allDay;
    }
  };

  const writeDay = (day, model) => {
    day.querySelector('input[name^=budget-]').value = model.budget;
    day.querySelector(`input[name^=allowed-mode-][value=${model.mode}]`).checked = true;
    for (const kind of kinds) {
      for (const row of rowsOf(day, kind)) {
        row.remove();
      }
      for (const window of model[kind]) {
        addRow(day, kind, window);
      }
    }
    showWindows(day);
  };

  // ---- Which day is open, and the summaries ----

  const summaryOf = (day) => summaries.children[days.indexOf(day)];

  const openDay = (open) => {
    for (const day of days) {
      day.hidden = day !== open;
      summaryOf(day).setAttribute('aria-expanded', String(day === open));
    }
  };

  const refreshSummary = (day) => {
    const summary = RulesModel.summarize(readDay(day));
    const button = summaryOf(day);
    button.querySelector('[data-summary-budget]').textContent = summary.budget;
    button.querySelector('[data-summary-hint]').textContent = summary.hint;
    const blocked = button.querySelector('[data-summary-blocked]');
    blocked.textContent = summary.blocked > 0 ? `⊘ ${summary.blocked}` : '';
    button.setAttribute('aria-label', `${day.dataset.dayName}, ${summary.spoken}`);
  };

  const buildSummary = (day) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'day-summary';
    button.setAttribute('aria-controls', day.id);
    button.classList.toggle('problem', day.hasAttribute('data-problem'));
    for (const [text, attribute] of [[day.dataset.dayName.slice(0, 3), 'data-summary-name'], ['', 'data-summary-budget'], ['', 'data-summary-hint'], ['', 'data-summary-blocked']]) {
      const part = document.createElement('span');
      part.setAttribute(attribute, '');
      part.textContent = text;
      button.append(part);
    }
    return button;
  };

  for (const day of days) {
    summaries.append(buildSummary(day));
    refreshSummary(day);
    showWindows(day);
  }
  summaries.hidden = false;
  openDay(days.find((day) => day.hasAttribute('data-problem')) ?? days[0]);

  summaries.addEventListener('click', (event) => {
    const button = event.target.closest('button');
    if (button) {
      openDay(days[[...summaries.children].indexOf(button)]);
    }
  });

  // ---- Windows: the mode, Add and Remove ----

  form.addEventListener('change', (event) => {
    const day = event.target.closest('[data-day]');
    if (day && event.target.name.startsWith('allowed-mode-')) {
      showWindows(day);
      // Selected windows needs one: the first row is there to be filled in.
      if (event.target.value === 'selected' && rowsOf(day, 'allowed').length === 0) {
        addRow(day, 'allowed').querySelector('input').focus();
      }
    }
  });

  form.addEventListener('click', (event) => {
    const day = event.target.closest('[data-day]');
    const add = event.target.closest('[data-add-window]');
    const remove = event.target.closest('[data-remove-window]');
    if (add) {
      const kind = add.dataset.addWindow;
      if (kind === 'allowed') {
        day.querySelector('input[name^=allowed-mode-][value=selected]').checked = true;
        showWindows(day);
      }
      addRow(day, kind).querySelector('input').focus();
    } else if (remove) {
      const list = remove.closest('[data-windows]');
      const row = remove.closest('[data-window]');
      const next = row.nextElementSibling?.querySelector('input') ?? row.previousElementSibling?.querySelector('input');
      row.remove();
      // Without a window left, Selected windows would allow nothing: back to All day.
      if (list.dataset.windows === 'allowed' && rowsOf(day, 'allowed').length === 0) {
        day.querySelector('input[name^=allowed-mode-][value=all]').checked = true;
        showWindows(day);
      }
      (next ?? day.querySelector(`[data-add-window=${list.dataset.windows}]`)).focus();
    }
    if (add || remove) {
      refreshSummary(day);
      refreshDraft();
    }
  });

  // ---- Copy day to ... ----

  let copySource = null;

  form.addEventListener('click', (event) => {
    const copy = event.target.closest('[data-copy-day]');
    if (!copy) {
      return;
    }
    copySource = copy.closest('[data-day]');
    const name = copySource.dataset.dayName;
    copyDialog.querySelector('[data-copy-title]').textContent = `Copy ${name} to…`;
    for (const box of copyDialog.querySelectorAll('input[name=target]')) {
      box.checked = false;
      box.closest('label').hidden = box.value === copySource.dataset.day;
    }
    for (const box of copyDialog.querySelectorAll('input[name=what]')) {
      box.checked = true;
    }
    copyDialog.querySelector('[data-copy-error]').hidden = true;
    copyDialog.addEventListener('close', () => copy.focus(), { once: true });
    copyDialog.showModal();
  });

  copyDialog.querySelector('form').addEventListener('submit', (event) => {
    event.preventDefault();
    const targets = [...copyDialog.querySelectorAll('input[name=target]:checked')].map((box) => days[Number(box.dataset.position)]);
    const what = { budget: copyDialog.querySelector('input[name=what][value=budget]').checked, windows: copyDialog.querySelector('input[name=what][value=windows]').checked };
    const error = copyDialog.querySelector('[data-copy-error]');
    if (targets.length === 0 || (!what.budget && !what.windows)) {
      error.textContent = targets.length === 0 ? 'Choose at least one day to copy to.' : 'Choose what to copy.';
      error.hidden = false;
      return;
    }
    const source = readDay(copySource);
    for (const target of targets) {
      writeDay(target, RulesModel.copyDay(source, readDay(target), what));
      refreshSummary(target);
    }
    copyDialog.close();
    const names = targets.map((target) => target.dataset.dayName).join(', ');
    announce(`Copied ${copySource.dataset.dayName} to ${names}. Not saved yet.`);
    refreshDraft();
  });

  // ---- The draft: unsaved changes ----

  const serialize = () => new URLSearchParams(new FormData(form)).toString();
  // A form the server refused comes back with what was typed, and that is not saved either.
  const saved = form.hasAttribute('data-unsaved') ? null : serialize();
  let submitting = false;

  const announce = (text) => {
    status.textContent = text;
  };

  const refreshDraft = () => {
    resetDraft.hidden = serialize() === saved;
  };

  // Typing, picking a time and choosing a mode all fire input.
  form.addEventListener('input', (event) => {
    const day = event.target.closest('[data-day]');
    if (day) {
      refreshSummary(day);
    }
    if (event.target.id === 'reset' && event.target.validity.valid) {
      form.querySelector('[data-reset-text]').textContent = event.target.value;
    }
    refreshDraft();
  });

  // The browser refuses to submit a form with a bad field and focuses it, which it cannot do in a
  // day that is not shown. 'invalid' does not bubble, so it is caught on the way down; the first
  // bad field's day is opened before the browser looks for the field to focus.
  form.addEventListener('invalid', (event) => {
    const day = event.target.closest('[data-day]');
    // Only the first: a later one in another day must not close it again.
    if (day?.hidden && !days.some((other) => !other.hidden && other.querySelector(':invalid'))) {
      openDay(day);
    }
  }, true);
  form.addEventListener('submit', () => {
    submitting = true;
  });

  // Coming back to the page from the history, a submit that left it is long over.
  window.addEventListener('pageshow', () => {
    submitting = false;
  });

  // Reset draft goes back to the saved rules: the page is loaded again.
  resetDraft.addEventListener('click', () => {
    submitting = true;
    window.location.assign(form.dataset.savedUrl);
  });

  window.addEventListener('beforeunload', (event) => {
    if (!submitting && serialize() !== saved) {
      event.preventDefault();
    }
  });
  refreshDraft();
})();
