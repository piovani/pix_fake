package main

import (
	"context"
	"net/http"
	"time"

	"pixfake/simulator/scenarios"
)

func (s *sim) scenarioList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, scenarios.All)
}

func (s *sim) scenarioRun(w http.ResponseWriter, r *http.Request) {
	// it goes on if the page is closed: stopping halfway would leave the clocks moved
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 4*time.Minute)
	defer cancel()
	res, err := s.world.Run(ctx, r.PathValue("name"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
