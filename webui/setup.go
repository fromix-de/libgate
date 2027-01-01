package webui

import (
	"context"
	"net/http"
	"slices"

	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/store"
)

// The commissioning lists what an administrator does after the installation
// until the product handles real traffic. Most steps are read from the state
// of the system; what cannot be seen from here, such as the rules of the
// firewall, is confirmed by an administrator. While a required step is open,
// the start page shows the checklist to administrators instead of the
// overview.

const setupPath = "/setup"

// Kinds of steps.
const (
	SetupAuto     = "auto"     // detected from the state of the system
	SetupConfirm  = "confirm"  // confirmed by an administrator
	setupOptional = "optional" // recommended, not required
)

// Setup is the checklist of a product. The core adds the recommended steps
// for the notification and the certificate of the web interface.
type Setup struct {
	// Steps returns the required steps in their order and the data that the
	// template "setupstep" of the product reads from .Page.Data.Extra. status
	// are the states of the settings.
	Steps func(r *http.Request, status StatusList) ([]SetupStep, any, error)
	// Traffic reports whether the product has handled anything yet.
	Traffic func(ctx context.Context) (bool, error)
	// More is a page for the time after the commissioning, named by the text
	// setup.more_tls.
	More string
}

// SetupStep is a step of the checklist. Its texts are setup.<ID>.title and
// .explain, .open and .state for its state, .open_page for Link, .confirm and
// .revoke for a step to confirm, .wait and .wait_hint with Wait.
//
// A step shows the button to confirm it, a link or, without both, the
// template "setupstep" of the product.
type SetupStep struct {
	ID, Kind string
	Done     bool   // filled by the core for a step to confirm
	State    string // text instead of .open or .state
	Explain  string // text instead of .explain
	Link     string // page on which the step is done
	Wait     bool   // done with the first traffic: the open checklist waits for it

	Number    int
	Current   bool
	Confirmed store.SetupConfirmation
}

// setupPage is the data of the checklist.
type setupPage struct {
	Steps        []SetupStep
	Done         int
	RequiredOpen int
	More         string
	Extra        any // of the product
}

// Complete reports whether every required step is done.
func (p setupPage) Complete() bool { return p.RequiredOpen == 0 }

// Open counts the open steps, recommended ones included.
func (p setupPage) Open() int { return len(p.Steps) - p.Done }

// setupContext passes a step and the page to the template of a step.
type setupContext struct {
	Page Page
	Step SetupStep
}

func (s *Server) setupRoutes(mux *http.ServeMux) {
	if s.extension.Setup == nil {
		return
	}
	mux.Handle("GET "+setupPath, Require(store.RightSettings, s.handleSetup))
	mux.Handle("GET "+setupPath+"/progress", Require(store.RightSettings, s.handleSetupProgress))
	mux.Handle("POST "+setupPath+"/{step}", Require(store.RightSystem, s.handleConfirmSetup))
}

// loadSetup determines the steps of the commissioning and renews their count
// in the side menu.
func (s *Server) loadSetup(r *http.Request, status StatusList) (setupPage, error) {
	page := setupPage{More: s.extension.Setup.More}
	var err error
	if page.Steps, page.Extra, err = s.extension.Setup.Steps(r, status); err != nil {
		return page, err
	}
	for _, step := range []struct{ id, tab string }{{"notify", TabNotifications}, {"certificate", TabWeb}} {
		done := slices.ContainsFunc(status.Tiles, func(t module.Tile) bool { return t.TitleKey == "settings.tab."+step.tab && t.Status == "ok" })
		page.Steps = append(page.Steps, SetupStep{ID: step.id, Kind: setupOptional, Done: done, Link: "/settings?tab=" + step.tab})
	}
	for i := range page.Steps {
		step := &page.Steps[i]
		step.Number = i + 1
		if step.Kind == SetupConfirm {
			if step.Confirmed, step.Done, err = s.Store.Q().SetupStepConfirmation(r.Context(), step.ID); err != nil {
				return page, err
			}
		}
		if step.Done {
			page.Done++
		} else if step.Kind != setupOptional {
			page.RequiredOpen++
		}
	}
	// The required steps come first in the list.
	if current := slices.IndexFunc(page.Steps, func(step SetupStep) bool { return !step.Done }); current >= 0 {
		page.Steps[current].Current = true
	}
	badge := NavBadge{Count: page.Open(), Level: "info"}
	if !page.Complete() {
		badge.Level = "soon"
	}
	s.setupOpen.set(s.Now(), badge)
	return page, nil
}

// setupBadge returns the open steps for the side menu of an administrator:
// "soon" while a required step is open, "info" while only recommended ones are.
func (s *Server) setupBadge(r *http.Request) NavBadge {
	if s.extension.Setup == nil {
		return NavBadge{}
	}
	badge, fresh := s.setupOpen.get(s.Now(), setupBadgeAge)
	if fresh {
		return badge
	}
	if _, err := s.loadSetup(r, s.SettingsStatus(r)); err != nil {
		s.Logger.Warn("reading the commissioning failed", "error", err)
		return badge
	}
	badge, _ = s.setupOpen.get(s.Now(), setupBadgeAge)
	return badge
}

// handleSetup shows the checklist of the commissioning.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	page, err := s.loadSetup(r, s.SettingsStatus(r))
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.renderSetup(w, r, page)
}

func (s *Server) renderSetup(w http.ResponseWriter, r *http.Request, page setupPage) {
	s.Renderer.Render(w, r, http.StatusOK, "setup", "setup.title", page)
}

// handleSetupProgress answers "1" once there is traffic and "0" before; the
// checklist reloads itself when the answer changes.
func (s *Server) handleSetupProgress(w http.ResponseWriter, r *http.Request) {
	traffic, err := s.extension.Setup.Traffic(r.Context())
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	answer := "0"
	if traffic {
		answer = "1"
	}
	_, _ = w.Write([]byte(answer))
}

// handleConfirmSetup records or revokes the confirmation of a step.
func (s *Server) handleConfirmSetup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("step")
	page, err := s.loadSetup(r, s.SettingsStatus(r))
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	if !slices.ContainsFunc(page.Steps, func(step SetupStep) bool { return step.ID == id && step.Kind == SetupConfirm }) {
		http.NotFound(w, r)
		return
	}
	action, change := "setup.revoke", func(ctx context.Context, q store.Queries) error { return q.RevokeSetupStep(ctx, id) }
	if FormBool(r, "confirm") {
		action, change = "setup.confirm", func(ctx context.Context, q store.Queries) error {
			return q.ConfirmSetupStep(ctx, id, CurrentUser(r).Username, s.Now())
		}
	}
	err = Change(s, r, s.Store.InTx, action, func(ctx context.Context, q store.Queries) (string, error) { return "step=" + id, change(ctx, q) })
	s.setupOpen.forget()
	if err != nil {
		s.Fail(w, r, setupPath, err)
		return
	}
	Redirect(w, r, setupPath, "saved")
}
