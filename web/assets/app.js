// cardo-flash UI enhancement. The screens are server-rendered static HTML; this script only
// enhances them, and every page works without it. No build step: plain JavaScript.
(function () {
  'use strict';

  var toastEl = null;
  function toast(msg) {
    toastEl = document.getElementById('toast');
    if (!toastEl) return;
    toastEl.textContent = msg;
    toastEl.hidden = false;
    clearTimeout(toastEl._h);
    toastEl._h = setTimeout(function () { toastEl.hidden = true; }, 2200);
  }

  // Theme toggle (light/dark, remembered).
  var root = document.documentElement;
  function setTheme(t) {
    root.dataset.theme = t;
    var b = document.getElementById('themeToggle');
    if (b) {
      b.setAttribute('aria-pressed', t === 'dark' ? 'true' : 'false');
      b.setAttribute('aria-label', t === 'dark' ? 'Switch to light theme' : 'Switch to dark theme');
    }
    try { localStorage.setItem('cardo-theme', t); } catch (e) {}
  }
  var toggle = document.getElementById('themeToggle');
  if (toggle) {
    toggle.addEventListener('click', function () {
      setTheme(root.dataset.theme === 'dark' ? 'light' : 'dark');
    });
    setTheme(root.dataset.theme === 'dark' ? 'dark' : 'light');
  }

  // The drawer: a measure drill-down, an insight or the collector health opens beside the page
  // (Datadog-style) instead of replacing it. It shows the target page's own content, keeps its
  // address in the URL (#drawer=…) so a reload or a shared link reopens it, and closes on Esc.
  var drawer = document.getElementById('drawer');
  var drawerBody = document.getElementById('drawerBody');
  var scrim = document.getElementById('drawerScrim');
  var lastFocus = null;
  function closeDrawer() {
    if (!drawer || drawer.hidden) return;
    drawer.hidden = true;
    if (scrim) scrim.hidden = true;
    if (location.hash.indexOf('#drawer=') === 0) history.replaceState(null, '', location.pathname + location.search);
    if (lastFocus) lastFocus.focus();
  }
  // sameOrigin is true only for a path on this server. "//host/x" starts with a slash too, and
  // fetching it would put another site's markup into this page.
  function sameOrigin(url) {
    try { return new URL(url, location.href).origin === location.origin; } catch (e) { return false; }
  }
  function openDrawer(url, select) {
    if (!sameOrigin(url)) return;
    if (!drawer) { location.href = url; return; }
    lastFocus = document.activeElement;
    var target = url;
    // Keep the week the page shows, unless the link names its own.
    var wk = new URLSearchParams(location.search).get('week');
    if (wk && target.indexOf('week=') < 0) target += (target.indexOf('?') < 0 ? '?' : '&') + 'week=' + encodeURIComponent(wk);
    fetch(target, { credentials: 'same-origin', redirect: 'error' })
      .then(function (r) { if (!r.ok) throw new Error(r.status); return r.text(); })
      .then(function (html) {
        var doc = new DOMParser().parseFromString(html, 'text/html');
        var node = doc.querySelector(select || 'main section.view');
        if (!node) throw new Error('empty');
        node.hidden = false;
        node.querySelectorAll('[data-drawer-hide]').forEach(function (el) { el.remove(); });
        drawerBody.innerHTML = '';
        drawerBody.appendChild(document.importNode(node, true));
        var title = (doc.title || '').replace(/^cardo-flash — /, '');
        document.getElementById('drawerTitle').textContent = select ? 'Collector health' : (title || 'Details');
        var full = document.getElementById('drawerFull');
        full.href = target;
        full.hidden = !!select;
        drawer.hidden = false;
        if (scrim) scrim.hidden = false;
        drawerBody.scrollTop = 0;
        history.replaceState(null, '', location.pathname + location.search + '#drawer=' + encodeURIComponent(select ? target + '|' + select : target));
        document.getElementById('drawerClose').focus();
      })
      .catch(function () { location.href = target; });
  }
  document.addEventListener('click', function (e) {
    if (e.target.closest('#drawerClose') || e.target === scrim) { closeDrawer(); return; }
    var d = e.target.closest('[data-drawer]');
    if (d && !e.metaKey && !e.ctrlKey) {
      e.preventDefault();
      e.stopPropagation();
      openDrawer(d.getAttribute('data-drawer'), d.getAttribute('data-drawer-select'));
    }
  }, true);
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') { closeDrawer(); return; }
    var d = e.target.closest && e.target.closest('[role=button][data-drawer]');
    if (d && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); d.click(); }
  });
  if (location.hash.indexOf('#drawer=') === 0) {
    var spec = decodeURIComponent(location.hash.slice(8)).split('|');
    if (spec[0].charAt(0) === '/' && sameOrigin(spec[0])) openDrawer(spec[0], spec[1]);
  }

  var demoToggle = document.getElementById('demoToggle');
  if (demoToggle) demoToggle.addEventListener('change', function () {
    location.href = '/demo?on=' + encodeURIComponent(demoToggle.value) + '&back=' + encodeURIComponent(location.pathname);
  });

  // ← and → step through weeks, unless the focus is in a field.
  document.addEventListener('keydown', function (e) {
    if (e.altKey || e.ctrlKey || e.metaKey || /^(INPUT|TEXTAREA|SELECT)$/.test((e.target || {}).tagName || '')) return;
    if (drawer && !drawer.hidden) return;
    var dir = e.key === 'ArrowLeft' ? 0 : e.key === 'ArrowRight' ? 1 : -1;
    if (dir < 0) return;
    var btns = document.querySelectorAll('.weeknav [data-week-nav]');
    var b = btns[dir];
    if (b && !b.disabled && b.dataset.weekNav) location.href = b.dataset.weekNav;
  });

  // Navigation buttons carry their target in data-nav / data-week-nav.
  document.addEventListener('click', function (e) {
    var row = e.target.closest('.table tbody tr');
    if (row && !e.target.closest('a,button,input,select,textarea')) {
      var link = row.querySelector('a.rowlink');
      if (link) { location.href = link.href; return; }
    }
    var nav = e.target.closest('[data-nav]');
    if (nav) { location.href = nav.dataset.nav; return; }
    var wk = e.target.closest('[data-week-nav]');
    if (wk && wk.dataset.weekNav) { location.href = wk.dataset.weekNav; return; }
    var act = e.target.closest('[data-action]');
    if (!act) return;
    var a = act.dataset.action;
    if (a === 'copy-enroll') {
      var text = act.dataset.copyText || '';
      if (navigator.clipboard) navigator.clipboard.writeText(text);
      toast('Enroll command copied');
    }
    if (a === 'uninstall') toast('cardo-flash service uninstall --data-dir /var/lib/cardo-flash');
    if (a === 'copy') {
      var t = act.dataset.copyText || '';
      if (navigator.clipboard) navigator.clipboard.writeText(t);
      toast('Copied');
    }
  });

  // Overview customize: the layout (which widgets, in what order, at what size) is one JSON list
  // saved on the server (POST /api/settings/overview, admin token), the same for every admin
  // browser. The panel edits a copy; the page shows removals live and redraws after a save.
  function customizer() {
    var panel = document.getElementById('customize');
    var open = document.getElementById('customizeOpen');
    if (!panel || !open) return;
    var view = document.getElementById('view-overview');
    var list = document.getElementById('custList');
    var status = document.getElementById('custStatus');
    var cards = Array.prototype.slice.call(panel.querySelectorAll('.g-card'));
    var reg = {};
    cards.forEach(function (c) {
      reg[c.dataset.gid] = { title: c.dataset.title, icon: c.dataset.icon, sizes: (c.dataset.sizes || '').split(',') };
    });
    function parse(s) { try { var v = JSON.parse(s || '[]'); return Array.isArray(v) ? v : []; } catch (e) { return []; } }
    var saved = parse(panel.dataset.layout);
    var defaults = parse(panel.dataset.default);
    var sponsor = parse(panel.dataset.sponsor || '[]');
    var layout = [];
    var added = {};

    function copy(a) { return a.map(function (x) { return { id: x.id, size: x.size }; }); }
    function say(text, bad) { status.textContent = text || ''; status.classList.toggle('bad', !!bad); }
    function esc(s) { return String(s).replace(/[&<>"']/g, function (c) { return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]; }); }
    function btn(cls, act, label, icon, disabled) {
      return '<button class="' + cls + '" type="button" data-cust="' + act + '" aria-label="' + label + '" title="' + label + '"' + (disabled ? ' disabled' : '') + '>' + icon + '</button>';
    }
    var UP = '<svg class="ico ico-sm" aria-hidden="true"><use href="#i-arrow-up"/></svg>';
    var DOWN = '<svg class="ico ico-sm" aria-hidden="true"><use href="#i-arrow-down"/></svg>';
    var DEL = '<svg width="12" height="12" viewBox="0 0 14 14" aria-hidden="true"><path d="M2 2l10 10M12 2L2 12" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>';

    function draw() {
      list.innerHTML = layout.map(function (it, i) {
        var r = reg[it.id] || { title: it.id, icon: 'i-grid', sizes: [it.size] };
        var seg = ['S', 'M', 'L'].map(function (s) {
          var ok = r.sizes.indexOf(s) >= 0;
          return '<button type="button" data-cust="size" data-size="' + s + '" aria-pressed="' + (it.size === s) + '"' + (ok ? '' : ' disabled') + ' title="' + (ok ? 'Size ' + s : 'Not available at ' + s) + '">' + s + '</button>';
        }).join('');
        return '<li data-i="' + i + '"' + (added[it.id] ? ' class="is-new"' : '') + '><svg class="ico ico-sm" aria-hidden="true"><use href="#' + esc(r.icon) + '"/></svg><b>' + esc(r.title) + '</b>' +
          '<span class="seg" role="group" aria-label="Size of ' + esc(r.title) + '">' + seg + '</span>' +
          btn('icon-btn', 'up', 'Move ' + esc(r.title) + ' up', UP, i === 0) +
          btn('icon-btn', 'down', 'Move ' + esc(r.title) + ' down', DOWN, i === layout.length - 1) +
          btn('icon-btn', 'remove', 'Remove ' + esc(r.title), DEL, false) + '</li>';
      }).join('') || '<li><b>No widgets. Add one below, or reset to the default.</b></li>';
      var on = {};
      layout.forEach(function (it) { on[it.id] = true; });
      cards.forEach(function (c) { c.hidden = !!on[c.dataset.gid]; });
      view.querySelectorAll('[data-w]').forEach(function (el) { el.classList.toggle('w-out', !on[el.dataset.w]); });
    }
    function show() {
      layout = copy(saved);
      added = {};
      say('');
      draw();
      panel.hidden = false;
      view.classList.add('customizing');
      open.setAttribute('aria-expanded', 'true');
      var first = panel.querySelector('[data-cust="close"]');
      if (first) first.focus();
    }
    function hide() {
      panel.hidden = true;
      view.classList.remove('customizing');
      view.querySelectorAll('.w-out').forEach(function (el) { el.classList.remove('w-out'); });
      open.setAttribute('aria-expanded', 'false');
      open.focus();
    }
    function save() {
      say('Saving…');
      fetch('/api/settings/overview', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ overview_layout: JSON.stringify(layout) })
      }).then(function (r) {
        if (!r.ok) return r.text().then(function (t) { throw new Error(t || r.status); });
        say('Saved');
        location.reload();
      }).catch(function (e) { say('Not saved: ' + String(e.message || e).trim(), true); });
    }

    open.addEventListener('click', function () { if (panel.hidden) show(); else hide(); });
    panel.addEventListener('click', function (e) {
      var b = e.target.closest('[data-cust]');
      if (!b || b.disabled) return;
      var a = b.dataset.cust;
      var li = b.closest('li[data-i]');
      var i = li ? +li.dataset.i : -1;
      if (a === 'close') { hide(); return; }
      if (a === 'save') { save(); return; }
      if (a === 'sponsor') { layout = copy(sponsor); added = {}; say('Sponsor layout — save to keep it'); draw(); return; }
      if (a === 'reset') { layout = copy(defaults); added = {}; say('Default layout — save to keep it'); draw(); return; }
      if (a === 'add') {
        var id = b.closest('.g-card').dataset.gid;
        var sizes = reg[id].sizes;
        layout.push({ id: id, size: sizes.indexOf('M') >= 0 ? 'M' : sizes[sizes.length - 1] });
        added[id] = true;
        say(reg[id].title + ' added at the end');
        draw();
        return;
      }
      if (i < 0) return;
      if (a === 'size') layout[i].size = b.dataset.size;
      if (a === 'remove') layout.splice(i, 1);
      if (a === 'up' && i > 0) layout.splice(i - 1, 0, layout.splice(i, 1)[0]);
      if (a === 'down' && i < layout.length - 1) layout.splice(i + 1, 0, layout.splice(i, 1)[0]);
      draw();
      var again = list.querySelector('li[data-i="' + (a === 'up' ? i - 1 : a === 'down' ? i + 1 : i) + '"] [data-cust="' + a + '"]');
      if (again && !again.disabled) again.focus();
    });
    // While customizing, a widget on the page selects its row instead of navigating.
    window.addEventListener('click', function (e) {
      if (!view.classList.contains('customizing')) return;
      var w = e.target.closest('#view-overview [data-w]');
      if (!w) return;
      e.preventDefault();
      e.stopPropagation();
      for (var k = 0; k < layout.length; k++) {
        if (layout[k].id === w.dataset.w) {
          var row = list.querySelector('li[data-i="' + k + '"]');
          if (row) { row.scrollIntoView({ block: 'nearest' }); var s = row.querySelector('.seg button[aria-pressed="true"]'); if (s) s.focus(); }
        }
      }
    }, true);
    document.addEventListener('keydown', function (e) { if (e.key === 'Escape' && !panel.hidden) hide(); });
  }
  customizer();

  // /me: the token lives in the URL fragment and never reaches the server's access logs. It is
  // sent to /api/me as an Authorization bearer; the shell carries no data.
  function meLoader() {
    var status = document.getElementById('meStatus');
    if (!status) return; // not the /me page
    function noLink(text) {
      status.textContent = text;
      status.hidden = false;
      var grid = document.getElementById('meGrid');
      if (grid) grid.hidden = true;
    }
    var m = /(?:^|[#&])t=([^&]+)/.exec(location.hash || '');
    if (!m) {
      noLink('This page needs your personal link (it ends in #t=…). Ask the server owner for one.');
      return;
    }
    var token = decodeURIComponent(m[1]);
    fetch('/api/me', { headers: { 'Authorization': 'Bearer ' + token } })
      .then(function (r) {
        if (!r.ok) throw new Error('link not valid');
        return r.json();
      })
      .then(function (d) {
        if (d.code) {
          var c = document.getElementById('meCode');
          if (c) c.textContent = d.code;
        }
        (d.metrics || []).forEach(function (mt) {
          var cell = document.querySelector('[data-me-key="' + mt.key + '"]');
          if (!cell) return;
          cell.querySelector('b').textContent = mt.value;
          cell.querySelector('em').textContent = mt.note;
        });
        // The switch over the person's own lines comes drawn from the server's template.
        var trends = document.getElementById('meTrendsBox');
        if (trends && d.trends_html) { trends.innerHTML = d.trends_html; if (window.cfFitCharts) window.cfFitCharts(); }
        var opens = document.getElementById('meOpens');
        if (opens && d.opens) {
          opens.textContent = '';
          d.opens.forEach(function (o) {
            var row = document.createElement('div');
            row.className = 'change-row';
            var when = document.createElement('span');
            when.textContent = o.at;
            var who = document.createElement('b');
            who.textContent = o.role;
            row.appendChild(when);
            row.appendChild(who);
            opens.appendChild(row);
          });
        }
        if (d.suggestion) {
          var box = document.getElementById('meSuggest');
          var txt = document.getElementById('meSuggestText');
          if (box && txt) { txt.innerHTML = d.suggestion; box.hidden = false; }
        }
      })
      .catch(function () {
        noLink('This link is not valid any more: it was revoked or mistyped. Ask the server owner for a new one.');
      });
  }
  meLoader();

  // Every .field label names its one control for assistive tech; a placeholder-only input gets
  // its placeholder as its name.
  var fid = 0;
  document.querySelectorAll('.field').forEach(function (f) {
    var label = f.querySelector(':scope > label');
    var ctl = f.querySelectorAll('input:not([type=radio]):not([type=checkbox]):not([type=hidden]),textarea,select');
    if (!label || label.htmlFor || ctl.length !== 1) return;
    if (!ctl[0].id) ctl[0].id = 'f-' + (++fid);
    label.htmlFor = ctl[0].id;
  });
  document.querySelectorAll('input[placeholder],textarea[placeholder]').forEach(function (el) {
    if (!el.labels || el.labels.length === 0) {
      if (!el.getAttribute('aria-label')) el.setAttribute('aria-label', el.getAttribute('placeholder'));
    }
  });
  // Charts. One tooltip for every chart. A chart over weeks carries its values in data-chart
  // (web/charts_hover.go): the pointer, or the arrow keys once the chart has focus, picks the
  // nearest week; a hairline marks it, a dot rides each line there, and the tooltip lists every
  // series at that week, value first. A mark that stands alone (a bar, a cell, a person's dot)
  // keeps its value in a <title>; on first hover it becomes the same tooltip, so the browser's
  // slow native one never doubles it. Names are set with textContent: they are data.
  var SVGNS = 'http://www.w3.org/2000/svg';
  var tip = null;
  function tipEl() {
    if (!tip) {
      tip = document.createElement('div');
      tip.className = 'chart-tip';
      tip.setAttribute('role', 'status');
      tip.hidden = true;
      document.body.appendChild(tip);
    }
    return tip;
  }
  function placeTip(cx, cy) {
    var t = tipEl(), pad = 14, r = t.getBoundingClientRect();
    var x = cx + pad, y = cy - r.height - pad;
    if (x + r.width > window.innerWidth - 8) x = cx - r.width - pad;
    if (y < 8) y = cy + pad;
    t.style.left = Math.max(8, x) + 'px';
    t.style.top = y + 'px';
  }
  function hideTip() { if (tip) tip.hidden = true; }
  function chartData(svg) {
    if (svg._cd === undefined) {
      try { svg._cd = JSON.parse(svg.getAttribute('data-chart')); } catch (e) { svg._cd = null; }
    }
    return svg._cd;
  }
  function hoverLayer(svg) {
    var g = svg.querySelector(':scope > g.hover-layer');
    if (!g) {
      g = document.createElementNS(SVGNS, 'g');
      g.setAttribute('class', 'hover-layer');
      var ln = document.createElementNS(SVGNS, 'line');
      ln.setAttribute('class', 'hover-x');
      g.appendChild(ln);
      svg.appendChild(g);
    }
    return g;
  }
  function showWeek(svg, i, cx, cy) {
    var d = chartData(svg);
    if (!d || !d.x || !d.x.length) return;
    i = Math.max(0, Math.min(d.x.length - 1, i));
    svg._ci = i;
    var g = hoverLayer(svg), ln = g.firstChild, x = d.x[i];
    ln.setAttribute('x1', x); ln.setAttribute('x2', x);
    ln.setAttribute('y1', d.t); ln.setAttribute('y2', d.b);
    g.querySelectorAll('circle').forEach(function (c) { c.remove(); });
    var t = tipEl();
    t.textContent = '';
    var head = document.createElement('div');
    head.className = 'ct-head';
    head.textContent = d.l[i] || '';
    t.appendChild(head);
    (d.m || []).forEach(function (mk) {
      if (mk.i !== i) return;
      var ev = document.createElement('div');
      ev.className = 'ct-ev' + (mk.k === 'first' ? ' k-first' : '');
      ev.textContent = mk.l;
      t.appendChild(ev);
    });
    var rows = d.s.slice();
    if (rows.every(function (s) { return s.y; })) {
      rows.sort(function (a, b) { var ya = a.y[i], yb = b.y[i]; return (ya == null ? 1e9 : ya) - (yb == null ? 1e9 : yb); });
    }
    rows.forEach(function (s) {
      var v = s.v[i];
      if (v === undefined || v === '') return;
      if (s.y && s.y[i] != null) {
        var c = document.createElementNS(SVGNS, 'circle');
        c.setAttribute('class', 'hover-dot');
        c.setAttribute('cx', x); c.setAttribute('cy', s.y[i]); c.setAttribute('r', 4.5);
        c.style.setProperty('--s', s.c);
        g.appendChild(c);
      }
      var row = document.createElement('div');
      row.className = 'ct-row';
      var key = document.createElement('i');
      key.style.background = s.c;
      var b = document.createElement('b');
      b.textContent = v;
      row.appendChild(key);
      row.appendChild(b);
      if (s.n) {
        var n = document.createElement('span');
        n.textContent = s.n;
        row.appendChild(n);
      }
      t.appendChild(row);
    });
    g.style.display = '';
    t.hidden = false;
    if (cx == null) {
      // Keyboard: anchor the tooltip on the week's hairline.
      var m = svg.getScreenCTM(), p = svg.createSVGPoint();
      p.x = x; p.y = d.t;
      var q = m ? p.matrixTransform(m) : { x: 0, y: 0 };
      cx = q.x; cy = q.y + 40;
    }
    placeTip(cx, cy);
  }
  function clearWeek(svg) {
    var g = svg && svg.querySelector(':scope > g.hover-layer');
    if (g) g.style.display = 'none';
    hideTip();
  }
  function nearest(svg, ev) {
    var d = chartData(svg), m = svg.getScreenCTM();
    if (!d || !m) return -1;
    var p = svg.createSVGPoint();
    p.x = ev.clientX; p.y = ev.clientY;
    var x = p.matrixTransform(m.inverse()).x, best = 0;
    for (var k = 1; k < d.x.length; k++) {
      if (Math.abs(d.x[k] - x) < Math.abs(d.x[best] - x)) best = k;
    }
    return best;
  }
  var hot = null;
  function markOf(el) {
    while (el && el.nodeName !== 'svg') {
      var t = el.querySelector && el.querySelector(':scope > title');
      if (t) {
        el.setAttribute('data-tip', t.textContent);
        if (!el.getAttribute('aria-label')) el.setAttribute('aria-label', t.textContent);
        t.remove();
      }
      if (el.hasAttribute && el.hasAttribute('data-tip')) return el;
      el = el.parentNode;
    }
    return null;
  }
  document.addEventListener('pointermove', function (ev) {
    var svg = ev.target.closest ? ev.target.closest('svg.chart') : null;
    if (svg && svg.hasAttribute('data-chart')) {
      showWeek(svg, nearest(svg, ev), ev.clientX, ev.clientY);
      return;
    }
    var mk = svg ? markOf(ev.target) : null;
    if (mk !== hot) {
      if (hot) hot.classList.remove('hot');
      hot = mk;
      if (hot) hot.classList.add('hot');
    }
    if (mk) {
      var t = tipEl();
      t.textContent = '';
      var row = document.createElement('div');
      row.className = 'ct-row ct-mark';
      row.textContent = mk.getAttribute('data-tip');
      t.appendChild(row);
      t.hidden = false;
      placeTip(ev.clientX, ev.clientY);
    } else if (!svg || !svg.hasAttribute('data-chart')) {
      hideTip();
    }
  }, { passive: true });
  document.addEventListener('pointerout', function (ev) {
    var svg = ev.target.closest ? ev.target.closest('svg.chart') : null;
    if (!svg || (ev.relatedTarget && svg.contains(ev.relatedTarget))) return;
    if (hot) { hot.classList.remove('hot'); hot = null; }
    if (svg.hasAttribute('data-chart') && document.activeElement === svg) return;
    clearWeek(svg);
  });
  document.addEventListener('focusin', function (ev) {
    var svg = ev.target;
    if (svg && svg.matches && svg.matches('svg.chart[data-chart]')) {
      var d = chartData(svg);
      showWeek(svg, svg._ci != null ? svg._ci : (d ? d.x.length - 1 : 0));
    }
  });
  document.addEventListener('focusout', function (ev) {
    if (ev.target && ev.target.matches && ev.target.matches('svg.chart[data-chart]')) clearWeek(ev.target);
  });
  document.addEventListener('keydown', function (ev) {
    var svg = document.activeElement;
    if (!svg || !svg.matches || !svg.matches('svg.chart[data-chart]')) return;
    var d = chartData(svg), i = svg._ci != null ? svg._ci : 0;
    if (!d) return;
    var to = { ArrowLeft: i - 1, ArrowRight: i + 1, Home: 0, End: d.x.length - 1 }[ev.key];
    if (ev.key === 'Escape') { clearWeek(svg); svg.blur(); return; }
    if (to === undefined) return;
    // The arrows move the week inside the chart; the page's own arrow shortcut must not see them.
    ev.preventDefault();
    ev.stopPropagation();
    showWeek(svg, to);
  }, true);
  window.addEventListener('scroll', hideTip, { passive: true });
  // Chart text is set in screen pixels, not drawing units: a chart drawn 760 wide shown 1,100
  // wide would otherwise blow its 12px labels up to 17. --k is the drawing's units per pixel.
  function fitCharts() {
    document.querySelectorAll('svg.chart').forEach(function (svg) {
      var vb = svg.viewBox && svg.viewBox.baseVal, w = svg.getBoundingClientRect().width;
      if (!vb || !vb.width || !w) return;
      svg.style.setProperty('--k', Math.min(1.25, Math.max(0.7, vb.width / w)).toFixed(3));
    });
  }
  // Event labels (charts_marks.go): once --k is known, measure each label, fit its pill to the
  // text and lay the two rows out again, so no text spills out of its pill at any chart width.
  // A label with no room in either row is hidden; its line stays and the tooltip names it.
  function fitMarks() {
    document.querySelectorAll('svg.chart').forEach(function (svg) {
      var pills = svg.querySelectorAll('g.ev-pill');
      // A chart in a hidden pane of a switch measures nothing: it is fitted when it is shown.
      if (!pills.length || !svg.getBoundingClientRect().width) return;
      var k = parseFloat(svg.style.getPropertyValue('--k')) || 1;
      var h = 16 * k, gap = 4 * k, ends = [-1e9, -1e9];
      pills.forEach(function (g) {
        var t = g.querySelector('text'), r = g.querySelector('rect'), line = g.previousElementSibling;
        var cx = +g.dataset.x, l = +g.dataset.l, rt = +g.dataset.r, top = +g.dataset.t;
        var w = t.getComputedTextLength() + 14 * k;
        var x0 = Math.min(Math.max(cx - w / 2, l), rt - w);
        var row = x0 >= ends[0] + gap ? 0 : (x0 >= ends[1] + gap ? 1 : -1);
        if (row < 0) {
          g.style.display = 'none';
          if (line) line.setAttribute('y1', top);
          return;
        }
        g.style.display = '';
        ends[row] = x0 + w;
        var py = top - gap - h - row * (h + gap);
        r.setAttribute('x', x0.toFixed(1)); r.setAttribute('y', py.toFixed(1));
        r.setAttribute('width', w.toFixed(1)); r.setAttribute('height', h.toFixed(1)); r.setAttribute('rx', (h / 2).toFixed(1));
        t.setAttribute('x', (x0 + w / 2).toFixed(1)); t.setAttribute('y', (py + h / 2).toFixed(1));
        if (line && line.classList.contains('ev-mark')) line.setAttribute('y1', (py + h).toFixed(1));
      });
    });
  }
  fitCharts();
  fitMarks();
  window.addEventListener('resize', function () { fitCharts(); fitMarks(); }, { passive: true });
  window.cfFitCharts = function () { fitCharts(); fitMarks(); };
  // A measures switch shows a chart that was hidden: fit it now that it has a width.
  document.addEventListener('change', function (e) {
    if (e.target && e.target.classList && e.target.classList.contains('help-radio')) { fitCharts(); fitMarks(); }
  });
  // Pointing at a line legend's entry lights that series' lines and dims the rest.
  function legendFocus(span, on) {
    var box = span.closest('.panel,.widget,section') || document;
    var col = span.style.getPropertyValue('--s').trim();
    box.querySelectorAll('svg.chart .stack-edge, svg.chart .dot').forEach(function (el) {
      var c = (el.style.getPropertyValue('--s') || el.style.getPropertyValue('--series')).trim();
      el.classList.toggle('dim', on && c !== col);
    });
  }
  document.addEventListener('pointerover', function (ev) {
    var span = ev.target.closest && ev.target.closest('.w-legend.lines > span');
    if (span) legendFocus(span, true);
  });
  document.addEventListener('pointerout', function (ev) {
    var span = ev.target.closest && ev.target.closest('.w-legend.lines > span');
    if (span && !(ev.relatedTarget && span.contains(ev.relatedTarget))) legendFocus(span, false);
  });
})();
