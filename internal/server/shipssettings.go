package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jbuffin/admiral/internal/config"
)

type shipsSettings struct {
	MaxShips         int `json:"max_ships"`
	CampaignMaxShips int `json:"campaign_max_ships"`
}

func (s *Server) serveShipsSettings(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		http.NotFound(w, r)
		return
	}
	s.writeShipsSettings(w)
}

func (s *Server) writeShipsSettings(w http.ResponseWriter) {
	cfg := s.Config.Current()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(shipsSettings{MaxShips: cfg.MaxShips, CampaignMaxShips: cfg.CampaignMaxShips})
}

func (s *Server) serveShipsSettingsSave(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		MaxShips         *int `json:"max_ships"`
		CampaignMaxShips *int `json:"campaign_max_ships"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "request is not valid JSON with whole numbers: "+err.Error())
		return
	}
	// max_ships has no ceiling, so a larger value set by hand saves back.
	if req.MaxShips == nil || *req.MaxShips < 1 {
		writeJSONError(w, http.StatusBadRequest, "Autopilot ships at once is a whole number, 1 or more.")
		return
	}
	if req.CampaignMaxShips == nil || *req.CampaignMaxShips < 1 || *req.CampaignMaxShips > config.MaxCampaignMaxShips {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("Ships per campaign is a whole number from 1 to %d.", config.MaxCampaignMaxShips))
		return
	}
	err := s.Config.SetShipCaps(*req.MaxShips, *req.CampaignMaxShips)
	switch {
	case errors.Is(err, config.ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	default:
		s.writeShipsSettings(w)
	}
}
