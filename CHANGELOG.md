# Changelog

## 2026-12-21 - Windows updates reach the whole app

- **Windows:** Fixed Soulseek search and downloads failing with "Object of type SearchResult is not JSON serializable". In-app updates only replaced the program file, so the fixed helper script never arrived. The program now carries its helper scripts and refreshes them at startup.
- **Windows:** "Restart now" on an update prompt now restarts Seekify. It only worked if the server was stopped from the tray within 30 seconds, and later update checks failed with "a restart is already in progress".
- **All:** The About tab in Settings shows the version number when signed in with a non-admin account.

## 2026-12-21 - Version in the tray menu

- **Windows:** Right-clicking the tray icon now shows a Version line with the installed version number.

## 2026-12-21 - Release notes on GitHub

- **All:** Replaced long dashes in the app text and release notes with plain hyphens.
- **Windows:** GitHub releases now show the user-facing changes in each release, taken from this changelog.

## 2026-12-21 - Centred controls on wide screens

- **All:** On wide screens, the playlists filter and upload button, the playlist list, and the home page options and library search are centred instead of stuck to the left.

## 2026-12-21 - Windows app: the window opens

- **Windows:** Soulseek searches and downloads failed with "Object of type SearchResult is not JSON serializable"; search results are now converted to the shape the app expects.
- The Windows app never showed its window. On Windows the server answered "not found" for its own pages, so after 30 seconds the app reported "The Seekify server did not start correctly" and "Open Seekify" had nothing to show. Every earlier Windows build had this; it is fixed.
- Tray: a new "Open in Browser" item, and "Check for Updates…" now says when you are already up to date instead of staying silent.

## 2026-12-19 - Sharing large queues

- Sharing a big queue from the queue panel no longer fails with a bare "Share failed" - a Favorites list of more than 500 songs was being refused. Queues up to 10,000 tracks can now be shared, and if a share is ever refused the message says why.

## 2026-11-01 - Windows fixes, round one

- Windows releases are BETA for now: they come from the windows-desktop branch, are published on GitHub Releases as prereleases, and update themselves within the beta channel until the Windows version is stable. Once stable, a test branch will verify merging back into main.
- Corrupt downloads are now caught automatically: about 10 minutes after startup (and daily after that) Seekify decode-checks every track and flags broken files in Needs Review, instead of waiting for a manual scan.
- Several features that silently did nothing on Windows now find the tools bundled with the app: cold audio conversion for browsers that need it, YouTube cookie extraction, optimized WebP cover images, download integrity checks and duration backfill. The installer also ships ffprobe now, which those checks use.

## 2026-10-30 - Seekify for Windows

- Fixed a download queue stall: after a while, queued items stopped starting. The Soulseek slot can no longer be lost when the queue is momentarily empty, so downloads keep flowing without a restart.
- Artist artwork now loads on its own in search results: a broken lookup meant the app only ever fetched art when you asked for it by hand.
- Soulseek searches no longer sit behind a long line of downloads: search results start within about one download instead of waiting behind the whole queue, and searches no longer lose part of their two-minute window while waiting for their turn.
- On wide windows the Listen Again cards no longer grow huge - the row caps at a sensible width.
- Uninstalling Seekify now also clears the app's history (database, settings, caches) so a reinstall starts fresh. Your music folder is never touched.
- The installer removes leftover uninstall entries from the old installer, so Windows no longer lists Seekify twice.

- The installer got a working-over: a bigger window, real folder-picking dialogs, a true percentage progress bar, working minimize/close and a Finish button - all in the Seekify look.
- The uninstaller now stops a running Seekify before removing it, so nothing is left behind. Your music folder is never touched.
- Tray → Restart Server works again: the app now closes cleanly and relaunches itself.
- Soulseek downloads are far more reliable: queue waiting no longer burns the attempt's time budget, peers that make you wait in their upload queue are given a fair window, and interrupted transfers no longer leave partial files in your library (they download to a scratch folder and only move into Artist/Album once fully validated - with a strict size check).
- The download queue now shows a live progress bar with transferred/total size, and jobs waiting for another Soulseek download honestly say so instead of pretending to download.
- New custom installer: a Seekify-styled setup window (welcome → install location → music folder → progress → finish) replaces the plain wizard.
- The Windows installer is about 60 MB smaller - it now ships a leaner ffmpeg build covering everything Seekify uses (AAC transcode, loudness, FLAC, images).
- The visualizer no longer plays by default - album art is the default everywhere unless the setting (or you) explicitly picks a visualizer.
- The visualizer canvas no longer draws stretched or cropped after the window is resized while it's hidden.
- Settings → Downloads now requires a Soulseek password before saving a username.
- The music library location can be changed from Settings → Library (desktop app only - Docker/server builds stay read-only).
- Tray → Check for Updates now tells you when you're already up to date, and restarting Seekify (port change, tray restart) no longer hangs.
- Closing the app window reliably pauses playback before hiding to the tray.
- Downloads now time out after 5 minutes instead of 10, so stuck transfers recover faster, and Windows installs run up to 10 parallel downloads by default (servers stay at 3).
- Soulseek configuration problems (missing Python/script, missing credentials) now stop with a clear error instead of silently falling back to YouTube; the setup prompt requires a password.
- Rip search results now fetch artist portraits automatically instead of waiting for a right-click.
- Tab switches are instant again - the full-window cross-fade is gone.
- First-run polish: the music-folder step now leads with a clear question, and the account-creation question sits on its own step with proper radio buttons.
- The Web UI address in the Options menu is now editable for admins - change the port and Seekify restarts onto it.
- First boot now asks who can create accounts: just you, signup-with-approval, or self-service signup - before the admin account is created. Changeable later in Settings → Users.
- Soulseek ripping now works out of the box on Windows - the installer ships its own Python runtime, no system Python or manual installs needed.
- The music folder is now shown in Settings → Library.
- Fixed the bottom navigation stretching across the whole window at phone size.
- The installer log no longer shows a harmless "process not found" note on fresh installs.
- Windows can now be resized down to phone width, where Seekify switches to its mobile layout.
- Soulseek ripping and tag enrichment now find Python on Windows, and the installer ships the helper scripts - on Docker deployments this stack was already present.
- The Soulseek setup prompt reads as short, clear lines instead of one block of text.
- The app's content now sits fully below the desktop title bar (player view, visualizer canvas and side navigation included), and the page no longer shifts on refresh.
- The window minimize/maximize/close buttons now work without signing in; they stay unreachable from other machines on the network.

