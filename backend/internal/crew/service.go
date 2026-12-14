// Package crew serves the peer accountability crew membership API: reading
// the caller's crews and pending invites, answering invites, leaving, and
// listing crew members. Matching itself lives in the worker; reports and
// score bands land in later slices.
package crew

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// Sentinel errors the handler maps to status codes.
var (
	ErrNoCrew       = errors.New("you are not in a crew")
	ErrNotMember    = errors.New("you are not a member of this crew")
	ErrNotInvited   = errors.New("no pending invite for this crew")
	ErrNotFound     = errors.New("not found")
	ErrInvalidInput = errors.New("invalid crew request")
)

// minActiveToForm is the smallest accepted crew: a forming crew flips to
// active once this many members accept (design: crews of 3-5).
const minActiveToForm = 3

// Store is the narrow sqlc seam the service needs; *db.Queries satisfies it
// and tests stub it.
type Store interface {
	ListCrewsForUser(ctx context.Context, userID uuid.UUID) ([]db.ListCrewsForUserRow, error)
	ListPendingInvitesForUser(ctx context.Context, userID uuid.UUID) ([]db.ListPendingInvitesForUserRow, error)
	ListCrewMembers(ctx context.Context, crewID uuid.UUID) ([]db.ListCrewMembersRow, error)
	GetCrew(ctx context.Context, id uuid.UUID) (db.Crew, error)
	GetCrewMembership(ctx context.Context, arg db.GetCrewMembershipParams) (db.CrewMember, error)
	RespondCrewInvite(ctx context.Context, arg db.RespondCrewInviteParams) (db.CrewMember, error)
	LeaveCrew(ctx context.Context, arg db.LeaveCrewParams) (db.CrewMember, error)
	CountActiveCrewMembers(ctx context.Context, crewID uuid.UUID) (int64, error)
	SetCrewStatus(ctx context.Context, arg db.SetCrewStatusParams) (db.Crew, error)
	GetActiveCrewThreadForCrew(ctx context.Context, crewID *uuid.UUID) (db.ChatThread, error)
	CreateCrewChatThread(ctx context.Context, crewID *uuid.UUID) (db.ChatThread, error)
	CloseCrewChatThreads(ctx context.Context, crewID *uuid.UUID) error
	CreateCrewReport(ctx context.Context, arg db.CreateCrewReportParams) (db.CrewReport, error)
	ListCrewReports(ctx context.Context, arg db.ListCrewReportsParams) ([]db.ListCrewReportsRow, error)
	UpdateCrewReportStatus(ctx context.Context, arg db.UpdateCrewReportStatusParams) (db.CrewReport, error)
	CountOpenCrewReports(ctx context.Context, crewID uuid.UUID) (int64, error)
}

// Member is one crew member as exposed to fellow members: identity and
// declared goals only - transcripts and raw scores never cross crew lines.
type Member struct {
	UserID        uuid.UUID  `json:"user_id"`
	DisplayName   string     `json:"display_name"`
	CoachingGoals []string   `json:"coaching_goals"`
	Status        string     `json:"status"`
	JoinedAt      *time.Time `json:"joined_at"`
}

// CrewView is a crew the caller belongs to (invited or active) plus its
// current member roster.
type CrewView struct {
	ID           uuid.UUID `json:"id"`
	Status       string    `json:"status"`
	MemberStatus string    `json:"member_status"`
	Members      []Member  `json:"members"`
}

// InviteView is a pending crew invite awaiting the caller's answer.
type InviteView struct {
	ID        uuid.UUID `json:"id"`
	InvitedAt time.Time `json:"invited_at"`
}

// MeResponse is GET /crew/me: every crew the caller is invited to or active
// in, plus the subset still awaiting an answer.
type MeResponse struct {
	Crews          []CrewView   `json:"crews"`
	PendingInvites []InviteView `json:"pending_invites"`
}

// Service holds the crew business rules over the store.
type Service struct {
	store Store
}

// NewService wires the service; cmd/api calls it once at startup.
func NewService(store Store) *Service {
	return &Service{store: store}
}

func toMember(row db.ListCrewMembersRow) Member {
	return Member{
		UserID:        row.UserID,
		DisplayName:   row.DisplayName,
		CoachingGoals: row.CoachingGoals,
		Status:        row.Status,
		JoinedAt:      row.JoinedAt,
	}
}

