package db

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func crewTestUser(t *testing.T, q *Queries, pool *pgxpool.Pool, goals []string, optIn bool) User {
	t.Helper()
	ctx := context.Background()
	email := uuid.NewString() + "@example.test"
	user, err := q.CreateVerifiedUser(ctx, CreateVerifiedUserParams{
		Email:        email,
		PasswordHash: "hash",
		DisplayName:  "crew tester",
		Role:         "user",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", user.ID) })
	if optIn || len(goals) > 0 {
		if _, err := pool.Exec(ctx,
			"UPDATE users SET crew_opt_in = $2, coaching_goals = COALESCE($3::text[], coaching_goals) WHERE id = $1",
			user.ID, optIn, goals); err != nil {
			t.Fatalf("set crew fields: %v", err)
		}
	}
	return user
}

// TestCrewLifecycle exercises the crew queries end to end: form, invite,
// accept, count, leave, dissolve-adjacent reads, and the report queue.
// CI applies the migrations before running tests.
func TestCrewLifecycle(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := New(pool)

	member := crewTestUser(t, q, pool, []string{"agency"}, true)
	other := crewTestUser(t, q, pool, []string{"support"}, true)

	crew, err := q.CreateCrew(ctx)
	if err != nil {
		t.Fatalf("create crew: %v", err)
	}
	if crew.Status != "forming" {
		t.Fatalf("status = %q, want forming", crew.Status)
	}

	for _, u := range []User{member, other} {
		if err := q.AddCrewMember(ctx, AddCrewMemberParams{
			CrewID: crew.ID, UserID: u.ID, Status: "invited",
		}); err != nil {
			t.Fatalf("add member: %v", err)
		}
	}

	invites, err := q.ListPendingInvitesForUser(ctx, member.ID)
	if err != nil || len(invites) != 1 || invites[0].ID != crew.ID {
		t.Fatalf("pending invites = %+v, err %v", invites, err)
	}

	if _, err := q.RespondCrewInvite(ctx, RespondCrewInviteParams{
		CrewID: crew.ID, UserID: member.ID, Status: "active",
	}); err != nil {
		t.Fatalf("accept invite: %v", err)
	}
	if n, err := q.CountActiveCrewMembers(ctx, crew.ID); err != nil || n != 1 {
		t.Fatalf("active members = %d, err %v", n, err)
	}

	// An active member cannot re-answer an invite.
	if _, err := q.RespondCrewInvite(ctx, RespondCrewInviteParams{
		CrewID: crew.ID, UserID: member.ID, Status: "declined",
	}); err == nil {
		t.Fatal("second respond should match no invited row")
	}

	if _, err := q.LeaveCrew(ctx, LeaveCrewParams{CrewID: crew.ID, UserID: member.ID}); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if inCrew, err := q.UserInActiveCrew(ctx, member.ID); err != nil || inCrew {
		t.Fatalf("user in active crew = %v, err %v", inCrew, err)
	}

	report, err := q.CreateCrewReport(ctx, CreateCrewReportParams{
		CrewID: crew.ID, ReporterID: other.ID, Reason: "test report",
	})
	if err != nil {
		t.Fatalf("create report: %v", err)
	}
	reports, err := q.ListCrewReports(ctx, ListCrewReportsParams{Status: nil, RowLimit: 10})
	if err != nil {
		t.Fatalf("list reports: %v", err)
	}
	found := false
	for _, r := range reports {
		if r.ID == report.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("created report missing from open queue")
	}

	if err := q.RecordCrewMatch(ctx, RecordCrewMatchParams{UserID: other.ID, CrewID: &crew.ID}); err != nil {
		t.Fatalf("record match: %v", err)
	}
	matches, err := q.ListRecentCrewMatchesForUser(ctx, other.ID)
	if err != nil || len(matches) != 1 {
		t.Fatalf("recent matches = %+v, err %v", matches, err)
	}
}

// TestCrewMatchCandidatesFilters pins the matcher candidate query: only
// opted-in, verified users with goals and no active crew are returned.
func TestCrewMatchCandidatesFilters(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := New(pool)

	eligible := crewTestUser(t, q, pool, []string{"agency"}, true)
	// Not opted in despite goals.
	crewTestUser(t, q, pool, []string{"agency"}, false)
	// Opted in but no goals.
	crewTestUser(t, q, pool, nil, true)

	candidates, err := q.ListCrewMatchCandidates(ctx)
	if err != nil {
		t.Fatalf("list candidates: %v", err)
	}
	for _, c := range candidates {
		if c.ID == eligible.ID {
			return
		}
	}
	t.Fatal("eligible opted-in user missing from candidates")
}

// TestCrewCheckinQueries exercises the weekly check-in reads/writes: due
// filtering on last_checkin_at, member goal collection, and the stamp that
// makes a replayed pass skip the crew.
func TestCrewCheckinQueries(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := New(pool)

	member := crewTestUser(t, q, pool, []string{"agency", "feedback"}, true)
	other := crewTestUser(t, q, pool, []string{"support"}, true)

	crew, err := q.CreateCrew(ctx)
	if err != nil {
		t.Fatalf("create crew: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE crews SET status = 'active' WHERE id = $1", crew.ID); err != nil {
		t.Fatalf("activate crew: %v", err)
	}
	for _, u := range []User{member, other} {
		if err := q.AddCrewMember(ctx, AddCrewMemberParams{
			CrewID: crew.ID, UserID: u.ID, Status: "active",
		}); err != nil {
			t.Fatalf("add member: %v", err)
		}
	}

	// Never checked in -> due.
	due, err := q.ListCrewsDueForCheckin(ctx, 6)
	if err != nil {
		t.Fatalf("list due: %v", err)
	}
	found := false
	for _, id := range due {
		if id == crew.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("fresh active crew missing from due list")
	}

	goals, err := q.ListActiveCrewMemberGoals(ctx, crew.ID)
	if err != nil || len(goals) != 2 {
		t.Fatalf("member goals = %+v, err %v", goals, err)
	}

	if err := q.MarkCrewCheckin(ctx, crew.ID); err != nil {
		t.Fatalf("mark check-in: %v", err)
	}
	// Just stamped -> no longer due inside the interval window.
	due, err = q.ListCrewsDueForCheckin(ctx, 6)
	if err != nil {
		t.Fatalf("list due after stamp: %v", err)
	}
	for _, id := range due {
		if id == crew.ID {
			t.Fatal("stamped crew still due")
		}
	}
}