- The installer now asks for a NEW, empty music folder before installing and explains that Seekify renames, re-tags and moves the files it rips - upgrades keep your existing library untouched.
- Closing the app window pauses local playback, so nothing keeps playing to nobody from the tray.
- In the desktop app, the Options menu shows the address other devices on your network can use to reach the player - click to copy it.
- Admins see a one-time prompt to save their Soulseek username on the Rip Search page, with an option to skip; existing setups are not interrupted.
- Download queue rows show a single spinner instead of spinner plus progress line.
- The title bar now matches the app's look, and the window opens at a comfortable size (resizable from every edge).
- Fix: on Windows the app window stayed closed with a "did not start" message - the built-in player page now loads correctly in the desktop app.
- New Windows desktop app: download `Seekify-Setup.exe` from GitHub Releases, install (per-user, no admin), and Seekify runs in the background with a tray icon - open the player window, start with Windows, restart or shut down from the tray. First launch asks where your music lives.
- The player window uses its own slim title bar (drag to move, minimize/maximize/close; close keeps the music playing from the tray) and the window frame can be resized from every edge.
- The window only appears once the app is actually serving - no more black or 404 windows at startup - and a leftover old Seekify process is closed automatically.
- Helper programs (ffmpeg, yt-dlp, python) no longer flash terminal windows while the app runs in the background.
- Update checks are silent in the background; the tray's "Check for Updates…" reports clearly, and downloaded updates ask before restarting.
- If "Restart now" cannot apply a downloaded update, Seekify now says why and points to the installer instead of closing the prompt and doing nothing.
- The app's version is shown in Settings → About on every client.
- The installer bundles ffmpeg and yt-dlp, so YouTube ripping works out of the box; the app also updates itself from GitHub.
- The app interface is now built into the program itself, so the window works no matter where the app runs from.
- The Docker/server build is unchanged: same binary, same data, one codebase.

## 2026-10-29 - Thumbs down: never hear it again

- New thumbs-down button beside the heart on the player and in the track menu - mark a song as "never for me" and shuffle will skip it (for your account only; everyone else is unaffected). Tap it again to take it back.
- Blocking a song never removes it from your library: browsing, search and playlists look the same, and if a shuffle list has everything blocked it simply plays unblocked-style instead of going silent.
- Thumbs-downing the song that's currently playing skips straight to the next one - like pressing next. The confirmation says "Not for me".

## 2026-10-29 - Reliability and account cleanup

- Editing a shared playlist (for example one synced from a watched playlist) now shows a clear "shared playlists are read-only" error instead of pretending to save while silently discarding the edit.
- Deleting a user now removes that user's favorites, recents, playlists and download jobs too - nothing is left orphaned in the database.
- Signing up with an already-taken username now says "username is already taken" instead of a raw database message.
- New optional setting `SESSION_COOKIE_SECURE=1` marks session cookies Secure for HTTPS deployments - off by default, so plain-HTTP LAN setups keep working (documented in the README).
- Login rejects an unknown username in the same time as a wrong password, so responses no longer reveal which usernames exist.
- Removed the legacy /admin page - it never worked in Docker installs.
- The server no longer tries to open a browser window when running in a container.

## 2026-09-16 - iOS playback polish

- Mobile keyboards no longer hide the tail of search results - the list now stays scrollable above the keyboard on iPhone and Android while typing.
- Search: the search bar now stays pinned at the top while results scroll underneath it.
- Detail pages: the track filter now matches the Play/Shuffle pill style and expands to use the free space in the row, so the hero actions look and fit consistently on desktop and phones.
- iOS: the now-playing view's album color now extends up behind the status bar and Dynamic Island instead of stopping at a black bar, on the installed app and the website, with the tab bar staying flush at the bottom; bottom sheets clear the home indicator properly.
- Waveform scrubber: a track whose waveform was still being generated now fills in automatically once it's ready, instead of staying flat until the next track (same for the visualizer timeline).

## 2026-09-14 - Data Saver preparation worker

- iOS playback: improved lock-screen track info and background auto-advance - the player now re-announces the current track once audio starts, and a track start blocked while the app is backgrounded is retried as soon as its audio data arrives.
- New: a background worker gives every track and every image in your library a compact Data Saver copy - made once, kept forever. Songs and artwork load instantly everywhere, and new additions are prepared automatically.
- Polish: Bulk Import moved from a tab into the Rip Search type menu (Artists / Songs / Albums / Bulk upload).
- New: prepared copies are permanent and tied to their source files - if a source file is ever replaced, its copy is remade; deleted sources take their copies with them. No cache expiry, no size limits.
- Fix: on slow connections (cellular), a healthy stream could be killed after exactly 30 seconds even while still loading. Loading now stays alive as long as data keeps arriving.
- Playback: skipping tracks no longer queues behind the encodes of songs you already left - abandoned prepares are cancelled instantly, so the next track starts preparing right away.
- Playback: a track start refused while the app was backgrounded is now retried automatically the moment the app is visible again.
- Home: new users now see the shuffle + recently-added row before they've listened to anything.
- Rip search: a "Bulk Search/Rip" button on the empty search state; Bulk Import moved into the search type menu (Artists / Songs / Albums / Bulk upload); clearing a search returns to the proper empty state.
- Polish: bigger white X on all search inputs; worker descriptions hidden on small screens; the "waiting for encoder" notice only appears when actually queued.
- Admin: the Tasks tab got an overhaul - friendly worker names (Meta Reviewer, New/Change Scanner), on/off toggles for the Data Saver preparation worker and Watched Playlists, a configurable interval for Data Saver preparation, toggle-controlled workers sorted to the top, and last-run times that survive restarts.

## 2026-09-12 - Background playback resilience

- Playback: playlists no longer stall when the app is backgrounded while a track is being prepared - the start is retried automatically the moment you come back to the app (no tap), and the next tracks are pre-prepared while the current one plays so the gap rarely happens at all.
- Performance: play-time encoding now gets its own reserved lane on the server, so a track you're about to hear never waits behind background library work.

## 2026-09-12 - Prepare progress + polish

- Playback: preparing a track for streaming now shows a real progress bar on the player artwork, so you can see exactly when first playback is ready.
- Polish: the action buttons on the Now Playing screen sit slightly closer to the song title on all screen sizes.

## 2026-09-12 - Hotfix: Downloads tab

