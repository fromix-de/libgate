package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

// Keys in the meta table.
const (
	metaLastSent = "notify.last_sent" // end of the last summary period, unix seconds
	metaError    = "notify.error"     // last delivery error, empty after a success
	metaErrorAt  = "notify.error_at"  // unix seconds
)

// maxCatchUp limits how far back a summary reaches, for example after the
// notification was switched off for a long time.
const maxCatchUp = 7 * 24 * time.Hour

// Service builds and sends the daily summary and reports alarms at once.
type Service struct {
	Store    *store.Store
	Settings settings.Store
	Source   Source
	Service  string // sender is <Service>@<Hostname> by default
	Catalog  *i18n.Catalog
	Mailer   Mailer
	Hostname string
	Logger   *slog.Logger
	Now      func() time.Time
	// Pair returns the state of the pair the node belongs to, nil without
	// one; nil for a product that cannot be paired.
	Pair func() *pairstate.Status
	// Alarms are the sources of the states that are reported at once.
	Alarms []AlarmSource
}

// Failure is the last failed delivery.
type Failure struct {
	Error string
	At    time.Time
}

// Run sends the summary of the period that ended at the last scheduled
// time, unless it was sent already. A period without events is closed
// without an e-mail. After a failed delivery the next run tries again.
func (s *Service) Run(ctx context.Context) error {
	values := s.Settings.Common()
	if !values.Notify.Enabled {
		return nil
	}
	location := s.Settings.Location()
	end, err := settings.LastSlot(s.Now(), values.Notify.Time, location)
	if err != nil {
		return err
	}
	q := s.Store.Q()
	last, err := s.lastSent(ctx, q)
	if err != nil || !last.Before(end) {
		return err
	}
	start := last
	if start.Before(end.Add(-maxCatchUp)) {
		start = end.Add(-24 * time.Hour)
	}
	digest, err := Collect(ctx, q, s.Source, values.Notify.Selected, start, end)
	if err != nil {
		return err
	}
	if s.Pair != nil && s.Pair().ReadOnly() {
		// The passive node reports only what happened to itself.
		digest.NewHosts, digest.Anomalies = nil, nil
	}
	if digest.Count() > 0 {
		message := Render(digest, s.Source, values.Notify, s.Catalog.Translator(values.UI.DefaultLanguage), location, s.sender(values))
		if err := s.send(ctx, q, values.Notify, message, fmt.Sprintf("events=%d", digest.Count())); err != nil {
			return err
		}
	} else if err := q.SetMeta(ctx, metaError, ""); err != nil {
		return err
	}
	return s.recordSent(ctx, q, end)
}

// send delivers a message and records the outcome. It fails when nobody got
// the message. Recipients the mail server refuses are only recorded: trying
// again would send the message to the others once more.
func (s *Service) send(ctx context.Context, q store.Queries, n settings.NotifyValues, message Message, content string) error {
	err := s.Mailer.Send(ctx, s.from(n), n.Recipients, message, s.Now())
	refused, delivered := errors.AsType[*RefusedError](err)
	if err != nil && !delivered {
		return errors.Join(err, s.recordFailure(ctx, q, err))
	}
	s.audit(ctx, q, "notify.sent", content+" recipients="+strings.Join(n.Recipients, ","))
	if delivered {
		return s.recordFailure(ctx, q, refused)
	}
	return q.SetMeta(ctx, metaError, "")
}

// Arm marks the most recent scheduled time as done, so that switching the
// notification on sends the first summary at the next scheduled time.
func (s *Service) Arm(ctx context.Context, values settings.Values) error {
	slot, err := settings.LastSlot(s.Now(), values.Notify.Time, s.Settings.Location())
	if err != nil {
		return err
	}
	q := s.Store.Q()
	return errors.Join(s.recordSent(ctx, q, slot), q.SetMeta(ctx, metaError, ""))
}

// Preview renders the summary with example events, as values would send
// it.
func (s *Service) Preview(values settings.Values) Message {
	location := s.Settings.Location()
	return Render(example(s.Source, s.Now()), s.Source, values.Notify, s.Catalog.Translator(values.UI.DefaultLanguage),
		location, s.sender(values))
}

