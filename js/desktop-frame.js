// Desktop-app frame: renders the custom title bar when the SPA runs inside
// the Windows app's window (loaded with ?desktop=1). In normal browsers
// (and phones) nothing changes — no param, no bar, no API calls.
// Window control buttons hit our own server (/api/window/*), which forwards
// to the desktop shell; the drag region is pure CSS (app-region: drag).
(function () {
  if (!/[?&]desktop=1\b/.test(location.search)) return;

  // Class must land before first paint: added later, the whole page shifts
  // 36px on every load and the fade-in reads as a bounce. Safe — this script
  // sits at the end of <body>, so body exists.
  document.body.classList.add('desktop-frame');

  document.addEventListener('DOMContentLoaded', function () {
    var svgMin = '<svg viewBox="0 0 12 12"><path d="M1 6h10" stroke="currentColor" stroke-width="1.4" fill="none"/></svg>';
    var svgMax = '<svg viewBox="0 0 12 12"><rect x="1.7" y="1.7" width="8.6" height="8.6" rx="1" stroke="currentColor" stroke-width="1.3" fill="none"/></svg>';
    var svgClose = '<svg viewBox="0 0 12 12"><path d="M2 2l8 8M10 2l-8 8" stroke="currentColor" stroke-width="1.4" fill="none"/></svg>';

    var bar = document.createElement('div');
    bar.id = 'desktop-titlebar';
    bar.innerHTML =
      '<div class="dt-title"><span class="dt-dot"></span><span>Seekify</span></div>' +
      '<div class="dt-actions">' +
      '<button class="dt-btn dt-min" title="Minimize">' + svgMin + '</button>' +
      '<button class="dt-btn dt-max" title="Maximize">' + svgMax + '</button>' +
      '<button class="dt-btn dt-close" title="Close (stays running in tray)">' + svgClose + '</button>' +
      '</div>';

    function act(kind) {
      fetch('/api/window/' + kind, { method: 'POST' }).catch(function () {});
    }
    bar.querySelector('.dt-min').addEventListener('click', function () { act('minimize'); });
    bar.querySelector('.dt-max').addEventListener('click', function () { act('maximize'); });
    // Close = pause music + hide to tray; the server keeps running and the
    // window comes back fresh. Real exit lives in the tray menu
    // ("Shutdown Server").
    bar.querySelector('.dt-close').addEventListener('click', function () {
      // Pause in-page BEFORE asking the shell to hide: the Go-side ExecJS
      // pause races with Hide() and may not land once the window is gone.
      // NOTE: window.Player is undefined — app globals are top-level consts,
      // not window properties. The old window.Player guard never fired.
      try { if (typeof Player !== 'undefined' && Player.pause) Player.pause(); } catch (e) {}
      act('close');
    });

    document.body.appendChild(bar);

    // LAN address of the web UI for the Home Options menu. Only the desktop
    // shell gets an answer — the server 404s every other caller, so this
    // never shows up in a remote user's browser.
    fetch('/api/desktop/url').then(function (r) { return r.ok ? r.json() : null; }).then(function (j) {
      if (!j || !j.url) return;
      window.DESKTOP_WEBUI_URL = j.url;
      // The answer lands after the first paint, so re-render the view that
      // shows the Web UI row (Home Options) or the Change-location button
      // (Settings) — otherwise both stay missing until the user navigates.
      try {
        if (window.UI && UI.renderHome && Store.currentView === 'home') UI.renderHome();
        else if (window.UI && UI.renderSettings && Store.currentView === 'settings') UI.renderSettings(true);
      } catch (e) {}
    }).catch(function () {});
  });
})();