- Fix: the previous update briefly broke the Downloads tab - it showed "Failed to load downloads" instead of the queue. Update to this version; everything else from that release is unaffected.
- Also new: guest share links now start in Data Saver mode, so people you share a song with don't wait on a large download (logged-in users keep their own choice).
- Also new: Data Saver copies of your library are now built in the background at low priority (once per library, never competing with playback), so first plays are instant instead of "preparing." New downloads get both copies warmed automatically.
- The "Preparing" notice is now a quiet in-player chip (spinner + text on the Now Playing screen) instead of a toast.

## 2026-09-12 - Speed, smoother playback, smaller downloads

- Playback: skipping tracks no longer stutters on big playlists - the queue now loads as you scroll and stays completely idle while hidden; fixed shuffling from a fresh load showing an empty queue until the next track.
- Playback: dragging to reorder on touch screens keeps the row under your finger; opening Now Playing shows the loaded waveform instantly instead of collapsing and re-animating; scrubbing is smoother and seeking works even while a song is still loading.
- Playback: the next song is fetched ahead while the current one plays, so pressing next starts instantly (with Data Saver on, that pre-fetch is itself a compact 128k stream).
- UI: on wide screens Now Playing now slides in with a fade instead of popping in, its header title sits truly centered, and the aborted-transition console error is gone.
- Browsing: the back button returns you to where you were scrolled; Library and Search tabs stop refetching and flashing when data is seconds old; large search results load progressively instead of all at once.
- Downloads & Tasks: the Downloads tab polls far less aggressively when idle, artwork matching after rips is much cheaper, the admin downloads filter is debounced, and the review/scan log keeps its most recent 500 lines without yanking your scroll position while a scan runs.
- Startup & art: stylesheets load directly for a faster first open, and - where the server's ffmpeg supports WebP - album covers and artist images are served as visually identical WebP copies, cutting image sizes substantially (originals are never modified).

## 2026-09-11 - Instant next track

- Player: the next song in the queue now downloads ahead in the background while the current one plays, so pressing next starts instantly (especially mid-playlist). It fetches one track ahead even with Data Saver on - with Data Saver on, that prefetch is itself a compact 128k stream.

## 2026-09-11 - Save bandwidth toggle

- UI (home): new "Save bandwidth" option in the homepage menu - visible to everyone, remembered per device. ON plays everything as compact 128k AAC (roughly 10x less data, ideal on cellular). OFF is the previous behavior: best quality, transcoding only for browsers that need it.

## 2026-08-26 - Now-playing artist link

- UI (player): the artist name on the Now Playing screen is now tappable and takes you straight to that artist's page (mini-player unchanged).

## 2026-08-26 - Library polish & Finder fixes

- Fix (player): the album's colors no longer flash back to the default green accent when opening/closing the Now Playing view or navigating while a song plays - the color now belongs to the playing track and stays until playback stops.
- UI (navigation): inactive tab icons in the bottom (mobile) and side (desktop) navbars are brighter and easier to see, and the faint green glow behind unselected mobile tabs is gone.
- UI (library): Favorites, All Music, and Create Playlist rows no longer use green icon accents - neutral colors throughout.
- UI (library): playlist, Favorites, All Music, album, and artist pages now have a filter box in the header row (next to Play/Shuffle) that narrows the track list as you type.
- Fix (Finder): opening an artist from a search no longer shows "No tracks found" while the catalog is still loading - a failed/throttled fetch is now reported as a failure with a Retry button, and "No tracks found" only appears when the artist genuinely has none.
- UI (Finder): search placeholders now read "Search by artist / by song / by album".
- UI (home): New Songs shows 18 tracks on desktop (3× more) while mobile keeps 6; the Albums row no longer snaps out of alignment with its title; section links are now white text ("Browse by artist / album").

## 2026-08-26 - Now-playing title marquee fix

- Fix (player): scrolling titles now actually show the rest of the words - the clip window previously travelled with the text, leaving the overflowed part permanently blank. The text now slides inside a fixed window so the whole title passes through.
- Fix (player): long song titles in the Now Playing view now sit flush against the left edge while scrolling - like a classic marquee - instead of starting centered with both ends clipped. Short titles remain centered, and each scroll pass restarts from the beginning of the title.
- Fix (player): long song titles in the Now Playing view no longer start with their first word cut off at the screen edge. The scrolling title now begins flush with the start of the name and scrolls just far enough to reveal the end - previously a centered overflow clipped both edges and the scroll never reached the beginning.

## 2026-08-26 - Album art placeholder

- UI (artwork): albums without cover art now show a vinyl-record placeholder - with a faint per-album color tint so a shelf of art-less albums doesn't look like a wall of identical records - instead of a nearly-blank gradient, everywhere covers appear, including the player.

## 2026-08-26 - Finder search reliability

- Fix (Finder): retyping a search no longer stalls or fails. Previously, changing your search terms left the old search running on the server, where it queued ahead of the new one through the MusicBrainz rate limiter - the new search could hang ~10s and then report "MusicBrainz may be rate-limited". The old search is now cancelled the moment you change the query, on both the client and the server.

## 2026-08-26 - Single-track downloads, toast polish

