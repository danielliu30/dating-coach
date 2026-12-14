package crew

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// stubStore records calls and answers from fixed fixtures.
type stubStore struct {
	crews       []db.ListCrewsForUserRow
	invites     []db.ListPendingInvitesForUserRow
	members     []db.ListCrewMembersRow
	crew        db.Crew
	membership  db.CrewMember
	activeCount int64

	respondErr  error
	leaveErr    error
	memberErr   error
	crewErr     error
	membersErr  error
	countErr    error
	setStatusEr error

	statusSets []string

	reportCrewID uuid.UUID
	openReports  int64
}

func (s *stubStore) ListCrewsForUser(context.Context, uuid.UUID) ([]db.ListCrewsForUserRow, error) {
	return s.crews, nil
}
func (s *stubStore) ListPendingInvitesForUser(context.Context, uuid.UUID) ([]db.ListPendingInvitesForUserRow, error) {
	return s.invites, nil
}
func (s *stubStore) ListCrewMembers(context.Context, uuid.UUID) ([]db.ListCrewMembersRow, error) {
	return s.members, s.membersErr
}
func (s *stubStore) GetCrew(context.Context, uuid.UUID) (db.Crew, error) {
	return s.crew, s.crewErr
}
func (s *stubStore) GetCrewMembership(context.Context, db.GetCrewMembershipParams) (db.CrewMember, error) {
	return s.membership, s.memberErr
}
func (s *stubStore) RespondCrewInvite(_ context.Context, arg db.RespondCrewInviteParams) (db.CrewMember, error) {
	if s.respondErr != nil {
		return db.CrewMember{}, s.respondErr
	}
	return db.CrewMember{CrewID: arg.CrewID, UserID: arg.UserID, Status: arg.Status}, nil
}
func (s *stubStore) LeaveCrew(_ context.Context, arg db.LeaveCrewParams) (db.CrewMember, error) {
	if s.leaveErr != nil {
		return db.CrewMember{}, s.leaveErr
	}
	return db.CrewMember{CrewID: arg.CrewID, UserID: arg.UserID, Status: "left"}, nil
}
func (s *stubStore) CountActiveCrewMembers(context.Context, uuid.UUID) (int64, error) {
	return s.activeCount, s.countErr
}
func (s *stubStore) SetCrewStatus(_ context.Context, arg db.SetCrewStatusParams) (db.Crew, error) {
	if s.setStatusEr != nil {
		return db.Crew{}, s.setStatusEr
	}
	s.statusSets = append(s.statusSets, arg.Status)
	return db.Crew{ID: arg.ID, Status: arg.Status}, nil
}
func (s *stubStore) GetActiveCrewThreadForCrew(context.Context, *uuid.UUID) (db.ChatThread, error) {
	return db.ChatThread{}, pgx.ErrNoRows
}
func (s *stubStore) CreateCrewChatThread(_ context.Context, crewID *uuid.UUID) (db.ChatThread, error) {
	return db.ChatThread{ID: uuid.New(), Kind: "crew", CrewID: crewID, Status: "active"}, nil
}
func (s *stubStore) CloseCrewChatThreads(context.Context, *uuid.UUID) error { return nil }
func (s *stubStore) CreateCrewReport(_ context.Context, arg db.CreateCrewReportParams) (db.CrewReport, error) {
	return db.CrewReport{
		ID: uuid.New(), CrewID: arg.CrewID, ReporterID: arg.ReporterID,
		MessageID: arg.MessageID, Reason: arg.Reason, Status: "open", CreatedAt: time.Now(),
	}, nil
}
func (s *stubStore) ListCrewReports(context.Context, db.ListCrewReportsParams) ([]db.ListCrewReportsRow, error) {
	return nil, nil
}

func (s *stubStore) UpdateCrewReportStatus(_ context.Context, arg db.UpdateCrewReportStatusParams) (db.CrewReport, error) {
	crewID := s.reportCrewID
	if crewID == uuid.Nil {
		crewID = uuid.New()
	}
	return db.CrewReport{ID: arg.ID, CrewID: crewID, Status: arg.Status, CreatedAt: time.Now()}, nil
}
func (s *stubStore) CountOpenCrewReports(context.Context, uuid.UUID) (int64, error) {
	return s.openReports, nil
}

