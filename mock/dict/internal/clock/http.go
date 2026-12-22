package clock

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

var errBadChange = errors.New(`send "instant" (RFC 3339) or "offset" (such as "24h")`)

// Handler serves /mock/clock: GET reads it, POST moves it and DELETE goes back to the real time.
func Handler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var c Change
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&c)
		var d time.Duration
		if err == nil {
			d, err = OffsetOf(c)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		Set(d)
	case http.MethodDelete:
		Set(0)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"now": Now().UTC(), "offset": Offset().String()})
}
