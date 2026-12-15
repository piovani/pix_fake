package fault

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Rule struct {
	Method     string `json:"method,omitempty"`
	PathPrefix string `json:"path_prefix,omitempty"`

	Status int `json:"status,omitempty"`

	RetryAfter int `json:"retry_after,omitempty"`

	DelayMS int `json:"delay_ms,omitempty"`

	Count int `json:"count,omitempty"`
}

func (r Rule) Validate() error {
	switch {
	case r.Status != 0 && r.Status != http.StatusTooManyRequests && r.Status != http.StatusServiceUnavailable:
		return errors.New("status must be 429 or 503 (or omitted, to only delay)")
	case r.Status == 0 && r.DelayMS <= 0:
		return errors.New("a rule needs a status or a delay_ms")
	case r.DelayMS < 0 || r.DelayMS > 60000:
		return errors.New("delay_ms must be between 0 and 60000")
	case r.RetryAfter < 0 || r.RetryAfter > 3600:
		return errors.New("retry_after must be between 0 and 3600 seconds")
	case r.Count < 0:
		return errors.New("count cannot be negative")
	case r.Method != "" && r.Method != strings.ToUpper(r.Method):
		return errors.New("method must be upper case, such as GET")
	case r.PathPrefix != "" && !strings.HasPrefix(r.PathPrefix, "/"):
		return errors.New("path_prefix must start with /")
	case strings.HasPrefix(r.PathPrefix, "/mock"):
		return errors.New("rules cannot target the control API")
	}
	return nil
}

type Active struct {
	ID        int  `json:"id"`
	Rule      Rule `json:"rule"`
	Remaining int  `json:"remaining,omitempty"`
}

type Set struct {
	mu     sync.Mutex
	nextID int
	rules  []*Active
}

func (s *Set) Add(r Rule) (int, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	s.rules = append(s.rules, &Active{ID: s.nextID, Rule: r, Remaining: r.Count})
	return s.nextID, nil
}

func (s *Set) Remove(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.rules {
		if a.ID == id {
			s.rules = append(s.rules[:i], s.rules[i+1:]...)
			return true
		}
	}
	return false
}

func (s *Set) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules = nil
}

func (s *Set) List() []Active {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Active, len(s.rules))
	for i, a := range s.rules {
		out[i] = *a
	}
	return out
}

func (s *Set) take(r *http.Request) (Rule, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.rules {
		if a.Rule.Method != "" && a.Rule.Method != r.Method {
			continue
		}
		if !strings.HasPrefix(r.URL.Path, a.Rule.PathPrefix) {
			continue
		}
		rule := a.Rule
		if a.Rule.Count > 0 {
			a.Remaining--
			if a.Remaining <= 0 {
				s.rules = append(s.rules[:i], s.rules[i+1:]...)
			}
		}
		return rule, true
	}
	return Rule{}, false
}

func (s *Set) Middleware(next http.Handler, exempt []string, respond func(w http.ResponseWriter, r *http.Request, status int)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, p := range exempt {
			if strings.HasPrefix(r.URL.Path, p) {
				next.ServeHTTP(w, r)
				return
			}
		}
		rule, ok := s.take(r)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if rule.DelayMS > 0 {
			select {
			case <-time.After(time.Duration(rule.DelayMS) * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		if rule.Status == 0 {
			next.ServeHTTP(w, r)
			return
		}
		if rule.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(rule.RetryAfter))
		}
		respond(w, r, rule.Status)
	})
}