// SendTest sends the preview to the recipients of values. The subject is
// marked as a test.
func (s *Service) SendTest(ctx context.Context, values settings.Values) error {
	if len(values.Notify.Recipients) == 0 {
		return errors.New("no recipients")
	}
	message := s.Preview(values)
	message.Subject = s.Catalog.Translator(values.UI.DefaultLanguage).T("notify.test_prefix") + " " + message.Subject
	return s.Mailer.Send(ctx, s.from(values.Notify), values.Notify.Recipients, message, s.Now())
}

// LastFailure returns the last failed delivery, or nil when the last
// delivery succeeded.
func (s *Service) LastFailure(ctx context.Context) (*Failure, error) {
	q := s.Store.Q()
	text, err := metaOrEmpty(ctx, q, metaError)
	if err != nil || text == "" {
		return nil, err
	}
	at, err := metaTime(ctx, q, metaErrorAt)
	if err != nil {
		return nil, err
	}
	return &Failure{Error: text, At: at}, nil
}

func (s *Service) sender(values settings.Values) Sender {
	return Sender{Hostname: s.Hostname, Product: s.Settings.CommonConfig().Product.Name}
}

// from returns the sender address; without one DefaultSender.
func (s *Service) from(n settings.NotifyValues) string {
	if n.Sender != "" {
		return n.Sender
	}
	return s.DefaultSender()
}

// DefaultSender is the sender address without a configured one.
func (s *Service) DefaultSender() string { return s.Service + "@" + s.Hostname }

func (s *Service) lastSent(ctx context.Context, q store.Queries) (time.Time, error) {
	return metaTime(ctx, q, metaLastSent)
}

func (s *Service) recordSent(ctx context.Context, q store.Queries, end time.Time) error {
	return q.SetMeta(ctx, metaLastSent, strconv.FormatInt(end.Unix(), 10))
}

// recordFailure keeps the error for the overview. The audit log receives
// it once, not on every retry.
func (s *Service) recordFailure(ctx context.Context, q store.Queries, sendErr error) error {
	// Answers of the mail server can have several lines.
	text := strings.ReplaceAll(sendErr.Error(), "\n", "; ")
	previous, err := metaOrEmpty(ctx, q, metaError)
	if err != nil {
		return err
	}
	if previous != text {
		s.audit(ctx, q, "notify.failed", text)
	}
	return errors.Join(
		q.SetMeta(ctx, metaError, text),
		q.SetMeta(ctx, metaErrorAt, strconv.FormatInt(s.Now().Unix(), 10)),
	)
}

// audit records an action of the service. A failure is logged; it does
// not stop the delivery.
func (s *Service) audit(ctx context.Context, q store.Queries, action, details string) {
	err := q.AddAudit(ctx, store.AuditEntry{Time: s.Now(), Username: store.SystemUser, Action: action, Details: details})
	if err != nil {
		s.Logger.Error("audit failed", "action", action, "error", err)
	}
}

func metaOrEmpty(ctx context.Context, q store.Queries, key string) (string, error) {
	value, err := q.GetMeta(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return value, err
}

func metaTime(ctx context.Context, q store.Queries, key string) (time.Time, error) {
	text, err := metaOrEmpty(ctx, q, key)
	if err != nil || text == "" {
		return time.Time{}, err
	}
	seconds, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("meta %s: %w", key, err)
	}
	return time.Unix(seconds, 0), nil
}

// example returns a summary with one new host and the example events of the
// product, for the preview and the test e-mail.
func example(source Source, now time.Time) Digest {
	end := now.Truncate(time.Minute)
	findings, events := source.Example(end)
	return Digest{
		Start: end.Add(-24 * time.Hour),
		End:   end,
		NewHosts: []store.Client{{Address: "192.0.2.15", Alias: "pc-buchhaltung-04",
			CreatedAt: end.Add(-5 * time.Hour)}},
		Anomalies: findings,
		System:    events,
	}
}
