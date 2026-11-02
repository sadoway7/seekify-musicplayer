// ============================================
// ui-finder.js — Finder (search/discovery) + Downloads rendering
// Extracted from ui.js. Loaded AFTER ui.js.
// ============================================
Object.assign(UI, {

  // First-run Soulseek setup for admins. Skipped entirely once a username is
  // saved (existing installs after an update) or the user dismissed it.
  _maybePromptSoulseek() {
    if (!Store.isAdmin || Store.isGuest) return;
    let skipped = false;
    try { skipped = localStorage.getItem('slsk-prompt-skip') === '1'; } catch (e) {}
    if (skipped || document.getElementById('slsk-prompt-modal')) return;
    Api.getSettings().then(s => {
      if (s && s.slsk_username) return;
      this._showSlskPrompt();
    }).catch(() => {});
  },

  _showSlskPrompt() {
    const wrap = document.createElement('div');
    wrap.id = 'slsk-prompt-modal';
    wrap.className = 'modal-overlay';
    wrap.innerHTML = '<div class="modal-sheet" style="max-width:420px">'
      + '<div class="modal-handle"></div>'
      + '<h3 class="modal-title">Set up Soulseek</h3>'
      + '<div style="padding:0 20px 8px;font-size:14px;color:var(--text-secondary,#aaa);line-height:1.6">'
      + 'Soulseek downloads need a username and password.<br>'
      + 'Save one and rips use Soulseek first, YouTube second.<br>'
      + '<span style="font-size:12px;opacity:.75">Prefer YouTube only? Add cookies in Settings → Downloads.</span>'
      + '</div>'
      + '<div style="padding:8px 20px 16px;display:flex;flex-direction:column;gap:10px">'
      + '<input id="slsk-prompt-user" class="settings-input" placeholder="Soulseek username" autocomplete="off">'
      + '<input id="slsk-prompt-pass" class="settings-input" type="password" placeholder="Password (required)" autocomplete="off">'
      + '<div id="slsk-prompt-error" hidden style="font-size:13px;color:#e5484d"></div>'
      + '<div class="settings-actions">'
      + '<button class="settings-btn" id="slsk-prompt-skip">Skip</button>'
      + '<button class="settings-btn settings-btn-primary" id="slsk-prompt-save">Save</button>'
      + '</div>'
      + '</div>'
      + '</div>';
    document.body.appendChild(wrap);
    const close = () => {
      wrap.classList.add('modalFadeOut');
      setTimeout(() => wrap.remove(), 250);
    };
    wrap.querySelector('#slsk-prompt-skip').addEventListener('click', () => {
      try { localStorage.setItem('slsk-prompt-skip', '1'); } catch (e) {}
      close();
    });
    wrap.querySelector('#slsk-prompt-save').addEventListener('click', async () => {
      const name = wrap.querySelector('#slsk-prompt-user').value.trim();
      const pass = wrap.querySelector('#slsk-prompt-pass').value;
      const err = wrap.querySelector('#slsk-prompt-error');
      if (!/^[A-Za-z0-9_.-]{3,30}$/.test(name)) {
        err.textContent = 'Soulseek usernames are 3–30 characters: letters, numbers, dot, dash, underscore.';
        err.hidden = false;
        return;
      }
      if (!pass) {
        err.textContent = 'A Soulseek password is required — accounts are free at slsknet.org.';
        err.hidden = false;
        return;
      }
      const payload = { slsk_username: name, slsk_enabled: 'true', download_source: 'soulseek_preferred' };
      if (pass) payload.slsk_password = pass;
      try {
        await Api.saveSettings(payload);
        close();
        if (typeof UI !== 'undefined' && UI.showToast) UI.showToast('Soulseek saved — rips use Soulseek with YouTube fallback');
        if (pass) Api.testSlskConnect({ username: name, password: pass }).catch(() => {});
      } catch (e) {
        err.textContent = 'Could not save — try again, or use Settings → Downloads.';
        err.hidden = false;
      }
    });
  },

  // Search-result artist portraits: the initial GET serves a placeholder
  // until someone fetches real art (Deezer). Results never did, so
  // placeholders stuck forever. Fire the fetch once per artist per page
  // load; on success swap the img (cache-buster) to the real image.
  _fetchArtistArt() {
    if (!this._artistArtTried) this._artistArtTried = new Set();
    this.els.content.querySelectorAll('img[data-artist-art-fetch]').forEach(img => {
      const name = img.dataset.artistArtFetch;
      if (!name || this._artistArtTried.has(name)) return;
      this._artistArtTried.add(name);
      fetch('/api/artist-art-fetch/' + encodeURIComponent(name), { method: 'POST' })
        .then(res => res.ok ? res.json() : null)
        .then(data => {
          if (data && data.fetched) img.src = Api.artistArtUrl(name) + '?t=' + Date.now();
        })
        .catch(() => {});
    });
  },

  renderFinder() {
    this._viewTrackList = [];
    if (!this._finderType) this._finderType = 'artist';
    if (!this._finderQuery) this._finderQuery = '';
    if (!this._finderResults) this._finderResults = null;
    if (!this._finderTab) this._finderTab = 'search';
    if (this._downloadPollTimer) { clearInterval(this._downloadPollTimer); this._downloadPollTimer = null; }

    if (Store.isGuest && (this._finderTab === 'bulk' || this._finderTab === 'downloads' || this._finderTab === 'playlists')) this._finderTab = 'search';
    let html = '<div class="lib-sticky-header">'
      + '<div class="lib-tabs">'
      + '<button class="lib-tab' + (this._finderTab === 'search' ? ' active' : '') + '" data-finder-tab="search">Rip Search</button>'
      + (Store.isGuest ? '' : '<button class="lib-tab' + (this._finderTab === 'downloads' ? ' active' : '') + '" data-finder-tab="downloads">Downloads</button>')
      + (Store.isGuest ? '' : '<button class="lib-tab' + (this._finderTab === 'playlists' ? ' active' : '') + '" data-finder-tab="playlists">Playlists</button>')
      + '</div>'
      + (this._finderTab === 'downloads' ? '' : '');

    if (this._finderTab === 'downloads') {
      html += '</div>'
        + '<div id="downloads-content" class="finder-constrained"><div class="loading-spinner" style="margin:40px auto"></div></div>';
    } else if (this._finderTab === 'bulk') {
      html += '</div>'
        + '<div class="bulk-import-content" style="padding:16px">'
        + '<div class="settings-section-desc">Paste a list of tracks to download. One per line: "Artist - Title"</div>'
        + '<textarea id="bulk-import-input" class="settings-textarea" rows="10" style="margin-bottom:12px;font-size:14px" placeholder="Daft Punk - Around the World&#10;The Prodigy - Smack My Bitch Up&#10;Joey Valence and Brae - WATCH YO STEP&#10;Sisqo - Thong Song"></textarea>'
        + '<div class="settings-actions">'
        + '<button class="settings-btn settings-btn-primary" id="btn-bulk-import">' + Icons.download() + '<span>Download All</span></button>'
        + '<span id="bulk-import-count" style="font-size:13px;color:var(--text3);margin-left:8px"></span>'
        + '</div>'
        + '<div id="bulk-import-result"></div>'
        + '</div>';
    } else if (this._finderTab === 'playlists') {
      // The import/watch logic (_doPlaylistImport, _loadWatchedPlaylists)
      // always existed but this markup was never rendered — the whole
      // feature was unreachable from the UI.
      html += '</div>'
        + '<div class="bulk-import-content" style="padding:16px">'
        + '<div class="settings-section-desc">Paste a YouTube playlist URL to import its tracks. Watch it and new videos are downloaded automatically.</div>'
        + '<input id="playlist-url-input" class="settings-input" style="margin:12px 0" placeholder="https://www.youtube.com/playlist?list=..." autocomplete="off">'
        + '<div class="settings-field settings-field-toggle" style="margin-bottom:12px">'
        + '<label>Watch this playlist</label>'
        + '<input type="checkbox" id="watch-playlist-toggle" class="settings-toggle" checked>'
        + '</div>'
        + '<div class="settings-actions">'
        + '<button class="settings-btn settings-btn-primary" id="btn-import-playlist">' + Icons.download() + '<span>Import Playlist</span></button>'
        + '</div>'
        + '<div id="playlist-import-result"></div>'
        + '<div class="settings-section-desc" style="margin-top:22px">Watched playlists</div>'
        + '<div id="watched-playlists"></div>'
        + '</div>';
    } else {
      const typeLabel = { artist: 'Artists', recording: 'Songs', release: 'Albums', youtube: 'YouTube' }[this._finderType] || 'Artists';
      const placeholderBy = { artist: 'Search by artist...', recording: 'Search by song...', release: 'Search by album...', youtube: 'Search YouTube...' }[this._finderType] || 'Search by artist...';
      const typeMenu = '<div class="finder-type-dropdown">'
        + '<button class="finder-type-toggle" data-finder-type-toggle aria-label="Search type" aria-haspopup="true" aria-expanded="false">'
        + '<span>' + typeLabel + '</span>' + Icons.chevronDown()
        + '</button>'
        + '<div class="finder-type-menu" role="menu" hidden>'
        + '<button class="finder-type-option' + (this._finderType === 'artist' ? ' active' : '') + '" data-finder-type="artist" role="menuitem">Artists</button>'
        + '<button class="finder-type-option' + (this._finderType === 'recording' ? ' active' : '') + '" data-finder-type="recording" role="menuitem">Songs</button>'
        + '<button class="finder-type-option' + (this._finderType === 'release' ? ' active' : '') + '" data-finder-type="release" role="menuitem">Albums</button>'
        + (!Store.isGuest ? '<button class="finder-type-option" data-finder-type="bulk" role="menuitem">Bulk upload</button>' : '')
        + (!Store.isGuest ? '<button class="finder-type-option' + (this._finderType === 'youtube' ? ' active' : '') + '" data-finder-type="youtube" role="menuitem">YouTube</button>' : '')
        + '</div>'
        + '</div>';
      html += '<div class="search-container finder-search-container">'
        + '<span class="search-icon">' + Icons.search() + '</span>'
        + '<input class="search-input finder-search-input" type="search" enterkeyhint="search" placeholder="' + placeholderBy + '" value="' + this._esc(this._finderQuery) + '">'
        + typeMenu
        + '</div>'
        + '</div>';

      if (!this._finderQuery) {
        html += '<div class="empty-state" id="finder-empty-state" style="padding:48px 22px">'
          + '<div class="empty-state-title">Find music to rip</div>'
          + '<div class="empty-state-text">Search for an artist, song, or album. Pick a result to download it from Soulseek or YouTube.</div>'
          + (!Store.isGuest ? '<button data-action="open-bulk-import" style="margin-top:18px;padding:10px 24px;border:1px solid rgba(255,255,255,0.8);border-radius:999px;background:transparent;color:#fff;font-family:var(--ff);font-size:14px;font-weight:700;cursor:pointer">Bulk Search/Rip</button>' : '')
          + '</div>';
      }

      html += '<div id="finder-results"></div>';
    }

    this.els.content.innerHTML = html;

    // Artist search results: fetch real portraits for artists still showing
    // the placeholder (one Deezer lookup per artist, cached server-side).
    this._fetchArtistArt();

    // Admin onboarding: prompt for a Soulseek username on first search visit.
    if (this._finderTab === 'search') this._maybePromptSoulseek();

    this.els.content.querySelectorAll('[data-finder-tab]').forEach(chip => {
      chip.addEventListener('click', () => {
        this._finderTab = chip.dataset.finderTab;
        this.renderFinder();
      });
    });

    if (this._finderTab === 'downloads') {
      this._downloadsSig = null;
      this._loadDownloads();
      this._downloadPollTimer = setInterval(() => this._loadDownloads(), 3000);
      return;
    }

    const input = this.els.content.querySelector('.finder-search-input');
    if (input) {
      input.addEventListener('input', (e) => {
        this._finderQuery = e.target.value.trim();
        clearTimeout(this._finderTimer);
        this._finderTimer = setTimeout(() => this._renderFinderResults(), 300);
      });
      input.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') {
          clearTimeout(this._finderTimer);
          this._renderFinderResults();
        }
      });
    }

    const bulkBtn = this.els.content.querySelector('[data-action="open-bulk-import"]');
    if (bulkBtn) {
      bulkBtn.addEventListener('click', () => {
        this._finderTab = 'bulk';
        this.renderFinder();
      });
    }

    const typeToggle = this.els.content.querySelector('[data-finder-type-toggle]');
    const typeMenu = this.els.content.querySelector('.finder-type-menu');
    if (typeToggle && typeMenu) {
      const closeTypeMenu = () => {
        typeMenu.hidden = true;
        typeToggle.setAttribute('aria-expanded', 'false');
        document.removeEventListener('click', onTypeOutside);
      };
      const onTypeOutside = (e) => {
        if (!typeMenu.contains(e.target) && e.target !== typeToggle) closeTypeMenu();
      };
      typeToggle.addEventListener('click', (e) => {
        e.stopPropagation();
        const open = typeMenu.hidden;
        typeMenu.hidden = !open;
        typeToggle.setAttribute('aria-expanded', open ? 'true' : 'false');
        if (open) document.addEventListener('click', onTypeOutside);
        else document.removeEventListener('click', onTypeOutside);
      });
      typeMenu.querySelectorAll('.finder-type-option').forEach(opt => {
        opt.addEventListener('click', () => {
          const newType = opt.dataset.finderType;
          closeTypeMenu();
          // "Bulk upload" is navigation, not a search scope: jump to the
          // bulk import form and leave the current search type alone.
          if (newType === 'bulk') {
            this._finderTab = 'bulk';
            this.renderFinder();
            return;
          }
          if (newType === this._finderType) return;
          this._finderType = newType;
          this.renderFinder();
        });
      });
    }

    if (this._finderQuery) {
      this._renderFinderResults();
    }

    this._clearPollTimers();
    this._pollFinderStatus();

    const bulkImportBtn = document.getElementById('btn-bulk-import');
    if (bulkImportBtn) bulkImportBtn.addEventListener('click', () => this._doBulkImport());

    const importBtn = document.getElementById('btn-import-playlist');
    const urlInput = document.getElementById('playlist-url-input');
    if (importBtn && urlInput) {
      importBtn.addEventListener('click', () => this._doPlaylistImport());
      urlInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') this._doPlaylistImport();
      });
    }

    this._loadWatchedPlaylists();
  },

  async _doPlaylistImport() {
    const input = document.getElementById('playlist-url-input');
    const watchToggle = document.getElementById('watch-playlist-toggle');
    if (!input || !input.value.trim()) return;
    const url = input.value.trim();

    const resultEl = document.getElementById('playlist-import-result');
    if (resultEl) resultEl.innerHTML = '<div class="loading-spinner" style="margin:12px auto"></div>';

    try {
      const result = await Api.importPlaylist(url);
      const total = result.total || result.trackCount || 0;
      const queued = result.queued || 0;
      const inLib = result.inLibrary || 0;
      const msg = '<strong>' + this._esc(result.name || 'Playlist') + '</strong>: ' + total + ' tracks found' + (queued > 0 ? ', ' + queued + ' downloading' : '') + (inLib > 0 ? ', ' + inLib + ' already in library' : '');
      if (resultEl) resultEl.innerHTML = '<div class="playlist-import-success">' + msg + '</div>';
      input.value = '';
      // "Watch this playlist" registers it for automatic refresh after the
      // one-time import lands (the toggle was previously read but unused).
      if (watchToggle && watchToggle.checked) {
        try { await Api.watchPlaylist(url); } catch (e) {}
      }
      this._loadWatchedPlaylists();
      this._pollDownloadBadge();
      this._showToast(queued > 0 ? queued + ' tracks added' : (total > 0 ? total + ' tracks imported' : 'Playlist imported'));
    } catch (e) {
      const detail = e && e.message ? e.message : '';
      if (resultEl) resultEl.innerHTML = '<div class="playlist-import-error">Failed' + (detail ? ': ' + this._esc(detail) : ': invalid URL or yt-dlp not available') + '</div>';
    }
  },

  async _loadWatchedPlaylists() {
    try {
      const playlists = await Api.getWatched();
      const container = document.getElementById('watched-playlists');
      if (!container) return;
      if (!playlists || playlists.length === 0) { container.innerHTML = ''; return; }

      let html = '<div class="watched-list">';
      playlists.forEach(p => {
        html += '<div class="watched-item">'
          + '<div class="watched-info">'
          + '<div class="watched-name">' + this._esc(p.name || 'Unnamed') + '</div>'
          + '<div class="watched-meta">' + (p.trackCount || 0) + ' tracks'
          + (p.lastRefresh ? ' · refreshed ' + new Date(p.lastRefresh).toLocaleDateString() : '')
          + '</div>'
          + '<div class="settings-field settings-field-toggle" style="margin:4px 0 0;padding:0">'
          + '<label style="font-size:11px;color:var(--text3)">Auto-refresh</label>'
          + '<input type="checkbox" class="settings-toggle watched-toggle" data-watch-id="' + this._esc(p.id) + '"' + (p.watching ? ' checked' : '') + '>'
          + '</div>'
          + '</div>'
          + '<div class="watched-actions">'
          + '<button class="watched-btn" data-refresh="' + this._esc(p.id) + '" title="Refresh now">&#x21bb;</button>'
          + '<button class="watched-btn watched-delete" data-delete="' + this._esc(p.id) + '" title="Remove">&times;</button>'
          + '</div>'
          + '</div>';
      });
      html += '</div>';
      container.innerHTML = html;

      container.querySelectorAll('.watched-toggle').forEach(toggle => {
        toggle.addEventListener('change', async (e) => {
          e.stopPropagation();
          try {
            await Api.toggleWatch(toggle.dataset.watchId, toggle.checked);
          } catch (err) {
            toggle.checked = !toggle.checked;
          }
        });
      });

      container.querySelectorAll('[data-refresh]').forEach(btn => {
        btn.addEventListener('click', async (e) => {
          e.stopPropagation();
          await Api.refreshWatch(btn.dataset.refresh);
          this._loadWatchedPlaylists();
          this._pollDownloadBadge();
        });
      });
      container.querySelectorAll('[data-delete]').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.stopPropagation();
          this.showConfirm('Delete this watched playlist?', async () => {
            await Api.deleteWatch(btn.dataset.delete);
            this._loadWatchedPlaylists();
          });
        });
      });
    } catch (e) {}
  },

  async _loadDownloads(force) {
    const container = document.getElementById('downloads-content');
    if (!container) return;

    // Admin sees every user's jobs (&all=1); resolve userId → username once so
    // job rows can show an owner badge. Cached on first load.
    if (Store.isAdmin && !this._adminUserMap) {
      try { const u = await Api.adminListUsers(); this._adminUserMap = {}; (u.users || []).forEach(x => { this._adminUserMap[x.id] = x.username; }); }
      catch (e) { this._adminUserMap = {}; }
    }

    try {
      let filter = this._downloadFilter || 'all';
      // Map chip → server status so completed/failed aren't hidden behind the
      // 1000-row cap by the queued backlog. 'all' stays unfiltered (actionable
      // items sort first; completed history trimmed at the cap is acceptable).
      const statusFor = (f) => f === 'all' ? '' : f === 'done' ? 'completed' : f === 'needs' ? 'needs_selection' : f;
      // Counts are cheap and polled every tick; the full job payload (each
      // job embeds its candidates JSON) is only refetched while jobs are
      // actively progressing. A settled queue rides its cached copy.
      const counts = await Api.getQueueCounts();
      this._updateDownloadBadge(counts);
      this._downloadPaused = counts.paused === 1;
      const activeJobs = (counts.queued || 0) + (counts.searching || 0) + (counts.downloading || 0) + (counts.tagging || 0);
      const countKey = JSON.stringify(counts);
      let jobs;
      if (!force && activeJobs === 0 && this._lastJobs && this._lastJobsFilter === filter && this._lastCountKey === countKey) {
        jobs = this._lastJobs;
      } else {
        jobs = await Api.getQueue(1000, statusFor(filter));
        this._lastJobs = jobs;
        this._lastJobsFilter = filter;
        this._lastCountKey = countKey;
      }

      // If the active filter just emptied (Retry All, or its last item resolved),
      // fall back to 'all' so the queue doesn't go blank.
      if (filter !== 'all') {
        let fc = counts[statusFor(filter)] || 0;
        if (filter === 'active') fc = (counts.searching||0)+(counts.downloading||0)+(counts.tagging||0);
        if (!fc) { this._downloadFilter = 'all'; filter = 'all'; jobs = await Api.getQueue(1000, ''); }
      }

      // Refresh library when new downloads complete so album art shows up
      // without requiring a page reload.
      const completedCount = counts.completed || 0;
      if (completedCount > (this._lastCompletedCount || 0)) {
        Store.refreshLibrary().catch(() => {});
      }
      this._lastCompletedCount = completedCount;

      const activeCount = (counts.queued || 0) + (counts.searching || 0) + (counts.downloading || 0);
      const failedCount = counts.failed || 0;
      const needsSel = counts.needs_selection || 0;
      const hasActivity = activeCount > 0 || counts.completed > 0 || counts.failed > 0 || needsSel > 0;

      // Skip the full DOM rebuild when the queue state is unchanged —
      // otherwise the 3s poll rewrites #downloads-content constantly,
      // which blinks the page and steals focus/selection.
      const sig = JSON.stringify(counts) + '|' + (jobs || []).map(j => j.id + ':' + j.status + ':' + (j.progressStage || '')).join(',');
      if (this._downloadsSig === sig) return;
      this._downloadsSig = sig;

      let html = '<div class="queue-stats">';
      // Filter chips: clickable, double as counts. Single scrollable row.
      const activeOnly = (counts.searching || 0) + (counts.downloading || 0) + (counts.tagging || 0);
      const totalCount = activeOnly + (counts.queued || 0) + needsSel + failedCount + (counts.completed || 0);
      const chips = [{ key: 'all', label: 'All', count: totalCount }];
      if (activeOnly > 0) chips.push({ key: 'active', label: 'Active', count: activeOnly });
      if (counts.queued > 0) chips.push({ key: 'queued', label: 'Queued', count: counts.queued });
      if (needsSel > 0) chips.push({ key: 'needs', label: 'Needs Pick', count: needsSel });
      if (failedCount > 0) chips.push({ key: 'failed', label: 'Failed', count: failedCount });
      if (counts.completed > 0) chips.push({ key: 'done', label: 'Done', count: counts.completed });
      html += '<div class="queue-stats-actions">'
        + '<div class="queue-stats-left">'
        + (Store.isAdmin ? '<button class="settings-btn icon-btn has-label" id="btn-dl-pause" title="' + (this._downloadPaused ? 'Resume' : 'Pause') + '" aria-label="' + (this._downloadPaused ? 'Resume downloads' : 'Pause downloads') + '">' + (this._downloadPaused ? Icons.play() : Icons.pause()) + '<span class="icon-btn-label">' + (this._downloadPaused ? 'Resume' : 'Pause') + '</span></button>' : '')
        + (failedCount > 0 ? '<button class="settings-btn icon-btn has-label" id="btn-retry-all-failed" title="Retry All" aria-label="Retry all failed">' + Icons.refresh() + '<span class="icon-btn-label">Retry</span></button>' : '')
        + (counts.completed > 0 || counts.failed > 0 ? '<button class="settings-btn icon-btn has-label" id="btn-clear-history" title="Clear History" aria-label="Clear completed history">' + Icons.trash() + '<span class="icon-btn-label">Clear</span></button>' : '')
        + '</div>'
        + (Store.isAdmin ? '<button class="settings-btn icon-btn" id="btn-dl-settings" title="Settings" aria-label="Download settings">' + Icons.gear() + '</button>' : '')
        + '</div>';
      let chipsHtml = '<div class="dl-chips">';
      chips.forEach(c => {
        const on = filter === c.key;
        chipsHtml += '<button class="dl-chip' + (on ? ' dl-chip-on' : '') + '" data-filter="' + c.key + '"><span>' + this._esc(c.label) + '</span><b>' + c.count + '</b></button>';
      });
      chipsHtml += '</div>';
      html += chipsHtml;
      html += '</div>';

      if (!jobs || jobs.length === 0) {
        html += '<div class="empty-state" style="padding:40px 22px">'
          + '<div class="empty-state-title">No Downloads Yet</div>'
          + '<div class="empty-state-text">Search for music in the Finder tab and tap download to start.</div></div>';
        container.innerHTML = html;
        const sBtn = document.getElementById('btn-dl-settings');
        if (sBtn) sBtn.addEventListener('click', () => this._openDownloadsSettings());
        return;
      }

      html += '<div class="queue-job-list">';
      const shown = jobs.filter(j => {
        if (filter === 'all') return true;
        if (filter === 'active') return j.status === 'searching' || j.status === 'downloading' || j.status === 'tagging';
        if (filter === 'queued') return j.status === 'queued';
        if (filter === 'needs') return j.status === 'needs_selection';
        if (filter === 'failed') return j.status === 'failed';
        if (filter === 'done') return j.status === 'completed';
        return true;
      });
      if (shown.length === 0) {
        html += '<div class="empty-state" style="padding:30px 18px">'
          + '<div class="empty-state-title">No ' + (filter === 'all' ? 'Downloads' : chips.find(c => c.key === filter).label) + '</div></div>';
      }
      const now = Date.now();
      let queuedIndex = 0;
      // One lowercase map for job→library art matching, rebuilt only when the
      // library actually refreshes — a linear scan per completed job was
      // O(jobs × library) on every render.
      const libKey = (a, t) => ((a || '') + '|' + (t || '')).toLowerCase();
      if (this._libMapForAt !== Store._libAt || !this._libTrackMap) {
        const m = new Map();
        Store.library.tracks.forEach(t => {
          if (t.artist && t.title) m.set(libKey(t.artist, t.title), t);
        });
        this._libTrackMap = m;
        this._libMapForAt = Store._libAt;
      }
      shown.forEach(j => {
        const active = j.status === 'searching' || j.status === 'downloading' || j.status === 'tagging';
        const isQueued = j.status === 'queued';
        const failed = j.status === 'failed';
        const completed = j.status === 'completed';
        const needsSelection = j.status === 'needs_selection';

        let elapsed = '';
        if (active || isQueued) {
          const created = new Date(j.createdAt).getTime();
          const diffSec = Math.floor((now - created) / 1000);
          if (diffSec < 60) elapsed = 'just now';
          else if (diffSec < 3600) elapsed = Math.floor(diffSec / 60) + 'm ago';
          else elapsed = Math.floor(diffSec / 3600) + 'h ' + Math.floor((diffSec % 3600) / 60) + 'm ago';
        }

        let queuePos = '';
        if (isQueued) {
          queuedIndex++;
          queuePos = '<span class="queue-pos">#' + queuedIndex + ' in line</span>';
        }

        const clickable = completed && j.filePath;
        let leftHtml;
        if (completed && j.artist && j.title) {
          const libTrack = this._libTrackMap.get(libKey(j.artist, j.title));
          if (libTrack && libTrack.albumID) {
            leftHtml = '<div class="queue-job-art">'
              + '<img src="' + Api.coverUrl(libTrack.albumID) + '" alt="" onerror="this.style.display=\'none\'">'
              + '</div>';
          }
        }
        if (!leftHtml) {
          leftHtml = '<div class="queue-job-status ' + (active ? 'job-active' : isQueued ? 'job-queued' : failed ? 'job-failed' : 'job-done') + '">'
          + (active ? '<div class="queue-spinner"></div>' : isQueued ? '<div class="queue-status-dot dot-waiting"></div>' : (failed ? '<div class="queue-status-dot dot-failed"></div>' : '<div class="queue-status-dot dot-done"></div>'))
          + '</div>';
        }        const cardClass = active ? ' queue-active' : isQueued ? ' queue-waiting' : needsSelection ? ' queue-needs-selection' : '';
        const isClickable = clickable || needsSelection;
        html += '<div class="queue-job-card' + cardClass + (isClickable ? ' queue-job-clickable' : '') + '"'
          + (clickable ? ' data-artist="' + this._esc(j.artist || '') + '" data-title="' + this._esc(j.title || '') + '"' : '')
          + (needsSelection ? ' data-job-id="' + this._esc(j.id) + '"' : '') + '>'
          + leftHtml
          + '<div class="queue-job-info">'
          + '<div class="queue-job-title">' + this._esc(j.artist || '') + (j.artist && j.title ? ' - ' : '') + this._esc(j.title || j.query || 'Unknown') + '</div>'
      + '<div class="queue-job-detail">'
      + (completed ? (j.audioQuality ? '<span class="queue-job-quality">' + this._esc(j.audioQuality) + '</span>' : '<span>Completed</span>') : (active ? '<span class="queue-elapsed">' + elapsed + '</span>' : (isQueued ? queuePos + '<span class="queue-elapsed">' + elapsed + '</span>' : '<span>' + j.status + '</span>')))
      + (j.source ? '<span class="source-tag source-tag-' + this._esc(j.source) + '">' + (j.source === 'soulseek' ? 'SLSK' : 'YT') + '</span>' : '')
      + (j.progressStage && !isQueued && !completed ? '<span class="queue-stage">' + this._esc(j.progressStage) + '</span>' : '')
      + (active && j.progressStage && /^\d+%/.test(j.progressStage) ? '<div class="queue-progress"><div style="width:' + parseInt(j.progressStage, 10) + '%"></div></div>' : '')
      + (!completed && j.audioQuality ? '<span class="queue-job-quality">' + this._esc(j.audioQuality) + '</span>' : '')
      + (failed && j.error ? '<span class="queue-job-error">' + this._esc(j.error) + '</span>' : '')
      + (Store.isAdmin && j.userId ? '<span style="font-size:11px;color:var(--accent);background:rgba(212,240,64,.12);padding:2px 7px;border-radius:6px">@' + this._esc((this._adminUserMap && this._adminUserMap[j.userId]) || String(j.userId).slice(0, 8)) + '</span>' : '')
      + '</div>'
          + '</div>'
      + '<div class="queue-job-actions">'
      + (needsSelection ? '<button class="queue-item-select" data-job-id="' + this._esc(j.id) + '" title="Pick a source" aria-label="Pick a source">&#x2699;</button>' : '')
      + (completed && j.filePath ? '<a class="queue-item-download" href="' + Api.downloadJobUrl(j.id) + '" title="Download file" download>' + Icons.download() + '</a>' : '')
      + (failed ? '<button class="queue-item-retry" data-job-id="' + this._esc(j.id) + '" title="Retry" aria-label="Retry">&#x21bb;</button>' : '')
      + '<button class="queue-item-delete" data-job-id="' + this._esc(j.id) + '" title="Remove" aria-label="Remove">&times;</button>'
      + '</div>'
          + '</div>';
      });
      html += '</div>';
      container.innerHTML = html;

      container.querySelectorAll('.queue-item-retry').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.stopPropagation();
          Api.retryJob(btn.dataset.jobId).then(() => this._loadDownloads());
        });
      });

      container.querySelectorAll('.dl-chip[data-filter]').forEach(btn => {
        btn.addEventListener('click', () => {
          this._downloadFilter = btn.dataset.filter;
          this._downloadsSig = ''; // force re-render despite unchanged counts
          this._loadDownloads();
        });
      });
      container.querySelectorAll('.queue-item-delete').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.stopPropagation();
          this.showConfirm('Delete this download job?', () => {
            Api.deleteJob(btn.dataset.jobId).then(() => this._loadDownloads());
          });
        });
      });

      container.querySelectorAll('.queue-item-select').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.stopPropagation();
          const job = jobs.find(j => j.id === btn.dataset.jobId);
          if (job && job.candidates) {
            this._showCandidateModal(job);
          }
        });
      });

      container.querySelectorAll('.queue-job-clickable').forEach(card => {
        card.addEventListener('click', (e) => {
          if (e.target.closest('.queue-job-actions')) return;
          const jobId = card.dataset.jobId;
          if (jobId) {
            const job = jobs.find(j => j.id === jobId);
            if (job && job.candidates) {
              this._showCandidateModal(job);
              return;
            }
          }
          const artist = card.dataset.artist;
          const title = card.dataset.title;
          if (!artist || !title) return;
          const find = () => Store.library.tracks.find(t =>
            t.artist && t.title &&
            t.artist.toLowerCase() === artist.toLowerCase() &&
            t.title.toLowerCase() === title.toLowerCase()
          );
          const tryPlay = (track) => {
            if (!track) return false;
            Player.play(track, [track], { type: 'album', name: track.album || '', id: track.albumID });
            return true;
          };
          const track = find();
          if (!tryPlay(track)) {
            Store.refreshLibrary().then(() => {
              if (!tryPlay(find())) {
                this._showToast('Track not in library yet — waiting for scan');
              }
            });
          }
        });
      });

      const retryAllBtn = document.getElementById('btn-retry-all-failed');
      if (retryAllBtn) {
        retryAllBtn.addEventListener('click', async () => {
          retryAllBtn.disabled = true;
          retryAllBtn.textContent = 'Retrying...';
          try {
            await Api.retryAllFailed();
          } catch (e) {
            this._showToast('Failed to retry all');
          }
          this._loadDownloads();
        });
      }

      const clearBtn = document.getElementById('btn-clear-history');
      if (clearBtn) {
        clearBtn.addEventListener('click', () => {
          this.showConfirm('Clear all completed download history?', async () => {
            clearBtn.disabled = true;
            clearBtn.textContent = 'Clearing...';
            try {
              await Api.clearCompletedJobs();
              this._pollDownloadBadge();
              this._loadDownloads();
            } catch (e) {
              this.showToast('Failed to clear history');
              clearBtn.disabled = false;
              clearBtn.textContent = 'Clear History';
            }
          });
        });
      }

      const dlSettingsBtn = document.getElementById('btn-dl-settings');
      if (dlSettingsBtn) dlSettingsBtn.addEventListener('click', () => this._openDownloadsSettings());

      const pauseBtn = document.getElementById('btn-dl-pause');
      if (pauseBtn) {
        pauseBtn.addEventListener('click', async () => {
          try {
            const res = await Api.toggleDownloadPause();
            this._downloadPaused = res.paused;
            pauseBtn.innerHTML = res.paused ? Icons.play() : Icons.pause();
            pauseBtn.title = res.paused ? 'Resume' : 'Pause';
            pauseBtn.setAttribute('aria-label', res.paused ? 'Resume downloads' : 'Pause downloads');
          } catch (e) {
            this.showToast('Failed to toggle pause');
          }
        });
      }
    } catch (e) {
      container.innerHTML = '<div class="empty-state-text">Failed to load downloads</div>';
    }
  },

  async _pollFinderStatus() {
    if (Store.isGuest) return;
    const gen = (this._pollFinderGen = (this._pollFinderGen || 0) + 1);
    try {
      const counts = await Api.getQueueCounts();
      if (gen !== this._pollFinderGen) return;
      this._updateDownloadBadge(counts);
      const active = (counts.queued || 0) + (counts.searching || 0) + (counts.downloading || 0) + (counts.tagging || 0);
      if (active > 0) {
        this._downloadJobs = await Api.getQueue();
        if (gen !== this._pollFinderGen) return;
        this._updateFinderBadges();
        this._finderStatusPoll = setTimeout(() => this._pollFinderStatus(), 5000);
      } else {
        if (this._downloadJobs && this._downloadJobs.some(j => j.status === 'completed')) {
          this._downloadJobs = await Api.getQueue();
          if (gen !== this._pollFinderGen) return;
          this._updateFinderBadges();
        }
        this._finderStatusPoll = setTimeout(() => this._pollFinderStatus(), 15000);
      }
    } catch (e) {
      if (gen !== this._pollFinderGen) return;
      this._finderStatusPoll = setTimeout(() => this._pollFinderStatus(), 15000);
    }
  },

  _updateFinderBadges() {
    // One pass over the library per tick, not one scan per result button.
    const libKeys = new Set();
    Store.library.tracks.forEach(t => {
      if (t.artist && t.title) libKeys.add(t.artist.toLowerCase() + '|' + t.title.toLowerCase());
    });
    this.els.content.querySelectorAll('.finder-download-btn').forEach(btn => {
      const key = (btn.dataset.artist || '').toLowerCase() + '|' + (btn.dataset.title || '').toLowerCase();
      const libTrack = libKeys.has(key);
      if (libTrack) {
        const badge = document.createElement('span');
        badge.className = 'finder-status-badge finder-in-library';
        badge.textContent = 'In Library';
        btn.replaceWith(badge);
      } else if (this._isQueued(btn.dataset.artist, btn.dataset.title)) {
        const badge = document.createElement('span');
        badge.className = 'finder-status-badge finder-in-queue';
        badge.textContent = 'Queued';
        btn.replaceWith(badge);
      }
    });
  },

  _showCandidateModal(job) {
    let candidates;
    try { candidates = typeof job.candidates === 'string' ? JSON.parse(job.candidates) : job.candidates; } catch { return; }
    if (!candidates || !candidates.length) return;

    const existing = document.querySelector('.candidate-modal-overlay');
    if (existing) existing.remove();

    let listHtml = '';
    candidates.forEach(c => {
      const dur = c.duration > 0 ? Math.floor(c.duration / 60) + ':' + String(c.duration % 60).padStart(2, '0') : '';
      const scoreLabel = c.score >= 60 ? 'Good' : c.score >= 30 ? 'Fair' : 'Weak';
      const scoreClass = c.score >= 60 ? 'score-good' : c.score >= 30 ? 'score-fair' : 'score-weak';
      const isSlsk = !!c.format || !!c.filename;
      let artHtml, subtitleParts = [this._esc(c.channel)];
      if (isSlsk) {
        const fmtBadge = c.format ? '<span class="cand-badge">' + this._esc(c.format.toUpperCase()) + '</span>' : '';
        const sizeBadge = c.sizeMB ? '<span class="cand-badge">' + this._esc(c.sizeMB) + '</span>' : '';
        const brBadge = c.bitrate ? '<span class="cand-badge">' + c.bitrate + 'k</span>' : '';
        artHtml = '<div class="candidate-item-icon">' + fmtBadge + sizeBadge + brBadge + '</div>';
        if (dur) subtitleParts.push(dur);
      } else {
        artHtml = '<div class="candidate-item-art"><img src="https://i.ytimg.com/vi/' + this._esc(c.videoId) + '/default.jpg" alt="" onerror="this.style.display=\'none\'"></div>';
        if (dur) subtitleParts.push(dur);
      }
      listHtml += '<div class="candidate-item" data-video-id="' + this._esc(c.videoId) + '">'
        + artHtml
        + '<div class="candidate-item-info">'
        + '<div class="candidate-item-title">' + this._esc(c.title) + '</div>'
        + '<div class="candidate-item-subtitle">' + subtitleParts.join(' &middot; ') + '</div>'
        + '</div>'
        + '<span class="candidate-score ' + scoreClass + '">' + scoreLabel + '</span>'
        + '</div>';
    });

    const overlay = document.createElement('div');
    overlay.className = 'candidate-modal-overlay';
    overlay.innerHTML = '<div class="candidate-modal">'
      + '<div class="candidate-modal-header">'
      + '<div class="candidate-modal-title">Pick a source for<br><strong>' + this._esc(job.artist || '') + (job.artist && job.title ? ' - ' : '') + this._esc(job.title || '') + '</strong></div>'
      + '<button class="candidate-modal-close" aria-label="Close">&times;</button>'
      + '</div>'
      + '<div class="candidate-modal-list">' + listHtml + '</div>'
      + '<div class="candidate-modal-actions">'
      + '<button class="settings-btn" id="cand-search-again">Search Again</button>'
      + '<button class="settings-btn settings-btn-danger" id="cand-remove">Remove</button>'
      + '</div>'
      + '</div>';

    document.body.appendChild(overlay);
    requestAnimationFrame(() => overlay.classList.add('show'));

    overlay.querySelector('.candidate-modal-close').addEventListener('click', () => this._fadeOutRemove(overlay, 200));
    overlay.addEventListener('click', (e) => { if (e.target === overlay) this._fadeOutRemove(overlay, 200); });

    overlay.querySelector('#cand-remove').addEventListener('click', () => {
      Api.deleteJob(job.id).then(() => {
        this._fadeOutRemove(overlay, 200);
        this._showToast('Removed from queue');
        this._loadDownloads();
      }).catch(() => this._showToast('Failed to remove'));
    });

    overlay.querySelector('#cand-search-again').addEventListener('click', () => {
      Api.retryJob(job.id).then(() => {
        this._fadeOutRemove(overlay, 200);
        this._showToast('Searching again...');
        this._loadDownloads();
      }).catch(() => this._showToast('Failed to retry'));
    });

    overlay.querySelectorAll('.candidate-item').forEach(item => {
      item.addEventListener('click', () => {
        const videoId = item.dataset.videoId;
        item.style.opacity = '0.5';
        item.style.pointerEvents = 'none';
        Api.selectVideo(job.id, videoId).then(() => {
          this._fadeOutRemove(overlay, 200);
          this._showToast('Download resumed with selected source');
          this._loadDownloads();
        }).catch(() => {
          this._showToast('Failed to select');
          item.style.opacity = '';
          item.style.pointerEvents = '';
        });
      });
    });
  },

  _updateDownloadBadge(counts) {
    const active = (counts.queued || 0) + (counts.searching || 0) + (counts.downloading || 0) + (counts.tagging || 0);
    const needsSel = counts.needs_selection || 0;
    const done = counts.completed || 0;
    const total = done + active + needsSel;
    const pending = active + needsSel;
    const tab = document.querySelector('[data-tab="finder"] .tab-badge');
    if (tab) {
      // Show progress as done/total while work remains; hide once drained.
      tab.textContent = (total > 0 && pending > 0) ? (done + '/' + total) : '';
      tab.style.display = (total > 0 && pending > 0) ? '' : 'none';
    }
  },

  _pollDownloadBadge() {
    if (Store.isGuest) return;
    Api.getQueueCounts().then(counts => {
      this._updateDownloadBadge(counts);
      const active = (counts.queued || 0) + (counts.searching || 0) + (counts.downloading || 0) + (counts.tagging || 0);
      if (active > 0 && !this._downloadPollInterval) {
        this._downloadPollInterval = setInterval(() => this._pollDownloadBadge(), 5000);
      } else if (active === 0 && this._downloadPollInterval) {
        clearInterval(this._downloadPollInterval);
        this._downloadPollInterval = null;
      }
    }).catch(() => {});
  },

  async _renderFinderResults() {
    const container = this.els.content.querySelector('#finder-results');
    if (!container) return;
    // Clear the "Find music to rip" empty state once results start rendering.
    const empty = this.els.content.querySelector('#finder-empty-state');
    if (empty) empty.remove();

    const requestId = (this._finderSearchRequestId || 0) + 1;
    this._finderSearchRequestId = requestId;
    const query = this._finderQuery;
    const type = this._finderType;
    const isCurrentRequest = () => requestId === this._finderSearchRequestId
      && query === this._finderQuery
      && type === this._finderType
      && this.els.content.querySelector('#finder-results') === container;

    // Abort the in-flight stale search: without this, the old request keeps
    // queuing on the server's MusicBrainz rate gate ahead of the new one.
    if (this._finderSearchAbort) this._finderSearchAbort.abort();
    const abortCtl = new AbortController();
    this._finderSearchAbort = abortCtl;

    if (!query) {
      // Back to the real empty state (with the Bulk Search/Rip button) —
      // not a lookalike placeholder inside the results area.
      this.renderFinder();
      return;
    }

    // Skeleton rows shaped like real results (art + title + subtitle) so the
    // layout doesn't jump when the response lands. Art and trailing element
    // match the result type (artists: circle art + badge block; songs: square
    // art + download pill).
    const isArtistType = type === 'artist';
    const artClass = isArtistType ? 'finder-item-art round' : 'finder-item-art';
    const artRadius = isArtistType ? 'border-radius:50%;' : 'border-radius:10px;';
    const tail = isArtistType
      ? '<div style="display:flex;gap:6px;flex-shrink:0"><div class="skeleton" style="width:58px;height:20px;border-radius:999px"></div><div class="skeleton" style="width:34px;height:20px;border-radius:999px"></div></div>'
      : '<div class="skeleton" style="width:76px;height:28px;border-radius:999px;flex-shrink:0"></div>';
    let skeletonRows = '';
    const prevCount = (this._finderResults && this._finderResults.length) || 8;
    for (let i = 0; i < Math.min(prevCount, 12); i++) {
      skeletonRows += '<div class="finder-item finder-item-skeleton">'
        + '<div class="' + artClass + ' skeleton" style="' + artRadius + '"></div>'
        + '<div class="finder-item-info">'
        + '<div class="skeleton" style="height:14px;width:' + (45 + (i * 13) % 30) + '%"></div>'
        + '<div class="skeleton" style="height:11px;width:' + (25 + (i * 7) % 20) + '%;margin-top:6px"></div>'
        + '</div>'
        + tail
        + '</div>';
    }
    container.innerHTML = '<div class="finder-list">' + skeletonRows + '</div>';

    try {
      if (type === 'recording' || type === 'youtube') {
        let downloadJobs;
        try { downloadJobs = await Api.getQueue(); } catch(e) { downloadJobs = []; }
        if (!isCurrentRequest()) return;
        this._downloadJobs = downloadJobs;
      }
      let results;
      if (type === 'youtube') {
        results = await Api.finderYouTubeSearch(query, abortCtl.signal);
      } else {
        results = await Api.finderSearch(query, type, abortCtl.signal);
      }
      if (!isCurrentRequest()) return;
      this._finderResults = results;
      this._renderFinderResultsList(container, results);
    } catch (err) {
      if (!isCurrentRequest()) return;
      container.innerHTML = '<div class="empty-state" style="padding:40px 22px">'
        + '<div class="empty-state-text">Search failed. MusicBrainz may be rate-limited — try again in a moment.</div></div>';
    }
  },

  _renderFinderResultsList(container, results) {
    if (!results || results.length === 0) {
      container.innerHTML = '<div class="empty-state" style="padding:40px 22px">'
        + '<div class="empty-state-title">No results</div>'
        + '<div class="empty-state-text">Try different keywords</div></div>';
      return;
    }

    let html = '';

    if (this._finderType === 'recording') {
      html += '<div class="finder-results-count">' + results.length + ' song' + (results.length !== 1 ? 's' : '') + '</div>';
      html += '<div class="finder-list">';
      results.forEach(r => {
        const length = r.length > 0 ? Math.floor(r.length / 60) + ':' + String(r.length % 60).padStart(2, '0') : '';
        let statusHtml;
        if (r.inLibrary) {
          statusHtml = '<span class="finder-status-badge finder-in-library">In Library</span>';
        } else if (this._isQueued(r.artist, r.title)) {
          statusHtml = '<span class="finder-status-badge finder-in-queue">Queued</span>';
        } else {
          statusHtml = '<button class="finder-download-btn" data-action="download-song" data-artist="' + this._esc(r.artist) + '" data-title="' + this._esc(r.title) + '" data-album="' + this._esc(r.album || '') + '" data-album-mbid="' + this._esc(r.albumId || '') + '" data-length="' + (r.length || 0) + '" aria-label="Download ' + this._esc(r.title) + '" title="Download">' + Icons.download() + '<span>Download</span></button>';
        }
        html += '<div class="finder-item">'
          + '<div class="finder-item-art"><img src="' + (r.albumId ? Api.finderCoverUrl(r.albumId) : '') + '" alt="" onerror="this.style.display=\'none\'"></div>'
          + '<div class="finder-item-info">'
          + '<div class="finder-item-title">' + this._esc(r.title) + '</div>'
          + '<div class="finder-item-subtitle">' + this._esc(r.artist) + (r.album ? ' · ' + this._esc(r.album) : '') + (r.year ? ' (' + r.year + ')' : '') + '</div>'
          + '</div>'
          + (length ? '<span class="finder-duration">' + length + '</span>' : '')
          + statusHtml
          + '</div>';
      });
      html += '</div>';
    } else if (this._finderType === 'youtube') {
      html += '<div class="finder-results-count">' + results.length + ' result' + (results.length !== 1 ? 's' : '') + ' on YouTube</div>';
      html += '<div class="finder-list">';
      results.forEach(r => {
        const length = r.duration > 0 ? Math.floor(r.duration / 60) + ':' + String(r.duration % 60).padStart(2, '0') : '';
        let statusHtml;
        if (r.inLibrary) {
          statusHtml = '<span class="finder-status-badge finder-in-library">In Library</span>';
        } else if (this._isQueued(r.channel, r.title)) {
          statusHtml = '<span class="finder-status-badge finder-in-queue">Queued</span>';
        } else {
          statusHtml = '<button class="finder-download-btn" data-action="download-song" data-artist="' + this._esc(r.channel) + '" data-title="' + this._esc(r.title) + '" aria-label="Download ' + this._esc(r.title) + '" title="Download">' + Icons.download() + '<span>Download</span></button>';
        }
        html += '<div class="finder-item">'
          + '<button class="finder-preview-btn" data-preview="' + this._esc(r.videoId) + '" title="Preview" aria-label="Preview">&#9654;</button>'
          + '<div class="finder-item-art"><img src="https://i.ytimg.com/vi/' + this._esc(r.videoId) + '/default.jpg" alt="" onerror="this.style.display=\'none\'"></div>'
          + '<div class="finder-item-info">'
          + '<div class="finder-item-title">' + this._esc(r.title) + '</div>'
          + '<div class="finder-item-subtitle">' + this._esc(r.channel) + '</div>'
          + '</div>'
          + '<div class="finder-item-meta">'
          + (length ? '<span class="finder-duration">' + length + '</span>' : '')
          + '</div>'
          + statusHtml
          + '</div>';
      });
      html += '</div>';
    } else if (this._finderType === 'artist') {
      html += '<div class="finder-results-count">' + results.length + ' artist' + (results.length !== 1 ? 's' : '') + '</div>';
      html += '<div class="finder-list">';
      results.forEach(r => {
        const type = r.type ? '<span class="finder-type-badge">' + this._esc(r.type) + '</span>' : '';
        html += '<div class="finder-item finder-item-artist" data-finder-artist="' + this._esc(r.id) + '" data-finder-artist-name="' + this._esc(r.name) + '">'
          + '<div class="finder-item-art round"><img src="' + Api.artistArtUrl(r.name) + '" alt="" data-artist-art-fetch="' + this._esc(r.name) + '"></div>'
          + '<div class="finder-item-info">'
          + '<div class="finder-item-title">' + this._esc(r.name) + '</div>'
          + '<div class="finder-item-subtitle">' + (r.disambiguation ? this._esc(r.disambiguation) + ' · ' : '') + (r.country || '') + '</div>'
          + '</div>'
          + '<div class="finder-item-meta">' + type
          + (r.inLibrary ? '<span class="finder-status-badge finder-in-library">In Library</span>' : '')
          + '</div>'
          + '</div>';
      });
      html += '</div>';
    } else if (this._finderType === 'release') {
      html += '<div class="finder-results-count">' + results.length + ' album' + (results.length !== 1 ? 's' : '') + '</div>';
      html += '<div class="finder-list">';
      results.forEach(r => {
        const typeBadge = r.type ? '<span class="finder-type-badge">' + this._esc(r.type) + '</span>' : '';
        html += '<div class="finder-item" data-finder-release="' + this._esc(r.id) + '" data-finder-release-title="' + this._esc(r.title) + '" data-finder-release-artist="' + this._esc(r.artist) + '">'
          + '<div class="finder-item-art"><img src="' + Api.finderCoverUrl(r.id) + '" alt="" onerror="this.style.display=\'none\'"></div>'
          + '<div class="finder-item-info">'
          + '<div class="finder-item-title">' + this._esc(r.title) + '</div>'
          + '<div class="finder-item-subtitle">' + this._esc(r.artist) + (r.year ? ' · ' + r.year : '') + (r.trackCount ? ' · ' + r.trackCount + ' tracks' : '') + '</div>'
          + '</div>'
          + '<div class="finder-item-meta">' + typeBadge
          + (r.inLibrary ? '<span class="finder-status-badge finder-in-library">In Library</span>' : '')
          + '</div>'
          + '</div>';
      });
      html += '</div>';
    }

    container.innerHTML = html;
    this._fadeIn(container);
    this._bindFinderResults();
  },

  _bindFinderResults() {
    const container = this.els.content.querySelector('#finder-results');
    if (!container) return;

    container.addEventListener('click', async (e) => {
      const previewBtn = e.target.closest('.finder-preview-btn');
      if (previewBtn) {
        e.stopPropagation();
        this._doPreview(previewBtn);
        return;
      }

      const dlBtn = e.target.closest('[data-action="download-song"]');
      if (dlBtn) {
        if (Store.isGuest) { this._showAccountRequired(); return; }
        e.stopPropagation();
        dlBtn.disabled = true;
        const queued = await this._addToQueue({
          artist: dlBtn.dataset.artist,
          title: dlBtn.dataset.title,
          album: dlBtn.dataset.album || '',
          albumMbid: dlBtn.dataset.albumMbid || '',
          lengthSec: parseInt(dlBtn.dataset.length) || 0
        });
        if (queued) {
          const badge = document.createElement('span');
          badge.className = 'finder-status-badge finder-in-queue';
          badge.textContent = 'Queued';
          dlBtn.replaceWith(badge);
        } else {
          dlBtn.disabled = false;
        }
        return;
      }

      const artistItem = e.target.closest('.finder-item-artist');
      if (artistItem) {
        const mbid = artistItem.dataset.finderArtist;
        const name = artistItem.dataset.finderArtistName;
        if (mbid) this.navigateTo('finder-artist', { mbid, name });
        return;
      }

      const releaseItem = e.target.closest('[data-finder-release]');
      if (releaseItem) {
        const mbid = releaseItem.dataset.finderRelease;
        const title = releaseItem.dataset.finderReleaseTitle;
        const artist = releaseItem.dataset.finderReleaseArtist;
        if (mbid) this.navigateTo('finder-release', { mbid, title, artist });
        return;
      }
    });
  },

  async _doPreview(btn) {
    if (this._previewAudio) {
      this._previewAudio.pause();
      this._previewAudio = null;
    }
    const videoId = btn.dataset.preview;
    const original = btn.textContent;
    btn.textContent = '...';
    btn.disabled = true;
    try {
      const result = await Api.previewUrl(videoId);
      const streamUrl = result.url;
      if (!streamUrl) { this._showToast('Preview not available'); return; }
      const audio = new Audio(streamUrl);
      audio.volume = 0.3;
      this._previewAudio = audio;
      audio.play().catch(() => this._showToast('Preview failed'));
    } catch (e) {
      this._showToast('Preview failed');
    } finally {
      btn.textContent = original;
      btn.disabled = false;
    }
  },

  async _addToQueue(track) {
    try {
      await Api.queueAdd(track);
      this._showToast('Added to download queue');
      try { this._downloadJobs = await Api.getQueue(); } catch(e) {}
      return true;
    } catch (err) {
      const msg = err.message || 'Failed to add to queue';
      if (msg.includes('already in library') || msg.includes('already')) {
        this._showToast('Already in library');
      } else {
        this._showToast(msg);
      }
      return false;
    }
  },

  _showToast(msg) {
    this.showToast(msg);
  },

  renderFinderArtist(data) {
    this._viewTrackList = [];
    const name = data.name || 'Artist';

    if (!this._artistView) this._artistView = 'tracklist';

    let html = '<div class="page-header">'
      + '<button class="back-btn">' + Icons.chevronLeft() + '</button>'
      + '<span class="page-header-title">' + this._esc(name) + '</span>'
      + '</div>'
      + '<div class="lib-tabs">'
      + '<button class="lib-tab' + (this._artistView === 'tracklist' ? ' active' : '') + '" data-artist-tab="tracklist">Tracklist</button>'
      + '<button class="lib-tab' + (this._artistView === 'albums' ? ' active' : '') + '" data-artist-tab="albums">Albums</button>'
      + '<button class="lib-tab' + (this._artistView === 'downloads' ? ' active' : '') + '" data-artist-tab="downloads">Downloads</button>'
      + '</div>'
      + '<div id="finder-artist-content">'
      + '<div id="artist-tracklist-panel">' + this._tracklistSkeleton() + '</div>'
      + '<div id="artist-albums-panel" style="display:none"></div>'
      + '</div>';

    this.els.content.innerHTML = html;

    this.els.content.querySelectorAll('[data-artist-tab]').forEach(chip => {
      chip.addEventListener('click', () => {
        if (chip.dataset.artistTab === 'downloads') {
          this._finderTab = 'downloads';
          this.navigateTo('finder');
          return;
        }
        this._artistView = chip.dataset.artistTab;
        const tlPanel = document.getElementById('artist-tracklist-panel');
        const alPanel = document.getElementById('artist-albums-panel');
        if (tlPanel) tlPanel.style.display = this._artistView === 'tracklist' ? '' : 'none';
        if (alPanel) alPanel.style.display = this._artistView === 'albums' ? '' : 'none';
        this.els.content.querySelectorAll('[data-artist-tab]').forEach(c => c.classList.toggle('active', c.dataset.artistTab === this._artistView));
        if (this._artistView === 'albums' && alPanel && !alPanel.hasChildNodes()) {
          this._renderArtistAlbums(alPanel, this._artistReleases);
        }
      });
    });

    this._artistReleases = null;
    this._artistTrackCache = null;
    this._artistTrackFetching = false;
    Api.finderArtistReleases(data.mbid).then(releases => {
      const tlPanel = document.getElementById('artist-tracklist-panel');
      if (!tlPanel) return;

      if (!releases || releases.length === 0) {
        tlPanel.innerHTML = '<div class="empty-state" style="padding:40px 22px">'
          + '<div class="empty-state-text">No releases found for this artist</div></div>';
        return;
      }

      this._artistReleases = releases;
      this._renderArtistTracklist(tlPanel, releases, name);
    }).catch(() => {
      const tlPanel = document.getElementById('artist-tracklist-panel');
      if (tlPanel) tlPanel.innerHTML = '<div class="empty-state-text">Failed to load releases</div>';
    });
  },

  _renderArtistAlbums(container, releases) {
    let rhtml = '<div class="finder-results-count">' + releases.length + ' release' + (releases.length !== 1 ? 's' : '') + '</div>';
    rhtml += '<div class="scroll-row" style="flex-wrap:wrap">';
    releases.forEach(r => {
      const typeLabel = r.type || '';
      rhtml += '<div class="card" data-finder-release="' + this._esc(r.id) + '" data-finder-release-title="' + this._esc(r.title) + '" data-finder-release-artist="' + this._esc(r.artist) + '">'
        + '<div class="card-art"><img src="' + Api.finderCoverUrl(r.id) + '" alt="" onerror="this.style.display=\'none\'"></div>'
        + '<div class="card-title">' + this._esc(r.title) + '</div>'
        + '<div class="card-subtitle">' + (r.year || '') + (typeLabel && r.year ? ' · ' : '') + (typeLabel ? typeLabel : '') + '</div>'
        + '</div>';
    });
    rhtml += '</div>';

    container.innerHTML = rhtml;

    container.querySelectorAll('[data-finder-release]').forEach(el => {
      el.addEventListener('click', () => {
        this.navigateTo('finder-release', {
          mbid: el.dataset.finderRelease,
          title: el.dataset.finderReleaseTitle,
          artist: el.dataset.finderReleaseArtist
        });
      });
    });
  },

  async _renderArtistTracklist(container, releases, artistName) {
    if (this._artistTrackCache) {
      this._renderArtistTracklistDOM(container, this._artistTrackCache, this._artistTrackTotal, releases, artistName);
      return;
    }
    if (this._artistTrackFetching) return;
    this._artistTrackFetching = true;
    this._artistTrackOffset = 0;
    this._artistTrackCache = [];
    this._artistTrackTotal = 0;

    container.innerHTML = '<div id="tracklist-loading">'
      + '<div class="tracklist-toolbar">'
      + '<div style="max-width:280px;flex:1">'
      + '<div class="progress-bar-track"><div class="progress-bar-fill" style="animation:progress-pulse 1.8s ease-in-out infinite"></div></div>'
      + '<div style="color:var(--text3);font-size:13px;margin-top:10px;text-align:center">Finding popular tracks&hellip; this can take a moment for artists with large catalogs.</div>'
      + '</div>'
      + '</div>'
      + this._tracklistSkeleton(10)
      + '</div>';

    const page = await Api.finderArtistTracks(releases[0].artistId || '', artistName, 0).catch(() => null);
    this._artistTrackFetching = false;

    if (!page || !page.tracks || page.tracks.length === 0) {
      if (this._artistView === 'tracklist' && this._artistTrackCache.length === 0) {
        container.innerHTML = '<div class="empty-state" style="padding:40px 22px">'
          + '<div class="empty-state-text">' + (page === null ? 'Failed to load tracks' : 'No tracks found') + '</div>'
          + (page === null
            ? '<button class="settings-btn settings-btn-primary" id="artist-tracks-retry" style="margin-top:14px">Retry</button>'
            : '')
          + '</div>';
        const retryBtn = container.querySelector('#artist-tracks-retry');
        if (retryBtn) retryBtn.addEventListener('click', () => {
          this._artistTrackCache = null;
          this._renderArtistTracklist(container, releases, artistName);
        });
      }
      return;
    }

    this._artistTrackCache = page.tracks;
    this._artistTrackTotal = page.total;
    this._artistTrackOffset = 100;
    if (this._artistView === 'tracklist') {
      this._renderArtistTracklistDOM(container, this._artistTrackCache, this._artistTrackTotal, releases, artistName);
    }
  },

  // Skeleton rows shaped like finder-track-row (num + title/album + length +
  // download pill) for the artist tracklist while it loads.
  _tracklistSkeleton(rows) {
    let html = '<div class="finder-tracklist">';
    for (let i = 0; i < (rows || 10); i++) {
      html += '<div class="finder-track-row">'
        + '<div class="skeleton" style="width:18px;height:14px;flex-shrink:0"></div>'
        + '<div class="finder-track-info">'
        + '<div class="skeleton" style="height:14px;width:' + (40 + (i * 11) % 30) + '%"></div>'
        + '<div class="skeleton" style="height:11px;width:' + (22 + (i * 7) % 18) + '%;margin-top:5px"></div>'
        + '</div>'
        + '<div class="skeleton" style="width:38px;height:13px;flex-shrink:0"></div>'
        + '<div class="skeleton" style="width:76px;height:28px;border-radius:999px;flex-shrink:0"></div>'
        + '</div>';
    }
    return html + '</div>';
  },

  _renderArtistTracklistDOM(container, allTracks, totalCount, releases, artistName) {
    const hasMore = allTracks.length < totalCount;
    let html = '<div class="tracklist-toolbar">'
      + '<div class="search-container finder-search-container">'
      + '<span class="search-icon">' + Icons.search() + '</span>'
      + '<input class="search-input artist-tracklist-search" type="search" enterkeyhint="search" placeholder="Filter tracks...">'
      + '</div>'
      + (hasMore ? '<button class="finder-load-more-btn" id="btn-load-more-tracks"><span>Load More</span></button>' : '')
      + '</div>';
    html += '<div class="finder-results-count" style="font-size:15px;text-align:right;padding:12px var(--page-margin) var(--sp-2);color:var(--text1)">' + allTracks.length + ' unique track' + (allTracks.length !== 1 ? 's' : '') + '</div>';
    html += '<div class="finder-tracklist">';
    allTracks.forEach((t, i) => {
      const length = t.length > 0 ? Math.floor(t.length / 60) + ':' + String(t.length % 60).padStart(2, '0') : '';
      let statusHtml;
      if (t.inLibrary) {
        statusHtml = '<span class="finder-status-badge finder-in-own-library">In Library</span>';
      } else if (this._isQueued(t.artist, t.title)) {
        statusHtml = '<span class="finder-status-badge finder-in-queue">Queued</span>';
      } else {
        statusHtml = '<button class="finder-download-btn finder-track-dl" data-action="download-song" data-artist="' + this._esc(t.artist) + '" data-title="' + this._esc(t.title) + '" data-album="' + this._esc(t.album) + '" data-album-mbid="' + this._esc(t.albumId) + '" data-track-number="' + (t.position || (i+1)) + '" data-track-total="0" data-length="' + (t.length || 0) + '" title="Download">' + Icons.download() + '<span>Download</span></button>';
      }
      html += '<div class="finder-track-row" data-track-search="' + this._esc((t.title + ' ' + t.album + ' ' + t.artist).toLowerCase()) + '">'
        + '<div class="finder-track-num">' + (i + 1) + '</div>'
        + '<div class="finder-track-info">'
        + '<div class="finder-track-title">' + this._esc(t.title) + '</div>'
        + '<div class="finder-track-artist">' + this._esc(t.album || '') + '</div>'
        + '</div>'
        + (length ? '<div class="finder-track-length">' + length + '</div>' : '')
        + statusHtml
        + '</div>';
    });
    html += '</div>';

    container.innerHTML = html;

    const loadMoreBtn = container.querySelector('#btn-load-more-tracks');
    if (loadMoreBtn) {
      loadMoreBtn.addEventListener('click', async () => {
        loadMoreBtn.disabled = true;
        loadMoreBtn.innerHTML = '<div class="progress-bar-track" style="width:80px"><div class="progress-bar-fill" style="animation:progress-pulse 1.8s ease-in-out infinite"></div></div>';
        const page = await Api.finderArtistTracks(releases[0].artistId || '', artistName, this._artistTrackOffset).catch(() => null);
        if (page && page.tracks && page.tracks.length > 0) {
          page.tracks.forEach(t => {
            const key = t.title.toLowerCase();
            if (!this._artistTrackCache.find(c => c.title.toLowerCase() === key)) {
              this._artistTrackCache.push(t);
            }
          });
          this._artistTrackOffset += 100;
        }
        this._renderArtistTracklistDOM(container, this._artistTrackCache, this._artistTrackTotal, releases, artistName);
      });
    }

    const searchInput = container.querySelector('.artist-tracklist-search');
    if (searchInput) {
      searchInput.addEventListener('input', () => {
        const q = searchInput.value.trim().toLowerCase();
        const countEl = container.querySelector('.finder-results-count');
        let visible = 0;
        container.querySelectorAll('.finder-track-row').forEach(row => {
          const match = !q || (row.dataset.trackSearch || '').includes(q);
          row.style.display = match ? '' : 'none';
          if (match) visible++;
        });
        if (countEl) countEl.textContent = q ? visible + ' of ' + allTracks.length + ' tracks' : allTracks.length + ' unique track' + (allTracks.length !== 1 ? 's' : '');
      });
    }

    container.querySelectorAll('.finder-track-dl').forEach(btn => {
      btn.addEventListener('click', async (e) => {
        e.stopPropagation();
        btn.disabled = true;
        const queued = await this._addToQueue({
          artist: btn.dataset.artist,
          title: btn.dataset.title,
          album: btn.dataset.album || '',
          albumMbid: btn.dataset.albumMbid || '',
          trackNumber: parseInt(btn.dataset.trackNumber) || 0,
          trackTotal: parseInt(btn.dataset.trackTotal) || 0,
          lengthSec: parseInt(btn.dataset.length) || 0
        });
        if (queued) {
          const badge = document.createElement('span');
          badge.className = 'finder-status-badge finder-in-queue';
          badge.textContent = 'Queued';
          btn.replaceWith(badge);
        } else {
          btn.disabled = false;
        }
      });
    });
  },

  renderFinderRelease(data) {
    this._viewTrackList = [];
    const title = data.title || 'Album';
    const artist = data.artist || '';

    let html = '<div class="detail-hero">'
      + '<button class="back-btn">' + Icons.chevronLeft() + '</button>'
      + '<div class="detail-hero-overlay"></div>'
      + '<div class="finder-hero-art"><img src="' + Api.finderCoverUrl(data.mbid) + '" alt="" onerror="this.style.display=\'none\'"></div>'
      + '<div class="detail-hero-info">'
      + '<div class="detail-hero-text">'
      + '<div class="detail-hero-title">' + this._esc(title) + '</div>'
      + '<div class="detail-hero-meta">' + this._esc(artist) + '</div>'
      + '</div></div></div>'
      + '<div id="finder-release-actions" style="display:none;padding:0 22px 8px"></div>'
      + '<div id="finder-release-content"><div class="loading-spinner" style="margin:40px auto"></div><div style="text-align:center;color:var(--text3);font-size:13px;margin-top:12px">Loading track listing&hellip; this can take a moment.</div></div>';

    this.els.content.innerHTML = html;

    Api.finderReleaseTracks(data.mbid).then(tracks => {
      const container = document.getElementById('finder-release-content');
      if (!container) return;

      if (!tracks || tracks.length === 0) {
        container.innerHTML = '<div class="empty-state" style="padding:40px 22px">'
          + '<div class="empty-state-text">No track listing available</div></div>';
        return;
      }

      const actionsEl = document.getElementById('finder-release-actions');
      if (actionsEl) {
        actionsEl.style.display = '';
        actionsEl.innerHTML = '<button class="settings-btn settings-btn-primary" id="btn-download-album" style="margin-bottom:8px">' + Icons.download() + '<span>Download All Tracks</span></button>';
        document.getElementById('btn-download-album').addEventListener('click', () => {
          if (Store.isGuest) { this._showAccountRequired(); return; }
          const trackList = tracks.map((t, i) => ({
            artist: t.artist || artist,
            title: t.title,
            album: title,
            albumMbid: data.mbid,
            trackNumber: t.position || (i + 1),
            trackTotal: tracks.length,
            lengthSec: t.length || 0
          }));
          Api.queueAddBatch(trackList).then(() => {
            this._showToast(tracks.length + ' tracks added');
          }).catch(() => {
            this._showToast('Failed to add tracks to queue');
          });
        });
      }

      let thtml = '<div class="finder-tracklist">';
      tracks.forEach((t, i) => {
        const length = t.length > 0 ? Math.floor(t.length / 60) + ':' + String(t.length % 60).padStart(2, '0') : '';
        const trackArtist = t.artist || artist;
        let statusHtml;
        if (t.inLibrary) {
          statusHtml = '<span class="finder-status-badge finder-in-own-library">In Library</span>';
        } else if (this._isQueued(trackArtist, t.title)) {
          statusHtml = '<span class="finder-status-badge finder-in-queue">Queued</span>';
        } else {
          statusHtml = '<button class="finder-download-btn finder-track-dl" data-action="download-song" data-artist="' + this._esc(trackArtist) + '" data-title="' + this._esc(t.title) + '" data-album="' + this._esc(title) + '" data-album-mbid="' + this._esc(data.mbid) + '" data-track-number="' + (t.position || (i+1)) + '" data-track-total="' + tracks.length + '" data-length="' + (t.length || 0) + '" title="Download">' + Icons.download() + '<span>Download</span></button>';
        }
        thtml += '<div class="finder-track-row">'
          + '<div class="finder-track-num">' + t.position + '</div>'
          + '<div class="finder-track-info">'
          + '<div class="finder-track-title">' + this._esc(t.title) + '</div>'
          + (t.artist && t.artist !== artist ? '<div class="finder-track-artist">' + this._esc(t.artist) + '</div>' : '')
          + '</div>'
          + (length ? '<div class="finder-track-length">' + length + '</div>' : '')
          + statusHtml
          + '</div>';
      });
      thtml += '</div>';

      container.innerHTML = thtml;

      container.querySelectorAll('.finder-track-dl').forEach(btn => {
        btn.addEventListener('click', async (e) => {
          e.stopPropagation();
          btn.disabled = true;
          const queued = await this._addToQueue({
            artist: btn.dataset.artist,
            title: btn.dataset.title,
            album: btn.dataset.album || '',
            albumMbid: btn.dataset.albumMbid || '',
            trackNumber: parseInt(btn.dataset.trackNumber) || 0,
            trackTotal: parseInt(btn.dataset.trackTotal) || 0,
            lengthSec: parseInt(btn.dataset.length) || 0
          });
          if (queued) {
            const badge = document.createElement('span');
            badge.className = 'finder-status-badge finder-in-queue';
            badge.textContent = 'Queued';
            btn.replaceWith(badge);
          } else {
            btn.disabled = false;
          }
        });
      });
    }).catch(() => {
      const container = document.getElementById('finder-release-content');
      if (container) container.innerHTML = '<div class="empty-state-text">Failed to load tracks</div>';
    });
  },

});
