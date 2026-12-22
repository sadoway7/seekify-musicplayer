package handlers

import (
	"encoding/json"
	"fmt"
	"musicapp/internal/auth"
	"musicapp/internal/store"
	"net/http"
	"strings"
)

func PlaylistsHandler(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	switch r.Method {
	case http.MethodGet:
		playlists := store.DbGetPlaylists(u.ID)
		writeJSON(w, playlists)

	case http.MethodPost:
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		if body.Name == "" {
			http.Error(w, "Name is required", http.StatusBadRequest)
			return
		}

		playlist := store.DbCreatePlaylist(u.ID, body.Name)

		writeJSON(w, playlist)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func PlaylistHandler(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	id := strings.TrimPrefix(r.URL.Path, "/api/playlists/")

	switch r.Method {
	case http.MethodPut:
		var body struct {
			Name     string   `json:"name"`
			TrackIDs []string `json:"trackIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		owned, err := store.DbUpdatePlaylist(u.ID, id, body.Name, body.TrackIDs)
		if err != nil {
			http.Error(w, "update playlist: "+err.Error(), http.StatusInternalServerError)
			return
		}

		playlists := store.DbGetPlaylists(u.ID)
		for _, p := range playlists {
			if p.ID == id {
				if !owned {
					// Listed for the user but not owned by them ⇒ shared/system playlist.
					http.Error(w, "shared playlists are read-only", http.StatusForbidden)
					return
				}
				writeJSON(w, p)
				return
			}
		}
		http.Error(w, "Playlist not found", http.StatusNotFound)

	case http.MethodDelete:
		if !store.DbDeletePlaylist(u.ID, id) {
			http.Error(w, "Playlist not found", http.StatusNotFound)
			return
		}

		writeJSON(w, map[string]bool{"deleted": true})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func FavoritesHandler(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	favorites := store.DbGetUserFavorites(u.ID)
	writeJSON(w, favorites)
}

func FavoriteToggleHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u := auth.CurrentUser(r)
	trackID := strings.TrimPrefix(r.URL.Path, "/api/favorites/")
	if trackID == "" {
		http.Error(w, "missing track id", http.StatusBadRequest)
		return
	}
	added := store.DbToggleUserFavorite(u.ID, trackID)
	writeJSON(w, map[string]bool{"added": added})
}

// Blocked is the per-user thumbs-down ("never for me"): same shapes as the
// favorites endpoints above - GET lists track ids, POST /<id> toggles.
func BlockedHandler(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	blocked := store.DbGetBlocked(u.ID)
	writeJSON(w, blocked)
}

func BlockedToggleHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u := auth.CurrentUser(r)
	trackID := strings.TrimPrefix(r.URL.Path, "/api/blocked/")
	if trackID == "" {
		http.Error(w, "missing track id", http.StatusBadRequest)
		return
	}
	added := store.DbToggleBlocked(u.ID, trackID)
	writeJSON(w, map[string]bool{"added": added})
}

func RecentHandler(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	recent := store.DbGetUserRecent(u.ID)
	writeJSON(w, recent)
}

func RecentAddHandler(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	trackID := strings.TrimPrefix(r.URL.Path, "/api/recent/")
	if trackID == "" {
		http.Error(w, "missing track id", http.StatusBadRequest)
		return
	}
	if err := store.DbAddUserRecent(u.ID, trackID); err != nil {
		http.Error(w, "add recent: "+err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"added": true})
}

// maxSharedQueueTracks bounds one stored queue. A favorites list is routinely
// several hundred tracks, so the original 500 cap rejected the queue people
// most want to share; 10k admits a whole-library queue (~150KB of IDs).
const maxSharedQueueTracks = 10000

func SharedQueueCreateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB cap
	var body struct {
		TrackIDs []string `json:"trackIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.TrackIDs) == 0 {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if len(body.TrackIDs) > maxSharedQueueTracks {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("Too many tracks to share (%d) - the limit is %d", len(body.TrackIDs), maxSharedQueueTracks))
		return
	}
	trackJSON, _ := json.Marshal(body.TrackIDs)
	id := store.DbSaveSharedQueue(string(trackJSON))
	writeJSON(w, map[string]string{"id": id})
}

func SharedQueueGetHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/shared-queue/")
	if id == "" {
		http.Error(w, "Missing queue id", http.StatusBadRequest)
		return
	}
	ids, err := store.DbGetSharedQueue(id)
	if err != nil {
		http.Error(w, "Queue not found", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string][]string{"trackIds": ids})
}