func crewRow(id uuid.UUID, crewStatus, memberStatus string) db.ListCrewsForUserRow {
	return db.ListCrewsForUserRow{ID: id, Status: crewStatus, MemberStatus: memberStatus, CreatedAt: time.Now()}
}

func memberRow(userID uuid.UUID, status string) db.ListCrewMembersRow {
	return db.ListCrewMembersRow{
		CrewID: uuid.New(), UserID: userID, Status: status,
		DisplayName: "member", CoachingGoals: []string{"agency"}, InvitedAt: time.Now(),
	}
}

func TestMeListsCrewsInvitesAndLiveMembers(t *testing.T) {
	crewID := uuid.New()
	me := uuid.New()
	store := &stubStore{
		crews: []db.ListCrewsForUserRow{
			crewRow(crewID, "active", "active"),
			crewRow(uuid.New(), "forming", "invited"),
		},
		invites: []db.ListPendingInvitesForUserRow{
			{ID: uuid.New(), Status: "forming", MemberInvitedAt: time.Now()},
		},
		members: []db.ListCrewMembersRow{
			memberRow(me, "active"),
			memberRow(uuid.New(), "left"), // departed members are filtered out
		},
	}
	out, err := NewService(store).Me(context.Background(), me)
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	if len(out.Crews) != 2 || len(out.PendingInvites) != 1 {
		t.Fatalf("unexpected shape: %+v", out)
	}
	if len(out.Crews[0].Members) != 1 || out.Crews[0].Members[0].UserID != me {
		t.Fatalf("members = %+v", out.Crews[0].Members)
	}
}

func TestRespondAcceptFormsCrewAtThreshold(t *testing.T) {
	crewID := uuid.New()
	store := &stubStore{
		crew:        db.Crew{ID: crewID, Status: "forming"},
		activeCount: minActiveToForm,
	}
	if err := NewService(store).Respond(context.Background(), uuid.New(), crewID, true); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	if len(store.statusSets) != 1 || store.statusSets[0] != "active" {
		t.Fatalf("status sets = %v", store.statusSets)
	}
}

func TestRespondBelowThresholdStaysForming(t *testing.T) {
	store := &stubStore{
		crew:        db.Crew{ID: uuid.New(), Status: "forming"},
		activeCount: minActiveToForm - 1,
	}
	if err := NewService(store).Respond(context.Background(), uuid.New(), uuid.New(), true); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	if len(store.statusSets) != 0 {
		t.Fatalf("status sets = %v", store.statusSets)
	}
}

func TestRespondDeclineNeverTouchesCrewStatus(t *testing.T) {
	store := &stubStore{crew: db.Crew{Status: "forming"}}
	if err := NewService(store).Respond(context.Background(), uuid.New(), uuid.New(), false); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	if len(store.statusSets) != 0 {
		t.Fatalf("status sets = %v", store.statusSets)
	}
}

func TestRespondNoInviteIsConflict(t *testing.T) {
	store := &stubStore{respondErr: pgx.ErrNoRows}
	err := NewService(store).Respond(context.Background(), uuid.New(), uuid.New(), true)
	if !errors.Is(err, ErrNotInvited) {
		t.Fatalf("err = %v, want ErrNotInvited", err)
	}
}

func TestLeaveDissolvesCrewUnderTwoActive(t *testing.T) {
	crewID := uuid.New()
	store := &stubStore{
		crews:       []db.ListCrewsForUserRow{crewRow(crewID, "active", "active")},
		crew:        db.Crew{ID: crewID, Status: "active"},
		activeCount: 1,
	}
	if err := NewService(store).Leave(context.Background(), uuid.New()); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	if len(store.statusSets) != 1 || store.statusSets[0] != "dissolved" {
		t.Fatalf("status sets = %v", store.statusSets)
	}
}