// Me returns the caller's crew memberships and pending invites.
func (s *Service) Me(ctx context.Context, userID uuid.UUID) (MeResponse, error) {
	crews, err := s.store.ListCrewsForUser(ctx, userID)
	if err != nil {
		return MeResponse{}, err
	}
	invites, err := s.store.ListPendingInvitesForUser(ctx, userID)
	if err != nil {
		return MeResponse{}, err
	}
	out := MeResponse{
		Crews:          make([]CrewView, 0, len(crews)),
		PendingInvites: make([]InviteView, 0, len(invites)),
	}
	for _, row := range crews {
		view := CrewView{
			ID:           row.ID,
			Status:       row.Status,
			MemberStatus: row.MemberStatus,
			Members:      []Member{},
		}
		members, err := s.store.ListCrewMembers(ctx, row.ID)
		if err != nil {
			return MeResponse{}, err
		}
		for _, m := range members {
			// Departed members stay in the table for the record but are not
			// shown to the crew.
			if m.Status == "invited" || m.Status == "active" {
				view.Members = append(view.Members, toMember(m))
			}
		}
		out.Crews = append(out.Crews, view)
	}
	for _, inv := range invites {
		out.PendingInvites = append(out.PendingInvites, InviteView{ID: inv.ID, InvitedAt: inv.MemberInvitedAt})
	}
	return out, nil
}

// Respond answers a pending invite. Accepting flips a forming crew to active
// once enough members have accepted; declining only marks the membership.
func (s *Service) Respond(ctx context.Context, userID, crewID uuid.UUID, accept bool) error {
	status := "declined"
	if accept {
		status = "active"
	}
	if _, err := s.store.RespondCrewInvite(ctx, db.RespondCrewInviteParams{
		CrewID: crewID, UserID: userID, Status: status,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotInvited
		}
		return err
	}
	if !accept {
		return nil
	}
	crew, err := s.store.GetCrew(ctx, crewID)
	if err != nil {
		return err
	}
	if crew.Status != "forming" {
		return nil
	}
	n, err := s.store.CountActiveCrewMembers(ctx, crewID)
	if err != nil {
		return err
	}
	if n >= minActiveToForm {
		if _, err := s.store.SetCrewStatus(ctx, db.SetCrewStatusParams{ID: crewID, Status: "active"}); err != nil {
			return err
		}
		s.ensureCrewThread(ctx, crewID)
	}
	return nil
}

// ensureCrewThread opens the crew's chat thread once it forms. A lost race
// (another accept creating it first) is fine - the partial unique index
// guarantees a single active thread per crew.
func (s *Service) ensureCrewThread(ctx context.Context, crewID uuid.UUID) {
	if _, err := s.store.GetActiveCrewThreadForCrew(ctx, &crewID); err == nil {
		return
	} else if !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("crew thread lookup failed", "error", err, "crew_id", crewID)
		return
	}
	if _, err := s.store.CreateCrewChatThread(ctx, &crewID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return
		}
		slog.Warn("crew thread create failed", "error", err, "crew_id", crewID)
	}
}

// Leave removes the caller from their most recent crew membership - an
// active crew or a pending invite alike. An active crew that drops below
// two members dissolves; forming crews are left for the matcher to reap.
func (s *Service) Leave(ctx context.Context, userID uuid.UUID) error {
	crews, err := s.store.ListCrewsForUser(ctx, userID)
	if err != nil {
		return err
	}
	if len(crews) == 0 {
		return ErrNoCrew
	}
	target := crews[0] // ListCrewsForUser orders by created_at DESC
	if _, err := s.store.LeaveCrew(ctx, db.LeaveCrewParams{CrewID: target.ID, UserID: userID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoCrew
		}
		return err
	}
	if target.MemberStatus != "active" {
		return nil
	}
	crew, err := s.store.GetCrew(ctx, target.ID)
	if err != nil {
		return err
	}
	if crew.Status != "active" && crew.Status != "paused" {
		return nil
	}
	n, err := s.store.CountActiveCrewMembers(ctx, target.ID)
	if err != nil {
		return err
	}
	if n < 2 {
		if _, err := s.store.SetCrewStatus(ctx, db.SetCrewStatusParams{ID: target.ID, Status: "dissolved"}); err != nil {
			return err
		}
		// Best-effort: dissolved crews already fail the membership checks that
		// gate thread access, so a missed close only leaves a stale row.
		if err := s.store.CloseCrewChatThreads(ctx, &target.ID); err != nil {
			slog.Warn("close crew threads failed", "error", err, "crew_id", target.ID)
		}
	}
	return nil
}