- UI (favorites): the heart button now responds instantly - the icon flips the moment you tap it, and the confirmation only appears after the server has actually saved the change (with an honest error and revert if it didn't).

- Fix (downloads): single-track downloads from a Finder search or artist/album tracklist now know the recording's real length, so the same wrong-version protection that already guarded album imports applies everywhere - live/extended YouTube uploads that run far longer than the studio recording are skipped at selection and rejected after download instead of quietly entering the library.

- UI (toasts): toast notices now carry a small icon matching their meaning (error, favorite, download, share, success), and wording was tightened throughout - shorter, consistent messages ("Couldn't …" for failures, unified "N tracks added", plain "Saved").

## 2026-08-26 - First-play feedback

- UI (playback): when a track needs a moment of server-side preparation before its first play (large file, first listen on this server), a "Preparing this track for streaming…" notice now appears instead of silence - so a slow start reads as work-in-progress, not a broken app. It dismisses itself the moment audio starts.

## 2026-08-25 - Playback resilience & visual refresh

- UI: visual refresh - signature lime accents replaced with a soft off-white across tabs, buttons, chips, and badges; action buttons and filter chips reshaped as smooth pills; Needs Review header actions realigned and sized to match the filter row.

- Performance (playback): tracks now get their compact AAC streaming copy prepared in the background when added (upload or download), and existing libraries get a one-time warm-up pass after upgrade - the first play of a large lossless file (e.g. on iPhone) no longer waits on a cold conversion or times out.

## 2026-08-23 - Playback reliability, toasts, cleanup

- UI: toast notifications redesigned - larger light pill, dead-centered on screen with a springy pop that matches the app's motion style.

- Fix (guests): tapping the favorite button while signed out now shows a clear "Log in to save favorites" toast instead of a generic failure.

- Fix (home): the signed-out sample strip now fills exactly one row on every screen size instead of spilling a stray card onto a second row on wide displays.

- Fix (web): app updates can no longer serve stale JS/CSS - asset versions are now stamped by the server on every deploy instead of hand-edited, removing the "forgot to bump" failure mode entirely.

- Internal (architecture): the in-memory library now sits behind a single locking module, routes are declared in one table with their auth levels, and the remaining cross-package hooks are wired in one visible place - no behavior change, just a smaller, safer surface for future work. (Full write-up: ARCHITECTURE-REVIEW-AUG-23.md, executed cards 1/2/4/5.)

- Cleanup (UI): the unused standalone `/ripperv2` page - an early duplicate of the Finder's search/download flow - has been removed. All rip/download functionality is unchanged and lives in the Finder tab.

- Performance (covers): album covers no longer re-download across the whole home page every time the library changes (a finished download, a scan, an edit) - only covers that actually changed refresh now, so background activity no longer causes visible cover flicker and reload bursts, especially on remote/phone connections.

- Performance (home): during an active download session or scan, the home page now refreshes once per settled batch instead of re-fetching and re-rendering the whole library after every single track lands.

- Fix (playback): losing internet mid-playlist no longer burns through the whole queue - network failures now pause playback and automatically resume the current track when the connection returns.

- Fix (playback): a track that stalls mid-song (buffer runs dry and never refills) now recovers itself - one automatic retry, then a clear "tap play" pause, instead of hanging the progress bar forever.

- Fix (playback): auto-skipping broken files stops after three consecutive failures instead of grinding through the entire queue with a skip-storm.

- Fix (playback): a late error from a skipped track can no longer be blamed on the next track - no more wrong files flagged for review or wrongly reported durations.

- Fix (guests): guest playback no longer pops the login screen when it reports a track duration or a playback hiccup in the background.

- Fix (playback): deep links (`?play=…`) now start through the same guarded load path as everything else, so the first tap of play can't hang silently on a bad connection.

- Fix (playback): Shuffle All uses a proper unbiased shuffle and resets shuffle state through the player instead of bypassing it.

- Fix (server): audio streams now send cache validators (ETag/Last-Modified) so clients re-validate cheaply and detect changed files after a retag instead of splicing stale bytes; the server also sheds hung connections via header/idle timeouts.

## 2026-08-22 - Downloads queue fixes

- Fix (downloads): deleting a job that is actively downloading now stops the download process instead of letting it finish in the background - the track no longer appears in the library after you deleted its job.

- Fix (downloads): picking a Soulseek quality candidate can no longer trigger a second, automatic search for the same job in the moment between your pick and the download starting - selections download exactly what you chose, once.

- Fix (watched playlists): when the download limit is reached during a watched-playlist sync, new tracks are retried on the next sync instead of being permanently marked completed and silently never downloaded.

- Fix (downloads): the download queue now takes the oldest waiting job first instead of the newest - queued tracks download in the order they were added and new submissions no longer starve older ones.

- Fix (downloads): "Clear Completed" no longer deletes jobs that are still searching or waiting for a quality pick - only finished/failed jobs are cleared.

- Fix (Needs Review): bulk-deleting all flagged tracks now skips playback forward if the currently-playing track was among the deleted, instead of continuing to play a deleted file.

- Fix (player): finishing a waveform seek drag after the track auto-changed no longer jumps the new track to the old drag position.

## 2026-08-20 - Playback compatibility & app-open performance

- Fix (playback): Dolby-audio .m4a files - Apple Music "Spatial Audio" and other Dolby Digital/Dolby Digital Plus rips - failed to play in Chrome and other browsers with a format error, exactly like the earlier Apple Lossless case. The server now detects all of these codecs and transparently serves a browser-playable copy.

- Fix (playback): on slow connections a track that was still downloading could be wrongly skipped as broken, and the skip cascade could make every following track fail too - even manual retries. Slow-loading tracks now retry once via a much smaller stream, and picking any track manually always starts fresh.

- Performance (covers): album covers now paint instantly from the browser cache on repeat views and quietly refresh in the background, instead of every render waiting on a revalidation round trip per cover - the home and library pages open visibly faster, especially on remote/phone connections.

- UI (home): the Shuffle All die got a new flat look - solid dark body with lime pips and a single soft shadow band, replacing the cream toon-shaded style (tuned in a live style demo).

- UI (Ripper): search results and the artist tracklist now show content-shaped skeleton rows while loading instead of a lone spinner - the layout no longer jumps when results arrive.

- UI (home): signed-out visitors now see a playable sample strip (shuffle card plus random tracks with cover art) below the welcome banner instead of an empty page.

- UI (navbar): the Ripper tab's download-count badge keeps its own colors when the tab is active - the active-label color no longer bleeds into the count.

- UI (navbar): the Home / Ripper / Library tab icons were replaced with a new custom "scan glitch" icon set - the active tab's icon gets a short glitch/scanline select animation and a settled glitched resting look.

- UI (mobile): the browser address-bar/app tint now matches the app's dark background exactly on all screens (a slightly lighter shade was used in two places).

- UI (PWA): installed-app identity is now pinned in the app manifest, so home-screen launches reliably open the installed app instead of occasionally spawning a duplicate browser tab.

- UI (Needs Review): per-category filter counts no longer include entries for tracks that are no longer in the library - the chips and their badge counts can't disagree after files are removed.

- Fix (stability): a transient database hiccup during startup or while deleting a playlist could crash the affected operation with an internal error instead of recovering cleanly. Both paths now tolerate the failure and continue.

- Performance (app open): the app now opens noticeably faster. Startup requests run in parallel instead of sequentially, and app assets (JS/CSS) are cached between releases instead of re-downloading on every open - only a deploy changes them. The ripper page's assets are now versioned per release too, so they can never go stale. Opening the app with an unchanged library now skips the full library re-download entirely (a tiny revalidation check replaces a multi-megabyte transfer), and review changes (approvals, flags) refresh the library for open tabs immediately.

- UI (PWA): the installed app opens with the app's dark background instead of a white flash.

- Fix (logs): the Server Log and Track Log in Settings → Logs showed empty or near-empty output once the server had been running for a while - the in-memory log buffer discarded its entire contents instead of the oldest lines when full. Logs now keep the most recent content as intended.

- Fix (playback): Apple Lossless (ALAC) .m4a tracks failed to play in Chrome and some other browsers (format error) because the browser claimed support for the container while unable to decode the codec. The server now detects ALAC files and transparently serves a browser-playable AAC copy.

## 2026-08-19 - Soulseek reliability & Logs tab

- UI (Needs Review): "Rescan Meta, Art & Genres" now processes only the tracks flagged for review shown on that page - previously it scanned the whole library for any track missing a canonical genre, making the run far longer than the page implied.

- Fix (downloads): a rare database hiccup during heavy library scans could crash an in-flight download job with an internal error instead of retrying; download job bookkeeping now tolerates transient database failures.

- UI (Needs Review): filter chips for review categories with zero matching tracks are now hidden - only categories that actually have flagged tracks appear.

- Internal (dependencies): updated the embedded SQLite engine (modernc.org/sqlite v1.51.0 → v1.57.0) and crypto libraries (golang.org/x/crypto v0.53.0 → v0.55.0). Brings upstream SQLite correctness and performance fixes; no API, schema, or behavior changes.

- UI: dragging across the app no longer highlights UI text (cards, rows, buttons behave like a native app). Text fields, download details, and log viewers remain selectable for copying.

- UI (stability): navigating away from the Needs Review page mid-load no longer overwrites the destination view, and review rows loaded late can no longer leak into another view's play queue. Background rescans/rechecks that finish while you're elsewhere now show a completion notice instead of yanking you back to the review page. The downloads badge keeps updating on every screen while downloads run (it previously froze after leaving the finder tab).

- Settings (admin): new Logs tab - view, copy, or download the server log, track log, weekly playback-failure log, and review log without shell access to the container.

- Fix (Soulseek, auto-fallback): in "Auto - Soulseek, then YouTube" mode, a failed Soulseek attempt pinned the job to Soulseek, so retries (and most queued tracks) failed permanently instead of falling back to YouTube. Only jobs with a user-picked Soulseek candidate stay on the Soulseek path now.

- Fix (Soulseek, matching): searches for tracks credited to multiple artists ("A, B & C") never matched - remote files usually credit only the primary artist. Matching now requires the primary artist and ignores extra credited collaborators.

- Fix (user downloads): the Save File / download button served library files with a mismatched length header, which browsers read as a truncated transfer - downloads failed on first attempt and only limped through after pressing resume. File downloads are now served uncompressed with an exact length, matching audio streaming.

- Fix (background): YouTube playlist watching no longer runs automatically. The playlist importer UI is not exposed, but previously saved watched playlists kept triggering hourly YouTube searches and downloads with no way to see or stop them. The feature can be re-enabled with the `watched_enabled` setting; the watch API itself is unchanged.

- Downloads (wrong-version protection): album/artist imports now know each track's real length (from MusicBrainz) and use it two ways - YouTube candidates whose duration closely matches the studio recording are strongly preferred (a "Live Version" upload of the same song runs 15-50% longer and previously won selection on title/channel bonuses alone), and a downloaded file substantially longer than the expected track is rejected automatically. When no length is known (single-track downloads, searches), behavior is unchanged. Verified against a real case: a live-version "I Am the Man" that previously shipped as the studio track now selects the correct studio recording.

- Reliability (background jobs): album cover and artist art fetching now runs on a daily schedule in addition to startup - previously a network hiccup at boot left placeholders until the next restart or manual trigger. The library cleanup pass (prune + duplicate removal) now keeps its own 5-minute schedule even when the file watcher is disabled, and the transcode-cache purge is visible in the Workers panel. The Workers panel now shows every background job with its true frequency.

## 2026-08-18 - Data safety & mobile playback hardening

- Reliability (database): the server now keeps a rolling 7-day safety backup of the library database (created at startup before anything touches it), so a failed upgrade or corruption never means total library loss. Restores are a file copy back.

- Fix (review worker): resolved a background scheduling bug where the metadata-review worker could re-check the same tracks every 2 seconds all day (CPU/database churn, noisy logs) due to a timestamp-format mismatch. Rechecks now occur on their intended schedule.

- Fix (Soulseek): a failed download in a bulk album rip no longer deletes files that earlier tracks in the same rip already downloaded and added to the library. Failure cleanup is now scoped to the files the failed transfer itself created.

- Fix (library): tracks no longer silently vanish after a restart when a database write fails mid-scan - failed writes are logged, and memory now always matches what was actually persisted.

- Fix (playlists): reordering a playlist can no longer wipe its contents if an error occurs mid-save - the rewrite is now a single atomic transaction.

- Fix (playlists): shared playlists (e.g. from watched-playlist sync) stay visible to all users across server restarts - a startup migration could re-assign them to the admin only.

- Fix (duplicates): duplicate detection between the primary and secondary library no longer flips repeatedly (delete/re-add churn every 5 minutes with a brief library lock each cycle). The primary-library copy now consistently wins, matching scanner policy.

- Downloads (YouTube): auto-selection now prefers the real music version over video uploads. Titles marked "Official Video", "Music Video", "MV", "Video Oficial" etc. are penalized (unless you searched for a video), closing the gap where a music-video upload could beat the studio audio - especially when YouTube Music search is unavailable and only regular YouTube results are in the candidate pool.

- Reliability (playback): a wedged ffmpeg transcode can no longer permanently break AAC streaming for Safari-family clients. Every encode now runs with a hard time limit, so a stalled process (pathological input, stalled disk) releases its slot and the next play attempt starts fresh instead of every subsequent request blocking forever. Cache pruning also no longer deletes the in-progress encode's temporary file mid-write, which could fail an otherwise healthy transcode.

- Fix (player): pausing during a slow track load no longer force-skips to the next song. Previously the load timeout kept running after you hit pause; when it fired it reported a false playback failure, skipped the track, and auto-played the next one. The timer is now cleared on pause (and stale timer callbacks are ignored).

- Fix (waveform): the waveform display now regenerates when a track's file changes on disk (re-download, re-tag). Previously the old waveform was served forever.

- Settings: "no cover art" review flag is now off by default for new installs (existing installs keep their saved setting). Library scans are less noisy out of the box; an admin can re-enable it in Settings → Library and it works exactly as before.

- Fix (rescrape): metadata rescrape now updates the album art in the UI immediately. Previously the server fetched the new art correctly, but the browser kept showing the stale image (same URL, no cache-bust) until a full page reload. The cover URL is now busted on every metadata update, and the update bumps the library version so other open tabs/devices refresh too.

- UI: the no-artwork placeholder is now a plain colored gradient (per album/artist) with no glyph or icon.

- Fix (review): the "Recheck" progress counter showed "Rechecking undefined/N" - the poll read a field the server never sends. Now shows the real count.

- Performance (PWA boot): the full library JSON is no longer downloaded twice on every app start (the home view re-fetched what boot had just fetched; it now reuses data fetched in the last 15s, and the stats poll still refreshes on library changes). Album covers are now served with ETag revalidation - unchanged covers return tiny 304 responses instead of being fully re-downloaded on every visit (~30-50 images per load), while new art still appears immediately.

- Fix (rescan): a background "Rescan Meta, Art & Genres" run now bumps the library version when it finishes, so its metadata/genre/cover results reach every open tab automatically - previously you had to stay on (or return to) the Needs Attention page to see results, and unattended sessions never picked them up.

- Diagnostics (playback): every player-side playback failure (load timeout, decode error, rejected play) is now logged server-side to a weekly rotating file `data/playback-failures-<year>-W<week>.jsonl` (one JSON object per line; prior weeks deleted on write). Each entry records the reporting client (user, user-agent), the failure itself (reason, HTMLMedia error code/message, network/ready state, whether the load was a transcode request) and track stats (format, duration, file size, transcode-cache state) - enough to answer "which client, which file, why" for any skip. Viewable at `GET /api/admin/playback-failures` (admin). The existing review-flagging behavior (codes 3/4 only) is unchanged; timeouts/network blips are logged but never flag a track.

- Fix (mobile/Safari playback, "sometimes songs don't play"): two root causes addressed. (1) The next-track transcode prewarm ran at normal CPU priority - when the user hit play while the prewarm encode was running, the two encodes raced for CPU and the foreground (play) encode could blow past the client's 10s load timeout, which then skipped the track. Prewarm now runs at background priority (`nice -n 19`, same playback-first policy as waveform/bands/normalize; `transcode.EnsureLow`). (2) That fixed 10s timeout was too tight for legitimate cold-cache transcodes of long files (a whole-file AAC encode can take 10-30s on first play); the client now arms a 30s load timeout for transcoded loads, 10s for native streams. Skipped: progressive/streaming transcode output (would eliminate the wait entirely but is a transcode-pipeline rewrite) - add if cold-start first-play latency still bothers after these fixes.

## 2026-08-10 - Visualizer & playback CPU policy

- Playback reliability (keystone): introduced a playback-first ffmpeg CPU policy so the reactive visualizer and fast mobile playback coexist. All background audio analysis (waveform, frequency bands, and EBU R128 normalize) now shells out to ffmpeg at the lowest OS scheduling priority (`nice -n 19`, via a shared `downloads.NicedFfmpegCommandContext` helper), so it always yields CPU to the foreground playback transcode - which runs synchronously in the stream handler (`StreamHandler` blocks until the AAC encode finishes) and must stay fast. Re-enabled the previously-disabled band-timeline generation (reactive visualizer on iOS, without breaking AirPlay); bands also remains cap-1 and only fetched when the visualizer is on. Root cause of the earlier ricocheting regressions (bands broke playback → disabling bands killed the visualizer) was the lack of any priority layer across the shared server CPU; this is that layer. See PROGRESS.md.

- Fix (mobile playback): the precomputed band timeline is now only generated when the visualizer is actually turned on. The initial implementation fetched `/api/bands/<id>` on every track change on iOS, triggering a heavy full-track ffmpeg decode per track in the background - which competed with the transcode endpoint for CPU and stalled mobile playback (songs not playing / slow to load). Bands now lazy-load from the render loop only while the visualizer is on, and bands generation concurrency is capped at 1 (was 2) so it never competes with playback/transcode. Users who don't use the visualizer incur zero server load.

- Visualizer (iOS, full solution): audio-reactive on iPhone again, with AirPlay intact - without any client-side Web Audio. iOS Safari has no `captureStream`, and every `createMediaElementSource` routing variant tested kills AirPlay (primary→speaker, secondary→speaker, secondary→MediaStreamDestination - all confirmed on device). The new approach sidesteps Web Audio entirely: the server precomputes a per-track frequency-band timeline (bass/mid-low/mid-high/treble over time) via ffmpeg + a Go FFT, cached as JSON (with source-mtime invalidation, unlike the waveform cache), served at `/api/bands/<id>` (lazy compute + poll, mirroring `/api/waveform/`). The client visualizer fetches the timeline on track change and drives the shaders from it synced to `Player.audio.currentTime`. No `AudioContext` is created on Safari → AirPlay stays on the primary element's native path. Until a track's timeline loads (first play), the visualizer renders ambient, then pulses. Chrome/Firefox/Android keep live `captureStream` analysis (unchanged, zero extra cost). The AirPlay smart-disable is retained (hides the visualizer to album art with a toast during casting).

- Visualizer (iOS): reverted to decorative mode (album colors + ambient motion, no pulse) - the only state where AirPlay reliably works on iPhone. Three Web Audio variants were tested on device and all broke AirPlay the moment a media element entered a running AudioContext: MES-on-primary → analyser → speaker (9051caf - the pre-regression "working" state, which actually had AirPlay dead), MES-on-secondary → gain(0) → speaker (b8b88c6, 077c6ff), and MES-on-secondary → analyser → MediaStreamDestinationNode (e22a5d3). The culprit is the `AudioContext` + `createMediaElementSource` itself, not where the graph outputs - so no Web Audio routing preserves AirPlay on iOS. The only theoretical path to reactive-viz + AirPlay is JS-side decoding with no AudioContext (WebCodecs/WASM), a separate major project. The AirPlay smart-disable is retained: when AirPlay engages, the visualizer hides to album art with a toast ("Visualizer is unavailable during AirPlay") and restores on disconnect. Chrome/Firefox/Android keep full reactivity via `captureStream` (unchanged).
- Fix (casting): restored Chromecast/AirPlay support by removing the shared Web Audio gain graph from the player. Routing the primary `<audio>` element through `createMediaElementSource` (added by the audio-normalization feature) silently disabled remote playback - Chrome drops Cast and Safari drops AirPlay for any media element tapped by Web Audio. The graph was created on first track load regardless of whether normalization was enabled, so casting broke for everyone. The visualizer is restored to its pre-graph design: Chrome/Firefox/Android analyze a silent `captureStream()` copy (primary element stays native → Cast/AirPlay keep working); Safari/iOS has no `captureStream`, so it runs decoratively (no Web Audio reroute) - AirPlay stays intact.
- Audio normalization: client-side replay-gain is temporarily disabled - it required the Web Audio graph that broke casting. The Settings toggle is shown greyed-out with an explanatory note; the backend (per-track `gain_db`, `/api/normalize/<id>`, EBU R128 analysis) remains in place dormant and will return as server-side gain baked into the transcode path, which doesn't conflict with remote playback.
## 2026-08-09 - Mobile playback & library reliability

- Fix: JS cache-busters bumped for all files changed this release (api, player, store, visualizer, app) - returning visitors were running old JS against the new backend, which caused slow/broken first loads after deploy.
- Settings: "missing genre" review flag is now off by default for new installs (existing installs keep their saved setting).
- UI: CSS cache-buster bumped so the cursor fix (arrow instead of I-beam on clickable elements) actually loads for returning visitors.
- Visualizer: shaders now compile lazily per-shader on first use instead of all 5 up front - the first frame previously took ~1.3s synchronously (Chrome flagged the safety-net interval at 1304ms), janking the main thread during playback. First frame is also deferred to requestAnimationFrame so a cold compile never runs inside a timer handler.
- Downloads: a Soulseek file that transfers but fails validation (corrupt audio, truncated, low bitrate) now falls back to the next candidate instead of failing the whole job. Previously the multi-candidate list only covered unreachable peers - a corrupt download abandoned the remaining candidates. Up to 3 attempts.
- Downloads: the corrupt-audio threshold is now 1 ffmpeg decode error (was 5). A localized corrupt region can emit as few as 3 error lines while still breaking playback/seeking - such files now get rejected at download time instead of entering the library.
- Playback: seek failures on corrupt files (Chrome reports them as network errors, code 2) are now reported to Needs Review as playback errors, so files that only break when you scrub get flagged instead of silently skipping.
- UI: no more text cursor (I-beam) on clickable elements - the app now defaults to an arrow cursor everywhere, restoring the text cursor only on actual text inputs. Also fixes a broken CSS rule where `-webkit-appearance` was orphaned outside its selector.
- Review: "filename-derived title" flag no longer false-positives on properly-tagged songs whose title happens to match their filename (common for yt-dlp and Soulseek downloads). The flag now only fires on tracks with no embedded tags, where the scanner actually fell back to guessing the title from the filename.
- Reliability: library scans no longer freeze the UI during the database commit. The scan previously held the global library write-lock (`store.Mu`) across the entire DB transaction - every `/api/library`, `/api/stream`, and `/api/cover` request blocked for the duration. The DB commit now runs lock-free; only the in-memory map swap holds the lock briefly.
- Reliability: the periodic duplicate-dedup pass no longer reloads the entire track/album maps from the DB every 5 minutes when no duplicates are found. The reload previously held the write-lock for a full table scan on every cleanup cycle.
- Reliability: no more redundant full rescan on every boot. The file watcher took its baseline snapshot while the startup scan was still running, so the first tick always saw a "changed" tree and triggered a second full scan. The watcher now waits for the startup scan to finish before snapshotting.
- Reliability: the review worker's first run is delayed 90s after boot so cover extraction and cover fetching complete first - previously it could flag tracks as missing covers before the boot-time cover pass ran, and those flags persisted on recheck.
- Mobile/Safari playback: tracks now start instantly on iPhone and iPad. iOS Safari can't stream FLAC/Opus/Ogg (it must download the whole file before playing), which made large FLACs take tens of seconds to load or get skipped. The player now detects which formats the browser can stream and requests a transcoded AAC copy for unsupported ones; the server transcodes on demand (ffmpeg, cached per track, invalidated when the source file changes) and serves it with full seek support. Desktop browsers keep getting the original lossless file untouched. Transcoding can be tuned (bitrate) or disabled in Settings; falls back to the original file if ffmpeg is unavailable. New tracks are primed in the background so the first play is instant too.
- Build: the server now compiles and runs on Windows as well as Linux/macOS. The MusicBrainz cross-process rate-limit file lock (Unix `flock`) and the download process-tree kill (Unix process groups + `kill -pgid`) were Unix-only syscalls that broke the Windows build; they're now build-tag-split per platform (Windows uses `LockFileEx` and `taskkill /T`). No behavior change on Linux/macOS; `scripts/start.bat` now builds successfully.
- Fix (downloads): the download watchdog no longer resets jobs that are still searching. `orphanReset` ran every 2 minutes and re-queued any `searching`/`downloading`/`tagging` job with no registered subprocess - but search-phase jobs (YouTube/Soulseek search) legitimately have no subprocess, so they were reset mid-search and processed a second time. This caused duplicate downloads, the UI flipping a completed job back to "downloading", and download slots being consumed by duplicates - worst for Soulseek, whose search can wait tens of minutes on the login mutex behind in-flight downloads. `orphanReset` now requires a job to be persistently orphaned (active status, no subprocess) for ~45 min before resetting - comfortably past any legitimate search window. Restart-time orphans are still recovered by `RecoverStalledDownloads` at boot.
- Concurrency: playlist-position assignment and the favorite/download toggles now run inside `BEGIN IMMEDIATE` transactions. Concurrent calls could previously interleave at statement granularity (e.g. several downloads finishing into the same playlist at once both read `MAX(position)` and created duplicate positions; rapid toggles lost updates). The legacy single-admin `DbAddRecent` - untransactional and with no callers - is removed; the live per-user recents path (`DbAddUserRecent`) was already transactional.
- Fix (downloads): the retry endpoint now rejects non-`failed` jobs with 409. It previously re-queued any job by id, so retrying an in-flight job would spawn a second processing goroutine (duplicate download). The UI only surfaces Retry on failed jobs, so this was reachable only via a direct API call.
## 2026-08-02 - Corrupt-audio detection

- Library: new "Scan for Corrupt Audio" admin action (Settings → Library/Tasks) decode-checks every file and surfaces corrupt ones in Needs Review under a "Corrupt Audio" flag - finds bad files nobody has played yet, complementing the playback-failure detector. Runs in the background with live progress; non-destructive (flags only).
- Downloads: newly downloaded files are now decode-validated (ffmpeg decodes the whole stream to null) before being accepted into the library, catching mid-stream corruption that passes the existing ffprobe header check. A file with intact headers but broken audio frames previously entered the library and only failed when played; it's now rejected at download time. (End-truncation was already caught by the duration-ratio check.)
- Bad-file detection: tracks that fail to play in-browser (decode error or unsupported codec) are now reported to the server and surface in Needs Review under a new "Playback Failed" flag. Previously the player logged the failure to the browser console and skipped - the most reliable "this file is broken" signal was discarded, so corrupt/truncated downloads stayed hidden. Network errors are ignored (transient); the periodic review worker now preserves this externally-set flag instead of wiping it on recheck.
- Fix: "Retry All" on the downloads/failed tab now retries every failed job in a single request instead of firing one HTTP call per job. The old per-job loop aborted on the first transient error (DB write contention, a 4xx, a network blip), leaving most of a large failed batch un-retried.
## 2026-07-30 - Desktop home & mini-player

- Home (desktop): "New Songs" and "Playlists" sections now use multi-column grids (2 columns at ≥768px, 3 at ≥1440px).
- Home: section titles now have a subtle gradient fade and slightly brighter text.
- Home: shuffle dice has ambient rotation again (slow continuous tumble on all axes).
- Desktop mini-player: progress bar expands on hover (desktop ≥768px only) and is click/drag-seekable - scrub or jump within a track without opening the full now-playing screen. Mobile is unchanged.
- Desktop mini-player: added shuffle, repeat, like, share, download, and more (track context menu) buttons. Active states use the album-derived accent color.
- Desktop mini-player: closing the now-playing overlay no longer force-hides the playlist/queue panel - it stays in whatever state it was in.
- Home (desktop): "Listen Again" grid now uses available width - removed the 1100px max-width cap, added a 7-column layout at ≥1440px, and re-renders on resize so the card count matches the column count (2 rows at every breakpoint).
- UI: context menu options now show a pointer cursor on hover (previously showed a text I-beam).
- Reliability: scanner now checks the DB commit error and skips the in-memory library update on failure - previously a failed commit left the UI showing tracks the DB never persisted, diverging from what a restart would load.
- Reliability: playlist UUID generation uses `google/uuid` instead of swallowing `crypto/rand` read errors (OS entropy failure previously yielded a zero-byte UUID and a PK violation).
- Security: `FinderCoverHandler` now closes upstream response bodies on 404/fallback paths - previously each non-200 MusicBrainz lookup leaked an HTTP connection until process exit.
- Security: `Content-Disposition` filename in download responses strips CR/LF/quotes - track titles can originate from remote YouTube metadata; this prevents response-splitting/header-injection toward anyone who downloads a track.
- Concurrency: the review-enrich active flag is now mutex-guarded - the unlocked read in `ReviewProgressHandler` raced the enrich goroutine's writes (benign data race, visible under `-race`).
- Privacy: `noindex, nofollow` meta tag in `index.html` plus a `/robots.txt` (`Disallow: /`) tell search engines not to index the app or follow its links. Deep links (`?play=`, `?album=`, `?playlist=`, `?artist=`) are unaffected - they're query-string based and handled client-side.
- Audio normalization (**experimental**): tracks are analyzed (EBU R128 via ffmpeg, lazy on first play) and replayed at a configurable target loudness (default −14 LUFS) using a shared Web Audio gain node. Per-track gain is cached in the DB and served via `/api/normalize/<id>`; the player applies it before playback. Enabled by default; toggle in Settings → Playback. The visualizer now taps the player's audio graph (post-gain) instead of building its own, so bars reflect the normalized signal. Marked experimental pending browser-matrix verification of the shared Web Audio graph across Safari/Chrome/Firefox.
- Fix: deleting a track no longer blocks re-downloading it from Finder - the download-queue dedup check now ignores completed jobs (previously any non-failed history row counted).
- Downloads: split the old "Soulseek only" mode into **Soulseek only (no YouTube fallback)** and **Soulseek preferred (falls back to YouTube)**. The old "Soulseek only" silently fell back to YouTube on any Soulseek failure; the new strict mode honors the label, and users who want the previous behavior pick "Soulseek preferred".
- Settings UI: download-source dropdown now reads consistently in fallback order - "Auto - YouTube, then Soulseek", "Auto - Soulseek, then YouTube", "YouTube only", "Soulseek only" (replacing the previous mix of dashes, commas, "preferred", and "(no YouTube fallback)" styles).
- Settings UI (admin): replaced the six-button tab bar with a centered section dropdown (Playback/Downloads/Library/Tasks/Users/About). Non-admin Account/About tabs are unchanged.

## 2026-07-29 - Player skip diagnostics

### Frontend
- Added console logging to `_onMediaError` / load-timeout / play-reject paths to identify which trigger fires when tracks skip (uncommitted investigation; revert once root cause is found)

### Unraid
- Community Apps `<Changes>` now shows a sanitized, dated changelog history (security specifics kept out of the public panel); added AGENTS.md note to always sanitize CA listing text

## 2026-07-28 - Security hardening, bug fixes, visualizer

### Security
- Static-file whitelist for SPA catch-all (was serving `data/music.db` unauthenticated)
- Path-traversal guards on cover/artist-art/finder cover handlers
- Auth required on previously-open endpoints: shared-queue, watch, resolve-url, search, preview, finder-youtube, track-duration
- Body cap on shared-queue writes
- Subprocess timeouts + concurrency caps on yt-dlp/python spawns (preview, v2-search, watched-playlist extract)

### Auth
- Password change now invalidates other sessions (keeps the current device logged in)
- First-run setup race guarded against duplicate admin creation

### Library
- AutoSort rolls back rename on DB failure (no more orphaned favorites); skips overwrite of existing destination
- Ring buffer log snapshot off-by-one fixed

### Frontend
- Visualizer shader cost halved (fixes audio contention when visualizer is on)
- Dice shuffle: Z-axis-only rotation, smooth pose blend on drag/release
- API client handles empty 204 responses

Full audit report: `docs/audits/2026-07-28-seekify-audit.md`.