func TestLeaveHealthyCrewStaysActive(t *testing.T) {
	crewID := uuid.New()
	store := &stubStore{
		crews:       []db.ListCrewsForUserRow{crewRow(crewID, "active", "active")},
		crew:        db.Crew{ID: crewID, Status: "active"},
		activeCount: 3,
	}
	if err := NewService(store).Leave(context.Background(), uuid.New()); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	if len(store.statusSets) != 0 {
		t.Fatalf("status sets = %v", store.statusSets)
	}
}

func TestLeaveWithoutCrew(t *testing.T) {
	err := NewService(&stubStore{}).Leave(context.Background(), uuid.New())
	if !errors.Is(err, ErrNoCrew) {
		t.Fatalf("err = %v, want ErrNoCrew", err)
	}
}

func TestMembersRequiresLiveMembership(t *testing.T) {
	crewID := uuid.New()
	userID := uuid.New()

	noRow := &stubStore{memberErr: pgx.ErrNoRows}
	if _, err := NewService(noRow).Members(context.Background(), userID, crewID); !errors.Is(err, ErrNotMember) {
		t.Fatalf("err = %v, want ErrNotMember", err)
	}

	departed := &stubStore{
		membership: db.CrewMember{CrewID: crewID, UserID: userID, Status: "left"},
		crew:       db.Crew{ID: crewID, Status: "active"},
	}
	if _, err := NewService(departed).Members(context.Background(), userID, crewID); !errors.Is(err, ErrNotMember) {
		t.Fatalf("err = %v, want ErrNotMember", err)
	}

	dissolved := &stubStore{
		membership: db.CrewMember{CrewID: crewID, UserID: userID, Status: "active"},
		crew:       db.Crew{ID: crewID, Status: "dissolved"},
	}
	if _, err := NewService(dissolved).Members(context.Background(), userID, crewID); !errors.Is(err, ErrNotMember) {
		t.Fatalf("err = %v, want ErrNotMember", err)
	}
}

func TestReportPausesActiveCrew(t *testing.T) {
	crewID := uuid.New()
	store := &stubStore{
		membership: db.CrewMember{CrewID: crewID, UserID: uuid.New(), Status: "active"},
		crew:       db.Crew{ID: crewID, Status: "active"},
	}
	view, err := NewService(store).Report(context.Background(), uuid.New(), crewID, "  felt unsafe  ", nil)
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	if view.Status != "open" || view.CrewStatus != "paused" || view.Reason != "felt unsafe" {
		t.Fatalf("view = %+v", view)
	}
	if len(store.statusSets) != 1 || store.statusSets[0] != "paused" {
		t.Fatalf("status sets = %v", store.statusSets)
	}
}

func TestReportRequiresActiveMember(t *testing.T) {
	store := &stubStore{memberErr: pgx.ErrNoRows}
	if _, err := NewService(store).Report(context.Background(), uuid.New(), uuid.New(), "reason", nil); !errors.Is(err, ErrNotMember) {
		t.Fatalf("err = %v, want ErrNotMember", err)
	}
	invited := &stubStore{membership: db.CrewMember{Status: "invited"}}
	if _, err := NewService(invited).Report(context.Background(), uuid.New(), uuid.New(), "reason", nil); !errors.Is(err, ErrNotMember) {
		t.Fatalf("err = %v, want ErrNotMember for invited", err)
	}
}

func TestReportRejectsEmptyReason(t *testing.T) {
	store := &stubStore{membership: db.CrewMember{Status: "active"}}
	if _, err := NewService(store).Report(context.Background(), uuid.New(), uuid.New(), "   ", nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
}

func TestResolveDismissedRestoresPausedCrewWhenClear(t *testing.T) {
	crewID := uuid.New()
	store := &stubStore{
		crew:         db.Crew{ID: crewID, Status: "paused"},
		reportCrewID: crewID,
	}
	view, err := NewService(store).ResolveReport(context.Background(), uuid.New(), "dismissed")
	if err != nil {
		t.Fatalf("ResolveReport: %v", err)
	}
	if view.CrewStatus != "active" {
		t.Fatalf("crew status = %q, want restored active", view.CrewStatus)
	}
}
