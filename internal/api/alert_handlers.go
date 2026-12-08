package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"solarview/internal/model"
	"solarview/internal/store"
)

type alertDeliveryResponse struct {
	PluginInstanceID string     `json:"plugin_instance_id"`
	InstanceName     string     `json:"instance_name"`
	State            string     `json:"state"`
	Status           string     `json:"status"`
	Attempts         int        `json:"attempts"`
	LastError        string     `json:"last_error"`
	SentAt           *time.Time `json:"sent_at"`
}

type alertDetail struct {
	model.Alert
	Deliveries []alertDeliveryResponse `json:"deliveries"`
}

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	switch state {
	case "", "active", "resolved", "all":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "state must be active, resolved or all", nil)
		return
	}
	filter := state
	if filter == "all" {
		filter = ""
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, http.StatusBadRequest, "bad_request", "limit must be between 1 and 1000", nil)
			return
		}
		limit = n
	}
	alerts, err := s.Store.ListAlerts(r.Context(), "", filter, limit)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, alerts)
}

func (s *Server) getAlert(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.GetAlert(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "alert not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	deliveries, err := s.Store.ListDeliveries(r.Context(), a.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	detail := alertDetail{Alert: a, Deliveries: make([]alertDeliveryResponse, 0, len(deliveries))}
	for _, d := range deliveries {
		name := ""
		if inst, err := s.Store.GetPluginInstance(r.Context(), d.PluginInstanceID); err == nil {
			name = inst.Name
		}
		detail.Deliveries = append(detail.Deliveries, alertDeliveryResponse{
			PluginInstanceID: d.PluginInstanceID,
			InstanceName:     name,
			State:            d.State,
			Status:           d.Status,
			Attempts:         d.Attempts,
			LastError:        d.LastError,
			SentAt:           d.SentAt,
		})
	}
	writeJSON(w, http.StatusOK, detail)
}
