// The time picker: a Material 3 dialog in input mode, with an hour and a minute field (24 hours), a
// button each to step them, and the arrow keys. Every time field of the page ([data-time-field]:
// a text input and a button with data-pick-time) opens the one dialog (#time-picker). Typing a time
// straight into the text input still works; the dialog only fills it in. Needs clock.js.
(() => {
  const dialog = document.getElementById('time-picker');
  if (!dialog) {
    return;
  }
  const form = dialog.querySelector('form');
  const hourField = form.elements.hour;
  const minuteField = form.elements.minute;
  const errorText = dialog.querySelector('#time-picker-error');
  const endOfDayButton = dialog.querySelector('[data-end-of-day]');

  // The field being set and the button that opened the dialog, which gets the focus back.
  let target = null;

  // The message is announced (it is an alert) and the fields it is about are marked invalid.
  const setError = (message) => {
    errorText.textContent = message ?? '';
    errorText.hidden = message === null;
    for (const field of [hourField, minuteField]) {
      if (message === null) {
        field.removeAttribute('aria-invalid');
      } else {
        field.setAttribute('aria-invalid', 'true');
      }
    }
  };

  const show = (minutes) => {
    hourField.value = String(Math.floor(minutes / 60)).padStart(2, '0');
    minuteField.value = String(minutes % 60).padStart(2, '0');
    setError(null);
  };

  // What the two fields say, or null. A minute of one digit means 05.
  const read = () => Clock.parse(`${hourField.value}:${minuteField.value.padStart(2, '0')}`, target.endOfDay);

  const apply = (minutes) => {
    target.input.value = Clock.format(minutes);
    // So that whatever watches the field (the editor's summaries) hears about it as if it was typed.
    target.input.dispatchEvent(new Event('input', { bubbles: true }));
    target.input.dispatchEvent(new Event('change', { bubbles: true }));
    dialog.close();
  };

  const step = (part, delta) => {
    show(Clock.step(read() ?? 0, part, delta, target.endOfDay));
    (part === 'hour' ? hourField : minuteField).select();
  };

  document.addEventListener('click', (event) => {
    const opener = event.target.closest('[data-pick-time]');
    if (!opener) {
      return;
    }
    const wrap = opener.closest('[data-time-field]');
    target = {
      input: wrap.querySelector('input'),
      button: opener,
      endOfDay: wrap.hasAttribute('data-end-of-day'),
    };
    dialog.querySelector('#time-picker-for').textContent = wrap.dataset.label;
    endOfDayButton.hidden = !target.endOfDay;
    show(Clock.parse(target.input.value, target.endOfDay) ?? 0);
    dialog.showModal();
    hourField.select();
  });

  // Alt+ArrowDown on the text field opens the picker, as on a combo box.
  document.addEventListener('keydown', (event) => {
    const wrap = event.target.closest('[data-time-field]');
    if (wrap && event.altKey && event.key === 'ArrowDown') {
      event.preventDefault();
      wrap.querySelector('[data-pick-time]').click();
    }
  });

  dialog.addEventListener('click', (event) => {
    const stepper = event.target.closest('[data-step]');
    if (stepper) {
      step(stepper.dataset.step, Number(stepper.dataset.delta));
    } else if (event.target.closest('[data-end-of-day]')) {
      apply(24 * 60);
    }
  });

  dialog.addEventListener('keydown', (event) => {
    const part = { hour: 'hour', minute: 'minute' }[event.target.name];
    const delta = { ArrowUp: 1, ArrowDown: -1 }[event.key];
    if (part && delta) {
      event.preventDefault();
      step(part, delta);
    }
  });

  // The hour field is done when two digits are in it: on to the minutes.
  hourField.addEventListener('input', () => {
    hourField.value = hourField.value.replace(/\D/g, '');
    if (hourField.value.length === 2) {
      minuteField.select();
    }
  });
  minuteField.addEventListener('input', () => {
    minuteField.value = minuteField.value.replace(/\D/g, '');
  });

  form.addEventListener('submit', (event) => {
    event.preventDefault();
    const minutes = read();
    if (minutes === null) {
      setError(`Enter a time from 00:00 to ${target.endOfDay ? '24:00' : '23:59'}.`);
      hourField.select();
      return;
    }
    apply(minutes);
  });

  // 'close' does not bubble. However the dialog was closed, the focus goes back to its button.
  dialog.addEventListener('close', () => target.button.focus());
})();
