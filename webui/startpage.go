package webui

import (
	"net/http"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/notify"
)

// StartPage is the part of the start page that all products share: the state
// in one sentence, the traffic of the day and the notes on the system. The
// page of a product embeds it, adds its own lists and calls Sum.
type StartPage struct {
	Watch
	// State is "alert", "tasks" or "calm"; Headline says it in words. Tasks
	// counts the open tasks, System those of them in the system drawer.
	State    string
	Headline string
	Tasks    int
	System   int
	// Updated is the time the page was built.
	Updated time.Time
	// NoTraffic is set while the product has not handled anything yet.
	NoTraffic bool
	Day       *DayChart
	// Drawer is the id of the section the chart opens, set by the product.
	Drawer      string
	MailFailure *notify.Failure
	// Alarms are the present alarms of the system.
	Alarms []string
	// Status lists the states of the settings; its warnings are tasks.
	Status StatusList
	// Draft counts the unactivated changes of the settings and names who
	// saved them; for users who may activate them.
	Draft        int
	DraftAuthors string
	// SetupOpen counts the open steps of the commissioning, recommended ones
	// included; for users who may read the settings.
	SetupOpen int
}

// StartPage loads the common part of the start page for a product with a
// Setup. While a required step of the commissioning is open, users who manage
// the system get the checklist instead. ok is false when the request is answered already.
func (s *Server) StartPage(w http.ResponseWriter, r *http.Request) (page StartPage, ok bool) {
	page = StartPage{Status: s.SettingsStatus(r), Updated: s.Now()}
	if CurrentUser(r).MayReadSettings() {
		setup, err := s.loadSetup(r, page.Status)
		if err != nil {
			s.ServerError(w, r, err)
			return page, false
		}
		if !setup.Complete() && CurrentUser(r).MayManageSystem() && r.URL.Query().Get("view") != "overview" {
			s.renderSetup(w, r, setup)
			return page, false
		}
		page.SetupOpen = setup.Open()
	}
	if err := s.loadStartPage(r, &page); err != nil {
		s.ServerError(w, r, err)
		return page, false
	}
	return page, true
}

func (s *Server) loadStartPage(r *http.Request, page *StartPage) error {
	ctx := r.Context()
	traffic, err := s.extension.Setup.Traffic(ctx)
	if err != nil {
		return err
	}
	page.NoTraffic = !traffic
	if page.Day, err = s.loadDay(ctx); err != nil {
		return err
	}
	if s.Notifier != nil && s.Settings.Common().Notify.Enabled {
		if page.MailFailure, err = s.Notifier.LastFailure(ctx); err != nil {
			return err
		}
	}
	if s.Notifier != nil {
		if page.Alarms, err = s.Notifier.SystemAlarms(ctx, s.Renderer.Translator(r)); err != nil {
			return err
		}
	}
	if CurrentUser(r).MayReadSettings() {
		page.Draft, page.DraftAuthors, err = s.DraftSummary(r)
	}
	return err
}

// Sum completes the page after the product has filled Watch: tasks are the
// open tasks of its lists, notes those of its template "systemnotes".
func (p *StartPage) Sum(translator i18n.Translator, tasks, notes int) {
	p.NoData = p.NoTraffic
	p.System = notes + len(p.Alarms) + p.Status.Warnings()
	if p.MailFailure != nil {
		p.System++
	}
	if p.Draft > 0 {
		p.System++
	}
	p.Tasks = tasks + p.System
	p.State, p.Headline = OverviewState(translator, p.AlertHosts, p.Tasks)
}

// heroContext is the data of the template "hero".
type heroContext struct {
	Page               Page
	State, Title, Text string
}