// ReportView is a crew report as the admin queue sees it.
type ReportView struct {
	ID         uuid.UUID  `json:"id"`
	CrewID     uuid.UUID  `json:"crew_id"`
	ReporterID uuid.UUID  `json:"reporter_id"`
	MessageID  *uuid.UUID `json:"message_id"`
	Reason     string     `json:"reason"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	CrewStatus string     `json:"crew_status"`
}

const (
	maxReportReason = 1000
	// Report resolutions an admin can apply; "reviewed" only marks the row.
	resolutionReviewed  = "reviewed"
	resolutionDismissed = "dismissed"
	resolutionActioned  = "actioned"
)

// Report files a member report against their crew. The first report on an
// active crew pauses it pending admin review; the reporter keeps access
// because paused crews still satisfy the membership checks.
func (s *Service) Report(ctx context.Context, userID, crewID uuid.UUID, reason string, messageID *uuid.UUID) (ReportView, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > maxReportReason {
		return ReportView{}, ErrInvalidInput
	}
	membership, err := s.store.GetCrewMembership(ctx, db.GetCrewMembershipParams{CrewID: crewID, UserID: userID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ReportView{}, ErrNotMember
		}
		return ReportView{}, err
	}
	if membership.Status != "active" {
		return ReportView{}, ErrNotMember
	}
	report, err := s.store.CreateCrewReport(ctx, db.CreateCrewReportParams{
		CrewID: crewID, ReporterID: userID, MessageID: messageID, Reason: reason,
	})
	if err != nil {
		return ReportView{}, err
	}
	crew, err := s.store.GetCrew(ctx, crewID)
	if err != nil {
		return ReportView{}, err
	}
	if crew.Status == "active" {
		if _, err := s.store.SetCrewStatus(ctx, db.SetCrewStatusParams{ID: crewID, Status: "paused"}); err != nil {
			return ReportView{}, err
		}
		crew.Status = "paused"
	}
	return ReportView{
		ID: report.ID, CrewID: report.CrewID, ReporterID: report.ReporterID,
		MessageID: report.MessageID, Reason: report.Reason, Status: report.Status,
		CreatedAt: report.CreatedAt, CrewStatus: crew.Status,
	}, nil
}

// ListReports returns the admin review queue, optionally filtered by status.
func (s *Service) ListReports(ctx context.Context, status *string, limit int32) ([]ReportView, error) {
	rows, err := s.store.ListCrewReports(ctx, db.ListCrewReportsParams{Status: status, RowLimit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]ReportView, 0, len(rows))
	for _, row := range rows {
		out = append(out, ReportView{
			ID: row.ID, CrewID: row.CrewID, ReporterID: row.ReporterID,
			MessageID: row.MessageID, Reason: row.Reason, Status: row.Status,
			CreatedAt: row.CreatedAt, CrewStatus: row.CrewStatus,
		})
	}
	return out, nil
}

// ResolveReport applies an admin resolution: reviewed only marks the row,
// dismissed restores a paused crew once no open reports remain, and actioned
// dissolves the crew and closes its chat threads.
func (s *Service) ResolveReport(ctx context.Context, reportID uuid.UUID, resolution string) (ReportView, error) {
	switch resolution {
	case resolutionReviewed, resolutionDismissed, resolutionActioned:
	default:
		return ReportView{}, ErrInvalidInput
	}
	updated, err := s.store.UpdateCrewReportStatus(ctx, db.UpdateCrewReportStatusParams{ID: reportID, Status: resolution})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ReportView{}, ErrNotFound
		}
		return ReportView{}, err
	}
	crew, err := s.store.GetCrew(ctx, updated.CrewID)
	if err != nil {
		return ReportView{}, err
	}
	view := ReportView{
		ID: updated.ID, CrewID: updated.CrewID, ReporterID: updated.ReporterID,
		MessageID: updated.MessageID, Reason: updated.Reason, Status: updated.Status,
		CreatedAt: updated.CreatedAt, CrewStatus: crew.Status,
	}
	switch resolution {
	case resolutionDismissed:
		open, err := s.store.CountOpenCrewReports(ctx, updated.CrewID)
		if err != nil {
			return ReportView{}, err
		}
		if open == 0 && crew.Status == "paused" {
			restored, err := s.store.SetCrewStatus(ctx, db.SetCrewStatusParams{ID: updated.CrewID, Status: "active"})
			if err != nil {
				return ReportView{}, err
			}
			view.CrewStatus = restored.Status
		}
	case resolutionActioned:
		if crew.Status != "dissolved" {
			if _, err := s.store.SetCrewStatus(ctx, db.SetCrewStatusParams{ID: updated.CrewID, Status: "dissolved"}); err != nil {
				return ReportView{}, err
			}
			view.CrewStatus = "dissolved"
		}
		if err := s.store.CloseCrewChatThreads(ctx, &updated.CrewID); err != nil {
			slog.Warn("close crew threads failed", "error", err, "crew_id", updated.CrewID)
		}
	}
	return view, nil
}

// Members lists the roster of a crew the caller belongs to. Membership in
// any live state (invited or active) grants read access; dissolved crews
// and departed members do not.
func (s *Service) Members(ctx context.Context, userID, crewID uuid.UUID) ([]Member, error) {
	membership, err := s.store.GetCrewMembership(ctx, db.GetCrewMembershipParams{CrewID: crewID, UserID: userID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotMember
		}
		return nil, err
	}
	if membership.Status != "invited" && membership.Status != "active" {
		return nil, ErrNotMember
	}
	crew, err := s.store.GetCrew(ctx, crewID)
	if err != nil {
		return nil, err
	}
	if crew.Status == "dissolved" {
		return nil, ErrNotMember
	}
	rows, err := s.store.ListCrewMembers(ctx, crewID)
	if err != nil {
		return nil, err
	}
	members := make([]Member, 0, len(rows))
	for _, row := range rows {
		if row.Status == "invited" || row.Status == "active" {
			members = append(members, toMember(row))
		}
	}
	return members, nil
}
