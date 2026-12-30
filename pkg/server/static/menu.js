// The overflow menus: a button (aria-haspopup="menu") and a <menu role="menu"> next to it, inside an
// element with data-menu. The keyboard model is the menu button pattern: Enter, Space, ArrowDown
// or ArrowUp on the button opens it with the first or last item focused; ArrowUp, ArrowDown, Home
// and End move through the items; Escape closes it and gives the focus back to the button; Tab
// closes it and moves on; a click elsewhere closes it. There is no type-ahead.
(() => {
  const itemsOf = (wrap) => [...wrap.querySelectorAll('[role=menuitem]')];
  const buttonOf = (wrap) => wrap.querySelector('[aria-haspopup]');

  const setOpen = (wrap, open) => {
    wrap.querySelector('menu').classList.toggle('active', open);
    buttonOf(wrap).setAttribute('aria-expanded', String(open));
  };

  // The bottom navigation covers the lowest 4.5rem of a phone's screen.
  const bottomMargin = 80;

  const openMenu = (wrap, last) => {
    for (const other of document.querySelectorAll('[data-menu]')) {
      setOpen(other, other === wrap);
    }
    // It opens downwards, or upwards if it would not fit below the button but fits above.
    const menu = wrap.querySelector('menu');
    menu.classList.remove('flip');
    const room = menu.getBoundingClientRect();
    const fitsBelow = room.bottom <= window.innerHeight - bottomMargin;
    menu.classList.toggle('flip', !fitsBelow && buttonOf(wrap).getBoundingClientRect().top >= room.height);
    const items = itemsOf(wrap);
    items[last ? items.length - 1 : 0].focus();
  };

  const closeMenu = (wrap, restoreFocus) => {
    setOpen(wrap, false);
    if (restoreFocus) {
      buttonOf(wrap).focus();
    }
  };

  document.addEventListener('click', (event) => {
    const wrap = event.target.closest('[data-menu]');
    for (const other of document.querySelectorAll('[data-menu]')) {
      if (other !== wrap) {
        closeMenu(other, false);
      }
    }
    if (!wrap) {
      return;
    }
    if (event.target.closest('[aria-haspopup]')) {
      if (wrap.querySelector('menu').classList.contains('active')) {
        closeMenu(wrap, false);
      } else {
        openMenu(wrap, false);
      }
    } else if (event.target.closest('[role=menuitem]')) {
      // What the item opens (a dialog) takes the focus back to the button when it closes.
      closeMenu(wrap, false);
    }
  });

  document.addEventListener('keydown', (event) => {
    const wrap = event.target.closest('[data-menu]');
    if (!wrap) {
      return;
    }
    if (event.target.closest('[aria-haspopup]')) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        openMenu(wrap, event.key === 'ArrowUp');
      }
      return;
    }
    const items = itemsOf(wrap);
    const at = items.indexOf(document.activeElement);
    const moves = {
      ArrowDown: (at + 1) % items.length,
      ArrowUp: (at - 1 + items.length) % items.length,
      Home: 0,
      End: items.length - 1,
    };
    if (event.key in moves) {
      event.preventDefault();
      items[moves[event.key]].focus();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      closeMenu(wrap, true);
    } else if (event.key === 'Tab') {
      // Not prevented: the focus goes to the button first, so Tab then leaves it for what follows.
      closeMenu(wrap, true);
    } else if (event.key === ' ' && event.target.tagName === 'A') {
      event.preventDefault();
      event.target.click(); // a link is activated by Enter only; menu items by Space as well
    }
  });
})();
