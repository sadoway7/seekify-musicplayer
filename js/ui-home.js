// ============================================
// ui-home.js - extracted from ui.js
// ============================================
Object.assign(UI, {

  // Rescan the library from the Options menu. POST /api/scan is admin-gated;
  // the scan itself is additive (new/changed files only).
  _rescanLibrary() {
    Api.scan()
      .then(() => { if (UI.showToast) UI.showToast('Library rescan started'); })
      .catch(() => { if (UI.showToast) UI.showToast('Rescan failed - are you an admin?'); });
  },

  // Editable Web UI port (desktop shell only, admins). Saves to the desktop
  // .env, then restarts Seekify so the new port takes effect.
  _showWebUIPortModal() {
    if (document.getElementById('webui-port-modal')) return;
    const url = String(window.DESKTOP_WEBUI_URL || '');
    let cur = '8081';
    try { cur = new URL(url).port || '8081'; } catch (e) {}
    const wrap = document.createElement('div');
    wrap.id = 'webui-port-modal';
    wrap.className = 'modal-overlay';
    wrap.innerHTML = '<div class="modal-sheet" style="max-width:400px">'
      + '<div class="modal-handle"></div>'
      + '<h3 class="modal-title">Web UI port</h3>'
      + '<div style="padding:0 20px 8px;font-size:14px;color:var(--text-secondary,#aaa);line-height:1.6">Other devices reach Seekify at:</div>'
      + '<div style="padding:0 20px;display:flex;align-items:center;gap:8px">'
      + '<span id="webui-port-url" style="user-select:all;font-size:13px;word-break:break-all;flex:1">' + url.replace(/:\d+$/, ':' + cur) + '</span>'
      + '<button class="settings-btn" id="webui-port-copy">Copy</button>'
      + '</div>'
      + '<div style="padding:8px 20px 16px;display:flex;flex-direction:column;gap:10px">'
      + '<input id="webui-port-input" class="settings-input" type="number" min="1024" max="65535" value="' + cur + '" inputmode="numeric">'
      + '<div style="font-size:12px;opacity:.75">Saving requires a restart of Seekify. Playback stops briefly, then the window reopens on the new port.</div>'
      + '<div id="webui-port-error" hidden style="font-size:13px;color:#e5484d"></div>'
      + '<div class="settings-actions">'
      + '<button class="settings-btn" id="webui-port-cancel">Cancel</button>'
      + '<button class="settings-btn settings-btn-primary" id="webui-port-save">Save &amp; restart</button>'
      + '</div>'
      + '</div>'
      + '</div>';
    document.body.appendChild(wrap);
    const close = () => {
      wrap.classList.add('modalFadeOut');
      setTimeout(() => wrap.remove(), 250);
    };
    wrap.querySelector('#webui-port-cancel').addEventListener('click', close);
    // Keep the shown address (and what Copy grabs) in sync with the port field,
    // so copying after editing - even before saving - yields the new address.
    const addrWith = (port) => url.replace(/:\d+$/, ':' + port);
    const portInput = wrap.querySelector('#webui-port-input');
    portInput.addEventListener('input', () => {
      wrap.querySelector('#webui-port-url').textContent = addrWith(portInput.value.trim() || cur);
    });
    wrap.querySelector('#webui-port-copy').addEventListener('click', () => {
      const addr = addrWith(portInput.value.trim() || cur);
      const done = () => { if (typeof UI !== 'undefined' && UI.showToast) UI.showToast('Copied ' + addr); };
      if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(addr).then(done, done);
      else done();
    });
    wrap.querySelector('#webui-port-save').addEventListener('click', async () => {
      const port = parseInt(wrap.querySelector('#webui-port-input').value, 10);
      const err = wrap.querySelector('#webui-port-error');
      if (!Number.isInteger(port) || port < 1024 || port > 65535) {
        err.textContent = 'Pick a port between 1024 and 65535.';
        err.hidden = false;
        return;
      }
      try {
        let res = await fetch('/api/desktop/port', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ port }) });
        if (!res.ok) throw new Error(await res.text());
        await fetch('/api/window/restart', { method: 'POST' });
        close();
      } catch (e) {
        err.textContent = 'Could not save - try again.';
        err.hidden = false;
      }
    });
  },

  homeSkeleton() {
    let html = '<div class="skeleton-home">';
    html += '<div class="skeleton-search"></div>';
    for (let s = 0; s < 3; s++) {
      html += '<div class="skeleton-section">';
      html += '<div class="skeleton-section-title"></div>';
      if (s === 0) {
        html += '<div class="skeleton-grid">';
        for (let i = 0; i < 6; i++) html += '<div class="skeleton-grid-item"></div>';
        html += '</div>';
      } else {
        html += '<div class="skeleton-row">';
        for (let i = 0; i < 5; i++) {
          html += '<div class="skeleton-card">'
            + '<div class="skeleton-card-art"></div>'
            + '<div class="skeleton-card-line"></div>'
            + '<div class="skeleton-card-line"></div>'
            + '</div>';
        }
        html += '</div>';
      }
      html += '</div>';
    }
    html += '</div>';
    this.els.content.innerHTML = html;
  },

  renderHome() {
    this._viewTrackList = [];
    this._renderHomeContent();

    let homeRenderPending = false;
    const scheduleHomeRender = () => {
      if (!homeRenderPending) {
        homeRenderPending = true;
        requestAnimationFrame(() => {
          homeRenderPending = false;
          if (Store.currentView === 'home') this._renderHomeContent();
        });
      }
    };

    // Boot just fetched the library; re-download only if it's stale. The
    // stats-poll path (app.js) refreshes on version bumps regardless.
    if (!Store.library || Date.now() - (Store._libAt || 0) > 15000) {
      Store.refreshLibrary().then(scheduleHomeRender);
    } else {
      scheduleHomeRender();
    }
    // Same freshness rule for recents and review counts: Store.init fetched
    // them moments ago, so re-fetching here just schedules extra full home
    // re-renders that can close a menu or wipe a half-typed search.
    if (!Store.isGuest) {
      if (Store.recent && Date.now() - (Store._recentAt || 0) < 15000) {
        scheduleHomeRender();
      } else {
        Store.refreshRecent().then(() => {
          Store._recentAt = Date.now();
          scheduleHomeRender();
        });
      }
    }
    if (Store.isAdmin) {
      if (Store.reviewCounts && Date.now() - (Store._reviewAt || 0) < 15000) {
        scheduleHomeRender();
      } else {
        Api.getReviewCounts().then(counts => {
          Store.reviewCounts = counts;
          Store._reviewAt = Date.now();
          scheduleHomeRender();
        }).catch(() => {});
      }
    }
  },

  _renderHomeContent() {
    let html = '';

    html += '<div class="home-top-row">'
      + '<div class="home-menu-wrap" id="home-menu-wrap">'
      + '<button class="home-menu-btn" id="home-menu-btn" aria-label="Menu"><svg viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="12" r="4"/></svg></button>'
      + '<div class="home-menu-dropdown" id="home-menu-dropdown">'
      + '<div class="home-menu-label">Options</div>'
      + '<div class="home-menu-item" data-action="homepage-layout">' + Icons.grid() + '<span>Home Layout</span></div>'
      + (Store.isGuest ? '' : '<div class="home-menu-divider"></div>'
        + '<div class="home-menu-item" data-action="my-account">' + Icons.person() + '<span>My Account</span></div>'
        + (Store.isAdmin ? '<div class="home-menu-item" data-action="settings">' + Icons.settings() + '<span>Admin Settings</span></div>' : ''))
      + '<div class="home-menu-divider"></div>'
      + (Store.isGuest
          ? '<div class="home-menu-item" data-action="login">' + Icons.circle() + '<span>Log in</span></div>'
            + (Store.registrationMode !== 'off' ? '<div class="home-menu-item" data-action="register">' + Icons.plus() + '<span>Register</span></div>' : '')
          : '<div class="home-menu-item" data-action="logout">' + Icons.circle() + '<span>Log out (' + (Store.user.username || '') + ')</span></div>')
      + '<div class="home-menu-divider"></div>'
      + '<div class="home-menu-item" data-action="data-saver"><div class="stoggle' + (Api.dataSaver() ? ' active' : '') + '"><div class="stoggle-track"><div class="stoggle-knob"></div></div></div><span>Save bandwidth</span></div>'
      // Desktop shell only (set by js/desktop-frame.js); never rendered for
      // remote browser users. Server-constructed URL, safe to interpolate.
      + (window.DESKTOP_WEBUI_URL ? '<div class="home-menu-divider"></div>'
        + '<div class="home-menu-item" data-action="copy-webui" title="' + (Store.isAdmin ? 'Click to change' : 'Click to copy') + '">' + Icons.circle() + '<span>Web UI: ' + window.DESKTOP_WEBUI_URL + '</span>' + (Store.isAdmin ? '<span style="font-size:11px;opacity:.7;margin-left:6px">edit</span>' : '') + '</div>' : '')
      + '</div>'
      + '</div>'
      + '<div class="home-search-bar" id="home-search-bar">'
      + '<span class="search-icon">' + Icons.search() + '</span>'
      + '<input class="search-input" type="search" enterkeyhint="search" placeholder="Search library...">'
      + '</div>'
      + '</div>';

    const layout = Store.getHomeLayout();
    const sectionRenderers = {
      'recent': () => this._homeRecent(),
      'artists': () => this._homeArtists(),
      'albums': () => this._homeAlbums(),
      'new-songs': () => this._homeNewSongs(),
      'playlists': () => this._homePlaylists(),
      'needs-review': () => this._homeNeedsReview(),
      'favorites': () => this._homeFavorites()
    };

    const sections = [];
    layout.forEach(s => {
      if (!s.enabled) return;
      const renderer = sectionRenderers[s.id];
      if (!renderer) return;
      const rendered = renderer();
      if (rendered) sections.push(rendered);
    });

    html += sections.join('');

    if (Store.library.tracks.length === 0) {
      html += this._emptyState('No music yet', 'Add music files and rescan to get started', Icons.music());
    }

    this.els.content.innerHTML = html;

    if (window.ShuffleDie) window.ShuffleDie.mountAll(this.els.content);
    this._bindHomeEvents();
  },

  _homeRecent() {
    if (Store.isGuest) {
      const reg = Store.registrationMode && Store.registrationMode !== 'off';
      let cta = '<div class="home-cta-banner" style="position:relative;margin-top:24px;overflow:hidden;background:var(--l1);min-height:144px;display:flex;align-items:center">';
      // Accent glow tints the banner backdrop.
      cta += '<div style="position:absolute;inset:0;background:radial-gradient(120% 160% at 6% 35%, rgba(212,240,64,.13), transparent 55%);pointer-events:none"></div>';
      // Logo as a large faded tilted backdrop on the right; screen blend drops the icon's black bg.
      cta += '<img src="/icon.png" alt="" aria-hidden="true" style="position:absolute;right:-6px;top:50%;transform:translateY(-50%) rotate(-15deg);width:232px;height:232px;opacity:.30;mix-blend-mode:screen;pointer-events:none">';
      // Content stacks left (block, not a flex row) so the capsule never gets
      // pushed over the logo on the right.
      cta += '<div style="position:relative;z-index:1;padding:24px 28px;width:100%">';
      // Wordmark - italic, slanted, hard layered drop shadow = sticker/bomb vibe.
      cta += '<div style="display:inline-block;font-style:italic;font-weight:800;font-size:42px;line-height:.95;letter-spacing:-0.025em;text-shadow:2px 2px 0 rgba(0,0,0,.55),4px 4px 0 rgba(0,0,0,.3);transform:rotate(-2deg);transform-origin:left center;margin-bottom:12px"><span style="color:var(--accent)">Seek</span><span style="color:var(--text-primary)">ify</span></div>';
      cta += '<div style="font-size:15px;line-height:1.45;color:var(--text-secondary);max-width:360px;margin-bottom:18px">Log in to track your listening, save favorites, and build playlists.</div>';
      // Integrated capsule action bar - buttons share one shell, no individual borders.
      cta += '<div style="display:inline-flex;align-items:stretch;background:var(--bg);border-radius:999px;padding:4px;box-shadow:var(--shadow-deep)">';
      cta += '<button id="home-cta-login" style="padding:11px 26px;border:none;border-radius:999px;background:var(--text-primary);color:var(--bg);font-family:var(--ff);font-size:14px;font-weight:700;cursor:pointer">Log in</button>';
      if (reg) {
        cta += '<button id="home-cta-register" style="padding:11px 26px;border:none;border-radius:999px;background:transparent;color:var(--text-primary);font-family:var(--ff);font-size:14px;font-weight:600;cursor:pointer">Create account</button>';
      }
      cta += '</div></div></div>';
      // Guests still get a playable strip below the banner so the page
      // doesn't feel empty - random picks each load, with cover art.
      const withArt = Store.library.tracks.filter(t => t.artist && t.artist !== 'Unknown' && t.albumID && Store.getAlbum(t.albumID) && Store.getAlbum(t.albumID).hasCover);
      if (withArt.length > 0) {
        const pool = withArt.slice();
        // Fill exactly one row: shuffle card + (cols-1) picks, matching the
        // grid breakpoints (3/4/5/7 columns) so wide screens never get an
        // orphan card spilling onto a second row.
        const cols = window.innerWidth >= 1440 ? 7 : window.innerWidth >= 1024 ? 5 : window.innerWidth >= 768 ? 4 : 3;
        const max = Math.min(pool.length, cols - 1);
        const picks = [];
        while (picks.length < max) picks.push(pool.splice(Math.floor(Math.random() * pool.length), 1)[0]);
        let sample = '<div class="mega-title" style="margin-top:24px"><span>Recently Played</span></div>';
        sample += '<div class="quick-play-grid" style="margin-top:24px">';
        sample += '<div class="quick-play-card quick-play-card-shuffle" data-action="shuffle-all" aria-label="Shuffle all">'
          + '<div class="quick-play-art">'
          + '<div class="shuffle-die-stage">'
          + '<img class="shuffle-die-fallback" src="/assets/shuffle-die.png" alt="" aria-hidden="true">'
          + '<canvas class="shuffle-die-canvas" aria-hidden="true"></canvas>'
          + '</div></div>'
          + '</div>';
        picks.forEach(t => {
          sample += '<div class="quick-play-card quick-play-card-recent" data-track-id="' + t.id + '" data-album-id="' + (t.albumID || t.id) + '">'
            + '<div class="quick-play-art"><img src="' + Api.coverUrl(t.albumID) + '" alt=""></div>'
            + '<div class="quick-play-title">' + this._esc(this._trackTitle(t)) + '</div>'
            + '</div>';
        });
        sample += '</div>';
        cta += sample;
      }
      return cta;
    }
    const recentTracks = Store.recent.map(id => Store.getTrack(id)).filter(Boolean);
    const currentTrack = Player.getCurrentTrack();

    const recentCards = [];
    const seenTracks = new Set();
    recentTracks.forEach(t => {
      if (!seenTracks.has(t.id)) {
        seenTracks.add(t.id);
        recentCards.push({ type: 'track', name: this._trackTitle(t), id: t.id, albumID: t.albumID });
      }
    });

    if (recentCards.length === 0) {
      // No listening history yet (fresh user): still render the row so the
      // shuffle die and the recently-added entry points are visible -
      // populated with the newest tracks in the library.
      Store.library.tracks
        .filter(t => t.artist && t.artist !== '' && t.albumID)
        .sort((a, b) => (b.modTime || 0) - (a.modTime || 0))
        .slice(0, 24)
        .forEach(t => recentCards.push({ type: 'track', name: this._trackTitle(t), id: t.id, albumID: t.albumID }));
      if (recentCards.length === 0) return '';
    }

    let html = '';
    html += '<div class="mega-title"><span>Listen Again</span></div>';
    html += '<div class="quick-play-grid" style="margin-top:24px">';

    html += '<div class="quick-play-card quick-play-card-shuffle" data-action="shuffle-all" aria-label="Shuffle all">'
      + '<div class="quick-play-art">'
      + '<div class="shuffle-die-stage">'
      + '<img class="shuffle-die-fallback" src="/assets/shuffle-die.png" alt="" aria-hidden="true">'
      + '<canvas class="shuffle-die-canvas" aria-hidden="true"></canvas>'
      + '</div></div>'
      + '</div>';

    const cols = window.innerWidth >= 1440 ? 7 : window.innerWidth >= 1024 ? 5 : window.innerWidth >= 768 ? 4 : 3;
    const maxRecent = cols * 2 - 2; // 2 rows minus shuffle-all and recently-added cards
    let addedRecent = 0;
    recentCards.forEach(c => {
      if (addedRecent >= maxRecent) return;
      addedRecent++;
      const isNowPlaying = currentTrack && c.id === currentTrack.id;
      const artInner = '<img src="' + Api.coverUrl(c.albumID || c.id) + '" alt="">';
      const nowPlayingBadge = isNowPlaying
        ? '<div class="quick-play-playing"><div class="eq"><div class="eqb" style="height:5px"></div><div class="eqb" style="height:11px"></div><div class="eqb" style="height:7px"></div></div></div>'
        : '';
      const cardClass = isNowPlaying ? ' quick-play-card-now' : '';
      html += '<div class="quick-play-card quick-play-card-recent' + cardClass + '" data-track-id="' + c.id + '" data-album-id="' + (c.albumID || c.id) + '">'
        + '<div class="quick-play-art">' + artInner + nowPlayingBadge + '</div>'
        + '<div class="quick-play-title">' + this._esc(c.name) + '</div>'
        + '</div>';
    });

    html += '<div class="quick-play-card quick-play-card-all" data-action="shuffle-recent">'
      + '<div class="quick-play-art" style="background:#0d0d0d;display:flex;align-items:center;justify-content:center">'
      + '<div style="position:absolute;bottom:0;left:0;right:0;height:55%;background:linear-gradient(175deg, rgba(220,50,80,0.35), rgba(50,100,220,0.25));pointer-events:none"></div>'
      + '<div style="position:absolute;top:-4px;right:-10px;width:40px;height:40px;background:rgba(220,50,80,0.6);border-radius:50%;pointer-events:none"></div>'
      + '<div style="position:absolute;bottom:28px;left:-6px;width:24px;height:24px;background:rgba(50,140,220,0.5);pointer-events:none"></div>'
      + '<div style="position:absolute;inset:0;display:flex;align-items:center;justify-content:center;overflow:hidden"><span style="font-family:Impact,Haettenschweiler,Arial Black,sans-serif;font-size:100px;font-weight:900;color:rgba(255,255,255,0.35);transform:rotate(-10deg);line-height:0.85;letter-spacing:-0.04em;display:block;margin-top:-8px;-webkit-text-stroke:1px rgba(255,255,255,0.08)">100</span></div></div>'
      + '<div class="quick-play-title" style="background:none;padding-top:38px;font-size:10px;font-weight:700;letter-spacing:0.06em;text-transform:uppercase;color:rgba(255,255,255,0.7);line-height:1.3;white-space:normal">Recently<br>Added</div>'
      + '</div>';

    html += '</div>';
    return html;
  },

  _homeArtists() {
    const artistsWithArt = new Set(Store.library.albums
      .filter(a => a.hasCover && a.artist)
      .map(a => a.artist.trim().toLowerCase()));
    const namedArtists = Store.library.artists.filter(a => {
      return a.name && a.name !== 'Unknown' && artistsWithArt.has(a.name.trim().toLowerCase());
    });
    const artistLimit = window.innerWidth >= 768 ? 10 : 6;
    const newArtists = namedArtists.sort((a, b) => {
      return this._homeDiscoveryScore(a.name) - this._homeDiscoveryScore(b.name) || a.name.localeCompare(b.name);
    }).slice(0, artistLimit);
    if (newArtists.length === 0) return '';
    let html = '<div class="mega-title"><span>Artists</span>'
      + '<button class="section-header-link" data-library-filter="artists">Browse by artist</button></div>';
    html += '<div class="scroll-row artist-row">';
    newArtists.forEach(a => {
      html += '<div class="quick-play-card-inline artist-pill" data-type="artist" data-id="' + this._esc(a.name) + '">'
        + '<div class="quick-play-art"><img src="' + Api.artistArtUrl(a.name) + '" alt=""></div>'
        + '<div class="quick-play-title">' + this._esc(a.name) + '</div>'
        + '</div>';
    });
    html += '</div>';
    return html;
  },

  _homeAlbums() {
    const namedAlbums = Store.library.albums.filter(a => {
      return a.hasCover && a.name && a.name !== 'Unknown';
    });
    if (namedAlbums.length === 0) return '';
    let html = '<div class="mega-title"><span>Albums</span>'
      + '<button class="section-header-link" data-library-filter="albums">Browse by album</button></div>';
    const shuffledAlbums = namedAlbums.sort((a, b) => {
      return this._homeDiscoveryScore(a.id) - this._homeDiscoveryScore(b.id) || a.id.localeCompare(b.id);
    }).slice(0, 15);
    html += '<div class="scroll-row">';
    shuffledAlbums.forEach(a => {
      html += '<div class="card" data-album-id="' + a.id + '">'
        + '<div class="card-art"><img src="' + Api.coverUrl(a.id) + '" alt=""></div>'
        + '<div class="card-title">' + this._esc(a.name) + '</div>'
        + '<div class="card-subtitle">' + this._esc(a.artist) + '</div>'
        + '</div>';
    });
    html += '</div>';
    return html;
  },

  _homeNewSongs() {
    const allTracks = Store.library.tracks.slice();
    const sortedNew = allTracks.filter(t => t.artist && t.artist !== '').sort((a, b) => (b.modTime || 0) - (a.modTime || 0));
    const newLimit = this._newSongsLimit || (window.innerWidth >= 768 ? 18 : 6);
    const newTracks = sortedNew.slice(0, newLimit);
    if (newTracks.length === 0) return '';
    let html = '<div class="mega-title"><span>New Songs</span></div>';
    html += '<div class="home-track-grid">' + this.renderTrackList(newTracks, { showArt: true }) + '</div>';
    if (sortedNew.length > newLimit) {
      html += '<button class="btn-text show-more-btn" data-action="show-more-new">Show more</button>';
    }
    return html;
  },

  _homePlaylists() {
    if (Store.playlists.length === 0) return '';
    let html = '<div class="mega-title"><span>Playlists</span></div>';
    html += '<div class="home-playlist-grid">';
    Store.playlists.slice(0, 6).forEach(p => {
      const pTracks = p.trackIds.map(tid => Store.getTrack(tid)).filter(Boolean);
      const firstTrack = pTracks[0];
      const artStyle = firstTrack && firstTrack.albumID
        ? 'background-image:url(' + Api.coverUrl(firstTrack.albumID) + ');background-size:cover;background-position:center'
        : 'background:var(--l2);display:flex;align-items:center;justify-content:center;color:var(--text-muted)';
      const artContent = firstTrack && firstTrack.albumID ? '' : Icons.music();
      html += '<div class="list-item" data-type="playlist" data-id="' + p.id + '">'
        + '<div class="list-item-art" style="' + artStyle + '">' + artContent + '</div>'
        + '<div class="list-item-info">'
        + '<div class="list-item-title">' + this._esc(p.name) + '</div>'
        + '<div class="list-item-subtitle">' + pTracks.length + ' tracks</div>'
        + '</div></div>';
    });
    html += '</div>';
    return html;
  },

  _homeNeedsReview() {
    if (!Store.isAdmin) return '';
    const reviewCount = Store.reviewCounts.needs_review || 0;
    if (reviewCount === 0) return '';
    let html = '<div class="home-review-card" data-action="needs-review">'
      + '<div class="home-review-icon">' + Icons.warning() + '</div>'
      + '<div class="home-review-info">'
      + '<div class="home-review-title"><span class="home-review-count">' + reviewCount + '</span> For Review</div>'
      + '</div>'
      + '<div class="home-review-arrow">' + Icons.chevronRight() + '</div>'
      + '</div>';
    return html;
  },

  _homeFavorites() {
    const favTracks = Store.favorites.map(id => Store.getTrack(id)).filter(Boolean);
    if (favTracks.length === 0) return '';
    const limit = window.innerWidth >= 768 ? 10 : 5;
    let html = '<div class="mega-title"><span>Favorites</span></div>';
    html += '<div class="home-fav-grid" data-home-section="favorites">';
    html += this.renderTrackList(favTracks.slice(0, limit), { showArt: true });
    html += '</div>';
    return html;
  },

  _homeDiscoveryScore(key) {
    const now = new Date();
    const day = now.getFullYear() + '-' + (now.getMonth() + 1) + '-' + now.getDate();
    return this._stableHash(day + '|' + key);
  },

  _bindHomeEvents() {
    const homeSearch = document.getElementById('home-search-bar');
    if (homeSearch) {
      homeSearch.addEventListener('click', () => {
        Store.currentView = 'search';
        Store.viewData = {};
        document.querySelectorAll('.tab-item').forEach(t => t.classList.remove('active'));
        const searchTab = document.querySelector('[data-tab="search"]');
        if (searchTab) searchTab.classList.add('active');
        this.renderSearch();
        const input = this.els.content.querySelector('.search-input');
        if (input) input.focus();
      });
      const searchInput = homeSearch.querySelector('.search-input');
      if (searchInput) {
        searchInput.addEventListener('keydown', (e) => {
          if (e.key === 'Enter') {
            const q = searchInput.value.trim();
            if (!q) return;
            Store.currentView = 'search';
            Store.viewData = {};
            document.querySelectorAll('.tab-item').forEach(t => t.classList.remove('active'));
            const searchTab = document.querySelector('[data-tab="search"]');
            if (searchTab) searchTab.classList.add('active');
            this.renderSearch();
            const input = this.els.content.querySelector('.search-input');
            if (input) { input.value = q; input.dispatchEvent(new Event('input')); }
          }
        });
      }
    }

    const menuBtn = document.getElementById('home-menu-btn');
    const menuDropdown = document.getElementById('home-menu-dropdown');
    if (menuBtn && menuDropdown) {
      menuBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        menuDropdown.classList.toggle('open');
      });
      // Bind once: _renderHomeContent runs on every home re-render, so without
      // removeEventListener each render would stack another closure on
      // document and leak the (possibly detached) menuDropdown node.
      if (this._homeOutsideClick) {
        document.removeEventListener('click', this._homeOutsideClick);
      }
      this._homeOutsideClick = () => menuDropdown.classList.remove('open');
      document.addEventListener('click', this._homeOutsideClick);
      menuDropdown.addEventListener('click', (e) => {
        e.stopPropagation();
        const item = e.target.closest('.home-menu-item');
        if (!item) return;
        const action = item.dataset.action;
        // A toggle stays open so the user sees the switch flip; the outside
        // click handler still closes it.
        if (action !== 'data-saver') menuDropdown.classList.remove('open');
        if (action === 'rescan') {
          this._rescanLibrary();
        } else if (action === 'my-account') {
          Store.currentView = 'settings';
          Store.viewData = {};
          this.renderSettings(true);
        } else if (action === 'settings') {
          Store.currentView = 'settings';
          Store.viewData = {};
          document.querySelectorAll('.tab-item').forEach(t => t.classList.remove('active'));
          const settingsTab = document.querySelector('[data-tab="settings"]');
          if (settingsTab) settingsTab.classList.add('active');
          this.renderSettings();
        } else if (action === 'homepage-layout') {
          this._openHomepageLayoutModal();
        } else if (action === 'data-saver') {
          try { localStorage.setItem('musicapp:data_saver', Api.dataSaver() ? '0' : '1'); } catch (e) {}
          // Drive icon and toast from the stored state, not the intent: if
          // storage refused the write (privacy mode), the UI must not claim
          // the toggle worked.
          const actual = Api.dataSaver();
          const toggle = item.querySelector('.stoggle');
          if (toggle) toggle.classList.toggle('active', actual);
          if (typeof UI !== 'undefined' && UI.showToast) UI.showToast(actual ? 'Data saver on - smaller files, lower quality' : 'Data saver off - best quality');
        } else if (action === 'copy-webui') {
          // Admins get the editable port (save restarts Seekify); everyone
          // else just copies the address.
          if (Store.isAdmin) { this._showWebUIPortModal(); }
          else {
            const url = String(window.DESKTOP_WEBUI_URL || '');
            const copied = () => { if (typeof UI !== 'undefined' && UI.showToast) UI.showToast('Copied - open ' + url + ' on any device on your network'); };
            if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(url).then(copied, copied);
            else copied();
          }
        } else if (action === 'login') {
          this.showLoginScreen();
        } else if (action === 'register') {
          this._showAuthOverlay('register');
        } else if (action === 'logout') {
          this._logout();
        }
      });
    }

    const ctaLogin = document.getElementById('home-cta-login');
    if (ctaLogin) ctaLogin.addEventListener('click', () => this.showLoginScreen());
    const ctaReg = document.getElementById('home-cta-register');
    if (ctaReg) ctaReg.addEventListener('click', () => this._showAuthOverlay('register'));
  },

});
