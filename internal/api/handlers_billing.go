package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func (s *Server) handleListBillingPlans(w http.ResponseWriter, _ *http.Request) {
	plans, err := s.store.ListSubscriptionPlans()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if plans == nil {
		plans = []store.SubscriptionPlan{}
	}
	summary := analytics.ComputeBillingSummary(s.GetConfig(), plans, time.Now().UTC())
	writeJSON(w, http.StatusOK, map[string]any{
		"plans":   plans,
		"summary": summary,
	})
}

func validatePlanInput(p *store.SubscriptionPlan) error {
	p.Provider = strings.ToLower(strings.TrimSpace(p.Provider))
	p.PlanName = strings.TrimSpace(p.PlanName)
	p.StartMonth = strings.TrimSpace(p.StartMonth)
	p.EndMonth = strings.TrimSpace(p.EndMonth)
	p.Note = strings.TrimSpace(p.Note)
	if p.Provider == "" {
		return errors.New("provider is required")
	}
	if p.MonthlyPriceUSD < 0 {
		return errors.New("monthly_price_usd must be >= 0")
	}
	if _, _, err := analytics.ParseYearMonth(p.StartMonth); err != nil {
		return err
	}
	if p.IsPresent {
		p.EndMonth = ""
	} else if p.EndMonth != "" {
		if _, _, err := analytics.ParseYearMonth(p.EndMonth); err != nil {
			return err
		}
		if p.EndMonth < p.StartMonth {
			return errors.New("end_month must be >= start_month")
		}
	}
	return nil
}

func (s *Server) handleCreateBillingPlan(w http.ResponseWriter, r *http.Request) {
	var p store.SubscriptionPlan
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if err := validatePlanInput(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	created, err := s.store.CreateSubscriptionPlan(p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	plans, _ := s.store.ListSubscriptionPlans()
	writeJSON(w, http.StatusCreated, map[string]any{
		"plan":    created,
		"plans":   plans,
		"summary": analytics.ComputeBillingSummary(s.GetConfig(), plans, time.Now().UTC()),
	})
}

func (s *Server) handleUpdateBillingPlan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid plan id"})
		return
	}
	var p store.SubscriptionPlan
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	p.ID = id
	if err := validatePlanInput(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.store.UpdateSubscriptionPlan(p); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "plan not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	plans, _ := s.store.ListSubscriptionPlans()
	writeJSON(w, http.StatusOK, map[string]any{
		"plans":   plans,
		"summary": analytics.ComputeBillingSummary(s.GetConfig(), plans, time.Now().UTC()),
	})
}

func (s *Server) handleDeleteBillingPlan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid plan id"})
		return
	}
	if err := s.store.DeleteSubscriptionPlan(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "plan not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	plans, _ := s.store.ListSubscriptionPlans()
	if plans == nil {
		plans = []store.SubscriptionPlan{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"plans":   plans,
		"summary": analytics.ComputeBillingSummary(s.GetConfig(), plans, time.Now().UTC()),
	})
}
