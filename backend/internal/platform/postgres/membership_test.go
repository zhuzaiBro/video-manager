package postgres

import (
	"context"
	"net/http"
	"os"
	"testing"

	"github.com/zood/video-manager/internal/platform"
)

func TestMembershipOnRestoredDatabase(t *testing.T) {
	appDSN := createFixture(t, startIsolatedPostgres(t))
	db := openDB(t, "postgres://postgres@127.0.0.1:55499/zood_test?sslmode=disable")
	const adminID = "00000000-0000-4000-8000-000000000001"
	const memberID = "00000000-0000-4000-8000-000000000002"
	const missingID = "00000000-0000-4000-8000-000000000003"
	// Production has auth.uid() and profile RLS, but no local password schema.
	_, err := db.Exec(`
		ALTER TABLE public.user_profiles ADD username text NOT NULL, ADD display_name text,
			ADD avatar_url text, ADD is_admin boolean, ADD vip_level integer, ADD vip_expires_at timestamptz;
		CREATE TABLE auth.users (id uuid PRIMARY KEY, email text);
		CREATE TABLE public.membership_consultation_requests (
			id bigint PRIMARY KEY, user_id uuid REFERENCES public.user_profiles, status text, paid_at timestamptz);
		INSERT INTO public.user_profiles (id, username, is_admin, vip_level, vip_expires_at) VALUES
			('00000000-0000-4000-8000-000000000001', 'admin', true, 0, NULL),
			('00000000-0000-4000-8000-000000000002', 'student', false, 0, now());
		INSERT INTO auth.users VALUES ('00000000-0000-4000-8000-000000000003', 'Test.User@example.test');
		INSERT INTO public.membership_consultation_requests VALUES
			(5000000001, '00000000-0000-4000-8000-000000000002', 'pending', NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../../migrations/013_admin_membership.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	source, err := Open(appDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { source.db.Close() })
	svc := platform.NewService(source, nil, "postgres")
	svc.SetPrivileged(source)
	ctx := context.Background()
	admin := platform.Caller{UserID: adminID, Token: "session"}
	member := platform.Caller{UserID: memberID, Token: "session"}
	if _, err := source.SetMembership(platform.WithCaller(ctx, member), memberID, 5, 0); statusOf(err) != http.StatusForbidden {
		t.Fatalf("database allowed self-upgrade: %v", err)
	}
	for _, level := range []int{1, 5, 0} {
		result, err := svc.GrantMembership(ctx, admin, memberID, level, 0)
		if err != nil {
			t.Fatal(err)
		}
		profile := result["profile"].(map[string]any)
		if profile["vip_level"] != float64(level) || profile["vip_expires_at"] != nil || profile["username"] != "student" {
			t.Fatalf("unexpected result for VIP %d: %v", level, profile)
		}
	}
	const requestID = 5000000001
	if _, err := svc.GrantMembership(ctx, admin, missingID, 1, requestID); statusOf(err) != http.StatusConflict {
		t.Fatalf("mismatched consultation: %v", err)
	}
	var inserted bool
	if err := db.QueryRow("SELECT EXISTS (SELECT FROM public.user_profiles WHERE id = $1)", missingID).Scan(&inserted); err != nil || inserted {
		t.Fatalf("failed consultation left a profile: %v, %v", inserted, err)
	}
	if _, err := svc.GrantMembership(ctx, admin, missingID, 1, 0); err != nil {
		t.Fatalf("backfill from local account: %v", err)
	}
	if _, err := svc.GrantMembership(ctx, admin, memberID, 1, requestID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GrantMembership(ctx, admin, memberID, 4, requestID); statusOf(err) != http.StatusConflict {
		t.Fatalf("duplicate payment: %v", err)
	}
	var paid bool
	if err := db.QueryRow(`SELECT p.vip_level = 1 AND p.vip_expires_at IS NULL AND r.status='paid' AND r.paid_at IS NOT NULL
		FROM public.user_profiles p JOIN public.membership_consultation_requests r ON r.user_id=p.id
		WHERE r.id=$1 AND p.id=$2`, requestID, memberID).Scan(&paid); err != nil || !paid {
		t.Fatalf("membership and payment: %v, %v", paid, err)
	}
}
