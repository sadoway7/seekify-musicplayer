// Seekify Setup — frontend flow. Talks to the Go shell via window.go.main.App
// (wailsjs shims are bypassed; window.runtime proved unreliable, so window
// controls also route through bound Go methods).
(() => {
  const $ = (id) => document.getElementById(id);
  const backend = () => window.go.main.App;

  const ORDER = ['s-welcome', 's-location', 's-music', 's-installing', 's-finish'];
  let idx = 0;
  let info = { version: '', existing: false, currentMusic: '' };
  let pollTimer = null;
  let installing = false;

  function show(i) {
    idx = i;
    ORDER.forEach((id, n) => $(id).classList.toggle('active', n === i));
    const back = $('btn-back');
    back.classList.toggle('hidden', i === 0 || i === 3 || i === 4);
    const next = $('btn-next');
    next.classList.toggle('hidden', i === 3 || i === 4);
    $('btn-finish').classList.toggle('hidden', i !== 4);
    next.textContent = i === 2 ? 'Install' : 'Next';
    if (i === 0) next.disabled = !$('ack').checked;
    else next.disabled = false;
  }

  function currentScreen() { return ORDER[idx]; }

  function validate() {
    const s = currentScreen();
    if (s === 's-welcome') return $('ack').checked;
    if (s === 's-location') return $('dir').value.trim() !== '';
    if (s === 's-music') return $('musicdir').value.trim() !== '';
    return true;
  }

  async function advance() {
    if (!validate()) return;
    if (currentScreen() === 's-music') return startInstall();
    show(idx + 1);
  }

  async function browse(inputId) {
    const p = await backend().ChooseDirectory($(inputId).value.trim());
    if (p) $(inputId).value = p;
  }

  async function startInstall() {
    installing = true;
    $('install-error').hidden = true;
    $('install-title').textContent = info.existing ? 'Updating Seekify' : 'Installing Seekify';
    $('install-status').textContent = 'Copying files…';
    $('bar').classList.add('indeterminate');
    show(3);
    const ok = await backend().StartInstall($('dir').value.trim(), $('musicdir').value.trim(), $('desktopicon').checked);
    if (!ok) return finishError('Installer is already running.');
    pollTimer = setInterval(async () => {
      let p;
      try { p = await backend().GetInstallProgress(); } catch (e) { return; }
      if (!p) return;
      if (!p.done && p.bytes > 0) {
        // True progress: installed bytes vs the known payload size.
        $('bar').classList.remove('indeterminate');
        $('bar').style.width = Math.min(Math.round((p.bytes / p.expected) * 100), 99) + '%';
      }
      if (!p.done) return;
      clearInterval(pollTimer); pollTimer = null;
      $('bar').classList.remove('indeterminate');
      if (p.error) return finishError(p.error);
      $('bar').style.width = '100%';
      $('install-status').textContent = 'Done.';
      show(4);
    }, 500);
  }

  function finishError(msg) {
    installing = false;
    $('install-status').textContent = 'The installation did not finish.';
    const err = $('install-error');
    err.textContent = 'Error: ' + msg;
    err.hidden = false;
    // Let the user back out to retry.
    $('btn-back').classList.remove('hidden');
    $('btn-next').classList.remove('hidden');
    $('btn-next').textContent = 'Retry';
    $('btn-next').disabled = false;
    idx = 2; // Back/Retry operate on the music screen
  }

  window.addEventListener('DOMContentLoaded', async () => {
    $('btn-min').addEventListener('click', () => backend().MinimiseApp());
    $('btn-close').addEventListener('click', () => {
      // Closing mid-install would orphan the engine process.
      if (installing) return;
      backend().QuitApp();
    });
    $('btn-back').addEventListener('click', () => show(Math.max(0, idx - 1)));
    $('btn-next').addEventListener('click', () => {
      if (idx === 2 && $('btn-next').textContent === 'Retry') { show(2); return; }
      advance();
    });
    $('btn-finish').addEventListener('click', async () => {
      if ($('launch').checked) await backend().LaunchSeekify($('dir').value.trim());
      backend().QuitApp();
    });
    $('btn-dir-browse').addEventListener('click', () => browse('dir'));
    $('btn-music-browse').addEventListener('click', () => browse('musicdir'));
    $('ack').addEventListener('change', () => { $('btn-next').disabled = !$('ack').checked; });

    try { info = await backend().GetInfo(); } catch (e) { info = { version: '', existing: false, currentMusic: '' }; }
    $('ver').textContent = 'v' + (info.version || '1.1.7');
    $('dir').value = await backend().DefaultDir();
    // Pre-fill the music folder: existing install keeps its configured
    // folder; fresh installs get a NEW subfolder of the user's Music.
    if (info.currentMusic) {
      $('musicdir').value = info.currentMusic;
      const note = $('music-note');
      note.textContent = 'This is your current music folder. Change it only if you want the library to move.';
      note.hidden = false;
    } else {
      $('musicdir').value = await backend().DefaultMusic();
    }
    if (info.existing) $('existing-note').hidden = false;
    show(0);
  });
})();
